package common

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestApplyReasoningEffortToBody(t *testing.T) {
	tests := []struct {
		name, model, effort string
		format              types.RelayFormat
		input, want         string
	}{
		{
			name:   "chat replaces both supported effort fields",
			format: types.RelayFormatOpenAI,
			input:  `{"reasoning_effort":"low","reasoning":{"enabled":false,"effort":"low","summary":"auto"}}`,
			want:   `{"reasoning_effort":"high","reasoning":{"enabled":true,"effort":"high","summary":"auto"}}`,
			effort: "high",
		},
		{
			name:   "responses removes persistent mode and preserves summary",
			format: types.RelayFormatOpenAIResponses,
			input:  `{"reasoning":{"effort":"persistent","summary":"auto","experimental":{"persistent":{"deadline":"24h"}}}}`,
			want:   `{"reasoning":{"effort":"medium","summary":"auto"}}`,
			effort: "medium",
		},
		{
			name:   "claude replaces thinking budget with the forced effort",
			format: types.RelayFormatClaude,
			input:  `{"output_config":{"format":"json","effort":"low"},"thinking":{"type":"enabled","budget_tokens":2048,"display":"summarized"}}`,
			want:   `{"output_config":{"format":"json","effort":"max"},"thinking":{"type":"adaptive","display":"summarized"}}`,
			effort: "max",
		},
		{
			name:   "Gemini 2.5 maps high effort to a bounded thinking budget",
			model:  "gemini-2.5-pro",
			format: types.RelayFormatGemini,
			input:  `{"generationConfig":{"temperature":0.4,"thinkingConfig":{"thinkingLevel":"LOW","thinkingBudget":1000}}}`,
			want:   `{"generationConfig":{"temperature":0.4,"thinkingConfig":{"includeThoughts":true,"thinkingBudget":26214}}}`,
			effort: "high",
		},
		{
			name:   "Gemini 3 maps xhigh to its highest supported level",
			model:  "gemini-3-pro",
			format: types.RelayFormatGemini,
			input:  `{"generationConfig":{"thinkingConfig":{"thinkingBudget":1000}}}`,
			want:   `{"generationConfig":{"thinkingConfig":{"includeThoughts":true,"thinkingLevel":"HIGH"}}}`,
			effort: "xhigh",
		},
		{
			name:   "Gemini snake case preserves request casing",
			model:  "gemini-3-pro",
			format: types.RelayFormatGemini,
			input:  `{"generation_config":{"thinking_config":{"thinking_budget":1000}}}`,
			want:   `{"generation_config":{"thinking_config":{"include_thoughts":true,"thinking_level":"HIGH"}}}`,
			effort: "max",
		},
		{
			name:   "follow leaves the outbound body unchanged",
			format: types.RelayFormatOpenAI,
			input:  `{"reasoning_effort":"low"}`,
			want:   `{"reasoning_effort":"low"}`,
			effort: dto.ReasoningEffortFollow,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := ApplyReasoningEffortToBody([]byte(test.input), test.format, test.model, test.effort)
			require.NoError(t, err)
			assert.JSONEq(t, test.want, string(got))
		})
	}
}

func TestForcedReasoningEffortOnlyAppliesToReasoningEndpoints(t *testing.T) {
	for _, test := range []struct {
		name       string
		format     types.RelayFormat
		mode       int
		wantEffort string
	}{
		{
			name:       "chat completions",
			format:     types.RelayFormatOpenAI,
			mode:       relayconstant.RelayModeChatCompletions,
			wantEffort: "high",
		},
		{
			name:   "legacy completions",
			format: types.RelayFormatOpenAI,
			mode:   relayconstant.RelayModeCompletions,
		},
		{
			name:   "Gemini embeddings",
			format: types.RelayFormatGemini,
			mode:   relayconstant.RelayModeEmbeddings,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			info := &RelayInfo{
				RelayFormat: test.format,
				RelayMode:   test.mode,
				ChannelMeta: &ChannelMeta{
					ChannelSetting: dto.ChannelSettings{ReasoningEffort: "high"},
				},
			}
			assert.Equal(t, test.wantEffort, info.forcedReasoningEffort())
		})
	}
}

func TestNewPassthroughBodyAppliesChannelReasoningEffortWithoutChangingFollowRequests(t *testing.T) {
	for _, test := range []struct {
		name, effort, input, want string
	}{
		{
			name:   "forced level replaces client effort",
			effort: "xhigh",
			input:  `{"model":"m","reasoning_effort":"low"}`,
			want:   `{"model":"m","reasoning_effort":"xhigh"}`,
		},
		{
			name:   "follow preserves client effort",
			effort: dto.ReasoningEffortFollow,
			input:  `{"model":"m","reasoning_effort":"low"}`,
			want:   `{"model":"m","reasoning_effort":"low"}`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(test.input))
			ctx.Request.Header.Set("Content-Type", "application/json")
			t.Cleanup(func() { common.CleanupBodyStorage(ctx) })

			info := &RelayInfo{
				RelayFormat: types.RelayFormatOpenAI,
				RelayMode:   relayconstant.RelayModeChatCompletions,
				ChannelMeta: &ChannelMeta{
					ChannelSetting: dto.ChannelSettings{
						ReasoningEffort: test.effort,
					},
				},
			}
			body, err := NewPassthroughBody(ctx, info)
			require.NoError(t, err)
			data, err := io.ReadAll(body)
			require.NoError(t, err)
			assert.JSONEq(t, test.want, string(data))
		})
	}
}

func TestGeminiPassthroughForcesEffortWithoutAddingARequestModel(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(
		http.MethodPost,
		"/v1beta/models/gemini-3-pro:generateContent",
		strings.NewReader(`{"contents":[{"parts":[{"text":"hi"}]}]}`),
	)
	ctx.Request.Header.Set("Content-Type", "application/json")
	t.Cleanup(func() { common.CleanupBodyStorage(ctx) })

	info := &RelayInfo{
		RelayFormat: types.RelayFormatGemini,
		RelayMode:   relayconstant.RelayModeGemini,
		ChannelMeta: &ChannelMeta{
			ChannelSetting:        dto.ChannelSettings{ReasoningEffort: "high"},
			FallbackModelOverride: true,
			UpstreamModelName:     "gemini-3-pro",
		},
	}
	body, err := NewPassthroughBody(ctx, info)
	require.NoError(t, err)
	data, err := io.ReadAll(body)
	require.NoError(t, err)
	assert.JSONEq(t, `{"contents":[{"parts":[{"text":"hi"}]}],"generationConfig":{"thinkingConfig":{"includeThoughts":true,"thinkingLevel":"HIGH"}}}`, string(data))
}

func TestNewChannelOutboundJSONBodyOverridesConvertedRequestEffort(t *testing.T) {
	info := &RelayInfo{
		RelayFormat: types.RelayFormatOpenAI,
		RelayMode:   relayconstant.RelayModeChatCompletions,
		RequestConversionChain: []types.RelayFormat{
			types.RelayFormatOpenAI,
			types.RelayFormatOpenAIResponses,
		},
		ChannelMeta: &ChannelMeta{
			ChannelSetting:    dto.ChannelSettings{ReasoningEffort: "max"},
			UpstreamModelName: "gpt-6",
		},
	}
	body, closer, err := NewChannelOutboundJSONBody(
		[]byte(`{"reasoning":{"effort":"low","summary":"auto"}}`),
		info,
	)
	require.NoError(t, err)
	defer closer.Close()

	data, err := io.ReadAll(body)
	require.NoError(t, err)
	assert.JSONEq(t, `{"reasoning":{"effort":"max","summary":"auto"}}`, string(data))
	assert.Equal(t, "max", info.ReasoningEffort)
	assert.Equal(t, "max", info.ReasoningEffortForLog())
}

func TestResetReasoningEffortForAttemptRestoresClientEffortAfterForcedChannelRetry(t *testing.T) {
	info := &RelayInfo{
		Request:         &dto.GeneralOpenAIRequest{ReasoningEffort: "medium"},
		ReasoningEffort: "max",
		ChannelMeta:     &ChannelMeta{logReasoningEffort: "max"},
	}

	info.ResetReasoningEffortForAttempt()

	assert.Equal(t, "medium", info.ReasoningEffort)
	assert.Equal(t, "medium", info.ReasoningEffortForLog())
}
