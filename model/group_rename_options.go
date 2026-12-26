package model

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"gorm.io/gorm"
)

const (
	groupPermissionsKey  = "group_ratio_setting.group_special_usable_group"
	groupDescriptionsKey = "group_ratio_setting.group_model_descriptions"
	groupRateLimitKey    = "ModelRequestRateLimitGroup"
)

// The config registry also exposes the two legacy ratio settings under
// dotted names. Existing rows for those names are reloaded into the same maps.
var groupRatioAliases = map[string]string{
	"group_ratio_setting.group_ratio":       "GroupRatio",
	"group_ratio_setting.group_group_ratio": "GroupGroupRatio",
}

// Options that have never been saved exist only as runtime defaults. The
// database overrides this snapshot inside the migration transaction.
func currentGroupOptions() map[string]string {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	settings := ratio_setting.GetGroupRatioSetting()
	return map[string]string{
		"GroupRatio":          ratio_setting.GroupRatio2JSONString(),
		"UserUsableGroups":    setting.UserUsableGroups2JSONString(),
		"TopupGroupRatio":     common.TopupGroupRatio2JSONString(),
		"GroupGroupRatio":     ratio_setting.GroupGroupRatio2JSONString(),
		groupPermissionsKey:   settings.GroupSpecialUsableGroup.MarshalJSONString(),
		groupDescriptionsKey:  settings.GroupModelDescriptions.MarshalJSONString(),
		groupRateLimitKey:     setting.ModelRequestRateLimitGroup2JSONString(),
		"AutoGroups":          setting.AutoGroups2JsonString(),
		"MaxTokenAutoGroups":  strconv.Itoa(setting.GetMaxTokenAutoGroups()),
		"DefaultUseAutoGroup": strconv.FormatBool(setting.DefaultUseAutoGroup),
	}
}

// UI formatting and key order do not count as concurrent edits.
func sameGroupOption(left, right string) bool {
	if left == right {
		return true
	}
	var a, b any
	return common.UnmarshalJsonStr(left, &a) == nil && common.UnmarshalJsonStr(right, &b) == nil && reflect.DeepEqual(a, b)
}

// A permission key can be plain, +:group or -:group. A deny and an allow
// referring to the same destination must never be merged in map iteration order.
func (m *groupMigration) renameOptionKeys(values map[string]any, permissions, stored bool) (bool, error) {
	changed := false
	// Snapshot the keys so inserted targets are not checked as conflicts.
	for _, key := range slices.Collect(maps.Keys(values)) {
		name, prefix := key, ""
		if permissions && (strings.HasPrefix(key, "+:") || strings.HasPrefix(key, "-:")) {
			name, prefix = key[2:], key[:2]
		}
		if stored && m.conflicts(name) {
			return false, errors.New("目标分组已被配置引用，请更换名称")
		}
		next, ok := m.rename[name]
		if !ok {
			continue
		}
		_, exists := values[next]
		if permissions {
			_, allowed := values["+:"+next]
			_, denied := values["-:"+next]
			exists = exists || allowed || denied
		}
		if exists {
			return false, errors.New("新旧分组的配置存在冲突，请先处理重复项")
		}
		values[prefix+next] = values[key]
		delete(values, key)
		changed = true
	}
	return changed, nil
}

func (m *groupMigration) rewriteGroupOption(key, raw string, stored bool) (string, error) {
	invalid := errors.New("分组设置的格式或数值无效")
	switch key {
	case "MaxTokenAutoGroups":
		return raw, setting.ValidateMaxTokenAutoGroups(raw)
	case "DefaultUseAutoGroup":
		if raw != "true" && raw != "false" {
			return "", invalid
		}
		return raw, nil
	case "AutoGroups":
		var groups []string
		if common.UnmarshalJsonStr(raw, &groups) != nil || groups == nil {
			return "", invalid
		}
		if !stored {
			// An edited Auto list may already refer to the new name.
			for i, group := range groups {
				if next := m.rename[group]; next != "" {
					groups[i] = next
				}
			}
		} else {
			next, err := m.renameBoundGroups(groups, true)
			if err != nil || next == nil {
				return raw, err
			}
			groups = next
		}
		data, err := common.Marshal(groups)
		return string(data), err
	}

	var items map[string]any
	if common.UnmarshalJsonStr(raw, &items) != nil || items == nil {
		return "", invalid
	}
	if key == "GroupRatio" {
		for old, next := range m.rename {
			_, hasOld := items[old]
			_, hasNew := items[next]
			if stored && !m.repair {
				if !hasOld || hasNew {
					return "", errors.New("原分组不存在或目标分组已存在，请刷新后重试")
				}
			} else if hasOld || !hasNew {
				return "", errors.New("原分组必须已移除，目标分组必须已设置倍率")
			}
		}
	}
	changed := false
	for _, value := range items {
		switch key {
		case "GroupRatio", "TopupGroupRatio":
			if ratio, ok := value.(float64); !ok || ratio < 0 {
				return "", invalid
			}
		case "UserUsableGroups":
			if _, ok := value.(string); !ok {
				return "", invalid
			}
		case "GroupGroupRatio", groupPermissionsKey, groupDescriptionsKey:
			inner, ok := value.(map[string]any)
			if !ok {
				return "", invalid
			}
			for _, entry := range inner {
				if key == "GroupGroupRatio" {
					if ratio, ok := entry.(float64); !ok || ratio < 0 {
						return "", invalid
					}
				} else if _, ok := entry.(string); !ok {
					return "", invalid
				}
			}
			if key == groupDescriptionsKey {
				continue // The inner keys are model names, not groups.
			}
			renamed, err := m.renameOptionKeys(inner, key == groupPermissionsKey, stored)
			if err != nil {
				return "", err
			}
			changed = changed || renamed
		}
	}
	renamed, err := m.renameOptionKeys(items, false, stored)
	if err != nil {
		return "", err
	}
	if renamed || changed {
		data, err := common.Marshal(items)
		if err != nil {
			return "", err
		}
		raw = string(data)
	}
	switch key {
	case groupDescriptionsKey:
		return raw, ratio_setting.CheckGroupModelDescriptions(raw)
	case groupRateLimitKey:
		return raw, setting.CheckModelRequestRateLimitGroup(raw)
	}
	return raw, nil
}

// Read only the group settings. Never pass arbitrary site options from the
// request to updateOptionMap; rate limits are migrated but not editable here.
func (m *groupMigration) groupOptions(tx *gorm.DB, req GroupRenameRequest, current map[string]string) (map[string]string, error) {
	keys := slices.Sorted(maps.Keys(current))
	lookup := slices.AppendSeq(slices.Clone(keys), maps.Keys(groupRatioAliases))
	var rows []Option
	query := tx
	if m.apply {
		query = lockForUpdate(tx)
	}
	if err := query.Where(commonKeyCol+" IN ?", lookup).Order(commonKeyCol).Find(&rows).Error; err != nil {
		return nil, err
	}
	persisted := make(map[string]string, len(rows))
	for _, row := range rows {
		persisted[row.Key] = row.Value
		if _, ok := current[row.Key]; ok {
			current[row.Key] = row.Value
		}
	}
	for alias, key := range groupRatioAliases {
		if value, ok := persisted[alias]; ok {
			if canonical, exists := persisted[key]; exists && !sameGroupOption(value, canonical) {
				return nil, fmt.Errorf("%s 与 %s 配置冲突，请先统一后再修改分组", key, alias)
			}
			current[key] = value
		}
	}
	if len(req.Options) != len(req.Baseline) {
		return nil, errors.New("缺少分组设置原值，请刷新后重试")
	}
	for key := range req.Options {
		if _, allowed := current[key]; !allowed || key == groupRateLimitKey {
			return nil, errors.New("不能同时修改其他系统设置")
		}
		if !sameGroupOption(current[key], req.Baseline[key]) {
			return nil, errors.New("分组设置已变更，请刷新后重试")
		}
	}
	updates := make(map[string]string)
	for _, key := range keys {
		value, err := m.rewriteGroupOption(key, current[key], true)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		if edit, ok := req.Options[key]; ok {
			value, err = m.rewriteGroupOption(key, edit, false)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", key, err)
			}
		}
		if value != current[key] {
			updates[key] = value
		}
	}
	for alias, key := range groupRatioAliases {
		if _, exists := persisted[alias]; exists && updates[key] != "" {
			updates[alias] = updates[key]
		}
	}
	return updates, nil
}
