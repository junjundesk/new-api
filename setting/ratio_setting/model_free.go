package ratio_setting

import (
	"errors"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
)

const ModelFreeRulesOptionKey = "ModelFreeRules"

const (
	ModelFreeMatchContains = "contains"
	ModelFreeMatchEquals   = "equals"
)

// ModelFreeRule makes a model free when its configured name matches.
type ModelFreeRule struct {
	Model     string `json:"model"`
	MatchType string `json:"match_type"`
}

var modelFreeRulesMu sync.RWMutex
var modelFreeRules = []ModelFreeRule{}

func parseModelFreeRules(jsonStr string) ([]ModelFreeRule, error) {
	trimmed := strings.TrimSpace(jsonStr)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil, errors.New("model free rules must be a JSON array")
	}

	var rules []ModelFreeRule
	if err := common.UnmarshalJsonStr(trimmed, &rules); err != nil {
		return nil, err
	}
	for i := range rules {
		rules[i].Model = strings.TrimSpace(rules[i].Model)
		if rules[i].Model == "" {
			return nil, errors.New("model free rule model must not be empty")
		}
		switch rules[i].MatchType {
		case ModelFreeMatchContains, ModelFreeMatchEquals:
		default:
			return nil, errors.New("model free rule match_type must be contains or equals")
		}
	}
	return rules, nil
}

func ValidateModelFreeRulesJSON(jsonStr string) error {
	_, err := parseModelFreeRules(jsonStr)
	return err
}

func UpdateModelFreeRulesByJSONString(jsonStr string) error {
	rules, err := parseModelFreeRules(jsonStr)
	if err != nil {
		return err
	}
	modelFreeRulesMu.Lock()
	modelFreeRules = rules
	modelFreeRulesMu.Unlock()
	return nil
}

func ModelFreeRules2JSONString() string {
	modelFreeRulesMu.RLock()
	rules := append([]ModelFreeRule{}, modelFreeRules...)
	modelFreeRulesMu.RUnlock()

	jsonBytes, err := common.Marshal(rules)
	if err != nil {
		common.SysError("error marshalling model free rules: " + err.Error())
		return "[]"
	}
	return string(jsonBytes)
}

// IsModelFree reports whether a model matches any configured free rule.
func IsModelFree(modelName string) bool {
	modelName = strings.ToLower(strings.TrimSpace(modelName))
	if modelName == "" {
		return false
	}

	modelFreeRulesMu.RLock()
	defer modelFreeRulesMu.RUnlock()
	for _, rule := range modelFreeRules {
		pattern := strings.ToLower(strings.TrimSpace(rule.Model))
		if pattern == "" {
			continue
		}
		switch rule.MatchType {
		case ModelFreeMatchContains:
			if strings.Contains(modelName, pattern) {
				return true
			}
		case ModelFreeMatchEquals:
			if modelName == pattern {
				return true
			}
		}
	}
	return false
}

// IsFreeModel is a compatibility alias for IsModelFree.
func IsFreeModel(modelName string) bool {
	return IsModelFree(modelName)
}
