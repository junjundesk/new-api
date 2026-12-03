package router

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type externalKeyFixture struct {
	router  *gin.Engine
	owner   model.User
	channel model.Channel
}

func newExternalKeyFixture(t *testing.T) *externalKeyFixture {
	t.Helper()
	require.NoError(t, i18n.Init())
	setupChannelKeyRouteTestDB(t)
	secret, configured := common.CryptoSecret, common.CryptoSecretConfigured
	common.CryptoSecret, common.CryptoSecretConfigured = "transient-external-key-test-secret", false
	t.Cleanup(func() { common.CryptoSecret, common.CryptoSecretConfigured = secret, configured })
	require.NoError(t, model.DB.AutoMigrate(&model.Token{}, &model.Ability{}, &model.ActivityCode{}, &model.ActivityGrant{}))
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Log{}))
	model.LOG_DB = db
	for _, db := range []*gorm.DB{model.DB, model.LOG_DB} {
		pool, err := db.DB()
		require.NoError(t, err)
		pool.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = pool.Close() })
	}
	oldLogType := common.LogDatabaseType()
	common.SetLogDatabaseType(common.DatabaseTypeSQLite)
	model.InitDatabaseColumnNames()
	batchUpdates, countTokens := common.BatchUpdateEnabled, constant.CountToken
	common.BatchUpdateEnabled, constant.CountToken = false, false
	consume, export, errorLogs, selfUse := common.LogConsumeEnabled, common.DataExportEnabled, constant.ErrorLogEnabled, operation_setting.SelfUseModeEnabled
	common.LogConsumeEnabled, common.DataExportEnabled, constant.ErrorLogEnabled, operation_setting.SelfUseModeEnabled = true, false, true, true
	t.Cleanup(func() {
		common.BatchUpdateEnabled, constant.CountToken = batchUpdates, countTokens
		common.SetLogDatabaseType(oldLogType)
		common.LogConsumeEnabled, common.DataExportEnabled, constant.ErrorLogEnabled, operation_setting.SelfUseModeEnabled = consume, export, errorLogs, selfUse
	})
	f := &externalKeyFixture{
		router:  gin.New(),
		owner:   model.User{Username: "issuer", AffCode: "issuer", Group: "default", Role: common.RoleRootUser, Status: common.UserStatusEnabled, AuthVersion: 1, Quota: 1000, Setting: `{"billing_preference":"wallet_only"}`},
		channel: model.Channel{Name: "partner", Key: "upstream-secret", Models: "shared-model", Group: "default", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusManuallyDisabled},
	}
	f.owner.SetAccessToken("issuer-pat")
	require.NoError(t, model.DB.Create(&f.owner).Error)
	require.NoError(t, model.DB.Create(&f.channel).Error)
	registerChannelRoutes(f.router.Group("/api"))
	SetRelayRouter(f.router)
	return f
}

func (f *externalKeyFixture) request(method, path, key, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, req)
	return w
}

func (f *externalKeyFixture) issue(t *testing.T, allowDisabled bool) string {
	t.Helper()
	w := f.request("POST", "/api/channel/external-keys", "issuer-pat", fmt.Sprintf(`{"name":"same name","channel_id":%d,"allow_disabled":%t}`, f.channel.Id, allowDisabled))
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Header().Get("Cache-Control"), "no-store")
	var result struct {
		Success bool
		Data    struct{ Key string }
	}
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &result))
	require.True(t, result.Success, w.Body.String())
	require.True(t, strings.HasPrefix(result.Data.Key, "sk-ext-"))
	return result.Data.Key
}

func TestExternalChannelKeyIsRelayOnlyAndHonorsChannelState(t *testing.T) {
	f := newExternalKeyFixture(t)
	user := &model.User{Username: "viewer", AffCode: "viewer", Group: "default", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, AuthVersion: 1}
	user.SetAccessToken("viewer-pat")
	require.NoError(t, model.DB.Create(user).Error)
	assert.Equal(t, http.StatusForbidden, f.request("POST", "/api/channel/external-keys", "viewer-pat", `{"name":"partner","channel_id":1}`).Code)
	key := f.issue(t, false)
	private := f.issue(t, true)
	assert.Equal(t, http.StatusForbidden, f.request("GET", "/v1/models", key, "").Code)
	require.NoError(t, model.DB.Model(&f.channel).Updates(map[string]interface{}{
		"models": "shared-model,literal-*,gpt-4o-gizmo-*", "model_mapping": `{"partner-*":"shared-model"}`,
	}).Error)
	models := f.request("GET", "/v1/models", private, "")
	require.Equal(t, http.StatusOK, models.Code)
	assert.Contains(t, models.Body.String(), "shared-model")
	for _, name := range []string{"partner-v1", "gpt-4o-gizmo-example"} {
		entry := f.request("GET", "/v1/models/"+name, private, "")
		assert.Contains(t, entry.Body.String(), `"id":"`+name+`"`)
	}
	unlisted := f.request("GET", "/v1/models/literal-private", private, "")
	assert.Contains(t, unlisted.Body.String(), "model_not_found")
	assert.Equal(t, http.StatusForbidden, f.request("POST", "/v1/chat/completions", private, `{"model":"unsupported"}`).Code)
	assert.Equal(t, http.StatusUnauthorized, f.request("GET", "/api/channel/external-keys", private, "").Code)
	SetDashboardRouter(f.router)
	SetVideoRouter(f.router)
	assert.Equal(t, http.StatusUnauthorized, f.request("GET", "/v1/dashboard/billing/usage", private, "").Code)
	assert.Equal(t, http.StatusUnauthorized, f.request("GET", "/v1/videos/some-task", private, "").Code)
	assert.Equal(t, http.StatusUnauthorized, f.request("GET", "/v1/models", private+"-2", "").Code)
	var stored model.Token
	require.NoError(t, model.DB.Last(&stored).Error)
	list := f.request("GET", "/api/channel/external-keys", "issuer-pat", "")
	require.Equal(t, http.StatusOK, list.Code)
	assert.Contains(t, list.Body.String(), "partner")
	assert.NotContains(t, list.Body.String(), stored.Key)
	assert.NotContains(t, list.Body.String(), private)
	assert.NotContains(t, list.Body.String(), f.channel.Key)
	assert.Equal(t, http.StatusUnauthorized, f.request("GET", "/v1/models", "sk-"+stored.Key, "").Code)
	require.NoError(t, model.DB.Model(&f.channel).Update("status", common.ChannelStatusEnabled).Error)
	assert.Equal(t, http.StatusOK, f.request("GET", "/v1/models", key, "").Code)
	require.NoError(t, model.DB.Model(&f.channel).Update("status", common.ChannelStatusAutoDisabled).Error)
	assert.Equal(t, http.StatusForbidden, f.request("GET", "/v1/models", private, "").Code)
	require.NoError(t, model.DB.Delete(&f.channel).Error)
	assert.Equal(t, http.StatusForbidden, f.request("GET", "/v1/models", private, "").Code)
}

func TestExternalChannelKeyRevealScope(t *testing.T) {
	f := newExternalKeyFixture(t)
	master := common.IsMasterNode
	common.IsMasterNode = true
	t.Cleanup(func() { common.IsMasterNode = master })
	require.NoError(t, model.DB.AutoMigrate(&model.AuthzRole{}, &model.CasbinRule{}))
	require.NoError(t, authz.Init(model.DB))
	require.NoError(t, model.DB.Model(&f.owner).Update("role", common.RoleAdminUser).Error)
	key := f.issue(t, true) // ordinary channel operator, not root
	var issued model.Token
	require.NoError(t, model.DB.First(&issued).Error)
	raw := strings.TrimPrefix(key, "sk-ext-")
	assert.Equal(t, model.ExternalKeyDigest(raw), issued.Key)
	// An unconfigured process gets a different transient secret on restart.
	common.CryptoSecret = "different-transient-secret"

	legacy := model.Token{UserId: f.owner.Id, ExternalChannelId: f.channel.Id, Key: model.ExternalKeyDigest("legacy-secret")}
	personal := model.Token{UserId: f.owner.Id, Key: "personal-key"}
	require.NoError(t, legacy.Insert())
	require.NoError(t, personal.Insert())
	_, err := model.ValidateExternalChannelKey("legacy-secret")
	require.NoError(t, err)
	root := model.User{Username: "other-root", AffCode: "other-root", Role: common.RoleRootUser, Status: common.UserStatusEnabled}
	root.SetAccessToken("other-pat")
	require.NoError(t, model.DB.Create(&root).Error)

	const base = "/api/channel/external-keys"
	listFlags := func(pat string) map[int]bool {
		t.Helper()
		w := f.request("GET", base, pat, "")
		var body struct {
			Success bool
			Data    struct {
				Items []struct {
					ID        int
					CanReveal *bool `json:"can_reveal"`
				}
			}
		}
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &body))
		require.True(t, body.Success)
		for _, sensitive := range []string{raw, issued.Key, legacy.Key, personal.Key, f.channel.Key} {
			assert.NotContains(t, w.Body.String(), sensitive)
		}
		flags := map[int]bool{}
		for _, row := range body.Data.Items {
			require.NotNil(t, row.CanReveal)
			flags[row.ID] = *row.CanReveal
		}
		return flags
	}
	assert.Equal(t, map[int]bool{issued.Id: true, legacy.Id: false}, listFlags("issuer-pat"))
	assert.Equal(t, map[int]bool{issued.Id: false, legacy.Id: false}, listFlags("other-pat"))
	reveal := func(id int, pat string) *httptest.ResponseRecorder {
		return f.request("POST", fmt.Sprintf("%s/%d/reveal", base, id), pat, "")
	}
	w := reveal(issued.Id, "issuer-pat")
	assert.Contains(t, w.Header().Get("Cache-Control"), "no-store")
	var success struct {
		Success bool
		Data    map[string]string
	}
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &success))
	require.True(t, success.Success)
	assert.Equal(t, map[string]string{"key": key}, success.Data)
	missing := reveal(9999, "issuer-pat").Body.String()
	require.Contains(t, missing, `"success":false`)
	assert.NotContains(t, missing, `"key":`)
	for _, denied := range []*httptest.ResponseRecorder{reveal(issued.Id, "other-pat"), reveal(legacy.Id, "issuer-pat"), reveal(personal.Id, "issuer-pat")} {
		assert.JSONEq(t, missing, denied.Body.String())
	}
	assert.Equal(t, http.StatusUnauthorized, reveal(issued.Id, key).Code)
	require.NoError(t, authz.SetUserPermissions(f.owner.Id, authz.PermissionsMap{authz.ResourceChannel: {authz.ActionRead: true, authz.ActionOperate: false}}))
	assert.True(t, listFlags("issuer-pat")[issued.Id], "metadata describes row eligibility, not RBAC")
	assert.Equal(t, http.StatusForbidden, reveal(issued.Id, "issuer-pat").Code)
	require.NoError(t, authz.ClearUserPermissions(f.owner.Id))
	require.Contains(t, f.request("DELETE", fmt.Sprintf("%s/%d", base, issued.Id), "issuer-pat", "").Body.String(), `"success":true`)
	assert.Equal(t, map[int]bool{issued.Id: false, legacy.Id: false}, listFlags("issuer-pat"))
	assert.JSONEq(t, missing, reveal(issued.Id, "issuer-pat").Body.String())
	var revoked model.Token
	require.NoError(t, model.DB.First(&revoked, issued.Id).Error)
	assert.Nil(t, revoked.ExternalKeyPlaintext)
}

func TestExternalChannelKeyRevealRateLimit(t *testing.T) {
	f := newExternalKeyFixture(t)
	key := f.issue(t, true)
	var issued model.Token
	require.NoError(t, model.DB.First(&issued).Error)

	// A fresh shared limiter avoids dependence on requests made by other tests.
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	oldClient, oldRedis := common.RDB, common.RedisEnabled
	enabled, limit, duration := common.CriticalRateLimitEnable, common.CriticalRateLimitNum, common.CriticalRateLimitDuration
	common.RDB, common.RedisEnabled = client, true
	common.CriticalRateLimitEnable, common.CriticalRateLimitNum, common.CriticalRateLimitDuration = true, 1, 30
	t.Cleanup(func() {
		common.RDB, common.RedisEnabled = oldClient, oldRedis
		common.CriticalRateLimitEnable, common.CriticalRateLimitNum, common.CriticalRateLimitDuration = enabled, limit, duration
		_ = client.Close()
	})
	f.router = gin.New()
	registerChannelRoutes(f.router.Group("/api"))
	path := fmt.Sprintf("/api/channel/external-keys/%d/reveal", issued.Id)
	require.Contains(t, f.request("POST", path, "issuer-pat", "").Body.String(), key)
	limited := f.request("POST", path, "issuer-pat", "")
	assert.Equal(t, http.StatusTooManyRequests, limited.Code)
	assert.Contains(t, limited.Header().Get("Cache-Control"), "no-store")
	assert.NotContains(t, limited.Body.String(), key)
}

func TestExternalChannelKeyEncryptedRevealRequiresOriginalSecret(t *testing.T) {
	f := newExternalKeyFixture(t)
	common.CryptoSecret, common.CryptoSecretConfigured = "external-key-test-secret", true
	key := f.issue(t, true)
	f.issue(t, true)
	var tokens []model.Token
	require.NoError(t, model.DB.Order("id").Find(&tokens).Error)
	require.Len(t, tokens, 2)
	require.NotNil(t, tokens[0].ExternalKeyCiphertext)
	assert.Nil(t, tokens[0].ExternalKeyPlaintext, "encrypted issuance must not also persist a plaintext copy")
	assert.NotContains(t, *tokens[0].ExternalKeyCiphertext, strings.TrimPrefix(key, "sk-ext-"))
	const base = "/api/channel/external-keys"
	list := f.request("GET", base, "issuer-pat", "")
	assert.Contains(t, list.Body.String(), `"can_reveal":true`)
	assert.NotContains(t, list.Body.String(), *tokens[0].ExternalKeyCiphertext)
	revealPath := fmt.Sprintf("%s/%d/reveal", base, tokens[0].Id)
	common.CryptoSecretConfigured = false
	assert.Contains(t, f.request("GET", base, "issuer-pat", "").Body.String(), `"can_reveal":false`)
	denied := f.request("POST", revealPath, "issuer-pat", "")
	require.Contains(t, denied.Body.String(), `"success":false`)
	assert.NotContains(t, denied.Body.String(), `"key":`)
	common.CryptoSecret, common.CryptoSecretConfigured = "different persistent secret", true
	assert.JSONEq(t, denied.Body.String(), f.request("POST", revealPath, "issuer-pat", "").Body.String())
	common.CryptoSecret = "external-key-test-secret"
	require.Contains(t, f.request("POST", revealPath, "issuer-pat", "").Body.String(), key)
	// A valid envelope copied from a sibling row must not disclose either key.
	require.NoError(t, model.DB.Model(&tokens[0]).Update("external_key_ciphertext", tokens[1].ExternalKeyCiphertext).Error)
	assert.JSONEq(t, denied.Body.String(), f.request("POST", revealPath, "issuer-pat", "").Body.String())
	assert.Equal(t, http.StatusOK, f.request("GET", "/v1/models", key, "").Code)
	require.NoError(t, model.RevokeExternalChannelKey(tokens[1].Id))
	var revoked model.Token
	require.NoError(t, model.DB.First(&revoked, tokens[1].Id).Error)
	assert.Nil(t, revoked.ExternalKeyCiphertext)
}

func externalKeyUpstream(t *testing.T, key, content string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer "+key, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id":"chat-1","object":"chat.completion","model":"shared-model","choices":[{"index":0,"message":{"role":"assistant","content":%q},"finish_reason":"stop"}],"usage":{"prompt_tokens":2,"completion_tokens":1,"total_tokens":3}}`, content)
	}))
	t.Cleanup(server.Close)
	return server
}

func TestExternalChannelTrafficRemainsSeparateAfterRevocation(t *testing.T) {
	f := newExternalKeyFixture(t)
	key := f.issue(t, true)
	var ext model.Token
	require.NoError(t, model.DB.First(&ext).Error)
	normal := model.Token{UserId: f.owner.Id, Key: "personal", Name: ext.Name, UnlimitedQuota: true, ExpiredTime: -1}
	require.NoError(t, normal.Insert())
	require.NoError(t, model.DB.AutoMigrate(&model.UserBonusGrant{}))
	oldPrice, oldGroup, oldUnit := ratio_setting.ModelPrice2JSONString(), ratio_setting.GroupRatio2JSONString(), common.QuotaPerUnit
	common.QuotaPerUnit = 100
	t.Cleanup(func() {
		common.QuotaPerUnit = oldUnit
		require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(oldPrice))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(oldGroup))
	})
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"shared-model":0.5}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1}`))
	partner := externalKeyUpstream(t, f.channel.Key, "partner response")
	require.NoError(t, model.DB.Model(&f.channel).Update("base_url", partner.URL).Error)
	ordinaryUpstream := externalKeyUpstream(t, "ordinary-upstream", "ordinary response")
	ordinary := model.Channel{Name: "ordinary", Type: constant.ChannelTypeOpenAI, Key: "ordinary-upstream", BaseURL: &ordinaryUpstream.URL, Models: "shared-model", Status: common.ChannelStatusEnabled, Group: "default"}
	require.NoError(t, model.DB.Create(&ordinary).Error)
	require.NoError(t, ordinary.AddAbilities(nil))
	for _, tc := range []struct{ key, response string }{{key, "partner response"}, {"sk-personal", "ordinary response"}} {
		reply := f.request("POST", "/v1/chat/completions", tc.key, `{"model":"shared-model","messages":[{"role":"user","content":"hello"}]}`)
		require.Equal(t, http.StatusOK, reply.Code, reply.Body.String())
		assert.Contains(t, reply.Body.String(), tc.response)
	}
	owner, err := model.GetUserById(f.owner.Id, false)
	require.NoError(t, err)
	assert.Equal(t, 900, owner.Quota)
	for _, id := range []int{ext.Id, normal.Id} {
		billed, err := model.GetTokenById(id)
		require.NoError(t, err)
		assert.Equal(t, 50, billed.UsedQuota)
	}
	// A retryable upstream failure must not fail over to the healthy ordinary
	// channel, nor create duplicate external error rows or consume extra quota.
	failed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprint(w, `{"error":{"message":"partner unavailable","type":"upstream_error"}}`)
	}))
	t.Cleanup(failed.Close)
	require.NoError(t, model.DB.Model(&f.channel).Update("base_url", failed.URL).Error)
	retry := common.RetryTimes
	common.RetryTimes = 2
	t.Cleanup(func() { common.RetryTimes = retry })
	failure := f.request("POST", "/v1/chat/completions", key, `{"model":"shared-model","messages":[{"role":"user","content":"hello"}]}`)
	assert.Equal(t, http.StatusServiceUnavailable, failure.Code, failure.Body.String())
	assert.Equal(t, http.StatusForbidden, f.request("POST", "/v1/chat/completions", key, `{"model":"unlisted"}`).Code)
	_, err = model.GetTokenByIds(ext.Id, f.owner.Id)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	personal, total, err := model.SearchUserTokens(f.owner.Id, ext.Name, "", 0, 20)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	assert.Equal(t, normal.Id, personal[0].Id)
	count, err := model.BatchDeleteTokens([]int{ext.Id}, f.owner.Id)
	require.NoError(t, err)
	assert.Zero(t, count)
	revoke := f.request("DELETE", fmt.Sprintf("/api/channel/external-keys/%d", ext.Id), "issuer-pat", "")
	require.Contains(t, revoke.Body.String(), `"success":true`)
	assert.Equal(t, http.StatusUnauthorized, f.request("GET", "/v1/models", key, "").Code)
	for _, tc := range []struct {
		group                string
		keyID, channel, rows int
	}{{model.LogGroupUsage, normal.Id, ordinary.Id, 1}, {model.LogGroupExternal, ext.Id, f.channel.Id, 3}} {
		logs, total, err := model.GetAllLogs(0, tc.group, 0, 0, "", f.owner.Username, ext.Name, 0, 20, 0, "", "", "", 0)
		require.NoError(t, err)
		require.Len(t, logs, tc.rows)
		assert.EqualValues(t, tc.rows, total)
		for _, entry := range logs {
			assert.Equal(t, tc.keyID, entry.TokenId)
			assert.Equal(t, tc.channel, entry.ChannelId)
		}
		stat, err := model.SumUsedQuota(0, 0, 0, "", f.owner.Username, ext.Name, 0, "", tc.group, 0)
		require.NoError(t, err)
		assert.Equal(t, 50, stat.Quota)
		assert.Equal(t, 1, stat.Rpm)
	}
	wrongKey, total, err := model.GetAllLogs(0, model.LogGroupExternal, 0, 0, "", "", "", 0, 20, 0, "", "", "", normal.Id)
	require.NoError(t, err)
	assert.Empty(t, wrongKey)
	assert.Zero(t, total)
	own, _, err := model.GetUserLogs(f.owner.Id, 0, model.LogGroupUsage, 0, 0, "", ext.Name, 0, 20, "", "", "", true)
	require.NoError(t, err)
	require.Len(t, own, 1)
	assert.Equal(t, normal.Id, own[0].TokenId)
}
