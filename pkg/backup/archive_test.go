package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	_ "github.com/glebarez/go-sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func openTestSQLite(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	return db
}

func TestStandardArchiveRestoresCommittedWALAndIndependentLogs(t *testing.T) {
	dir := t.TempDir()
	main := openTestSQLite(t, filepath.Join(dir, "live.sqlite"))
	logs := openTestSQLite(t, filepath.Join(dir, "live-logs.sqlite"))
	_, err := main.Exec(`PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0;
		CREATE TABLE users(id INTEGER PRIMARY KEY, quota INTEGER, name TEXT);
		CREATE TABLE tokens(user_id INTEGER, secret TEXT);
		INSERT INTO users VALUES (1, 500000, '测试用户'); INSERT INTO tokens VALUES (1, 'example-token');`)
	require.NoError(t, err)
	_, err = logs.Exec(`CREATE TABLE logs(id INTEGER PRIMARY KEY, user_id INTEGER); INSERT INTO logs VALUES (10, 1);`)
	require.NoError(t, err)
	require.FileExists(t, filepath.Join(dir, "live.sqlite-wal"))
	var archive bytes.Buffer
	sum, err := Create(t.Context(), &archive, dir, Source{Type: common.DatabaseTypeSQLite, DB: main}, Source{Type: common.DatabaseTypeSQLite, DB: logs})
	require.NoError(t, err)
	hash := sha256.Sum256(archive.Bytes())
	assert.Equal(t, hex.EncodeToString(hash[:]), sum)
	assert.NoFileExists(t, filepath.Join(dir, "database.sqlite"))
	_, err = main.Exec(`UPDATE users SET quota=0; DELETE FROM tokens`)
	require.NoError(t, err)

	out := filepath.Join(dir, "recovered")
	// Ordinary gzip/tar tools can read the snapshot without a key or our CLI.
	gz, err := gzip.NewReader(bytes.NewReader(archive.Bytes()))
	require.NoError(t, err)
	defer gz.Close()
	files := tar.NewReader(gz)
	for _, name := range []string{"database.sqlite", "logs.sqlite", "manifest.json"} {
		header, err := files.Next()
		require.NoError(t, err)
		assert.Equal(t, name, header.Name)
	}
	manifest, err := Extract(bytes.NewReader(archive.Bytes()), out)
	require.NoError(t, err)
	require.Len(t, manifest.Databases, 2)
	assert.FileExists(t, filepath.Join(out, "manifest.json"))
	_, err = Extract(bytes.NewReader(archive.Bytes()), out)
	require.ErrorIs(t, err, os.ErrExist)
	restored := openTestSQLite(t, filepath.Join(out, "database.sqlite"))
	var quota int
	var name, token, integrity string
	require.NoError(t, restored.QueryRow(`PRAGMA integrity_check`).Scan(&integrity))
	assert.Equal(t, "ok", integrity)
	require.NoError(t, restored.QueryRow(`SELECT users.quota, users.name, tokens.secret FROM users JOIN tokens ON users.id=tokens.user_id`).Scan(&quota, &name, &token))
	assert.Equal(t, 500000, quota)
	assert.Equal(t, "测试用户", name)
	assert.Equal(t, "example-token", token)
	restoredLogs := openTestSQLite(t, filepath.Join(out, "logs.sqlite"))
	var userID int
	require.NoError(t, restoredLogs.QueryRow(`SELECT user_id FROM logs WHERE id=10`).Scan(&userID))
	assert.Equal(t, 1, userID)
}

func TestExtractRejectsCorruption(t *testing.T) {
	dir := t.TempDir()
	db := openTestSQLite(t, ":memory:")
	_, err := db.Exec(`CREATE TABLE channels(id INTEGER PRIMARY KEY, data TEXT); INSERT INTO channels VALUES(1, 'sample')`)
	require.NoError(t, err)
	var archive bytes.Buffer
	_, err = Create(t.Context(), &archive, dir, Source{Type: common.DatabaseTypeSQLite, DB: db})
	require.NoError(t, err)
	data := archive.Bytes()
	corrupt := bytes.Clone(data)
	corrupt[len(corrupt)-1] ^= 1
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"truncated", data[:len(data)-1]},
		{"corrupt final block", corrupt},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := filepath.Join(dir, "recovered")
			_, err := Extract(bytes.NewReader(tc.data), out)
			require.Error(t, err)
			assert.NoDirExists(t, out)
		})
	}
}

func TestDumpToolsKeepPasswordsOutOfArgvAndRejectInvalidDSNs(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"pg_dump", "mysqldump", "pg_dump.exe", "mysqldump.exe"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), nil, 0700))
	}
	t.Setenv("PATH", dir)
	t.Setenv("SESSION_SECRET", "not-for-export")
	for _, tc := range []struct {
		dialect common.DatabaseType
		dsn     string
		env     string
	}{
		{common.DatabaseTypePostgreSQL, "postgresql://alice:sample%40password@db:5432/new-api?sslmode=require", "PGPASSWORD=sample@password"},
		{common.DatabaseTypePostgreSQL, "postgres://alice@db/new-api?password=sample%40password", "PGPASSWORD=sample@password"},
		{common.DatabaseTypeMySQL, "alice:sample@password@tcp(db:3306)/new-api?parseTime=true", "MYSQL_PWD=sample@password"},
	} {
		cmd, err := (Source{Type: tc.dialect, DSN: tc.dsn}).dumpCommand(t.Context())
		require.NoError(t, err)
		assert.NotContains(t, strings.Join(cmd.Args, " "), "sample")
		assert.NotContains(t, strings.Join(cmd.Env, " "), "not-for-export")
		assert.Contains(t, cmd.Env, tc.env)
	}
	for _, dialect := range []common.DatabaseType{common.DatabaseTypeMySQL, common.DatabaseTypePostgreSQL} {
		_, err := (Source{Type: dialect, DSN: "sample-password"}).dumpCommand(context.Background())
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "sample-password")
	}
}
