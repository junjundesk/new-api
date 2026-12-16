package dto

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/samber/lo"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const persistentReasoningDeadline = "24h"

func HasPersistentReasoningSuffix(model string) bool {
	return strings.HasPrefix(model, "gpt-") && strings.HasSuffix(model, "-persistent")
}

type ReasoningExperimental struct {
	Persistent *PersistentReasoning `json:"persistent,omitempty"`
}

type PersistentReasoning struct {
	Deadline *string `json:"deadline,omitempty"`
}

func (r *Reasoning) IsPersistent() bool {
	return r != nil && (r.Effort == "persistent" || lo.FromPtr(r.Persistent) ||
		(r.Experimental != nil && r.Experimental.Persistent != nil))
}

// NormalizePersistentReasoning expands gateway shortcuts to the Responses API
// mode. A fixed effort and a persistent deadline are mutually exclusive.
func (r *OpenAIResponsesRequest) NormalizePersistentReasoning() error {
	if r.Reasoning == nil {
		return nil
	}
	reasoning := *r.Reasoning
	if !reasoning.IsPersistent() {
		if reasoning.Persistent != nil {
			reasoning.Persistent = nil
			r.Reasoning = &reasoning
		}
		return nil
	}
	if reasoning.Effort != "" && reasoning.Effort != "persistent" {
		return errors.New("persistent reasoning cannot be combined with reasoning.effort")
	}
	if gjson.ParseBytes(r.Conversation).Type != gjson.Null || gjson.ParseBytes(r.Truncation).Type != gjson.Null {
		return errors.New("persistent reasoning does not support conversation or truncation")
	}
	if reasoning.Experimental != nil && reasoning.Experimental.Persistent != nil {
		deadline := reasoning.Experimental.Persistent.Deadline
		if deadline == nil || *deadline != persistentReasoningDeadline {
			return errors.New(`reasoning.experimental.persistent.deadline must be "24h"`)
		}
	}
	tools, err := withClockTool(r.Tools)
	if err != nil {
		return err
	}
	r.Tools = tools
	reasoning.Effort = ""
	reasoning.Persistent = nil
	reasoning.Experimental = &ReasoningExperimental{
		Persistent: &PersistentReasoning{Deadline: lo.ToPtr(persistentReasoningDeadline)},
	}
	r.Reasoning = &reasoning
	return nil
}

// WithResponsesReasoning updates a cached request without dropping fields
// unknown to the gateway, including when body pass-through is enabled.
func WithResponsesReasoning(body []byte, effort string) ([]byte, error) {
	if effort != "persistent" {
		var err error
		for _, path := range []string{"reasoning.persistent", "reasoning.experimental.persistent"} {
			if body, err = sjson.DeleteBytes(body, path); err != nil {
				return nil, err
			}
		}
		if experimental := gjson.GetBytes(body, "reasoning.experimental"); experimental.IsObject() && len(experimental.Map()) == 0 {
			if body, err = sjson.DeleteBytes(body, "reasoning.experimental"); err != nil {
				return nil, err
			}
		}
		return sjson.SetBytes(body, "reasoning.effort", effort)
	}
	tools, err := withClockTool(json.RawMessage(gjson.GetBytes(body, "tools").Raw))
	if err != nil {
		return nil, err
	}
	for _, path := range []string{"reasoning.effort", "reasoning.persistent"} {
		body, err = sjson.DeleteBytes(body, path)
		if err != nil {
			return nil, err
		}
	}
	body, err = sjson.SetBytes(body, "reasoning.experimental.persistent.deadline", persistentReasoningDeadline)
	if err != nil {
		return nil, err
	}
	return sjson.SetRawBytes(body, "tools", tools)
}

// Keep the original tool definitions, including numeric
// schema constraints that cannot round-trip through map[string]any.
func withClockTool(tools json.RawMessage) (json.RawMessage, error) {
	parsed := gjson.ParseBytes(tools)
	if parsed.Type == gjson.Null {
		return json.RawMessage(`[{"type":"clock"}]`), nil
	}
	if !parsed.IsArray() {
		return nil, errors.New("persistent reasoning requires tools to be an array")
	}
	if parsed.Get(`#(type=="clock")`).Exists() {
		return tools, nil
	}
	return sjson.SetRawBytes(tools, "-1", []byte(`{"type":"clock"}`))
}
