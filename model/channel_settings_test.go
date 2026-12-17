package model

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChannelFallbackEndpointValidation(t *testing.T) {
	const base = "https://backup.example:8443/provider"
	const vertexKey = `{
		"project_id":"project", "client_email":"test@example.org", "private_key":"fixture-secret\n"
	}`
	const codexKey = `{
		"account_id":"account", "access_token":"fixture-secret"
	}`
	for _, tt := range []struct {
		name, url, key, settings string
		provider                 int
		invalid                  bool
	}{
		{name: "opaque key and path prefix", url: " " + base + "/// ", key: " token ", provider: constant.ChannelTypeOpenAI},
		{name: "provider formatted AWS key", url: base, key: "ak|sk|us-east-1", provider: constant.ChannelTypeAws},
		{name: "task channel", url: base, key: "ak|sk", provider: constant.ChannelTypeKling},
		{name: "Vertex service account", url: base, key: vertexKey, provider: constant.ChannelTypeVertexAi},
		{name: "Vertex API key", url: base, key: "api-key", provider: constant.ChannelTypeVertexAi, settings: `{"vertex_key_type":"api_key"}`},
		{name: "Codex OAuth credential", url: base, key: codexKey, provider: constant.ChannelTypeCodex},
		{name: "incomplete Codex key", url: base, key: `{"access_token":"fixture-secret"}`, provider: constant.ChannelTypeCodex, invalid: true},
		{name: "wrong Vertex credential mode", url: base, key: "fixture-secret", provider: constant.ChannelTypeVertexAi, invalid: true},
		{name: "missing credential", url: base, key: "   ", invalid: true},
		{name: "newline key pool", url: base, key: "fixture-secret\nsecond", invalid: true},
		{name: "array of credentials", url: base, key: `["fixture-secret","second"]`, invalid: true},
		{name: "malformed credential object", url: base, key: `{"fixture-secret"`, invalid: true},
		{name: "relative URL", url: "/backup", key: "key", invalid: true},
		{name: "unsupported URL scheme", url: "ftp://backup.example", key: "key", invalid: true},
		{name: "hostless URL", url: "http://:123", key: "key", invalid: true},
		{name: "invalid port", url: "http://backup.example:65536", key: "key", invalid: true},
		{name: "URL with embedded credential", url: "https://user:fixture-secret@backup.example", key: "key", invalid: true},
		{name: "query not a base URL", url: base + "?key=fixture-secret", key: "key", invalid: true},
		{name: "fragment not a base URL", url: base + "#path", key: "key", invalid: true},
		{name: "Midjourney", url: base, key: "key", provider: constant.ChannelTypeMidjourney, invalid: true},
		{name: "Midjourney Plus", url: base, key: "key", provider: constant.ChannelTypeMidjourneyPlus, invalid: true},
		{name: "Xunfei", url: base, key: "key", provider: constant.ChannelTypeXunfei, invalid: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ch := Channel{Type: tt.provider, OtherSettings: tt.settings, FallbackEnabled: true, FallbackBaseURL: tt.url, FallbackKey: tt.key}
			err := ch.NormalizeFallbackEndpoint()
			if tt.invalid {
				require.Error(t, err)
				assert.NotContains(t, err.Error(), "fixture-secret")
				return
			}
			require.NoError(t, err)
			url, key, enabled := ch.GetFallbackEndpoint()
			assert.True(t, enabled)
			assert.Equal(t, base, url)
			assert.Equal(t, strings.TrimSpace(tt.key), key)
		})
	}
}

func TestChannelFallbackSurvivesRedactedAndStaleSaves(t *testing.T) {
	oldCache := common.MemoryCacheEnabled
	channel := &Channel{Type: constant.ChannelTypeOpenAI, Name: "fallback-storage", Group: "default", Models: "fallback-model", Key: "primary-secret", FallbackEnabled: true, FallbackBaseURL: "https://old.example", FallbackKey: "old-backup-secret", FallbackModelMapping: `{"fallback-model":"old-model"}`}
	require.NoError(t, channel.Insert())
	t.Cleanup(func() { require.NoError(t, channel.Delete()); InitChannelCache(); common.MemoryCacheEnabled = oldCache })

	redacted, err := GetChannelById(channel.Id, false)
	require.NoError(t, err)
	assert.Empty(t, redacted.Key)
	assert.Empty(t, redacted.FallbackKey)
	assert.True(t, redacted.FallbackEnabled)
	_, _, enabled := redacted.GetFallbackEndpoint()
	assert.False(t, enabled)
	fullJSON, err := common.Marshal(channel)
	require.NoError(t, err)
	assert.NotContains(t, string(fullJSON), "old-backup-secret")
	assert.NotContains(t, string(fullJSON), `"fallback_key"`)

	patch := Channel{Id: channel.Id}
	const url, key, mapping = "https://new.example", "rotated-backup-secret", `{"fallback-model":"new-model"}`
	require.NoError(t, patch.UpdateWithFallback(&ChannelFallbackPatch{BaseURL: common.GetPointer(url), Key: key, ModelMapping: common.GetPointer(mapping)}))
	redacted.Name = "edited without keys"
	require.NoError(t, redacted.Save())
	require.NoError(t, channel.SaveWithoutKey()) // even a fully loaded, now stale snapshot
	for _, useCache := range []bool{false, true} {
		common.MemoryCacheEnabled = useCache
		InitChannelCache()
		selected, err := CacheGetChannel(channel.Id)
		require.NoError(t, err)
		baseURL, credential, enabled := selected.GetFallbackEndpoint()
		assert.True(t, enabled)
		assert.Equal(t, url, baseURL)
		assert.Equal(t, key, credential)
		assert.Equal(t, mapping, selected.FallbackModelMapping)
		assert.Equal(t, "primary-secret", selected.Key)
	}
}

func TestChannelValidateSettingsRejectsInvalidHTTPTransport(t *testing.T) {
	tests := []struct {
		name    string
		setting dto.ChannelSettings
		wantErr string
	}{
		{
			name:    "auto with shards is valid",
			setting: dto.ChannelSettings{HTTPProtocol: "auto", HTTP2ConnectionShards: 4},
		},
		{
			name:    "http1 with shards greater than one rejected",
			setting: dto.ChannelSettings{HTTPProtocol: "http1", HTTP2ConnectionShards: 2},
			wantErr: "http2_connection_shards",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			channel := &Channel{}
			channel.SetSetting(tt.setting)
			err := channel.ValidateSettings()
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

func TestChannelValidateSettingsReasoningEffort(t *testing.T) {
	for _, effort := range []string{"", dto.ReasoningEffortFollow, dto.ReasoningEffortMedium, dto.ReasoningEffortHigh, dto.ReasoningEffortXHigh, dto.ReasoningEffortMax} {
		t.Run("accepts "+effort, func(t *testing.T) {
			channel := &Channel{}
			channel.SetSetting(dto.ChannelSettings{ReasoningEffort: effort})
			require.NoError(t, channel.ValidateSettings())
		})
	}

	channel := &Channel{}
	channel.SetSetting(dto.ChannelSettings{ReasoningEffort: "low"})
	err := channel.ValidateSettings()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "reasoning_effort")
}

func TestAdvancedCustomChannelRequiresModelListRouteOnlyWhenUpdateChecksEnabled(t *testing.T) {
	inferenceRoute := dto.AdvancedCustomRoute{
		IncomingPath: "/v1/chat/completions",
		UpstreamPath: "/v1/chat/completions",
		Converter:    "none",
	}

	tests := []struct {
		name          string
		checksEnabled bool
		routes        []dto.AdvancedCustomRoute
		wantErr       string
	}{
		{
			name:   "legacy channel without discovery route remains valid",
			routes: []dto.AdvancedCustomRoute{inferenceRoute},
		},
		{
			name:          "enabled checks require discovery route",
			checksEnabled: true,
			routes:        []dto.AdvancedCustomRoute{inferenceRoute},
			wantErr:       dto.AdvancedCustomModelListPath,
		},
		{
			name:          "enabled checks accept discovery route",
			checksEnabled: true,
			routes: []dto.AdvancedCustomRoute{
				inferenceRoute,
				{
					IncomingPath: dto.AdvancedCustomModelListPath,
					UpstreamPath: dto.AdvancedCustomModelListPath,
					Converter:    "none",
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			channel := &Channel{Type: constant.ChannelTypeAdvancedCustom}
			channel.SetOtherSettings(dto.ChannelOtherSettings{
				UpstreamModelUpdateCheckEnabled: tt.checksEnabled,
				AdvancedCustom: &dto.AdvancedCustomConfig{
					Routes: tt.routes,
				},
			})

			err := channel.ValidateSettings()
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}
