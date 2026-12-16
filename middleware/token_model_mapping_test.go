package middleware

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/setting"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func newTokenMappingContext(t *testing.T, path string, body string, mappings []setting.TokenModelMapping) *gin.Context {
	t.Helper()
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	c.Request = req
	if mappings != nil {
		common.SetContextKey(c, constant.ContextKeyTokenModelMappings, mappings)
	}
	return c
}

func readCachedBody(t *testing.T, c *gin.Context) []byte {
	t.Helper()
	storage, err := common.GetBodyStorage(c)
	require.NoError(t, err)
	body, err := storage.Bytes()
	require.NoError(t, err)
	return body
}

func TestApplyTokenModelMapping(t *testing.T) {
	tests := []struct {
		name       string
		path       string
		body       string
		mappings   []setting.TokenModelMapping
		model      string
		wantModel  string
		effortPath string
		wantEffort string
	}{
		{
			name:      "no mappings keeps request untouched",
			path:      "/v1/chat/completions",
			body:      `{"model":"gpt-6-luna"}`,
			model:     "gpt-6-luna",
			wantModel: "gpt-6-luna",
		},
		{
			name:      "exact match rewrites model and keeps client effort",
			path:      "/v1/chat/completions",
			body:      `{"model":"gpt-6-luna","reasoning_effort":"high"}`,
			mappings:  []setting.TokenModelMapping{{SourceModel: "gpt-6-luna", TargetModel: "gpt-6-sol"}},
			model:     "gpt-6-luna",
			wantModel: "gpt-6-sol", effortPath: "reasoning_effort", wantEffort: "high",
		},
		{
			name:      "mapping runs one hop only",
			path:      "/v1/chat/completions",
			body:      `{"model":"a"}`,
			mappings:  []setting.TokenModelMapping{{SourceModel: "a", TargetModel: "b"}, {SourceModel: "b", TargetModel: "c"}},
			model:     "a",
			wantModel: "b",
		},
		{
			name:      "no prefix or wildcard matching",
			path:      "/v1/chat/completions",
			body:      `{"model":"gpt-6-luna-high"}`,
			mappings:  []setting.TokenModelMapping{{SourceModel: "gpt-6-luna", TargetModel: "gpt-6-sol"}},
			model:     "gpt-6-luna-high",
			wantModel: "gpt-6-luna-high",
		},
		{
			name:      "chat completions effort override",
			path:      "/v1/chat/completions",
			body:      `{"model":"gpt-6-luna","reasoning_effort":"high"}`,
			mappings:  []setting.TokenModelMapping{{SourceModel: "gpt-6-luna", TargetModel: "gpt-6-sol", ReasoningEffort: "low"}},
			model:     "gpt-6-luna",
			wantModel: "gpt-6-sol", effortPath: "reasoning_effort", wantEffort: "low",
		},
		{
			name:      "responses effort override",
			path:      "/v1/responses",
			body:      `{"model":"gpt-6-luna"}`,
			mappings:  []setting.TokenModelMapping{{SourceModel: "gpt-6-luna", TargetModel: "gpt-6-luna", ReasoningEffort: "xhigh"}},
			model:     "gpt-6-luna",
			wantModel: "gpt-6-luna", effortPath: "reasoning.effort", wantEffort: "xhigh",
		},
		{
			name:      "claude messages effort override",
			path:      "/v1/messages",
			body:      `{"model":"claude-a"}`,
			mappings:  []setting.TokenModelMapping{{SourceModel: "claude-a", TargetModel: "claude-b", ReasoningEffort: "max"}},
			model:     "claude-a",
			wantModel: "claude-b", effortPath: "output_config.effort", wantEffort: "max",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newTokenMappingContext(t, tt.path, tt.body, tt.mappings)
			modelRequest := &ModelRequest{Model: tt.model}
			require.NoError(t, applyTokenModelMapping(c, modelRequest))
			assert.Equal(t, tt.wantModel, modelRequest.Model)

			body := readCachedBody(t, c)
			assert.Equal(t, tt.wantModel, gjson.GetBytes(body, "model").String())
			if tt.effortPath != "" {
				assert.Equal(t, tt.wantEffort, gjson.GetBytes(body, tt.effortPath).String())
			}
		})
	}
}

func TestTokenMappingSwitchesResponsesReasoningMode(t *testing.T) {
	for _, tt := range []struct {
		name, effort, input, want string
	}{
		{
			name: "persistent replaces fixed effort without replacing tools or summary", effort: "persistent",
			input: `{"model":"alias","reasoning":{"effort":"max","summary":"auto"},"tools":[{"type":"web_search"}]}`,
			want:  `{"model":"gpt-6.3-astra","reasoning":{"experimental":{"persistent":{"deadline":"24h"}},"summary":"auto"},"tools":[{"type":"web_search"},{"type":"clock"}]}`,
		},
		{
			name: "fixed effort clears persistent settings", effort: "high",
			input: `{"model":"alias","reasoning":{"experimental":{"persistent":{"deadline":"24h"}},"summary":"auto"}}`,
			want:  `{"model":"gpt-6.3-astra","reasoning":{"effort":"high","summary":"auto"}}`,
		},
		{
			name: "fixed effort overrides shorthand", effort: "low",
			input: `{"model":"alias","reasoning":{"persistent":true}}`,
			want:  `{"model":"gpt-6.3-astra","reasoning":{"effort":"low"}}`,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := newTokenMappingContext(t, "/v1/responses", tt.input, []setting.TokenModelMapping{
				{SourceModel: "alias", TargetModel: "gpt-6.3-astra", ReasoningEffort: tt.effort},
			})
			t.Cleanup(func() { common.CleanupBodyStorage(c) })
			require.NoError(t, applyTokenModelMapping(c, &ModelRequest{Model: "alias"}))
			assert.JSONEq(t, tt.want, string(readCachedBody(t, c)))
		})
	}
}
