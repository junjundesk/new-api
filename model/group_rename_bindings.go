package model

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting"
	"gorm.io/gorm"
)

const groupBindingBatchSize = 250

// renameBoundGroups returns nil when there is nothing to migrate. In a repair,
// channel memberships and Auto lists keep the first occurrence of a group. A
// chain cannot merge rows: each one can have its own restricted set of models.
func (m *groupMigration) renameBoundGroups(groups []string, merge bool) ([]string, error) {
	changed := false
	for i, group := range groups {
		if m.conflicts(group) {
			return nil, errors.New("目标分组已有绑定，请使用其他名称")
		}
		if next, ok := m.rename[group]; ok {
			groups[i] = next
			changed = true
		}
	}
	if !changed {
		return nil, nil
	}
	seen := make(map[string]struct{}, len(groups))
	unique := groups[:0]
	for _, group := range groups {
		if _, exists := seen[group]; exists {
			if !merge {
				return nil, errors.New("迁移后分组链中存在重复分组，请先调整该链")
			}
			continue
		}
		seen[group] = struct{}{}
		unique = append(unique, group)
	}
	return unique, nil
}

// Model chains route by Items, not by their denormalized Groups column.
// SetItems checks the serialized size and rebuilds Groups in model-row order.
func (m *groupMigration) renameChainBindings(chain *UserChannelChain) (bool, error) {
	var groups []string
	items, err := chain.GetItems()
	if err != nil {
		return false, errors.New("分组链配置无效，请先修复该链")
	}
	if chain.GetType() == UserChannelChainTypeModels {
		for _, item := range items {
			groups = append(groups, item.Group)
		}
	} else if chain.Groups != "" {
		if err := common.UnmarshalJsonStr(chain.Groups, &groups); err != nil {
			return false, errors.New("分组列表无效，请先修复该链")
		}
	}
	groups, err = m.renameBoundGroups(groups, false)
	if err != nil || groups == nil {
		return false, err
	}
	if chain.GetType() == UserChannelChainTypeModels {
		for i := range items {
			items[i].Group = groups[i]
		}
		if err := chain.SetItems(items); err != nil {
			return false, errors.New("迁移后模型链配置无效或超出长度限制")
		}
		return true, nil
	}
	return true, chain.SetGroupList(groups)
}

func (m *groupMigration) tokenBindingUpdates(token *Token) (map[string]any, error) {
	if m.conflicts(token.Group) {
		return nil, errors.New("目标分组已被密钥绑定，请使用其他名称")
	}
	updates := make(map[string]any)
	if next, ok := m.rename[token.Group]; ok {
		updates["group"] = next
	}
	auto, err := token.GetAutoGroups()
	if err != nil {
		return nil, errors.New("自动分组配置无效，请先修复该密钥")
	}
	auto, err = m.renameBoundGroups(auto, true)
	if err != nil {
		return nil, err
	}
	if auto != nil {
		if err := token.SetAutoGroups(auto); err != nil {
			return nil, err
		}
		updates["auto_groups"] = token.AutoGroups
	}

	// Disabled fallbacks are editable drafts. Keep their incomplete rows and
	// change only group references, never source/target model identifiers.
	fallbacks, err := token.GetFallbackModels()
	if err != nil {
		return nil, errors.New("兜底模型配置无效，请先修复该密钥")
	}
	changed := false
	for i, row := range fallbacks {
		if m.conflicts(row.Group) {
			return nil, errors.New("目标分组已被兜底模型引用，请使用其他名称")
		}
		if next, ok := m.rename[row.Group]; ok {
			fallbacks[i].Group = next
			changed = true
		}
	}
	if changed {
		if token.FallbackEnabled {
			if _, err := setting.NormalizeTokenFallbackModels(fallbacks); err != nil {
				return nil, errors.New("迁移后兜底模型配置重复或无效，请先调整该密钥")
			}
		}
		if err := token.SetFallbackModels(fallbacks); err != nil {
			return nil, err
		}
		updates["fallback_models"] = token.FallbackModels
	}
	return updates, nil
}

func (m *groupMigration) migrateChannelGroups(rows *gorm.DB, names []string) error {
	// Never load upstream credentials. Include multi-group rows, then compare
	// exact trimmed members in Go rather than matching a substring in SQL.
	var channels []Channel
	return rows.Select("id", "group", "models", "status", "weight", "priority", "tag").
		Where("TRIM("+commonGroupCol+") IN ? OR "+commonGroupCol+" LIKE ?", names, "%,%").
		FindInBatches(&channels, groupBindingBatchSize, func(batch *gorm.DB, _ int) error {
			for i := range channels {
				channel := &channels[i]
				groups, err := m.renameBoundGroups(channel.GetGroups(), true)
				if err != nil {
					return fmt.Errorf("渠道 #%d：%w", channel.Id, err)
				}
				if groups == nil {
					continue
				}
				channel.Group = strings.Join(groups, ",")
				if utf8.RuneCountInString(channel.Group) > 64 {
					return fmt.Errorf("渠道 #%d 迁移后的分组列表超过 64 个字符", channel.Id)
				}
				m.counts.Channels++
				if !m.apply {
					continue
				}
				if err := batch.Model(channel).UpdateColumn("group", channel.Group).Error; err != nil {
					return errors.New("更新渠道分组失败")
				}
				if err := channel.UpdateAbilities(batch); err != nil {
					return errors.New("更新渠道模型能力失败")
				}
			}
			return nil
		}).Error
}

func (m *groupMigration) migrateBindings(tx *gorm.DB) error {
	rows := tx
	if m.apply {
		// Reuse the lock clause, but keep each table's query independent.
		rows = lockForUpdate(tx).Session(&gorm.Session{})
	}
	names := make([]string, 0, len(m.rename)*2)
	for old, next := range m.rename {
		names = append(names, old)
		if !m.repair {
			names = append(names, next)
		}
	}

	if err := m.migrateChannelGroups(rows, names); err != nil {
		return err
	}

	// Chain IDs are globally unique. Verify ownership as well, just like auth.
	chainOwners := make(map[string]int)
	var chains []UserChannelChain
	err := rows.Select("id", "user_id", "chain_id", "type", "groups", "items").
		FindInBatches(&chains, groupBindingBatchSize, func(batch *gorm.DB, _ int) error {
			for i := range chains {
				chain := &chains[i]
				changed, err := m.renameChainBindings(chain)
				if err != nil {
					return fmt.Errorf("分组链 #%d：%w", chain.Id, err)
				}
				if !changed {
					continue
				}
				chainOwners["chain:"+chain.ChainId] = chain.UserId
				m.users[chain.UserId] = struct{}{}
				m.counts.Chains++
				if !m.apply {
					continue
				}
				updates := map[string]any{"groups": chain.Groups}
				if chain.GetType() == UserChannelChainTypeModels {
					updates["items"] = chain.Items
				}
				if err := batch.Model(chain).UpdateColumns(updates).Error; err != nil {
					return errors.New("更新分组链失败")
				}
			}
			return nil
		}).Error
	if err != nil {
		return err
	}

	// Escaped JSON names cannot reliably be found with LIKE. Restrict the
	// scan to personal keys with snapshots, fallbacks or a possible group hit.
	fields := []string{"id", "user_id", "group", "auto_groups", "fallback_models", "fallback_enabled"}
	if m.apply && common.RedisEnabled {
		fields = append(fields, "key")
	}
	filter := commonGroupCol + " IN ? OR auto_groups <> '' OR fallback_models <> ''"
	if len(chainOwners) > 0 {
		filter += " OR " + commonGroupCol + " LIKE 'chain:%'"
	}
	var tokens []Token
	return personalTokens(rows).Select(fields).Where("("+filter+")", names).
		FindInBatches(&tokens, groupBindingBatchSize, func(batch *gorm.DB, _ int) error {
			// Group-only changes share one UPDATE per destination per batch.
			fixed := make(map[string][]int)
			for i := range tokens {
				token := &tokens[i]
				updates, err := m.tokenBindingUpdates(token)
				if err != nil {
					return fmt.Errorf("密钥 #%d：%w", token.Id, err)
				}
				owner, bound := chainOwners[token.Group]
				if len(updates) == 0 && (!bound || owner != token.UserId) {
					continue
				}
				m.counts.Tokens++
				m.users[token.UserId] = struct{}{}
				if !m.apply {
					continue
				}
				if token.Key != "" {
					m.tokenCacheKeys = append(m.tokenCacheKeys, tokenCacheKey(token.Key))
				}
				if len(updates) == 0 {
					continue // The chain itself changed, not the key's chain ID.
				}
				if next, ok := updates["group"].(string); ok && len(updates) == 1 {
					fixed[next] = append(fixed[next], token.Id)
					continue
				}
				if err := batch.Model(token).UpdateColumns(updates).Error; err != nil {
					return errors.New("更新密钥分组配置失败")
				}
			}
			for group, ids := range fixed {
				if err := batch.Model(&Token{}).Where("id IN ?", ids).UpdateColumn("group", group).Error; err != nil {
					return errors.New("批量更新密钥分组失败")
				}
			}
			return nil
		}).Error
}
