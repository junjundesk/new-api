package model

import (
	"errors"
	"fmt"
	"slices"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// Lookups use SQL to narrow candidates, but always check the actual strings in
// Go: case/accent-insensitive collations must never expand the set of accounts.
func (m *groupMigration) migrateAccounts(tx *gorm.DB) error {
	names := make([]string, 0, len(m.rename)*2)
	for from, to := range m.rename {
		names = append(names, from, to)
	}
	if err := m.migrateSubscriptionGroups(tx, names); err != nil {
		return err
	}
	if err := m.migrateActivityGroups(tx, names); err != nil {
		return err
	}

	var users []User
	return m.accountRows(tx).Select("id", commonGroupCol).Where(commonGroupCol+" IN ?", names).
		FindInBatches(&users, 500, func(_ *gorm.DB, _ int) error {
			moves := make(accountGroupMoves)
			for _, user := range users {
				if m.conflicts(user.Group) {
					return fmt.Errorf("目标分组 %s 已有关联账号，不能合并", user.Group)
				}
				if to, ok := m.rename[user.Group]; ok {
					m.users[user.Id] = struct{}{}
					if m.apply {
						m.accountIDs = append(m.accountIDs, user.Id)
						moves[to] = append(moves[to], user.Id)
					}
				}
			}
			return moves.update(tx, &User{}, "group")
		}).Error
}

func (m *groupMigration) accountRows(tx *gorm.DB) *gorm.DB {
	if m.apply {
		return lockForUpdate(tx)
	}
	return tx
}

// Each batch contains at most 500 locked rows. Update by primary key instead
// of repeating a potentially case-insensitive group predicate in the write.
type accountGroupMoves map[string][]int

func (moves accountGroupMoves) update(tx *gorm.DB, table any, column string) error {
	for group, ids := range moves {
		if err := tx.Model(table).Where("id IN ?", ids).UpdateColumn(column, group).Error; err != nil {
			return err
		}
	}
	return nil
}

// Even during repair, collapsing two separate groups in a single transition
// may disable a downgrade. The same applies to per-group activity limits.
func (m *groupMigration) accountGroupsConflict(groups ...string) bool {
	for _, name := range groups {
		if m.conflicts(name) {
			return true
		}
		if to, ok := m.rename[name]; ok && m.repair && slices.Contains(groups, to) {
			return true
		}
	}
	return false
}

func (m *groupMigration) subscriptionGroupChanges(upgrade, downgrade, previous string) map[string]any {
	changes := make(map[string]any, 3)
	if to, ok := m.rename[upgrade]; ok {
		changes["upgrade_group"] = to
	}
	if to, ok := m.rename[downgrade]; ok {
		changes["downgrade_group"] = to
	}
	if to, ok := m.rename[previous]; ok {
		changes["prev_user_group"] = to
	}
	return changes
}

func (m *groupMigration) migrateSubscriptionGroups(tx *gorm.DB, names []string) error {
	const match = "upgrade_group IN ? OR downgrade_group IN ?"
	var plans []SubscriptionPlan
	if err := m.accountRows(tx).Select("id", "upgrade_group", "downgrade_group").
		Where(match, names, names).Order("id").Find(&plans).Error; err != nil {
		return err
	}
	for _, plan := range plans {
		if m.accountGroupsConflict(plan.UpgradeGroup, plan.DowngradeGroup) {
			return fmt.Errorf("套餐 %d 已引用目标分组，不能合并", plan.Id)
		}
		changes := m.subscriptionGroupChanges(plan.UpgradeGroup, plan.DowngradeGroup, "")
		if len(changes) == 0 {
			continue
		}
		m.counts.Subscriptions++
		if m.apply {
			if err := tx.Model(&plan).UpdateColumns(changes).Error; err != nil {
				return err
			}
			m.planIDs = append(m.planIDs, plan.Id)
		}
	}

	// Until ExpireDueSubscriptions processes an active row its group transition
	// is still pending, even if its end timestamp has just passed.
	var subs []UserSubscription
	return m.accountRows(tx).Select("id", "user_id", "upgrade_group", "downgrade_group", "prev_user_group").
		Where("status = ?", "active").Where(match+" OR prev_user_group IN ?", names, names, names).
		FindInBatches(&subs, 500, func(_ *gorm.DB, _ int) error {
			for _, sub := range subs {
				if m.accountGroupsConflict(sub.UpgradeGroup, sub.DowngradeGroup, sub.PrevUserGroup) {
					return fmt.Errorf("有效订阅 %d 已引用目标分组，不能合并", sub.Id)
				}
				changes := m.subscriptionGroupChanges(sub.UpgradeGroup, sub.DowngradeGroup, sub.PrevUserGroup)
				if len(changes) == 0 {
					continue
				}
				m.users[sub.UserId] = struct{}{}
				m.counts.Subscriptions++
				if m.apply {
					if err := tx.Model(&sub).UpdateColumns(changes).Error; err != nil {
						return err
					}
				}
			}
			return nil
		}).Error
}

func (m *groupMigration) migrateActivityGroups(tx *gorm.DB, names []string) error {
	// The indexed group_name mirrors only the first benefit. Inspect every
	// structured list without string replacement in model names or benefit keys.
	var codes []ActivityCode
	err := m.accountRows(tx).Select("id", "group_name", "benefits").
		Where("group_name IN ? OR benefits IS NOT NULL", names).
		FindInBatches(&codes, 500, func(_ *gorm.DB, _ int) error {
			for _, code := range codes {
				groups := []string{code.GroupName}
				for _, benefit := range code.Benefits {
					groups = append(groups, benefit.GroupName)
				}
				if m.accountGroupsConflict(groups...) {
					return fmt.Errorf("活动 %d 的权益已引用目标分组，不能合并", code.Id)
				}
				changes := make(map[string]any, 2)
				if to, ok := m.rename[code.GroupName]; ok {
					changes["group_name"] = to
				}
				for i, benefit := range code.Benefits {
					if to, ok := m.rename[benefit.GroupName]; ok {
						code.Benefits[i].GroupName = to
						changes["benefits"] = code.Benefits
					}
				}
				if len(changes) == 0 {
					continue
				}
				m.counts.Activities++
				if m.apply {
					if err := tx.Model(&code).UpdateColumns(changes).Error; err != nil {
						return err
					}
				}
			}
			return nil
		}).Error
	if err != nil {
		return err
	}

	now := common.GetTimestamp()
	var grants []ActivityGrant
	// Repair accepts a single pair, but never merge active grants for the same
	// user: the combined view could inherit a lower ratio or a higher limit.
	original := make(map[int]string)
	return m.accountRows(tx).Select("id", "user_id", "group_name").
		Where("status = ? AND (expire_time = 0 OR expire_time > ?) AND (activity_end_time = 0 OR activity_end_time > ?)", ActivityGrantStatusActive, now, now).
		Where("group_name IN ?", names).FindInBatches(&grants, 500, func(_ *gorm.DB, _ int) error {
		moves := make(accountGroupMoves)
		for _, grant := range grants {
			if m.conflicts(grant.GroupName) {
				return fmt.Errorf("目标分组 %s 已有关联活动授权，不能合并", grant.GroupName)
			}
			to, source := m.rename[grant.GroupName]
			if _, target := m.targets[grant.GroupName]; m.repair && (source || target) {
				if previous, ok := original[grant.UserId]; ok && previous != grant.GroupName {
					return errors.New("同一用户在新旧分组均有生效活动授权，不能合并")
				}
				original[grant.UserId] = grant.GroupName
			}
			if !source {
				continue
			}
			m.counts.Activities++
			m.users[grant.UserId] = struct{}{}
			if m.apply {
				m.grantUsers[grant.UserId] = struct{}{}
				moves[to] = append(moves[to], grant.Id)
			}
		}
		return moves.update(tx, &ActivityGrant{}, "group_name")
	}).Error
}
