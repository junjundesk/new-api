package model

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"gorm.io/gorm"
)

type GroupRename struct {
	OldGroup string `json:"old_group"`
	NewGroup string `json:"new_group"`
}

// GroupRenameRequest is a preview unless it carries the matching preview ID.
// Options contains only edited fields; unchanged references are migrated server-side.
type GroupRenameRequest struct {
	Renames   []GroupRename     `json:"renames"`
	Repair    bool              `json:"repair"`
	Options   map[string]string `json:"options"`
	Baseline  map[string]string `json:"baseline"`
	PreviewID string            `json:"preview_id"`
}

type GroupRenameImpact struct {
	Channels      int    `json:"channels"`
	Tokens        int    `json:"tokens"`
	Chains        int    `json:"chains"`
	Users         int    `json:"users"`
	Subscriptions int    `json:"subscriptions"`
	Activities    int    `json:"activities"`
	PreviewID     string `json:"preview_id"`
	CacheWarning  bool   `json:"cache_warning,omitempty"`
}

// The transaction collects cache invalidations, but never publishes them before commit.
type groupMigration struct {
	rename         map[string]string
	targets        map[string]struct{}
	apply          bool
	repair         bool
	counts         GroupRenameImpact
	users          map[int]struct{}
	tokenCacheKeys []string
	accountIDs     []int
	planIDs        []int
	grantUsers     map[int]struct{}
}

func newGroupMigration(req GroupRenameRequest) (*groupMigration, error) {
	if len(req.Renames) == 0 || len(req.Renames) > 64 {
		return nil, errors.New("每次可修改 1 至 64 个分组")
	}
	if req.Repair && (len(req.Renames) != 1 || len(req.Options) != 0 || len(req.Baseline) != 0) {
		return nil, errors.New("修复历史绑定时仅可指定一对分组，不能同时修改其他设置")
	}
	m := &groupMigration{
		rename:     make(map[string]string),
		targets:    make(map[string]struct{}),
		users:      make(map[int]struct{}),
		grantUsers: make(map[int]struct{}),
		apply:      req.PreviewID != "",
		repair:     req.Repair,
	}
	for _, pair := range req.Renames {
		for _, name := range []string{pair.OldGroup, pair.NewGroup} {
			lower := strings.ToLower(name)
			if name == "" || lower == "default" || lower == "auto" || strings.HasPrefix(lower, "chain:") ||
				strings.HasPrefix(name, "+:") || strings.HasPrefix(name, "-:") || strings.Contains(name, ",") ||
				strings.TrimSpace(name) != name || utf8.RuneCountInString(name) > 64 || strings.ContainsFunc(name, unicode.IsControl) {
				return nil, errors.New("分组名称无效或为系统保留名称")
			}
			_, target := m.targets[name]
			if m.rename[name] != "" || target || pair.OldGroup == pair.NewGroup {
				return nil, errors.New("新旧分组名称不能重复或交叉，请分次保存")
			}
		}
		if strings.ContainsFunc(pair.NewGroup, unicode.IsSpace) {
			return nil, errors.New("新分组名称不能包含空白字符")
		}
		m.rename[pair.OldGroup] = pair.NewGroup
		m.targets[pair.NewGroup] = struct{}{}
	}
	return m, nil
}

// Only an explicit repair may point existing bindings at a live target.
func (m *groupMigration) conflicts(group string) bool {
	_, exists := m.targets[group]
	return !m.repair && exists
}

// RenameGroups previews or atomically applies a pricing group rename. A repair
// explicitly maps an already retired name to a configured destination.
func RenameGroups(req GroupRenameRequest) (GroupRenameImpact, error) {
	m, err := newGroupMigration(req)
	if err != nil {
		return GroupRenameImpact{}, err
	}
	if err := m.migrateAndPublish(req); err != nil {
		return GroupRenameImpact{}, err
	}
	if m.apply {
		m.refreshGroupCaches()
	}
	return m.counts, nil
}

func (m *groupMigration) migrateAndPublish(req GroupRenameRequest) error {
	// Serialize with periodic reloads and ordinary settings saves, including
	// the window between database commit and publishing the new options.
	optionWriteMu.Lock()
	defer optionWriteMu.Unlock()
	current := currentGroupOptions()
	var updates map[string]string
	err := DB.Transaction(func(tx *gorm.DB) error {
		var err error
		updates, err = m.groupOptions(tx, req, current)
		if err != nil {
			return err
		}
		if err := m.migrateBindings(tx); err != nil {
			return err
		}
		if err := m.migrateAccounts(tx); err != nil {
			return err
		}
		m.counts.Users = len(m.users)
		if req.Repair && m.counts == (GroupRenameImpact{}) && len(updates) == 0 {
			return errors.New("未找到需要修复的旧分组绑定，请核对原分组名称")
		}
		// Bind confirmation to the submitted mapping, source settings and
		// actual impact. A stale confirmation rolls back all provisional writes.
		data, err := common.Marshal([]any{req.Renames, req.Repair, current, updates, m.counts, sortedUserIds(m.users)})
		if err != nil {
			return err
		}
		m.counts.PreviewID = common.GenerateHMAC(string(data))
		if !m.apply {
			return nil
		}
		if req.PreviewID != m.counts.PreviewID {
			return errors.New("分组设置或受影响的绑定已变更，请重新预览并确认")
		}
		return saveOptionsTx(tx, updates)
	})
	if err != nil || !m.apply {
		return err
	}
	common.OptionMapRWMutex.Lock()
	defer common.OptionMapRWMutex.Unlock()
	for key, value := range updates {
		if err := updateOptionMapLocked(key, value); err != nil {
			m.counts.CacheWarning = true
		}
	}
	return nil
}

// The database is already committed. An invalidation failure must not be
// reported as a failed migration, which could prompt an unsafe retry.
func (m *groupMigration) refreshGroupCaches() {
	if err := reloadChannelCache(); err != nil {
		m.counts.CacheWarning = true
	}
	ratio_setting.InvalidateExposedDataCache()
	if len(m.planIDs) > 0 {
		keys := make([]string, 0, len(m.planIDs))
		for _, id := range m.planIDs {
			keys = append(keys, subscriptionPlanCacheKey(id))
		}
		if _, err := getSubscriptionPlanCache().DeleteMany(keys); err != nil {
			m.counts.CacheWarning = true
		}
		if err := getSubscriptionPlanInfoCache().Purge(); err != nil {
			m.counts.CacheWarning = true
		}
	}
	if common.RedisEnabled {
		for keys := range slices.Chunk(m.tokenCacheKeys, groupBindingBatchSize) {
			if err := common.RDB.Del(context.Background(), keys...).Err(); err != nil {
				m.counts.CacheWarning = true
			}
		}
		for _, id := range m.accountIDs {
			if err := RefreshUserGroupCache(id); err != nil {
				m.counts.CacheWarning = true
			}
		}
		for id := range m.grantUsers {
			if err := InvalidateActivityGrantCache(id); err != nil {
				m.counts.CacheWarning = true
			}
		}
	}
	if m.counts.CacheWarning {
		common.SysError("group rename committed with cache refresh errors")
	}
}
