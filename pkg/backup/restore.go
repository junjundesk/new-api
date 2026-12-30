package backup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/shirou/gopsutil/disk"
)

// Restore only files with independently recorded successful uploads. The
// filename and remote directory listing alone are not a trust anchor.
func (d *WebDAV) RestoreDigest(name string) (string, error) {
	file, err := d.parseName(name)
	if err != nil {
		return "", err
	}
	if strings.HasSuffix(name, ".age") {
		return "", errors.New("encrypted archives require offline recovery")
	}
	return file.SHA256, nil
}

// DownloadRestore verifies the exact bytes before any decompression. dir is a
// private staging directory on the same filesystem as the live database.
func (d *WebDAV) DownloadRestore(ctx context.Context, trusted RemoteFile, dir string) (*Manifest, error) {
	digest, err := d.RestoreDigest(trusted.Name)
	if err != nil {
		return nil, err
	}
	const maxSize int64 = 32 << 30
	if digest != trusted.SHA256 || trusted.Size <= 0 || trusted.Size > maxSize {
		return nil, errors.New("invalid restore record or archive larger than 32 GiB")
	}
	space, err := disk.Usage(dir)
	if err != nil {
		return nil, err
	}
	const reserve = 128 << 20
	if space.Free <= uint64(trusted.Size)+reserve {
		return nil, errors.New("insufficient free space for database restore")
	}
	// Leave room for SQLite's journal and the current database's pending writes.
	limit := int64(min((space.Free-uint64(trusted.Size)-reserve)/2, uint64(maxSize)))
	if limit < 4096 {
		return nil, errors.New("insufficient free space to extract database")
	}
	body, length, err := d.Open(ctx, trusted.Name)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	if length >= 0 && length != trusted.Size {
		return nil, ErrChecksumMismatch
	}
	f, err := os.CreateTemp(dir, "download-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, sum), io.LimitReader(body, trusted.Size+1))
	if err != nil {
		return nil, errors.New("backup download interrupted")
	}
	if n != trusted.Size || hex.EncodeToString(sum.Sum(nil)) != digest {
		return nil, ErrChecksumMismatch
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	manifest, err := extract(ctx, f, filepath.Join(dir, "snapshot"), limit)
	if err != nil {
		return nil, fmt.Errorf("validate backup archive: %w", err)
	}
	if manifest.Databases[0].Type != common.DatabaseTypeSQLite || manifest.CreatedAt.IsZero() || manifest.Version == "" {
		return nil, errors.New("not a compatible SQLite backup")
	}
	return manifest, nil
}

// A swap is only allowed after the process has drained HTTP requests and
// closed its database pools. A hard link preserves the exact closed database
// before an atomic replacement. A pending directory is a durable rollback
// journal until the replacement process has initialized and bound its port.
type SQLiteRestore struct {
	Live   string
	Dir    string
	TaskID string
}

var restoreID = regexp.MustCompile(`^systask_[a-zA-Z0-9]{32}$`)

func (s SQLiteRestore) Candidate() string  { return filepath.Join(s.Dir, "snapshot", "database.sqlite") }
func (s SQLiteRestore) pending() string    { return s.Live + ".restore-pending" }
func (s SQLiteRestore) SafetyCopy() string { return s.Live + ".before-restore-" + s.TaskID }

func syncPath(path string) error {
	flag := os.O_RDONLY
	if runtime.GOOS == "windows" {
		// Windows cannot flush directory handles and requires write access for FlushFileBuffers.
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			return nil
		}
		flag = os.O_RDWR
	}
	f, err := os.OpenFile(path, flag, 0)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

func (s SQLiteRestore) Install() error {
	if !restoreID.MatchString(s.TaskID) || filepath.Dir(s.Dir) != filepath.Dir(s.Live) {
		return errors.New("invalid restore staging path")
	}
	for _, path := range []string{s.pending(), s.SafetyCopy()} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return errors.New("a restore journal or safety copy already exists")
		}
	}
	for _, path := range []string{s.Live, s.Candidate()} {
		st, err := os.Lstat(path)
		if err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
			return errors.New("expected a regular SQLite database file")
		}
		for _, ext := range []string{"-wal", "-shm", "-journal"} {
			if _, err := os.Lstat(path + ext); !errors.Is(err, os.ErrNotExist) {
				return errors.New("SQLite sidecar still present; refusing to replace an active database")
			}
		}
		if err := syncPath(path); err != nil {
			return err
		}
	}
	// The safety copy contains only the closed original, not the extracted
	// backup or the separate log database. No live path comes from the archive.
	journal := filepath.Join(s.Dir, "journal")
	if err := os.Mkdir(journal, 0700); err != nil {
		return err
	}
	if err := os.Link(s.Live, filepath.Join(journal, "previous.sqlite")); err != nil {
		return err
	}
	marker := filepath.Join(journal, "task")
	if err := os.WriteFile(marker, []byte(s.TaskID), 0600); err != nil {
		return err
	}
	if err := syncPath(marker); err != nil {
		return err
	}
	if err := syncPath(journal); err != nil {
		return err
	}
	if err := os.Rename(journal, s.pending()); err != nil {
		return err
	}
	if err := syncPath(filepath.Dir(s.Live)); err != nil {
		return err
	}
	if err := os.Rename(s.Candidate(), s.Live); err != nil {
		return err
	}
	return syncPath(filepath.Dir(s.Live))
}

// BeginSQLiteStartup runs before any database connection is opened. Only the
// direct restart after Install can try the new file. On any subsequent startup
// an unfinished switch is rolled back first, even after a crash during migration.
func BeginSQLiteStartup(live, trialID string) (*SQLiteRestore, error) {
	s := SQLiteRestore{Live: live}
	info, err := os.Lstat(s.pending())
	if errors.Is(err, os.ErrNotExist) && trialID == "" {
		return nil, nil
	}
	if err != nil || !info.IsDir() {
		return nil, errors.New("invalid SQLite restore journal")
	}
	id, err := os.ReadFile(filepath.Join(s.pending(), "task"))
	if err != nil || !restoreID.Match(id) {
		return nil, errors.New("damaged SQLite restore journal")
	}
	s.TaskID = string(id)
	previous := filepath.Join(s.pending(), "previous.sqlite")
	original, err := os.Lstat(previous)
	if err != nil || !original.Mode().IsRegular() {
		return nil, errors.New("missing pre-restore database")
	}
	current, err := os.Lstat(live)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if current != nil && !current.Mode().IsRegular() {
		return nil, errors.New("unexpected live database file type")
	}
	if !os.SameFile(current, original) {
		if trialID == s.TaskID && current != nil {
			return &s, nil
		}
		// A failed trial may have written a WAL. Quarantine it; never replay
		// it against the original. Keep previous.sqlite until rollback is durable.
		for _, ext := range []string{"-wal", "-shm", "-journal"} {
			if err := os.Rename(live+ext, filepath.Join(s.pending(), "failed.sqlite"+ext)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
		}
		link := filepath.Join(s.pending(), "rollback.sqlite")
		if err := os.Remove(link); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if err := os.Link(previous, link); err != nil {
			return nil, err
		}
		if err := os.Rename(link, live); err != nil {
			return nil, err
		}
		if err := syncPath(filepath.Dir(live)); err != nil {
			return nil, err
		}
	}
	failed := live + ".restore-failed-" + s.TaskID
	if err := os.Rename(s.pending(), failed); err != nil {
		return nil, err
	}
	if err := syncPath(filepath.Dir(live)); err != nil {
		return nil, err
	}
	// previous.sqlite now aliases the live inode. Do not leave a second
	// writable path to the production database in the diagnostic directory.
	if err := os.Remove(filepath.Join(failed, "previous.sqlite")); err != nil {
		return nil, err
	}
	common.SysLog("rolled back incomplete SQLite restore: " + s.TaskID)
	return nil, syncPath(failed)
}

func (s SQLiteRestore) Commit() error {
	if err := os.Rename(s.pending(), s.SafetyCopy()); err != nil {
		return err
	}
	return syncPath(filepath.Dir(s.Live))
}
