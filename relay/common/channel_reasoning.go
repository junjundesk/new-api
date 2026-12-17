package common

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	hostcommon "github.com/QuantumNous/new-api/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

func (info *RelayInfo) forcedReasoningEffort() string {
	if info == nil {
		return ""
	}
	switch info.RelayFormat {
	case types.RelayFormatOpenAI:
		if info.RelayMode != relayconstant.RelayModeChatCompletions {
			return ""
		}
	case types.RelayFormatOpenAIResponses, types.RelayFormatClaude:
	case types.RelayFormatGemini:
		if info.RelayMode != relayconstant.RelayModeGemini {
			return ""
		}
	default:
		return ""
	}
	return info.ChannelSetting.ForcedReasoningEffort()
}

func ApplyReasoningEffortToBody(body []byte, format types.RelayFormat, model, effort string) ([]byte, error) {
	if effort == "" || effort == dto.ReasoningEffortFollow {
		return body, nil
	}

	switch format {
	case types.RelayFormatOpenAI:
		updated, err := sjson.SetBytes(body, "reasoning_effort", effort)
		if err != nil {
			return nil, err
		}
		if gjson.GetBytes(body, "reasoning").IsObject() {
			updated, err = sjson.SetBytes(updated, "reasoning.effort", effort)
			if err != nil {
				return nil, err
			}
			updated, err = sjson.SetBytes(updated, "reasoning.enabled", true)
			if err != nil {
				return nil, err
			}
		}
		return updated, nil
	case types.RelayFormatOpenAIResponses:
		return dto.WithResponsesReasoning(body, effort)
	case types.RelayFormatClaude:
		updated, err := sjson.SetBytes(body, "output_config.effort", effort)
		if err != nil {
			return nil, err
		}
		updated, err = sjson.SetBytes(updated, "thinking.type", "adaptive")
		if err != nil {
			return nil, err
		}
		return sjson.DeleteBytes(updated, "thinking.budget_tokens")
	case types.RelayFormatGemini:
		return applyGeminiReasoningEffortToBody(body, model, effort)
	default:
		return body, nil
	}
}

func applyGeminiReasoningEffortToBody(body []byte, model, effort string) ([]byte, error) {
	var err error
	body, err = applyGeminiReasoningEffortToObject(body, "", model, effort)
	if err != nil {
		return nil, err
	}

	for index := range gjson.GetBytes(body, "requests").Array() {
		prefix := "requests." + strconv.Itoa(index) + "."
		body, err = applyGeminiReasoningEffortToObject(body, prefix, model, effort)
		if err != nil {
			return nil, err
		}
	}
	return body, nil
}

func applyGeminiReasoningEffortToObject(body []byte, prefix, model, effort string) ([]byte, error) {
	generationPath := prefix + "generationConfig"
	if !gjson.GetBytes(body, generationPath).IsObject() &&
		(gjson.GetBytes(body, prefix+"generation_config").IsObject() ||
			gjson.GetBytes(body, prefix+"generation_config").Exists()) {
		generationPath = prefix + "generation_config"
	}

	thinkingPath := generationPath + ".thinkingConfig"
	snakeGeneration := strings.HasSuffix(generationPath, "generation_config")
	if !gjson.GetBytes(body, thinkingPath).IsObject() &&
		(gjson.GetBytes(body, generationPath+".thinking_config").IsObject() || snakeGeneration) {
		thinkingPath = generationPath + ".thinking_config"
	}
	levelPath := thinkingPath + ".thinkingLevel"
	budgetPath := thinkingPath + ".thinkingBudget"
	includeThoughtsPath := thinkingPath + ".includeThoughts"
	if strings.HasSuffix(thinkingPath, "thinking_config") {
		levelPath = thinkingPath + ".thinking_level"
		budgetPath = thinkingPath + ".thinking_budget"
		includeThoughtsPath = thinkingPath + ".include_thoughts"
	}

	config := &dto.GeminiThinkingConfig{}
	relayconvert.ApplyGeminiReasoningEffort(config, model, effort)
	body, err := sjson.SetBytes(body, includeThoughtsPath, config.IncludeThoughts)
	if err != nil {
		return nil, err
	}
	if config.ThinkingBudget != nil {
		body, err = sjson.SetBytes(body, budgetPath, *config.ThinkingBudget)
		if err != nil {
			return nil, err
		}
		return sjson.DeleteBytes(body, levelPath)
	}
	body, err = sjson.SetBytes(body, levelPath, config.ThinkingLevel)
	if err != nil {
		return nil, err
	}
	return sjson.DeleteBytes(body, budgetPath)
}

func NewChannelOutboundJSONBody(body []byte, info *RelayInfo) (hostcommon.ReplayableBody, io.Closer, error) {
	if info != nil {
		effort := info.forcedReasoningEffort()
		if effort != "" {
			format := info.GetFinalRequestRelayFormat()
			if format == "" {
				format = info.RelayFormat
			}
			updated, err := ApplyReasoningEffortToBody(body, format, info.UpstreamModelName, effort)
			if err != nil {
				return nil, nil, fmt.Errorf("apply channel reasoning effort: %w", err)
			}
			body = updated
			info.SetReasoningEffort(effort)
		}
	}
	return NewOutboundJSONBody(body)
}
