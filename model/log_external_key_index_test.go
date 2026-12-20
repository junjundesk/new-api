package model

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func explainSQLiteQueryPlan(t *testing.T, db *gorm.DB, query string, args ...any) string {
	t.Helper()
	var rows []struct {
		Detail string `gorm:"column:detail"`
	}
	require.NoError(t, db.Raw("EXPLAIN QUERY PLAN "+query, args...).Scan(&rows).Error)
	details := make([]string, 0, len(rows))
	for _, row := range rows {
		details = append(details, row.Detail)
	}
	return strings.Join(details, " | ")
}

func TestMigrateLogExternalKeyIndexSQLiteReplacesLegacyIndexAndIsIdempotent(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })

	require.NoError(t, db.AutoMigrate(&Log{}))
	require.NoError(t, db.Exec("CREATE INDEX idx_logs_external_key_id ON logs (external_key_id)").Error)
	require.True(t, db.Migrator().HasIndex(&Log{}, legacyLogExternalKeyIndexName))

	require.NoError(t, migrateLogExternalKeyIndex(db, common.DatabaseTypeSQLite))
	assert.False(t, db.Migrator().HasIndex(&Log{}, legacyLogExternalKeyIndexName))
	assert.True(t, db.Migrator().HasIndex(&Log{}, partialLogExternalKeyIndexName))

	var indexSQL string
	require.NoError(t, db.Raw(
		"SELECT sql FROM sqlite_master WHERE type = 'index' AND tbl_name = 'logs' AND name = ?",
		partialLogExternalKeyIndexName,
	).Scan(&indexSQL).Error)
	assert.Contains(t, strings.ToLower(indexSQL), "where external_key_id > 0")
	assert.Contains(t, indexSQL, "(created_at, id, external_key_id)")

	// Re-running AutoMigrate and the helper must not recreate the legacy index.
	require.NoError(t, db.AutoMigrate(&Log{}))
	require.NoError(t, migrateLogExternalKeyIndex(db, common.DatabaseTypeSQLite))
	assert.False(t, db.Migrator().HasIndex(&Log{}, legacyLogExternalKeyIndexName))
	assert.True(t, db.Migrator().HasIndex(&Log{}, partialLogExternalKeyIndexName))
}

func TestLogExternalKeyPartialIndexQueryPlansWithoutAnalyze(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })

	require.NoError(t, db.AutoMigrate(&Log{}))
	require.NoError(t, migrateLogExternalKeyIndex(db, common.DatabaseTypeSQLite))
	require.NoError(t, db.Create(&Log{CreatedAt: 100, Type: LogTypeConsume, ExternalKeyID: 0}).Error)
	require.NoError(t, db.Create(&Log{CreatedAt: 200, Type: LogTypeConsume, ExternalKeyID: 42}).Error)
	require.NoError(t, db.Create(&Log{CreatedAt: 300, Type: LogTypeConsume, ExternalKeyID: 77}).Error)

	dry := db.Session(&gorm.Session{DryRun: true})
	var logs []Log

	usageStmt := applyLogGroupFilter(applyLogSourceFilter(dry.Model(&Log{}), LogGroupUsage, 0), LogTypeUnknown, LogGroupUsage).
		Where("logs.created_at >= ? AND logs.created_at <= ?", 100, 300).
		Order("logs.created_at desc, logs.id desc").
		Limit(100).
		Find(&logs).Statement
	usagePlan := explainSQLiteQueryPlan(t, db, usageStmt.SQL.String(), usageStmt.Vars...)
	assert.Contains(t, usagePlan, "idx_created_at_id")
	assert.NotContains(t, usagePlan, "external_key")

	extAllStmt := applyLogSourceFilter(dry.Model(&Log{}), LogGroupExternal, 0).
		Order("logs.created_at desc, logs.id desc").
		Limit(100).
		Find(&logs).Statement
	extAllPlan := explainSQLiteQueryPlan(t, db, extAllStmt.SQL.String(), extAllStmt.Vars...)
	assert.Contains(t, extAllPlan, partialLogExternalKeyIndexName)
	assert.NotContains(t, extAllPlan, "USE TEMP B-TREE FOR ORDER BY")

	extAllTimeStmt := applyLogSourceFilter(dry.Model(&Log{}), LogGroupExternal, 0).
		Where("logs.created_at >= ? AND logs.created_at <= ?", 100, 300).
		Order("logs.created_at desc, logs.id desc").
		Limit(100).
		Find(&logs).Statement
	extAllTimePlan := explainSQLiteQueryPlan(t, db, extAllTimeStmt.SQL.String(), extAllTimeStmt.Vars...)
	assert.Contains(t, extAllTimePlan, partialLogExternalKeyIndexName)
	assert.NotContains(t, extAllTimePlan, "USE TEMP B-TREE FOR ORDER BY")

	extOneStmt := applyLogSourceFilter(dry.Model(&Log{}), LogGroupExternal, 42).
		Order("logs.created_at desc, logs.id desc").
		Limit(100).
		Find(&logs).Statement
	extOnePlan := explainSQLiteQueryPlan(t, db, extOneStmt.SQL.String(), extOneStmt.Vars...)
	assert.Contains(t, extOnePlan, partialLogExternalKeyIndexName)
	assert.NotContains(t, extOnePlan, "USE TEMP B-TREE FOR ORDER BY")

	var filtered []Log
	require.NoError(t, applyLogSourceFilter(db.Model(&Log{}), LogGroupExternal, 42).Find(&filtered).Error)
	require.Len(t, filtered, 1)
	assert.Equal(t, 42, filtered[0].ExternalKeyID)
}
