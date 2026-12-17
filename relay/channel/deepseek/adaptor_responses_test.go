package deepseek

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReasoningLogFollowsEachMappedDeepSeekAttempt(t *testing.T) {
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	info := &relaycommon.RelayInfo{
		OriginModelName: "deepseek-flash",
		Request:         &dto.GeneralOpenAIRequest{Model: "deepseek-flash"},
	}
	adaptor := &Adaptor{}
	for _, tc := range []struct{ upstream, want string }{
		{"deepseek-v4-flash-max", "max"},
		{"deepseek-v4-flash", ""},
		{"deepseek-v4-flash-none", "disabled"},
	} {
		info.InitChannelMeta(ctx)
		info.UpstreamModelName = tc.upstream
		converted, err := adaptor.ConvertOpenAIRequest(ctx, info, &dto.GeneralOpenAIRequest{Model: tc.upstream})
		require.NoError(t, err)
		relaycommon.AppendRequestConversionFromRequest(info, converted)
		assert.Equal(t, tc.want, info.ReasoningEffortForLog(), tc.upstream)
	}
}

func TestNormalizeDeepSeekResponsesInputConvertsSummaryToReasoningText(t *testing.T) {
	input := json.RawMessage(`[
		{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]},
		{"type":"reasoning","summary":[{"type":"summary_text","text":"think step by step"}]}
	]`)

	out, err := normalizeDeepSeekResponsesInput(input)
	require.NoError(t, err)

	var items []map[string]any
	require.NoError(t, common.Unmarshal(out, &items))
	require.Len(t, items, 2)

	reasoning, ok := items[1]["content"].([]any)
	require.True(t, ok)
	require.Len(t, reasoning, 1)
	part, ok := reasoning[0].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "reasoning_text", part["type"])
	assert.Equal(t, "think step by step", part["text"])

	_, hasSummary := items[1]["summary"]
	assert.False(t, hasSummary)
}
