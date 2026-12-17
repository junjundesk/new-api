package common

import (
	"strings"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/tidwall/gjson"
)

// ReasoningEffortForLog reads recorded settings without changing relay behavior
// (in particular, the transport deadline for persistent reasoning).
func (info *RelayInfo) ReasoningEffortForLog() string {
	if info == nil {
		return ""
	}
	if info.ChannelMeta != nil {
		if info.logReasoningEffort != "" {
			return info.logReasoningEffort
		}
	} else if effort := strings.TrimSpace(info.ReasoningEffort); effort != "" {
		return effort
	}
	return requestReasoningEffort(info.Request)
}

func (info *RelayInfo) ResetReasoningEffortForAttempt() {
	if info == nil {
		return
	}
	info.ReasoningEffort = requestReasoningEffort(info.Request)
	if info.ChannelMeta != nil {
		info.ChannelMeta.logReasoningEffort = ""
	}
}

func requestReasoningEffort(request any) string {
	// Adaptors may return either a DTO value or its pointer.
	switch req := request.(type) {
	case dto.OpenAIResponsesRequest:
		return requestReasoningEffort(&req)
	case dto.GeneralOpenAIRequest:
		return requestReasoningEffort(&req)
	case dto.ClaudeRequest:
		return requestReasoningEffort(&req)
	case dto.GeminiChatRequest:
		return requestReasoningEffort(&req)
	case *dto.OpenAIResponsesRequest:
		if req == nil {
			return ""
		}
		if req.Reasoning.IsPersistent() || dto.HasPersistentReasoningSuffix(req.Model) {
			return "persistent"
		}
		if req.Reasoning != nil {
			if effort := strings.TrimSpace(req.Reasoning.Effort); effort != "" {
				return effort
			}
		}
		return thinkingToggleLabel(gjson.ParseBytes(req.EnableThinking))
	case *dto.GeneralOpenAIRequest:
		if req == nil {
			return ""
		}
		if dto.HasPersistentReasoningSuffix(req.Model) {
			return "persistent"
		}
		if effort := strings.TrimSpace(req.ReasoningEffort); effort != "" {
			return effort
		}
		if len(req.Reasoning) != 0 {
			reasoning := gjson.ParseBytes(req.Reasoning)
			if level := strings.TrimSpace(reasoning.Get("effort").Str); level != "" {
				return level
			}
			if mode := thinkingToggleLabel(reasoning.Get("enabled")); mode != "" {
				return mode
			}
		}
		if mode := gjson.GetBytes(req.THINKING, "type").Str; mode == "disabled" || mode == "enabled" || mode == "adaptive" {
			return mode
		}
		if mode := thinkingToggleLabel(gjson.ParseBytes(req.EnableThinking)); mode != "" {
			return mode
		}
		if mode := thinkingToggleLabel(gjson.GetBytes(req.ChatTemplateKwargs, "enable_thinking")); mode != "" {
			return mode
		}
		think := gjson.ParseBytes(req.Think)
		switch think.Str {
		case "low", "medium", "high", "max":
			return think.Str
		}
		return thinkingToggleLabel(think)
	case *dto.ClaudeRequest:
		if req == nil {
			return ""
		}
		if len(req.OutputConfig) != 0 {
			if effort := strings.TrimSpace(req.GetEfforts()); effort != "" {
				return effort
			}
		}
		if req.Thinking != nil {
			switch req.Thinking.Type {
			case "adaptive", "disabled", "enabled":
				return req.Thinking.Type
			}
		}
	case *dto.GeminiChatRequest:
		if req == nil || req.GenerationConfig.ThinkingConfig == nil {
			return ""
		}
		thinking := req.GenerationConfig.ThinkingConfig
		if level := strings.TrimSpace(thinking.ThinkingLevel); level != "" {
			return strings.ToLower(level)
		}
		if budget := thinking.ThinkingBudget; budget != nil {
			switch {
			case *budget == 0:
				return "disabled"
			case *budget == -1:
				return "auto"
			case *budget > 0:
				return "enabled"
			}
		}
	}
	return ""
}

func thinkingToggleLabel(value gjson.Result) string {
	switch value.Type {
	case gjson.True:
		return "enabled"
	case gjson.False:
		return "disabled"
	default:
		return ""
	}
}
