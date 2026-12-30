package backup

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/webdav"
)

func TestRemoteRestoreChecksLocalRecordAndDownloadBeforeExtraction(t *testing.T) {
	ctx := t.Context()
	fs := webdav.NewMemFS()
	remote := testDAV(t, &webdav.Handler{Prefix: "/dav", FileSystem: fs, LockSystem: webdav.NewMemLS()}, "backups", testSite)
	require.NoError(t, remote.EnsureDirectory(ctx))
	dir := t.TempDir()
	db := openTestSQLite(t, ":memory:")
	_, err := db.Exec("CREATE TABLE data(id INTEGER PRIMARY KEY); INSERT INTO data VALUES (17)")
	require.NoError(t, err)
	var archive bytes.Buffer
	digest, err := Create(ctx, &archive, dir, Source{Type: common.DatabaseTypeSQLite, DB: db})
	require.NoError(t, err)
	f := filepath.Join(dir, "backup.tar.gz")
	require.NoError(t, os.WriteFile(f, archive.Bytes(), 0600))
	record, err := remote.Upload(ctx, f, digest, "example.org", true, time.Now())
	require.NoError(t, err)
	manifest, err := remote.DownloadRestore(ctx, record, t.TempDir())
	require.NoError(t, err)
	assert.Equal(t, "database.sqlite", manifest.Databases[0].Name)
	for _, name := range []string{record.Name + ".age", strings.ReplaceAll(record.Name, testSite, strings.Repeat("9", 32)), "../" + record.Name} {
		_, err := remote.RestoreDigest(name)
		require.Error(t, err)
	}
	altered, err := fs.OpenFile(ctx, "/backups/"+record.Name, os.O_RDWR|os.O_TRUNC, 0600)
	require.NoError(t, err)
	data := archive.Bytes()
	data[5] ^= 1
	_, err = altered.Write(data)
	require.NoError(t, err)
	require.NoError(t, altered.Close())
	dest := t.TempDir()
	_, err = remote.DownloadRestore(ctx, record, dest)
	require.ErrorIs(t, err, ErrChecksumMismatch)
	assert.NoDirExists(t, filepath.Join(dest, "snapshot"))
	_, err = extract(context.Background(), bytes.NewReader(data), filepath.Join(dir, "small"), 1024)
	require.ErrorContains(t, err, "insufficient space")
	assert.NoDirExists(t, filepath.Join(dir, "small"))
}

func sqliteSwapFixture(t *testing.T) SQLiteRestore {
	t.Helper()
	dir := t.TempDir()
	swap := SQLiteRestore{Live: filepath.Join(dir, "main.db"), Dir: filepath.Join(dir, "staging"), TaskID: "systask_" + testSite}
	require.NoError(t, os.MkdirAll(filepath.Dir(swap.Candidate()), 0700))
	for path, value := range map[string]int{swap.Live: 300, swap.Candidate(): 100} {
		db := openTestSQLite(t, path)
		_, err := db.Exec("CREATE TABLE wallet(balance INTEGER)")
		require.NoError(t, err)
		_, err = db.Exec("INSERT INTO wallet VALUES(?)", value)
		require.NoError(t, err)
		require.NoError(t, db.Close())
	}
	return swap
}

func TestSQLiteRestoreRetainsOriginalAndCommitsOnlyAfterTrialStartup(t *testing.T) {
	s := sqliteSwapFixture(t)
	require.NoError(t, s.Install())
	trial, err := BeginSQLiteStartup(s.Live, s.TaskID)
	require.NoError(t, err)
	require.NotNil(t, trial)
	require.NoError(t, trial.Commit())
	next, err := BeginSQLiteStartup(s.Live, "")
	require.NoError(t, err)
	assert.Nil(t, next)
	for path, want := range map[string]int{s.Live: 100, filepath.Join(s.SafetyCopy(), "previous.sqlite"): 300} {
		db := openTestSQLite(t, path)
		var got int
		require.NoError(t, db.QueryRow("SELECT balance FROM wallet").Scan(&got))
		assert.Equal(t, want, got)
	}
}

func TestSQLiteRestoreRollsBackInterruptedStartupWithoutReplayingCandidateWAL(t *testing.T) {
	s := sqliteSwapFixture(t)
	require.NoError(t, s.Install())
	trial, err := BeginSQLiteStartup(s.Live, s.TaskID)
	require.NoError(t, err)
	require.NotNil(t, trial)
	// Simulate termination before startup acknowledged the new file.
	require.NoError(t, os.WriteFile(s.Live+"-wal", []byte("failed trial"), 0600))
	next, err := BeginSQLiteStartup(s.Live, "")
	require.NoError(t, err)
	assert.Nil(t, next)
	assert.NoFileExists(t, s.Live+"-wal")
	db := openTestSQLite(t, s.Live)
	var balance int
	require.NoError(t, db.QueryRow("SELECT balance FROM wallet").Scan(&balance))
	assert.Equal(t, 300, balance)
}

func TestSQLiteRestoreRefusesUncheckpointedDatabase(t *testing.T) {
	s := sqliteSwapFixture(t)
	require.NoError(t, os.WriteFile(s.Live+"-journal", []byte("pending"), 0600))
	require.ErrorContains(t, s.Install(), "sidecar")
	assert.FileExists(t, s.Live+"-journal")
	assert.FileExists(t, s.Candidate())
	assert.NoDirExists(t, s.pending())
}
