package service

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/backup"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/webdav"
	"gorm.io/gorm"
)

func setupBackup(t *testing.T) {
	t.Helper()
	truncate(t)
	require.NoError(t, model.DB.AutoMigrate(&model.BackupConfig{}))
	previous, configured := common.CryptoSecret, common.CryptoSecretConfigured
	common.CryptoSecret, common.CryptoSecretConfigured = "test-backup-credential-key", true
	t.Cleanup(func() {
		common.CryptoSecret, common.CryptoSecretConfigured = previous, configured
		require.NoError(t, model.DB.Delete(&model.BackupConfig{}, 1).Error)
	})
	t.Chdir(t.TempDir())
}

func TestBackupCredentialStorageAndBinding(t *testing.T) {
	setupBackup(t)
	cfg, err := model.GetBackupConfig()
	require.NoError(t, err)
	require.False(t, cfg.Enabled)
	cfg.Endpoint = "https://example.org/dav/"
	cfg.Username = "alice"
	cfg, err = PrepareBackupConfig(cfg.BackupSettings, "test-password")
	require.NoError(t, err)
	require.NoError(t, cfg.Save())
	saved, err := model.GetBackupConfig()
	require.NoError(t, err)
	assert.NotContains(t, saved.PasswordCiphertext, "test-password")
	data, err := common.Marshal(saved)
	require.NoError(t, err)
	assert.NotContains(t, string(data), saved.PasswordCiphertext)
	assert.NotContains(t, string(data), "test-password")
	saved.Keep = 12
	retained, err := PrepareBackupConfig(saved.BackupSettings, "")
	require.NoError(t, err)
	password, err := retained.Password()
	require.NoError(t, err)
	assert.Equal(t, "test-password", password)
	saved.Endpoint = "https://new.example.org/"
	_, err = PrepareBackupConfig(saved.BackupSettings, "")
	require.Error(t, err)
	_, err = saved.Password()
	require.Error(t, err)
	common.CryptoSecret = "rotated deployment key"
	_, err = retained.Password()
	require.Error(t, err)
	common.CryptoSecretConfigured = false
	_, err = retained.Password()
	require.Error(t, err)
}

func TestBackupWebDAVLoginSurvivesRestartWithoutDeploymentSecret(t *testing.T) {
	setupBackup(t)
	common.CryptoSecretConfigured = false
	cfg, err := PrepareBackupConfig(model.BackupSettings{Endpoint: "https://example.org/dav/", Directory: "/backup/", Username: "alice", DailyTime: "03:00", Keep: 7}, "test-password")
	require.NoError(t, err)
	require.NoError(t, cfg.Save())
	common.CryptoSecret = "different-process-secret"
	saved, err := model.GetBackupConfig()
	require.NoError(t, err)
	assert.NotContains(t, saved.PasswordCiphertext, "test-password")
	password, err := saved.Password()
	require.NoError(t, err)
	assert.Equal(t, "test-password", password)
	require.NoError(t, os.Remove(".webdav-credentials"))
	_, err = saved.Password()
	require.Error(t, err)
	assert.NoFileExists(t, ".webdav-credentials")
	require.NoError(t, saved.SetPassword("replacement-password"))
	password, err = saved.Password()
	require.NoError(t, err)
	assert.Equal(t, "replacement-password", password)
}

func TestBackupLegacyScheduleRequiresSaveBeforeUnencryptedUpload(t *testing.T) {
	setupBackup(t)
	settings := model.BackupSettings{Endpoint: "https://example.org/dav/", Directory: "/backup/", Username: "alice", DailyTime: "03:00", Keep: 7, Enabled: true}
	cfg, err := PrepareBackupConfig(settings, "test-password")
	require.NoError(t, err)
	cfg.NextRunAt = common.GetTimestamp() - 1
	require.NoError(t, model.DB.Create(cfg).Error)
	due, err := model.BackupDue(common.GetTimestamp())
	require.NoError(t, err)
	assert.False(t, due)
	_, _, err = StartManualBackup()
	require.Error(t, err)
	assert.Equal(t, int64(0), countSystemTasks(t, model.SystemTaskTypeDatabaseBackup))
	cfg, err = PrepareBackupConfig(settings, "")
	require.NoError(t, err)
	require.True(t, cfg.NeedsResave())
	assert.Greater(t, cfg.NextRunAt, common.GetTimestamp())
	require.NoError(t, cfg.Save())
	_, created, err := StartManualBackup()
	require.NoError(t, err)
	assert.True(t, created)
}

func TestBackupScheduleKeepsDailyTimeOrHours(t *testing.T) {
	zone := time.FixedZone("UTC+8", 8*3600)
	now := time.Date(2026, 10, 28, 3, 0, 0, 0, zone)
	for _, tc := range []struct {
		clock    string
		interval int
		want     time.Time
	}{
		{"03:00", 0, now.AddDate(0, 0, 1)},
		{"03:01", 0, now.Add(time.Minute)},
		{"01:00", 0, now.Add(22 * time.Hour)},
		{"03:00", 5, now.Add(5 * time.Hour)},
	} {
		next, err := nextBackupTime(model.BackupSettings{Enabled: true, DailyTime: tc.clock, IntervalHours: tc.interval}, now)
		require.NoError(t, err)
		assert.Equal(t, tc.want.Unix(), next)
	}
	for _, cfg := range []model.BackupSettings{{DailyTime: "24:00"}, {DailyTime: "03:00", IntervalHours: -1}, {DailyTime: "03:00", IntervalHours: 169}} {
		_, err := nextBackupTime(cfg, now)
		require.Error(t, err)
	}
}

func TestBackupTaskDeduplicatesAndConsumesMissedScheduleOnlyOnce(t *testing.T) {
	setupBackup(t)
	withSystemTaskRegistry(t, backupTaskHandler{})
	cfg, err := PrepareBackupConfig(model.BackupSettings{Endpoint: "https://127.0.0.1/dav/", Directory: "/backups/", Username: "alice", Keep: 7, DailyTime: "03:00", Enabled: true}, "secret-password")
	require.NoError(t, err)
	cfg.NextRunAt = common.GetTimestamp() - 1
	require.NoError(t, cfg.Save())
	runSystemTaskScheduler()
	task, created, err := StartManualBackup()
	require.NoError(t, err)
	assert.False(t, created)
	require.Equal(t, int64(1), countSystemTasks(t, model.SystemTaskTypeDatabaseBackup))
	claimed, ok, err := model.ClaimSystemTask(task.ID, task.Type, "runner", systemTaskLockUntil())
	require.NoError(t, err)
	require.True(t, ok)
	// An unreadable WebDAV login must not cause an endless scheduling loop.
	common.CryptoSecret = "rotated deployment key"
	backupTaskHandler{}.Run(t.Context(), claimed, "runner")
	finished, err := model.GetSystemTaskByTaskID(task.TaskID)
	require.NoError(t, err)
	require.NotNil(t, finished)
	assert.Equal(t, model.SystemTaskStatusFailed, finished.Status)
	assert.Contains(t, finished.Error, "WebDAV credential")
	assert.NotContains(t, finished.Error+finished.Payload, "secret-password")
	runSystemTaskScheduler()
	require.Equal(t, int64(1), countSystemTasks(t, model.SystemTaskTypeDatabaseBackup))
	updated, err := model.GetBackupConfig()
	require.NoError(t, err)
	assert.Greater(t, updated.NextRunAt, common.GetTimestamp())
	changed, err := model.AdvanceBackupSchedule(cfg.NextRunAt, updated.NextRunAt+1)
	require.NoError(t, err)
	assert.False(t, changed)
}

func TestBackupSiteHost(t *testing.T) {
	for _, tc := range []struct{ address, fallback, want string }{
		{"https://API.Example.org:8443/v1?foo=bar#hi", "other.example.org", "api.example.org"},
		{"api.example.org:3000", "", "api.example.org"},
		{"http://192.0.2.12:3000/", "dav.example.org", "192.0.2.12"},
		{"https://[2001:db8::1]:443/", "", "2001-db8--1"},
		{"https://例子.测试/", "", "xn--fsqu00a.xn--0zwm56d"},
		{"http://localhost:3000", "public.example.org:8443", "public.example.org"},
		{"", "198.51.100.2:3000", "198.51.100.2"},
		{"https://user:pass@other.example.org/", "site.example.org", "site.example.org"},
		{"../bad", "example.org", "example.org"},
	} {
		assert.Equal(t, tc.want, backupSiteHost(tc.address, tc.fallback), tc.address)
	}
}

func TestWebDAVBackupRestoresBusinessDataOffline(t *testing.T) {
	original := system_setting.ServerAddress
	system_setting.ServerAddress = "https://my.site.example:8443/console"
	t.Cleanup(func() { system_setting.ServerAddress = original })
	setupBackup(t)
	common.CryptoSecretConfigured = false
	seedUser(t, 107, 500000)
	seedToken(t, 108, 107, "test-token", 1234)
	seedChannel(t, 109)
	order := model.TopUp{UserId: 107, Amount: 45, TradeNo: "fixture-order", Status: "success"}
	require.NoError(t, model.DB.Create(&order).Error)
	handler := &webdav.Handler{Prefix: "/dav", FileSystem: webdav.NewMemFS(), LockSystem: webdav.NewMemLS()}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Some gateways reject MKCOL with a trailing slash, or report 409
		// rather than 404 when a parent collection is missing.
		if r.Method == "MKCOL" && strings.HasSuffix(r.URL.Path, "/") {
			w.WriteHeader(http.StatusConflict)
			return
		}
		if r.Method == "PROPFIND" && r.URL.Path == "/dav/backups/daily/" {
			if _, err := handler.FileSystem.Stat(r.Context(), "/backups"); os.IsNotExist(err) {
				w.WriteHeader(http.StatusConflict)
				return
			}
		}
		handler.ServeHTTP(w, r)
	}))
	defer srv.Close()
	cfg, err := PrepareBackupConfig(model.BackupSettings{Endpoint: srv.URL + "/dav", Directory: "/backups/daily/", Username: "alice", Keep: 7, DailyTime: "03:00"}, "password")
	require.NoError(t, err)
	require.NoError(t, cfg.Save())
	remote, err := backup.NewWebDAV(cfg.Endpoint, cfg.Directory, cfg.Username, "password", cfg.SiteID, srv.Client().Transport.(*http.Transport))
	require.NoError(t, err)
	defer remote.Close()
	var progress int
	result, err := runDatabaseBackup(t.Context(), cfg, remote, false, func(p int) error { progress = p; return nil })
	require.NoError(t, err)
	require.Empty(t, result.Warning)
	assert.True(t, strings.HasPrefix(result.File.Name, "newapi_my.site.example_"), result.File.Name)
	assert.Equal(t, 100, progress)
	require.NoError(t, remote.Verify(t.Context(), result.File.Name))
	body, _, err := remote.Open(t.Context(), result.File.Name)
	require.NoError(t, err)
	defer body.Close()
	dir := filepath.Join(t.TempDir(), "recovered")
	assert.Equal(t, ".gz", filepath.Ext(result.File.Name))
	_, err = backup.Extract(body, dir)
	require.NoError(t, err)
	recovered, err := gorm.Open(sqlite.Open(filepath.Join(dir, "database.sqlite")), &gorm.Config{})
	require.NoError(t, err)
	db, err := recovered.DB()
	require.NoError(t, err)
	defer db.Close()
	var user model.User
	var token model.Token
	var channel model.Channel
	var restoredOrder model.TopUp
	var settings model.BackupConfig
	require.NoError(t, recovered.First(&user, 107).Error)
	require.NoError(t, recovered.First(&token, 108).Error)
	require.NoError(t, recovered.First(&channel, 109).Error)
	require.NoError(t, recovered.First(&restoredOrder, order.Id).Error)
	require.NoError(t, recovered.First(&settings, 1).Error)
	assert.Equal(t, 500000, user.Quota)
	assert.Equal(t, 1234, token.RemainQuota)
	assert.Equal(t, "sk-test", channel.Key)
	assert.Equal(t, "fixture-order", restoredOrder.TradeNo)
	assert.Equal(t, cfg.BackupSettings, settings.BackupSettings)
	pass, err := settings.Password()
	require.NoError(t, err)
	assert.Equal(t, "password", pass)
}
