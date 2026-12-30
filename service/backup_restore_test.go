package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/backup"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/webdav"
	"gorm.io/gorm"
)

func TestRestoreMaintenanceRejectsNewTrafficAndAbortsOnDrainTimeout(t *testing.T) {
	var gate restoreGate
	entered := make(chan struct{})
	release := make(chan struct{})
	finished := make(chan struct{})
	handler := gate.wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/stream" {
			close(entered)
			<-release
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	go func() {
		defer close(finished)
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/stream", nil))
	}()
	<-entered
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := gate.drain(ctx)
	close(release)
	<-finished
	require.ErrorContains(t, err, "active requests")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("POST", "/write", nil))
	assert.Equal(t, http.StatusNoContent, w.Code)
	require.NoError(t, gate.drain(t.Context()))
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("POST", "/write", nil))
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	assert.NotEmpty(t, w.Header().Get("Retry-After"))
}

func TestRestoreCannotReplayAfterProcessRestart(t *testing.T) {
	setupBackup(t)
	task, err := model.CreateSystemTask(model.SystemTaskTypeDatabaseRestore, restorePayload{Operator: 1, BootID: "previous-process"}, nil)
	require.NoError(t, err)
	running, claimed, err := model.ClaimSystemTask(task.ID, task.Type, "runner", systemTaskLockUntil())
	require.NoError(t, err)
	require.True(t, claimed)
	restoreTaskHandler{}.Run(t.Context(), running, "runner")
	finished, err := model.GetSystemTaskByTaskID(task.TaskID)
	require.NoError(t, err)
	require.NotNil(t, finished)
	assert.Equal(t, model.SystemTaskStatusFailed, finished.Status)
	assert.Contains(t, finished.Error, "confirmation expired")
}

func TestRemoteRestorePreparesIsolatedDatabaseAndKeepsCurrentDestination(t *testing.T) {
	setupBackup(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Option{}, &model.Setup{}, &model.UserSession{}, &model.AuthFlow{}, &model.SystemInstance{}))
	require.NoError(t, model.DB.Create(&model.Setup{Version: common.Version, InitializedAt: 1}).Error)
	t.Cleanup(func() {
		for _, row := range []any{&model.Setup{}, &model.UserSession{}, &model.AuthFlow{}} {
			require.NoError(t, model.DB.Where("1=1").Delete(row).Error)
		}
	})
	user := model.User{Id: 401, Username: "restore-admin", Role: common.RoleRootUser, Status: common.UserStatusEnabled, Quota: 123, AffCode: "restore"}
	user.SetAccessToken("old-management-token")
	require.NoError(t, model.DB.Create(&user).Error)
	require.NoError(t, model.DB.Create(&model.UserSession{SID: "old-session", UserID: user.Id, UserAuthVersion: 1, RefreshHash: "old", Status: model.UserSessionStatusActive}).Error)
	require.NoError(t, model.DB.Create(&model.AuthFlow{UserId: user.Id, TokenHash: "old-flow"}).Error)
	seedToken(t, 402, user.Id, "restore-api-token", 456)
	srv := httptest.NewTLSServer(&webdav.Handler{Prefix: "/dav", FileSystem: webdav.NewMemFS(), LockSystem: webdav.NewMemLS()})
	defer srv.Close()
	cfg, err := PrepareBackupConfig(model.BackupSettings{Endpoint: srv.URL + "/dav", Directory: "/archive/", Username: "alice", Keep: 7, DailyTime: "03:00"}, "secret")
	require.NoError(t, err)
	require.NoError(t, cfg.Save())
	remote, err := backup.NewWebDAV(cfg.Endpoint, cfg.Directory, cfg.Username, "secret", cfg.SiteID, srv.Client().Transport.(*http.Transport))
	require.NoError(t, err)
	defer remote.Close()
	upload, err := model.CreateSystemTask(model.SystemTaskTypeDatabaseBackup, nil, nil)
	require.NoError(t, err)
	_, claimed, err := model.ClaimSystemTask(upload.ID, upload.Type, "test", systemTaskLockUntil())
	require.NoError(t, err)
	require.True(t, claimed)
	result, err := runDatabaseBackup(t.Context(), cfg, remote, true, func(int) error { return nil })
	require.NoError(t, err)
	_, err = model.BackupUploadRecord(result.File.SHA256)
	require.Error(t, err, "an unconfirmed upload is not trusted")
	require.NoError(t, model.FinishSystemTask(upload.TaskID, "test", model.SystemTaskStatusSucceeded, result, ""))
	_, err = model.BackupUploadRecord(result.File.SHA256)
	require.NoError(t, err)
	require.NoError(t, model.DB.Model(&user).Update("quota", 789).Error)
	cfg.Directory = "/destination-changed/"
	require.NoError(t, cfg.Save())
	restore, err := model.CreateSystemTask(model.SystemTaskTypeDatabaseRestore, nil, nil)
	require.NoError(t, err)
	dir := t.TempDir()
	_, err = remote.DownloadRestore(t.Context(), result.File, dir)
	require.NoError(t, err)
	path := filepath.Join(dir, "snapshot", "database.sqlite")
	other := *cfg
	other.SiteID = "another-site"
	require.ErrorContains(t, model.PrepareSQLiteReplacement(t.Context(), path, &other, restore, user.Id, nil), "different backup site")
	require.ErrorContains(t, model.PrepareSQLiteReplacement(t.Context(), path, cfg, restore, 9999, nil), "root administrator")
	require.NoError(t, model.PrepareSQLiteReplacement(t.Context(), path, cfg, restore, user.Id, result))
	candidate, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
	require.NoError(t, err)
	pool, err := candidate.DB()
	require.NoError(t, err)
	defer pool.Close()
	var previous, live model.User
	require.NoError(t, candidate.First(&previous, user.Id).Error)
	require.NoError(t, model.DB.First(&live, user.Id).Error)
	assert.Equal(t, 789, live.Quota)
	assert.Equal(t, 123, previous.Quota)
	assert.Nil(t, previous.AccessToken)
	assert.NotNil(t, live.AccessToken)
	var restored model.BackupConfig
	require.NoError(t, candidate.First(&restored, 1).Error)
	assert.Equal(t, cfg.Directory, restored.Directory)
	for _, row := range []any{&model.UserSession{}, &model.AuthFlow{}, &model.SystemTaskLock{}} {
		var count int64
		require.NoError(t, candidate.Model(row).Count(&count).Error)
		assert.Zero(t, count)
	}
	var jobs []model.SystemTask
	require.NoError(t, candidate.Order("id").Find(&jobs).Error)
	require.Len(t, jobs, 2)
	assert.Equal(t, upload.TaskID, jobs[0].TaskID)
	assert.Equal(t, restore.TaskID, jobs[1].TaskID)
	assert.Equal(t, model.SystemTaskStatusSucceeded, jobs[1].Status)
	var token model.Token
	require.NoError(t, candidate.First(&token, 402).Error)
	assert.Equal(t, 456, token.RemainQuota)
}
