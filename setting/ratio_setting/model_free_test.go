package ratio_setting

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestModelFreeRulesParseAndMatchCaseInsensitively(t *testing.T) {
	saved := ModelFreeRules2JSONString()
	t.Cleanup(func() {
		require.NoError(t, UpdateModelFreeRulesByJSONString(saved))
	})

	require.NoError(t, UpdateModelFreeRulesByJSONString(`[
		{"model":"OpenAI","match_type":"contains"},
		{"model":"gemini-pro","match_type":"equals"}
	]`))

	assert.True(t, IsModelFree("my-openai-compatible-model"))
	assert.True(t, IsModelFree("GEMINI-PRO"))
	assert.True(t, IsFreeModel("prefix-openai-suffix"))
	assert.False(t, IsModelFree("gemini-pro-preview"), "equals rules require the full model name")
	assert.False(t, IsModelFree(""))
	assert.False(t, IsModelFree("unlisted-model"))
}

func TestModelFreeRulesRejectInvalidInputWithoutReplacingCurrentRules(t *testing.T) {
	saved := ModelFreeRules2JSONString()
	t.Cleanup(func() {
		require.NoError(t, UpdateModelFreeRulesByJSONString(saved))
	})
	require.NoError(t, UpdateModelFreeRulesByJSONString(`[{"model":"kept-model","match_type":"equals"}]`))

	invalid := []string{
		"null",
		"{}",
		"[{\"model\":\"\",\"match_type\":\"equals\"}]",
		"[{\"model\":\"model\",\"match_type\":\"prefix\"}]",
		"[{\"model\":\"model\"}]",
		"[{\"model\":3,\"match_type\":\"equals\"}]",
	}
	for _, value := range invalid {
		assert.Error(t, ValidateModelFreeRulesJSON(value), "input %s", value)
		assert.Error(t, UpdateModelFreeRulesByJSONString(value), "input %s", value)
		assert.True(t, IsModelFree("KEPT-MODEL"), "invalid input must leave the last valid rules active")
	}

	require.NoError(t, ValidateModelFreeRulesJSON(`[]`))
	require.NoError(t, UpdateModelFreeRulesByJSONString(`[]`))
	assert.False(t, IsModelFree("kept-model"))
}

func TestModelFreeRules2JSONStringKeepsEmptyArray(t *testing.T) {
	saved := ModelFreeRules2JSONString()
	t.Cleanup(func() {
		require.NoError(t, UpdateModelFreeRulesByJSONString(saved))
	})

	require.NoError(t, UpdateModelFreeRulesByJSONString(`[]`))
	assert.Equal(t, `[]`, ModelFreeRules2JSONString())
}
