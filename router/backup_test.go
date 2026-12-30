package router

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBackupAPIRequiresRootAndDoesNotExposePassword(t *testing.T) {
	gin.SetMode(gin.TestMode)
	require.NoError(t, i18n.Init())
	setupChannelKeyRouteTestDB(t)
	pool, err := model.DB.DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	require.NoError(t, model.DB.AutoMigrate(&model.BackupConfig{}, &model.SystemTask{}))
	secret, configured := common.CryptoSecret, common.CryptoSecretConfigured
	t.Chdir(t.TempDir())
	common.CryptoSecret, common.CryptoSecretConfigured = "ephemeral", false
	t.Cleanup(func() { common.CryptoSecret, common.CryptoSecretConfigured = secret, configured })
	for role, name := range map[int]string{common.RoleRootUser: "root", common.RoleAdminUser: "admin"} {
		user := &model.User{Username: name, Role: role, AffCode: name, Status: common.UserStatusEnabled, AuthVersion: 1, Group: "default"}
		user.SetAccessToken(name + "-test-pat")
		require.NoError(t, model.DB.Create(user).Error)
	}
	r := gin.New()
	SetApiRouter(r)
	request := func(method, path, user, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/backup/"+path, strings.NewReader(body))
		req.Host = "backup-site.example.org:3000"
		req.Header.Set("Authorization", "Bearer "+user+"-test-pat")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	for _, tc := range [][2]string{{"GET", "config"}, {"PUT", "config"}, {"POST", "test"}, {"POST", "run"}, {"GET", "status"}, {"GET", "files"}, {"GET", "files/name"}, {"POST", "files/name/verify"}, {"POST", "files/name/restore"}, {"DELETE", "files/name"}} {
		w := request(tc[0], tc[1], "admin", "")
		assert.Equal(t, http.StatusForbidden, w.Code, "%s %s", tc[0], tc[1])
	}
	body := `{"endpoint":"https://example.org/dav/","directory":"/backup/","username":"alice","password":"test-password","daily_time":"03:00","keep":7,"enabled":true}`
	w := request("PUT", "config", "root", body)
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), `"success":true`)
	saved, err := model.GetBackupConfig()
	require.NoError(t, err)
	require.NotEmpty(t, saved.PasswordCiphertext)
	assert.Equal(t, "backup-site.example.org:3000", saved.SiteHost)
	w = request("GET", "config", "root", "")
	assert.Contains(t, w.Header().Get("Cache-Control"), "no-store")
	assert.Contains(t, w.Body.String(), `"has_password":true`)
	assert.NotContains(t, w.Body.String(), "test-password")
	assert.NotContains(t, w.Body.String(), saved.PasswordCiphertext)
	assert.NotContains(t, w.Body.String(), "recipient_ready")
	assert.NotContains(t, w.Body.String(), "secret_ready")
	w = request("POST", "run", "root", "")
	assert.Contains(t, w.Body.String(), `"success":true`)
	w = request("DELETE", "files/name", "root", "")
	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Contains(t, w.Body.String(), "SECURITY_PROOF_")
	w = request("POST", "files/name/restore", "root", `{"confirm":"RESTORE"}`)
	require.Equal(t, http.StatusForbidden, w.Code)
	require.Contains(t, w.Body.String(), "SECURITY_PROOF_")
	// A valid proof for deletion cannot authorize overwriting the database.
	var root model.User
	require.NoError(t, model.DB.Where("username = ?", "root").First(&root).Error)
	now := common.GetTimestamp()
	session := &model.UserSession{SID: "backup-restore", UserID: root.Id, Version: 1, UserAuthVersion: 1, Status: model.UserSessionStatusActive, RefreshHash: "test-hash", LoginMethod: "password", LastActiveAt: now, ExpiresAt: now + 600}
	require.NoError(t, model.CreateUserSession(session))
	identity := service.AuthIdentity{UserID: root.Id, SessionID: session.SID, SessionVersion: 1, UserAuthVersion: 1}
	access, _, err := service.IssueAccessToken(identity)
	require.NoError(t, err)
	for _, tc := range []struct {
		scope, body, want string
		status            int
	}{
		{"backup.delete", `{"confirm":"RESTORE"}`, "SECURITY_PROOF_SCOPE_MISMATCH", http.StatusForbidden},
		{"backup.restore", `{"confirm":"yes"}`, "type RESTORE", http.StatusOK},
	} {
		proof, _, err := service.IssueSecurityProof(identity, "2fa", []string{tc.scope})
		require.NoError(t, err)
		req := httptest.NewRequest("POST", "/api/backup/files/name/restore", strings.NewReader(tc.body))
		req.Header.Set("Authorization", "Bearer "+access)
		req.Header.Set("X-Security-Proof", proof)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		assert.Equal(t, tc.status, w.Code)
		assert.Contains(t, w.Body.String(), tc.want)
	}
	active, err := model.GetActiveSystemTask(model.SystemTaskTypeDatabaseRestore)
	require.NoError(t, err)
	assert.Nil(t, active)
	// Wait for the asynchronous audit fallback on rejected writes.
	require.EventuallyWithT(t, func(check *assert.CollectT) {
		model.FlushPendingLogs()
		var logs []model.Log
		require.NoError(check, model.LOG_DB.Where("type = ?", model.LogTypeManage).Find(&logs).Error)
		require.Len(check, logs, 6)
		for _, entry := range logs {
			assert.NotContains(check, entry.Other+entry.Content, "test-password")
		}
	}, 3*time.Second, 10*time.Millisecond)
}
