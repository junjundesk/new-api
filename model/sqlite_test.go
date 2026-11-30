package model

import (
	"path/filepath"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestSQLiteConnectionSettings(t *testing.T) {
	for _, tc := range []struct {
		name        string
		logDB       bool
		query       string
		timeout     int
		journalMode string
		foreignKeys int
	}{
		{"primary defaults", false, "", 30000, "delete", 0},
		{"dedicated log defaults", true, "", 30000, "wal", 0},
		{"unrelated pragma preserved", true, "?_pragma=foreign_keys(1)", 30000, "wal", 1},
		{"explicit zero timeout wins over legacy alias", true, "?_busy_timeout=777&_pragma=BUSY_TIMEOUT%20%3D%200", 0, "wal", 0},
		{"explicit journal with legacy timeout", true, "?_pragma=main.journal_mode(TRUNCATE)&_busy_timeout=1200", 1200, "truncate", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dsn := filepath.Join(t.TempDir(), "usage logs.db") + tc.query
			var db *gorm.DB
			var err error
			if tc.logDB {
				db, err = openLogSQLite(dsn)
			} else {
				t.Setenv("SQL_DSN", "")
				original := common.SQLitePath
				t.Cleanup(func() { common.SQLitePath = original })
				common.SQLitePath = dsn
				db, _, err = chooseDB("SQL_DSN", false)
			}
			require.NoError(t, err)
			pool, err := db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { assert.NoError(t, pool.Close()) })
			pool.SetMaxOpenConns(2)

			// Hold the first connection: settings must also apply to new pool connections.
			for range 2 {
				conn, err := pool.Conn(t.Context())
				require.NoError(t, err)
				t.Cleanup(func() { assert.NoError(t, conn.Close()) })
				var timeout, foreignKeys int
				var journalMode string
				require.NoError(t, conn.QueryRowContext(t.Context(), "PRAGMA busy_timeout").Scan(&timeout))
				require.NoError(t, conn.QueryRowContext(t.Context(), "PRAGMA journal_mode").Scan(&journalMode))
				require.NoError(t, conn.QueryRowContext(t.Context(), "PRAGMA foreign_keys").Scan(&foreignKeys))
				assert.Equal(t, tc.timeout, timeout)
				assert.Equal(t, tc.journalMode, journalMode)
				assert.Equal(t, tc.foreignKeys, foreignKeys)
			}
		})
	}
}

// existingRollbackLogDB represents a log file created by an older deployment.
func existingRollbackLogDB(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "usage logs.db")
	db, err := openSQLite(path+"?_pragma=journal_mode(DELETE)", false)
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	defer func() { assert.NoError(t, pool.Close()) }()
	require.NoError(t, db.AutoMigrate(&Log{}))
	require.NoError(t, db.Create(&Log{Type: LogTypeConsume, Quota: 7}).Error)
	return path
}

func TestSQLiteLogWriteWithOpenStatisticsReader(t *testing.T) {
	// Zero lock wait makes an incompatible reader/writer configuration fail immediately.
	db, err := openLogSQLite(existingRollbackLogDB(t) + "?_pragma=busy_timeout(0)")
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, pool.Close()) })
	pool.SetMaxOpenConns(2)

	reader := db.Begin()
	require.NoError(t, reader.Error)
	t.Cleanup(func() { assert.NoError(t, reader.Rollback().Error) })
	var total int
	require.NoError(t, reader.Model(&Log{}).Select("SUM(quota)").Scan(&total).Error)
	assert.Equal(t, 7, total)

	// The read transaction is still open on the first connection when the write commits.
	require.NoError(t, db.Create(&Log{Type: LogTypeConsume, Quota: 11}).Error)
	require.NoError(t, db.Model(&Log{}).Select("SUM(quota)").Scan(&total).Error)
	assert.Equal(t, 18, total)
}

func TestSQLiteReadOnlyLogPreservesJournalMode(t *testing.T) {
	path := existingRollbackLogDB(t)

	for _, access := range []string{"mode=ro", "immutable=1"} {
		t.Run(access, func(t *testing.T) {
			db, err := openLogSQLite("file:" + filepath.ToSlash(path) + "?" + access)
			require.NoError(t, err)
			pool, err := db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { assert.NoError(t, pool.Close()) })
			var mode string
			require.NoError(t, pool.QueryRow("PRAGMA journal_mode").Scan(&mode))
			assert.Equal(t, "delete", mode)
			_, err = pool.Exec("INSERT INTO logs (quota) VALUES (1)")
			assert.ErrorContains(t, err, "readonly")
		})
	}
}
