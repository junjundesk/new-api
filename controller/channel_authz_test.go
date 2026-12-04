package controller

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChannelFallbackCRUDKeepsCredentialWriteOnly(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Log{}))
	oldCache := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = false
	t.Cleanup(func() { common.MemoryCacheEnabled = oldCache })
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		c.Set("id", 42)
		c.Set("role", common.RoleAdminUser)
		if c.GetHeader("Test-Role") == "root" {
			c.Set("role", common.RoleRootUser)
		}
	})
	engine.POST("/", AddChannel)
	engine.PUT("/", UpdateChannel)
	engine.GET("/", GetAllChannels)
	engine.GET("/search", SearchChannels)
	engine.GET("/:id", GetChannel)
	const initial, rotated = "fixture-old-fallback-credential", "fixture-new-fallback-credential"
	call := func(method, path, role string, payload any, success bool) json.RawMessage {
		t.Helper()
		data, err := common.Marshal(payload)
		require.NoError(t, err)
		req := httptest.NewRequest(method, path, bytes.NewReader(data))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Test-Role", role)
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, req)
		require.Equal(t, http.StatusOK, response.Code)
		assert.NotContains(t, response.Body.String(), initial)
		assert.NotContains(t, response.Body.String(), rotated)
		var reply struct {
			Success bool            `json:"success"`
			Message string          `json:"message"`
			Data    json.RawMessage `json:"data"`
		}
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &reply))
		require.Equal(t, success, reply.Success, reply.Message)
		assert.NotContains(t, string(reply.Data), `"fallback_key"`)
		return reply.Data
	}

	const firstURL, secondURL = "https://first.example", "https://second.example/api"
	input := gin.H{"name": "source", "type": 1, "group": "default", "models": "model-a", "tag": "fallback", "key": "primary-secret", "fallback_enabled": true, "fallback_base_url": firstURL + "/"}
	const mapping = `{"model-a":"backup-alias"}`
	input["fallback_model_mapping"] = mapping
	add := gin.H{"mode": "single", "channel": input}
	call(http.MethodPost, "/", "root", add, false)
	input["fallback_key"] = initial
	call(http.MethodPost, "/", "root", add, true)
	var channels []model.Channel
	require.NoError(t, db.Find(&channels).Error)
	require.Len(t, channels, 1)
	id := channels[0].Id
	assert.Equal(t, initial, channels[0].FallbackKey)
	for _, path := range []string{fmt.Sprintf("/%d", id), "/", "/?tag_mode=true", "/search?keyword=source", "/search?keyword=source&tag_mode=true"} {
		data := call(http.MethodGet, path, "admin", nil, true)
		assert.Contains(t, string(data), `"fallback_enabled":true`)
		assert.Contains(t, string(data), firstURL)
		assert.Contains(t, string(data), "backup-alias")
		assert.NotContains(t, string(data), "primary-secret")
	}

	// Permission to edit routing fields alone does not grant authority over
	// fallback. Round-tripping the public state and a blank key remains allowed.
	call(http.MethodPut, "/", "admin", gin.H{"id": id, "name": "renamed"}, true)
	call(http.MethodPut, "/", "admin", gin.H{"id": id, "remark": "safe", "fallback_enabled": true, "fallback_base_url": firstURL, "fallback_key": "", "fallback_model_mapping": ` {"model-a" : "backup-alias"} `}, true)
	for _, change := range []gin.H{{"fallback_key": rotated}, {"fallback_key": initial}, {"fallback_base_url": secondURL}, {"fallback_model_mapping": ""}, {"fallback_enabled": false}} {
		change["id"] = id
		call(http.MethodPut, "/", "admin", change, false)
	}
	call(http.MethodPut, "/", "root", gin.H{"id": id, "fallback_base_url": secondURL, "fallback_key": ""}, true)
	stored, err := model.GetChannelById(id, true)
	require.NoError(t, err)
	assert.Equal(t, secondURL, stored.FallbackBaseURL)
	assert.Equal(t, initial, stored.FallbackKey)
	assert.Equal(t, mapping, stored.FallbackModelMapping)
	assert.Equal(t, "renamed", stored.Name)
	call(http.MethodPut, "/", "root", gin.H{"id": id, "fallback_model_mapping": `{"model-a":["backup"]}`}, false)
	cleared := call(http.MethodPut, "/", "root", gin.H{"id": id, "fallback_model_mapping": "{}"}, true)
	assert.Contains(t, string(cleared), `"fallback_model_mapping":""`)
	call(http.MethodPut, "/", "root", gin.H{"id": id, "fallback_key": rotated, "fallback_model_mapping": mapping}, true)
	call(http.MethodPut, "/", "root", gin.H{"id": id, "fallback_base_url": "", "name": "invalid edit"}, false)
	call(http.MethodPut, "/", "root", gin.H{"id": id, "fallback_enabled": nil}, false)
	call(http.MethodPut, "/", "root", gin.H{"id": id, "type": 14}, false) // no silent reuse across providers
	stored, err = model.GetChannelById(id, true)
	require.NoError(t, err)
	assert.Equal(t, rotated, stored.FallbackKey)
	assert.Equal(t, secondURL, stored.FallbackBaseURL)
	assert.Equal(t, "renamed", stored.Name)

	call(http.MethodPut, "/", "root", gin.H{"id": id, "fallback_enabled": false, "fallback_key": initial, "fallback_base_url": firstURL}, true)
	call(http.MethodPut, "/", "root", gin.H{"id": id, "fallback_enabled": true, "fallback_base_url": secondURL}, false)
	stored, err = model.GetChannelById(id, true)
	require.NoError(t, err)
	assert.False(t, stored.FallbackEnabled)
	assert.Empty(t, stored.FallbackBaseURL)
	assert.Empty(t, stored.FallbackKey)
	assert.Empty(t, stored.FallbackModelMapping)
	assert.Equal(t, "primary-secret", stored.Key)

	// Old rows have NULLs in the added columns. An edit response must still
	// describe the saved state, not echo ignored inputs sent while disabled.
	require.NoError(t, db.Table("channels").Where("id = ?", id).Updates(map[string]any{"fallback_enabled": nil, "fallback_base_url": nil, "fallback_key": nil}).Error)
	data := call(http.MethodPut, "/", "admin", gin.H{"id": id, "fallback_enabled": false, "fallback_base_url": "https://admin:" + initial + "@ignored.example"}, true)
	assert.Contains(t, string(data), `"fallback_enabled":false`)
	assert.Contains(t, string(data), `"fallback_base_url":""`)
}

func TestChannelHasSensitiveChanges(t *testing.T) {
	baseURL := "https://api.example.com"
	headerOverride := `{"Authorization":"Bearer {api_key}"}`
	origin := &model.Channel{
		Type:           1,
		Key:            "old-key",
		BaseURL:        &baseURL,
		HeaderOverride: &headerOverride,
		Models:         "gpt-4o",
		Group:          "default",
	}

	t.Run("non-sensitive routing fields", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		updated.Models = "gpt-4o,gpt-4o-mini"
		updated.Group = "vip"

		assert.False(t, channelHasSensitiveChanges(&updated, origin, map[string]any{
			"models": updated.Models,
			"group":  updated.Group,
		}))
	})

	t.Run("key change", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		updated.Key = "new-key"

		assert.True(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"key": updated.Key}))
	})

	t.Run("base url change", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		newBaseURL := "https://leak.example.com"
		updated.BaseURL = &newBaseURL

		assert.True(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"base_url": newBaseURL}))
	})

	t.Run("legacy single base url is not sensitive when unchanged", func(t *testing.T) {
		originWithSlash := *origin
		slashURL := "https://api.example.com/"
		originWithSlash.BaseURL = &slashURL
		updated := PatchChannel{Channel: originWithSlash}
		normalized := "https://api.example.com"
		updated.BaseURL = &normalized
		updated.BaseURLs = []string{normalized}

		assert.False(t, channelHasSensitiveChanges(&updated, &originWithSlash, map[string]any{
			"base_url":  normalized,
			"base_urls": []string{normalized},
		}))
	})

	t.Run("base url order change", func(t *testing.T) {
		originMulti := *origin
		originMulti.BaseURLs = []string{"https://a.example.com", "https://b.example.com"}
		updated := PatchChannel{Channel: originMulti}
		updated.BaseURLs = []string{"https://b.example.com", "https://a.example.com"}

		assert.True(t, channelHasSensitiveChanges(&updated, &originMulti, map[string]any{
			"base_urls": updated.BaseURLs,
		}))
	})

	t.Run("header override change", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		newHeaderOverride := `{"X-Key":"{api_key}"}`
		updated.HeaderOverride = &newHeaderOverride

		assert.True(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"header_override": newHeaderOverride}))
	})

	t.Run("omitted sensitive fields do not use zero values", func(t *testing.T) {
		updated := PatchChannel{}
		updated.Id = origin.Id
		updated.Priority = origin.Priority

		assert.False(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"priority": 10}))
	})

	t.Run("unknown field fails closed", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}

		assert.True(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"future_secret_field": "x"}))
	})

	t.Run("status is operational", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		updated.Status = common.ChannelStatusManuallyDisabled

		assert.False(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"status": updated.Status}))
	})

	t.Run("read-only fields are ignored by sensitivity check", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		updated.Balance = 99
		updated.UsedQuota = 100
		updated.ResponseTime = 200

		assert.False(t, channelHasSensitiveChanges(&updated, origin, map[string]any{
			"balance":       updated.Balance,
			"used_quota":    updated.UsedQuota,
			"response_time": updated.ResponseTime,
		}))
	})
}

func TestClearChannelReadOnlyFields(t *testing.T) {
	channel := PatchChannel{Channel: model.Channel{
		CreatedTime:        11,
		TestTime:           22,
		ResponseTime:       33,
		Balance:            44.5,
		BalanceUpdatedTime: 55,
		UsedQuota:          66,
		Models:             "gpt-4o",
		Group:              "default",
	}}

	clearChannelReadOnlyFields(&channel, map[string]any{
		"created_time":         channel.CreatedTime,
		"test_time":            channel.TestTime,
		"response_time":        channel.ResponseTime,
		"balance":              channel.Balance,
		"balance_updated_time": channel.BalanceUpdatedTime,
		"used_quota":           channel.UsedQuota,
		"models":               channel.Models,
		"group":                channel.Group,
	})

	assert.Zero(t, channel.CreatedTime)
	assert.Zero(t, channel.TestTime)
	assert.Zero(t, channel.ResponseTime)
	assert.Zero(t, channel.Balance)
	assert.Zero(t, channel.BalanceUpdatedTime)
	assert.Zero(t, channel.UsedQuota)
	assert.Equal(t, "gpt-4o", channel.Models)
	assert.Equal(t, "default", channel.Group)
}

func TestUpdateChannelRejectsStatusField(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(
		http.MethodPut,
		"/api/channel/",
		bytes.NewBufferString(`{"id":1,"status":2}`),
	)
	ctx.Request.Header.Set("Content-Type", "application/json")

	UpdateChannel(ctx)

	require.Equal(t, http.StatusOK, recorder.Code)
	var response struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.False(t, response.Success)
}

func TestChannelStatusValidation(t *testing.T) {
	assert.True(t, isManageableChannelStatus(common.ChannelStatusEnabled))
	assert.True(t, isManageableChannelStatus(common.ChannelStatusManuallyDisabled))
	assert.False(t, isManageableChannelStatus(common.ChannelStatusAutoDisabled))
	assert.False(t, isManageableChannelStatus(0))
}

// TestChannelFieldsAreClassified guards the fail-closed sensitivity check: every
// JSON field of PatchChannel (including the embedded model.Channel) must be listed
// in channelSensitiveFields, channelNonSensitiveFields, or
// channelOperationalFields. A newly added field that is left unclassified will
// fail this test, forcing a conscious permission decision instead of silently
// defaulting either way.
func TestChannelFieldsAreClassified(t *testing.T) {
	classified := func(name string) bool {
		if _, ok := channelSensitiveFields[name]; ok {
			return true
		}
		if _, ok := channelNonSensitiveFields[name]; ok {
			return true
		}
		if _, ok := channelOperationalFields[name]; ok {
			return true
		}
		_, ok := channelReadOnlyFields[name]
		return ok
	}

	var collect func(rt reflect.Type) []string
	collect = func(rt reflect.Type) []string {
		var names []string
		for i := 0; i < rt.NumField(); i++ {
			field := rt.Field(i)
			if field.Anonymous && field.Type.Kind() == reflect.Struct {
				names = append(names, collect(field.Type)...)
				continue
			}
			name := strings.Split(field.Tag.Get("json"), ",")[0]
			if name == "" || name == "-" {
				continue
			}
			names = append(names, name)
		}
		return names
	}

	for _, name := range collect(reflect.TypeOf(PatchChannel{})) {
		assert.Truef(t, classified(name),
			"channel field %q is not classified; add it to channelSensitiveFields, channelNonSensitiveFields, channelOperationalFields, or channelReadOnlyFields in channel_authz.go", name)
	}
}
