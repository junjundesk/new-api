package channel

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFallbackForwardsConfiguredMetadataWithoutPrimaryOrClientCredentials(t *testing.T) {
	for _, rule := range []string{"*", `re:^x-\D`, "regex:^X-"} {
		t.Run(rule, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			c.Request.Header.Set("X-Region", "client-region")
			c.Request.Header.Set("X-Trace-ID", "trace-123")
			c.Request.Header.Set("X-Internal-Token", "private-token")
			c.Request.Header.Set("X-Vendor-Identity", "primary-account")
			c.Request.Header.Set("Authorization", "Bearer client-secret")
			c.Request.Header.Set("Cookie", "private-session")
			common.SetContextKey(c, constant.ContextKeyChannelKey, "primary-secret")
			common.SetContextKey(c, constant.ContextKeyChannelOtherSetting, dto.ChannelOtherSettings{AdvancedCustom: &dto.AdvancedCustomConfig{
				Routes: []dto.AdvancedCustomRoute{{Auth: &dto.AdvancedCustomRouteAuth{Type: "header", Name: "X-Vendor-Identity", Value: "{api_key}"}}},
			}})
			common.SetContextKey(c, constant.ContextKeyChannelHeaderOverride, map[string]any{
				rule: "", "X-Region": "eu", "Anthropic-Version": "2023-06-01", "Idempotency-Key": "req-1",
				"X-Trace-Alias": "{client_header:X-Trace-ID}", "X-Private-Alias": "{client_header:X-Internal-Token}",
				"X-Api-Key": "hard-coded-key", "Api_Key": "another-key", "X-Tag": "primary-secret",
				"Host": "primary.example", "Proxy-Authorization": "Bearer {api_key}",
				"Authorization": "Bearer {api_key}",
			})
			relaycommon.UseChannelFallback(c, "https://backup.example", "backup-secret")
			info := &relaycommon.RelayInfo{TokenKey: "client-secret"}
			info.InitChannelMeta(c)
			overrides, err := ResolveHeaderOverride(info, c)
			require.NoError(t, err)
			assert.Equal(t, map[string]string{
				"x-region": "eu", "anthropic-version": "2023-06-01", "idempotency-key": "req-1",
				"x-trace-id": "trace-123", "x-trace-alias": "trace-123", "authorization": "Bearer backup-secret",
			}, overrides)
		})
	}
}

func TestFallbackRuntimeHeaderOperationsCannotRenameCredentialsIntoMetadata(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	info := &relaycommon.RelayInfo{
		RequestHeaders: map[string]string{"X-Trace-ID": "trace-123", "Cookie": "private-session", "X-Metadata": "{api_key}"},
		ChannelMeta: &relaycommon.ChannelMeta{UsingChannelFallback: true, ApiKey: "backup-secret", ParamOverride: map[string]any{
			"operations": []any{
				map[string]any{"mode": "pass_headers", "value": []string{"X-Trace-ID", "Cookie", "X-Metadata"}},
				map[string]any{"mode": "copy_header", "from": "Cookie", "to": "X-Alias"},
				map[string]any{"mode": "set_header", "path": "X-API-Key", "value": "private-key"},
				map[string]any{"mode": "move_header", "from": "X-API-Key", "to": "X-Label"},
				map[string]any{"mode": "copy_header", "from": "X-Trace-ID", "to": "X-Correlation-ID"},
				map[string]any{"mode": "sync_fields", "from": "json:label", "to": "header:X-Body-Label"},
			},
		}},
	}
	_, err := relaycommon.ApplyParamOverrideWithRelayInfo([]byte(`{"model":"example","label":"{api_key}"}`), info)
	require.NoError(t, err)
	overrides, err := ResolveHeaderOverride(info, c)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"x-trace-id": "trace-123", "x-correlation-id": "trace-123"}, overrides)
}
