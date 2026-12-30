package model

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// SQLiteStartupFile resolves the configured database before opening it, so
// crash recovery cannot accidentally initialize an empty database instead.
func SQLiteStartupFile() string {
	if dsn := os.Getenv("SQL_DSN"); dsn != "" && !strings.HasPrefix(dsn, "local") {
		return ""
	}
	return sqliteFilePath(common.SQLitePath)
}

// SQLiteRestorePath is intentionally stricter than ordinary database startup.
// A memory/URI-only DB, symlink, or read-only handle cannot be atomically swapped.
func SQLiteRestorePath() (string, error) {
	raw, params, _ := strings.Cut(common.SQLitePath, "?")
	if raw == "" || strings.ContainsAny(raw, "%#") || strings.Contains(raw, ":memory:") || strings.Contains(params, "mode=ro") || strings.Contains(params, "mode=memory") || strings.Contains(params, "immutable=") {
		return "", errors.New("restore requires a writable SQLite file")
	}
	path := SQLiteStartupFile()
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("SQLite file not found or not a regular file")
	}
	return path, nil
}

func CheckSQLiteRestoreTarget(path string, operatorID int) error {
	if !common.UsingMainDatabase(common.DatabaseTypeSQLite) || !common.IsMasterNode || common.RedisEnabled {
		return errors.New("online restore requires a standalone SQLite primary without Redis")
	}
	var roots int64
	if err := DB.Model(&User{}).Where("id = ? AND role = ? AND status = ?", operatorID, common.RoleRootUser, common.UserStatusEnabled).Count(&roots).Error; err != nil || roots != 1 {
		return errors.New("restore operator is no longer an active root administrator")
	}
	var instances int64
	err := DB.Model(&SystemInstance{}).Where("node_name <> ? AND last_seen_at >= ?", common.NodeName, common.GetTimestamp()-SystemInstanceStaleAfterSeconds).Count(&instances).Error
	if err != nil {
		return err
	}
	if instances > 0 {
		return errors.New("stop other instances before restoring")
	}
	var active int64
	if err := DB.Model(&SystemTask{}).Where("type IN ? AND status IN ?", []string{SystemTaskTypeDatabaseBackup, SystemTaskTypeLogMigration, SystemTaskTypeLogCleanup}, activeSystemTaskStatuses()).Count(&active).Error; err != nil {
		return err
	}
	if active > 0 {
		return errors.New("wait for backups and log maintenance to finish")
	}
	var actual string
	if err := DB.Raw("SELECT file FROM pragma_database_list WHERE name = 'main'").Row().Scan(&actual); err != nil {
		return err
	}
	if actual == "" || filepath.Clean(actual) != path {
		return errors.New("configured SQLite path does not match the live database")
	}
	return nil
}

// New transactions are rejected after Close. Refuse to rename while any
// background job still has a connection checked out, even in rollback mode.
func CloseForSQLiteRestore() error {
	primary, err := DB.DB()
	if err != nil {
		return err
	}
	if err := CloseDB(); err != nil {
		return err
	}
	if primary.Stats().InUse != 0 {
		return errors.New("SQLite still has active writers; restore aborted")
	}
	return nil
}

// BackupUploadRecord locates the locally recorded successful upload, not just a
// matching digest supplied by the WebDAV server. Check the decoded result too.
func BackupUploadRecord(digest string) (string, error) {
	if len(digest) != 64 || strings.Trim(digest, "0123456789abcdef") != "" {
		return "", errors.New("invalid backup digest")
	}
	var task SystemTask
	err := DB.Select("result").Where("type = ? AND status = ? AND result LIKE ?", SystemTaskTypeDatabaseBackup, SystemTaskStatusSucceeded, "%"+digest+"%").Order("id DESC").Limit(1).Find(&task).Error
	if err != nil {
		return "", err
	}
	if task.Result == "" {
		return "", errors.New("no successful local upload record for this backup; use offline recovery")
	}
	return task.Result, nil
}

// PrepareSQLiteReplacement operates exclusively on a verified, private copy.
// A backup is captured while its own task is running. Do not bring that task,
// historical sessions, stale locks, or an old upload destination back to life.
func PrepareSQLiteReplacement(ctx context.Context, path string, cfg *BackupConfig, task *SystemTask, operatorID int, result any) (err error) {
	if !common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		return errors.New("SQLite main database required")
	}
	candidate, err := openSQLite(path+"?mode=rw&_pragma=trusted_schema(OFF)", false)
	if err != nil {
		return errors.New("cannot open SQLite backup")
	}
	pool, err := candidate.DB()
	if err != nil {
		return err
	}
	pool.SetMaxOpenConns(1)
	defer func() { err = errors.Join(err, pool.Close()) }()
	candidate = candidate.WithContext(ctx)
	var mode, integrity string
	if err := candidate.Raw("PRAGMA journal_mode=DELETE").Row().Scan(&mode); err != nil || mode != "delete" {
		return errors.New("unable to isolate the restored SQLite journal")
	}
	if err := candidate.Raw("PRAGMA integrity_check").Row().Scan(&integrity); err != nil || integrity != "ok" {
		return errors.New("SQLite integrity check failed")
	}
	for _, table := range []string{"users", "tokens", "channels", "top_ups", "options", "setups", "user_sessions", "auth_flows", "system_instances", "system_tasks", "system_task_locks", "backup_configs"} {
		if !candidate.Migrator().HasTable(table) {
			return fmt.Errorf("incompatible SQLite backup: missing %s", table)
		}
	}
	var count int64
	if err := candidate.Model(&BackupConfig{}).Where("id = ? AND site_id = ?", 1, cfg.SiteID).Count(&count).Error; err != nil || count != 1 || cfg.SiteID == "" {
		return errors.New("database belongs to a different backup site")
	}
	if err := candidate.Model(&User{}).Where("id = ? AND role = ? AND status = ?", operatorID, common.RoleRootUser, common.UserStatusEnabled).Count(&count).Error; err != nil || count != 1 {
		return errors.New("the current root administrator is not active in this backup")
	}
	if err := candidate.Migrator().AutoMigrate(&BackupConfig{}); err != nil {
		return err
	}
	payload, err := marshalSystemTaskJSON(result)
	if err != nil {
		return err
	}
	err = candidate.Transaction(func(tx *gorm.DB) error {
		for _, row := range []any{&UserSession{}, &AuthFlow{}, &SystemInstance{}, &SystemTaskLock{}, &BackupConfig{}} {
			if err := tx.Where("1 = 1").Delete(row).Error; err != nil {
				return err
			}
		}
		if err := tx.Create(cfg).Error; err != nil {
			return err
		}
		// Personal management tokens revoked after the snapshot must not be
		// reactivated. API keys in the tokens table are part of the restore.
		if err := tx.Unscoped().Model(&User{}).Where("access_token IS NOT NULL").UpdateColumn("access_token", nil).Error; err != nil {
			return err
		}
		if err := tx.Where("status IN ? OR type IN ?", activeSystemTaskStatuses(), []string{SystemTaskTypeDatabaseBackup, SystemTaskTypeDatabaseRestore}).Delete(&SystemTask{}).Error; err != nil {
			return err
		}
		// Preserve the local provenance of every retained WebDAV archive,
		// including newer backups absent from this point-in-time snapshot.
		var history []SystemTask
		err := DB.WithContext(ctx).Where("type IN ? AND status IN ?", []string{SystemTaskTypeDatabaseBackup, SystemTaskTypeDatabaseRestore}, []SystemTaskStatus{SystemTaskStatusSucceeded, SystemTaskStatusFailed}).FindInBatches(&history, 50, func(_ *gorm.DB, _ int) error {
			batch := append([]SystemTask(nil), history...)
			for i := range batch {
				batch[i].ID = 0
			}
			return tx.Create(&batch).Error
		}).Error
		if err != nil {
			return err
		}
		completed := SystemTask{TaskID: task.TaskID, Type: SystemTaskTypeDatabaseRestore, Status: SystemTaskStatusSucceeded, Payload: task.Payload, Result: payload, LockedBy: task.LockedBy, CreatedAt: task.CreatedAt}
		return tx.Create(&completed).Error
	})
	if err != nil {
		return err
	}
	if err := candidate.Raw("PRAGMA quick_check").Row().Scan(&integrity); err != nil || integrity != "ok" {
		return errors.New("prepared SQLite database failed verification")
	}
	return nil
}
