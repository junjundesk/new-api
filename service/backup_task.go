package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/backup"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

type backupTaskHandler struct{}

type backupTaskPayload struct {
	Manual bool `json:"manual"`
}

type BackupTaskResult struct {
	File    backup.RemoteFile `json:"file"`
	Warning string            `json:"warning,omitempty"`
}

func init() { RegisterSystemTaskHandler(backupTaskHandler{}) }

func (backupTaskHandler) Type() string { return model.SystemTaskTypeDatabaseBackup }

// The persistent schedule, not the time the last manual job finished, decides
// when the automatic job is due. A missed slot is run once after restart.
func (backupTaskHandler) Enabled() bool {
	due, err := model.BackupDue(common.GetTimestamp())
	if err != nil {
		common.SysError("backup scheduler: " + err.Error())
		return false
	}
	if !due {
		return false
	}
	active, err := model.GetActiveSystemTask(model.SystemTaskTypeDatabaseRestore)
	return err == nil && active == nil
}
func (backupTaskHandler) Interval() time.Duration { return 0 }
func (backupTaskHandler) NewPayload() any         { return backupTaskPayload{} }

func StartManualBackup() (*model.SystemTask, bool, error) {
	active, err := model.GetActiveSystemTask(model.SystemTaskTypeDatabaseRestore)
	if err != nil {
		return nil, false, err
	}
	if active != nil {
		return nil, false, errors.New("database restore in progress")
	}
	cfg, err := model.GetBackupConfig()
	if err != nil {
		return nil, false, err
	}
	if cfg.PasswordCiphertext == "" || cfg.NeedsResave() {
		return nil, false, errors.New("save the WebDAV settings before backing up")
	}
	remote, err := BackupRemote(cfg)
	if err != nil {
		return nil, false, err
	}
	remote.Close()
	return EnqueueSystemTask(model.SystemTaskTypeDatabaseBackup, backupTaskPayload{Manual: true})
}

func (backupTaskHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	var payload backupTaskPayload
	if err := task.DecodePayload(&payload); err != nil {
		failSystemTask(task, runnerID, err)
		return
	}
	cfg, err := model.GetBackupConfig()
	if err != nil {
		failSystemTask(task, runnerID, err)
		return
	}
	if !payload.Manual {
		now := time.Now()
		next, err := nextBackupTime(cfg.BackupSettings, now)
		if err != nil {
			failSystemTask(task, runnerID, err)
			return
		}
		if !cfg.Enabled || cfg.NextRunAt <= 0 || cfg.NextRunAt > now.Unix() {
			failSystemTask(task, runnerID, errors.New("backup schedule changed before execution"))
			return
		}
		advanced, err := model.AdvanceBackupSchedule(cfg.NextRunAt, next)
		if err != nil {
			failSystemTask(task, runnerID, err)
			return
		}
		if !advanced {
			failSystemTask(task, runnerID, errors.New("backup schedule already changed"))
			return
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Hour)
	defer cancel()
	var result BackupTaskResult
	remote, err := BackupRemote(cfg)
	if err == nil {
		defer remote.Close()
		result, err = runDatabaseBackup(ctx, cfg, remote, payload.Manual, func(progress int) error {
			return model.UpdateSystemTaskState(task.TaskID, runnerID, SystemTaskProgress{Total: 100, Processed: progress, Progress: progress})
		})
	}
	if err != nil {
		failSystemTask(task, runnerID, err)
		if cfg.NotifyFailure && !errors.Is(err, context.Canceled) && !errors.Is(err, model.ErrSystemTaskLockLost) {
			NotifyRootUser("database_backup", "New API: WebDAV 备份失败", err.Error())
		}
		return
	}
	if err := model.FinishSystemTask(task.TaskID, runnerID, model.SystemTaskStatusSucceeded, result, ""); err != nil {
		logSystemTaskLockError(ctx, task, err)
	}
	if result.Warning != "" {
		logger.LogWarn(ctx, "WebDAV backup retention: "+result.Warning)
		if cfg.NotifyFailure {
			NotifyRootUser("database_backup", "New API: 已完成备份，但清理旧备份失败", result.Warning)
		}
	}
}

func runDatabaseBackup(ctx context.Context, cfg *model.BackupConfig, remote *backup.WebDAV, manual bool, progress func(int) error) (BackupTaskResult, error) {
	var result BackupTaskResult
	if cfg.NeedsResave() {
		return result, errors.New("save the WebDAV settings before backing up")
	}
	if err := progress(5); err != nil {
		return result, err
	}
	if err := remote.EnsureDirectory(ctx); err != nil {
		return result, err
	}
	primary, err := model.DB.DB()
	if err != nil {
		return result, err
	}
	sources := []backup.Source{{Type: common.MainDatabaseType(), DB: primary, DSN: os.Getenv("SQL_DSN")}}
	if cfg.IncludeLogs {
		if model.LOG_DB == nil || model.LOG_DB == model.DB || common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
			return result, errors.New("configured independent log database is unavailable or unsupported")
		}
		logs, err := model.LOG_DB.DB()
		if err != nil {
			return result, err
		}
		sources = append(sources, backup.Source{Type: common.LogDatabaseType(), DB: logs, DSN: os.Getenv("LOG_SQL_DSN")})
	}
	if err := progress(15); err != nil {
		return result, err
	}
	created := time.Now()
	dir, err := os.MkdirTemp("", "new-api-backup-*")
	if err != nil {
		return result, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "archive.tar.gz")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return result, err
	}
	digest, buildErr := backup.Create(ctx, f, dir, sources...)
	if err := errors.Join(buildErr, f.Close()); err != nil {
		return result, fmt.Errorf("create backup: %w", err)
	}
	if err := progress(50); err != nil {
		return result, err
	}
	common.OptionMapRWMutex.RLock()
	address := system_setting.ServerAddress
	common.OptionMapRWMutex.RUnlock()
	host := backupSiteHost(address, cfg.SiteHost)
	result.File, err = remote.Upload(ctx, path, digest, host, manual, created)
	if err != nil {
		return result, err
	}
	if err := progress(95); err != nil {
		return result, err
	}
	if err := remote.Prune(ctx, result.File, cfg.Keep); err != nil {
		if errors.Is(err, backup.ErrChecksumMismatch) {
			return result, err
		}
		result.Warning = err.Error()
	}
	return result, progress(100)
}
