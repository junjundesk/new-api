package service

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/backup"
)

type restoreTaskHandler struct{}

type restorePayload struct {
	Name     string `json:"name"`
	Operator int    `json:"operator_id"`
	BootID   string `json:"boot_id"`
}

type restoreResult struct {
	Name       string `json:"name"`
	Version    string `json:"version"`
	SafetyCopy string `json:"safety_copy"`
	Operator   int    `json:"operator_id"`
}

// Only the process which accepted the interactive confirmation may execute it.
// A pending row inherited across a crash is never permission to replace a DB.
var restoreBootID = rand.Text()
var restoreReady = make(chan backup.SQLiteRestore)
var restoreTraffic restoreGate

type restoreGate struct {
	draining atomic.Bool
	active   atomic.Int64
}

// Track the lifetime of every HTTP handler, including upgraded connections
// which net/http.Server.Shutdown alone does not wait for.
func RestoreTrafficGuard(next http.Handler) http.Handler {
	if RestoreUnavailable() != "" {
		return next
	}
	return restoreTraffic.wrap(next)
}

func (g *restoreGate) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.active.Add(1)
		defer g.active.Add(-1)
		if g.draining.Load() {
			w.Header().Set("Retry-After", "10")
			http.Error(w, "Database restore in progress", http.StatusServiceUnavailable)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (g *restoreGate) drain(ctx context.Context) error {
	if !g.draining.CompareAndSwap(false, true) {
		return errors.New("database restore already in progress")
	}
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for g.active.Load() != 0 {
		select {
		case <-ctx.Done():
			g.draining.Store(false)
			return errors.New("active requests did not finish; database not replaced")
		case <-tick.C:
		}
	}
	return nil
}

func SQLiteRestoreReady() <-chan backup.SQLiteRestore { return restoreReady }

func init()                             { RegisterSystemTaskHandler(restoreTaskHandler{}) }
func (restoreTaskHandler) Type() string { return model.SystemTaskTypeDatabaseRestore }

// RestoreUnavailable returns a stable reason for the administration page.
func RestoreUnavailable() string {
	switch {
	case !common.UsingMainDatabase(common.DatabaseTypeSQLite):
		return "database"
	case runtime.GOOS != "linux":
		return "platform"
	case common.RedisEnabled:
		return "redis"
	case !common.IsMasterNode:
		return "node"
	}
	if _, err := os.Stat("/proc/self/exe"); err != nil {
		return "platform"
	}
	if _, err := model.SQLiteRestorePath(); err != nil {
		return "file"
	}
	return ""
}

func trustedBackup(remote *backup.WebDAV, name string) (backup.RemoteFile, error) {
	var result BackupTaskResult
	digest, err := remote.RestoreDigest(name)
	if err != nil {
		return backup.RemoteFile{}, err
	}
	raw, err := model.BackupUploadRecord(digest)
	if err != nil {
		return backup.RemoteFile{}, err
	}
	if err := common.UnmarshalJsonStr(raw, &result); err != nil || result.File.Name != name || result.File.SHA256 != digest || result.File.Size <= 0 {
		return backup.RemoteFile{}, errors.New("backup does not match local upload history")
	}
	return result.File, nil
}

func StartDatabaseRestore(name string, operator int) (*model.SystemTask, error) {
	if reason := RestoreUnavailable(); reason != "" {
		return nil, fmt.Errorf("online restore unavailable: %s", reason)
	}
	path, err := model.SQLiteRestorePath()
	if err != nil {
		return nil, err
	}
	if err := model.CheckSQLiteRestoreTarget(path, operator); err != nil {
		return nil, err
	}
	remote, err := SavedBackupRemote()
	if err != nil {
		return nil, err
	}
	defer remote.Close()
	if _, err := trustedBackup(remote, name); err != nil {
		return nil, err
	}
	task, created, err := EnqueueSystemTask(model.SystemTaskTypeDatabaseRestore, restorePayload{Name: name, Operator: operator, BootID: restoreBootID})
	if err != nil {
		return nil, err
	}
	if !created {
		return nil, errors.New("a restore is already active")
	}
	return task, nil
}

// The original task stays running until the handoff. Its success record is
// written only into the staged database, so a rollback cannot report success.
func (restoreTaskHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	ctx, cancel := context.WithTimeout(ctx, 35*time.Minute)
	defer cancel()
	if err := restoreDatabase(ctx, task, runnerID); err != nil {
		failSystemTask(task, runnerID, err)
	}
}

// Record completion in the new database as well. The request audit belongs
// to the pre-restore database when logs share the primary.
func AuditCompletedRestore(taskID string) {
	task, err := model.GetSystemTaskByTaskID(taskID)
	var result restoreResult
	if err != nil || task == nil || task.Type != model.SystemTaskTypeDatabaseRestore || common.UnmarshalJsonStr(task.Result, &result) != nil {
		common.SysError("could not locate committed SQLite restore record: " + taskID)
		return
	}
	model.RecordOperationAuditLog(result.Operator, "Restored SQLite database from "+result.Name, "", "backup.restore_completed", map[string]any{"name": result.Name, "task_id": taskID}, nil, nil)
	model.FlushPendingLogs()
	common.SysLog("SQLite restore completed: " + taskID + "; safety copy: " + result.SafetyCopy)
}

func restoreDatabase(ctx context.Context, task *model.SystemTask, runnerID string) error {
	var payload restorePayload
	if task.DecodePayload(&payload) != nil || payload.BootID != restoreBootID || payload.Operator <= 0 || common.GetTimestamp()-task.CreatedAt > 120 {
		return errors.New("restore confirmation expired; confirm again")
	}
	if reason := RestoreUnavailable(); reason != "" {
		return fmt.Errorf("online restore unavailable: %s", reason)
	}
	live, err := model.SQLiteRestorePath()
	if err != nil {
		return err
	}
	if err := model.CheckSQLiteRestoreTarget(live, payload.Operator); err != nil {
		return err
	}
	cfg, err := model.GetBackupConfig()
	if err != nil {
		return err
	}
	remote, err := BackupRemote(cfg)
	if err != nil {
		return err
	}
	defer remote.Close()
	file, err := trustedBackup(remote, payload.Name)
	if err != nil {
		return err
	}
	if err := model.UpdateSystemTaskState(task.TaskID, runnerID, SystemTaskProgress{Progress: 10}); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(filepath.Dir(live), ".new-api-restore-*")
	if err != nil {
		return errors.New("cannot create staging directory beside the SQLite file")
	}
	handedOff := false
	defer func() {
		if !handedOff {
			_ = os.RemoveAll(dir)
		}
	}()
	swap := backup.SQLiteRestore{Live: live, Dir: dir, TaskID: task.TaskID}
	manifest, err := remote.DownloadRestore(ctx, file, dir)
	if err != nil {
		return err
	}
	if err := model.UpdateSystemTaskState(task.TaskID, runnerID, SystemTaskProgress{Progress: 60}); err != nil {
		return err
	}
	result := restoreResult{Name: file.Name, Version: manifest.Version, SafetyCopy: filepath.Base(swap.SafetyCopy()), Operator: payload.Operator}
	if err := model.PrepareSQLiteReplacement(ctx, swap.Candidate(), cfg, task, payload.Operator, result); err != nil {
		return err
	}
	if err := model.UpdateSystemTaskState(task.TaskID, runnerID, SystemTaskProgress{Progress: 90}); err != nil {
		return err
	}
	drainCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if err := restoreTraffic.drain(drainCtx); err != nil {
		return err
	}
	defer func() {
		if !handedOff {
			restoreTraffic.draining.Store(false)
		}
	}()
	// Recheck mutable state after draining: a concurrent edit or backup
	// during a slow download must not be silently lost.
	current, err := model.GetBackupConfig()
	if err != nil {
		return err
	}
	if *current != *cfg {
		return errors.New("backup configuration changed; start restore again")
	}
	if err := model.CheckSQLiteRestoreTarget(live, payload.Operator); err != nil {
		return err
	}
	if err := model.UpdateSystemTaskState(task.TaskID, runnerID, SystemTaskProgress{Progress: 95}); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case restoreReady <- swap:
		handedOff = true
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
