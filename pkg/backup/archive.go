package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/QuantumNous/new-api/common"
)

const formatVersion = 1

type Manifest struct {
	Format    int            `json:"format"`
	Version   string         `json:"version"`
	CreatedAt time.Time      `json:"created_at"`
	Databases []DatabaseFile `json:"databases"`
}

type DatabaseFile struct {
	Type   common.DatabaseType `json:"type"`
	Name   string              `json:"name"`
	Size   int64               `json:"size"`
	SHA256 string              `json:"sha256"`
}

func databaseName(index int, dialect common.DatabaseType) string {
	base := "database"
	if index == 1 {
		base = "logs"
	}
	switch dialect {
	case common.DatabaseTypeSQLite:
		return base + ".sqlite"
	case common.DatabaseTypeMySQL:
		return base + ".sql"
	case common.DatabaseTypePostgreSQL:
		return base + ".dump"
	default:
		return ""
	}
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

// Create writes a standard, unencrypted tar.gz to dst. dir must be a private scratch
// directory. Only one uncompressed snapshot is kept on disk at a time.
func Create(ctx context.Context, dst io.Writer, dir string, sources ...Source) (string, error) {
	if len(sources) < 1 || len(sources) > 2 {
		return "", errors.New("a main database and at most one log database are required")
	}
	sum := sha256.New()
	compressed := gzip.NewWriter(io.MultiWriter(dst, sum))
	archive := tar.NewWriter(compressed)
	manifest := Manifest{Format: formatVersion, Version: common.Version, CreatedAt: time.Now().UTC()}
	for i, source := range sources {
		name := databaseName(i, source.Type)
		if name == "" {
			return "", errors.New("unsupported database type")
		}
		file, err := source.archiveSnapshot(ctx, dir, name, archive)
		if err != nil {
			return "", fmt.Errorf("snapshot %s: %w", name, err)
		}
		manifest.Databases = append(manifest.Databases, file)
	}
	data, err := common.Marshal(manifest)
	if err != nil {
		return "", err
	}
	if err := archive.WriteHeader(&tar.Header{Name: "manifest.json", Mode: 0600, Size: int64(len(data))}); err != nil {
		return "", err
	}
	if _, err := archive.Write(data); err != nil {
		return "", err
	}
	if err := errors.Join(archive.Close(), compressed.Close()); err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

func (s Source) archiveSnapshot(ctx context.Context, dir, name string, archive *tar.Writer) (DatabaseFile, error) {
	file := DatabaseFile{Type: s.Type, Name: name}
	path := filepath.Join(dir, name)
	if err := s.snapshot(ctx, dir, path); err != nil {
		return file, err
	}
	defer os.Remove(path)
	f, err := os.Open(path)
	if err != nil {
		return file, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return file, err
	}
	file.Size = info.Size()
	if file.Size == 0 {
		return file, errors.New("empty database dump")
	}
	if err := archive.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: file.Size}); err != nil {
		return file, err
	}
	sum := sha256.New()
	if _, err := io.Copy(io.MultiWriter(archive, sum), contextReader{ctx, f}); err != nil {
		return file, err
	}
	file.SHA256 = hex.EncodeToString(sum.Sum(nil))
	return file, nil
}

// Extract never opens a live database or overwrites an existing destination.
// Verify database checksums and the entire gzip stream before reporting
// success. The archive controls neither output paths nor permissions.
func Extract(src io.Reader, dir string) (*Manifest, error) {
	return extract(context.Background(), src, dir, 0)
}

// Online restores must bound expanded data as well as the download. The
// offline tool is not limited by the space on the running server.
func extract(ctx context.Context, src io.Reader, dir string, maxBytes int64) (*Manifest, error) {
	compressed, err := gzip.NewReader(src)
	if err != nil {
		return nil, err
	}
	defer compressed.Close()
	if err := os.Mkdir(dir, 0700); err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(dir)
		}
	}()
	var stream io.Reader = contextReader{ctx, compressed}
	var limit *io.LimitedReader
	if maxBytes > 0 {
		limit = &io.LimitedReader{R: stream, N: maxBytes + 1}
		stream = limit
	}
	archive := tar.NewReader(stream)
	var files []DatabaseFile
	var manifest Manifest
	for {
		header, err := archive.Next()
		if err != nil {
			return nil, fmt.Errorf("missing or corrupt backup manifest: %w", err)
		}
		if header.Typeflag != tar.TypeReg || header.Size <= 0 {
			return nil, errors.New("invalid backup entry")
		}
		if header.Name == "manifest.json" {
			if header.Size > 64<<10 || len(files) == 0 {
				return nil, errors.New("invalid backup manifest")
			}
			data, err := io.ReadAll(archive)
			if err != nil {
				return nil, err
			}
			if err := common.DecodeJsonStrict(bytes.NewReader(data), &manifest); err != nil {
				return nil, err
			}
			if manifest.Format != formatVersion || len(manifest.Databases) != len(files) {
				return nil, errors.New("unexpected backup format or database count")
			}
			for i, file := range files {
				if file != manifest.Databases[i] {
					return nil, errors.New("backup checksum or metadata mismatch")
				}
			}
			if _, err := archive.Next(); err != io.EOF {
				return nil, errors.New("invalid end of backup archive")
			}
			if n, err := io.Copy(io.Discard, stream); err != nil || n != 0 {
				return nil, errors.New("trailing data or corrupt backup stream")
			}
			if limit != nil && limit.N == 0 {
				return nil, errors.New("expanded backup exceeds the restore limit")
			}
			if err := os.WriteFile(filepath.Join(dir, "manifest.json"), data, 0600); err != nil {
				return nil, err
			}
			break
		}
		var file DatabaseFile
		for _, dialect := range []common.DatabaseType{common.DatabaseTypeSQLite, common.DatabaseTypeMySQL, common.DatabaseTypePostgreSQL} {
			if name := databaseName(len(files), dialect); name == header.Name {
				file = DatabaseFile{Name: name, Type: dialect, Size: header.Size}
				break
			}
		}
		if len(files) >= 2 || file.Name == "" {
			return nil, errors.New("unexpected database entry")
		}
		if maxBytes > 0 && file.Size > maxBytes {
			return nil, errors.New("insufficient space for expanded backup")
		}
		f, err := os.OpenFile(filepath.Join(dir, file.Name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return nil, err
		}
		sum := sha256.New()
		_, copyErr := io.Copy(io.MultiWriter(f, sum), archive)
		if err := errors.Join(copyErr, f.Close()); err != nil {
			return nil, err
		}
		file.SHA256 = hex.EncodeToString(sum.Sum(nil))
		files = append(files, file)
	}
	ok = true
	return &manifest, nil
}
