package main

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"filippo.io/age"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/backup"
	_ "github.com/glebarez/go-sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExtractStandardAndLegacyWebDAVBackups(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec("CREATE TABLE accounts (id INTEGER PRIMARY KEY); INSERT INTO accounts VALUES (123)")
	require.NoError(t, err)
	var archive bytes.Buffer
	_, err = backup.Create(t.Context(), &archive, dir, backup.Source{Type: common.DatabaseTypeSQLite, DB: db})
	require.NoError(t, err)
	plain := filepath.Join(dir, "backup.tar.gz")
	require.NoError(t, os.WriteFile(plain, archive.Bytes(), 0600))
	first := filepath.Join(dir, "plain")
	require.NoError(t, run([]string{"extract", plain, first}))
	original, err := os.ReadFile(filepath.Join(first, "database.sqlite"))
	require.NoError(t, err)
	require.NotEmpty(t, original)

	// Legacy backups wrapped the same gzip stream with age.
	identity, err := age.GenerateHybridIdentity()
	require.NoError(t, err)
	key := filepath.Join(dir, "legacy.key")
	require.NoError(t, os.WriteFile(key, []byte(identity.String()+"\n"), 0600))
	var encrypted bytes.Buffer
	writer, err := age.Encrypt(&encrypted, identity.Recipient())
	require.NoError(t, err)
	_, err = writer.Write(archive.Bytes())
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	legacy := plain + ".age"
	require.NoError(t, os.WriteFile(legacy, encrypted.Bytes(), 0600))
	second := filepath.Join(dir, "old")
	require.Error(t, run([]string{"extract", legacy, second}))
	assert.NoDirExists(t, second)
	wrong, err := age.GenerateHybridIdentity()
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(key+".wrong", []byte(wrong.String()+"\n"), 0600))
	require.Error(t, run([]string{"extract", key + ".wrong", legacy, second}))
	assert.NoDirExists(t, second)
	require.NoError(t, run([]string{"extract", key, legacy, second}))
	restored, err := os.ReadFile(filepath.Join(second, "database.sqlite"))
	require.NoError(t, err)
	assert.Equal(t, original, restored)
}
