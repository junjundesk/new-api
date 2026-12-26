package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func groupAccountTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&User{}, &SubscriptionPlan{}, &UserSubscription{}, &ActivityCode{}, &ActivityGrant{}))
	return db
}

func TestGroupRenameAccountsPreviewAndApply(t *testing.T) {
	db := groupAccountTestDB(t)
	now := common.GetTimestamp()
	req := GroupRenameRequest{Renames: []GroupRename{
		{OldGroup: "vip", NewGroup: "pro"},
		{OldGroup: "A&B", NewGroup: "专线"},
	}}
	users := []User{
		{Id: 11, Username: "vip", AffCode: "one", Group: "vip", Quota: 111, AuthVersion: 5},
		{Id: 12, Username: "secondary", AffCode: "two", Group: "A&B", Status: common.UserStatusDisabled},
		{Id: 13, Username: "other", AffCode: "three", Group: "vip2"},
		{Id: 14, Username: "deleted", AffCode: "four", Group: "vip"},
	}
	require.NoError(t, db.Create(&users).Error)
	require.NoError(t, db.Delete(&users[3]).Error)
	require.NoError(t, db.Unscoped().First(&users[3], users[3].Id).Error)
	plan := SubscriptionPlan{Title: "vip", UpgradeGroup: "vip", DowngradeGroup: "A&B"}
	require.NoError(t, db.Create(&plan).Error)
	subs := []UserSubscription{
		{UserId: 11, PlanId: plan.Id, Status: "active", EndTime: now + 3600, UpgradeGroup: "vip", DowngradeGroup: "A&B", PrevUserGroup: "default", AmountUsed: 42},
		{UserId: 15, Status: "active", EndTime: now + 3600, UpgradeGroup: "other", PrevUserGroup: "vip"},
		{UserId: 16, Status: "expired", EndTime: now - 3600, UpgradeGroup: "vip", PrevUserGroup: "pro"},
		{UserId: 17, Status: "cancelled", EndTime: now + 3600, DowngradeGroup: "vip"},
	}
	require.NoError(t, db.Create(&subs).Error)
	codes := []ActivityCode{
		{Code: "one", GroupName: "vip", UsedCount: 3, ModelRatioOverrides: ActivityModelRatioOverrides{"vip": 0.5}},
		{Code: "two", Type: ActivityCodeTypeBenefit, GroupName: "vip", Benefits: ActivityBenefits{
			{Key: "vip", GroupName: "vip", Scope: ActivityBenefitScopeGroup, RpmLimit: 3},
			{Key: "plan", GroupName: "A&B", Scope: ActivityBenefitScopeModel, ModelName: "vip", TokenTotal: 300},
		}},
		{Code: "three", Type: ActivityCodeTypeBenefit, GroupName: "other", Benefits: ActivityBenefits{
			{Key: "first", GroupName: "other", Scope: ActivityBenefitScopeGroup},
			{Key: "second", GroupName: "vip", Scope: ActivityBenefitScopeModel, ModelName: "A&B"},
		}},
		{Code: "four", GroupName: "vip"},
	}
	require.NoError(t, db.Create(&codes).Error)
	require.NoError(t, db.Delete(&codes[3]).Error)
	require.NoError(t, db.Unscoped().First(&codes[3], codes[3].Id).Error)
	grants := []ActivityGrant{
		{UserId: 11, Status: ActivityGrantStatusActive, GroupName: "vip", TokenUsed: 70, TokenTotal: 200, BenefitKey: "vip", CodeName: "vip"},
		{UserId: 18, Status: ActivityGrantStatusActive, GroupName: "A&B", ExpireTime: now + 3600, ActivityEndTime: now + 1800, PriceQuota: 42},
		{UserId: 19, Status: ActivityGrantStatusRevoked, GroupName: "vip"},
		{UserId: 19, Status: ActivityGrantStatusExpired, GroupName: "pro"},
		{UserId: 20, Status: ActivityGrantStatusActive, GroupName: "vip", ExpireTime: now - 1},
		{UserId: 21, Status: ActivityGrantStatusActive, GroupName: "vip", ActivityEndTime: now - 1},
	}
	require.NoError(t, db.Create(&grants).Error)

	preview, err := newGroupMigration(req)
	require.NoError(t, err)
	require.NoError(t, db.Transaction(preview.migrateAccounts))
	assert.Equal(t, map[int]struct{}{11: {}, 12: {}, 15: {}, 18: {}}, preview.users)
	assert.Equal(t, 3, preview.counts.Subscriptions)
	assert.Equal(t, 5, preview.counts.Activities)
	assert.Empty(t, preview.accountIDs)
	assert.Empty(t, preview.planIDs)
	assert.Empty(t, preview.grantUsers)
	checkStored := func() {
		t.Helper()
		var gotUsers []User
		var gotPlan SubscriptionPlan
		var gotSubs []UserSubscription
		var gotCodes []ActivityCode
		var gotGrants []ActivityGrant
		require.NoError(t, db.Unscoped().Order("id").Find(&gotUsers).Error)
		require.NoError(t, db.First(&gotPlan, plan.Id).Error)
		require.NoError(t, db.Order("id").Find(&gotSubs).Error)
		require.NoError(t, db.Unscoped().Order("id").Find(&gotCodes).Error)
		require.NoError(t, db.Order("id").Find(&gotGrants).Error)
		assert.Equal(t, users, gotUsers)
		assert.Equal(t, plan, gotPlan)
		assert.Equal(t, subs, gotSubs)
		assert.Equal(t, codes, gotCodes)
		assert.Equal(t, grants, gotGrants)
	}
	checkStored()

	m, err := newGroupMigration(req)
	require.NoError(t, err)
	m.apply = true
	require.NoError(t, db.Transaction(m.migrateAccounts))
	assert.Equal(t, preview.counts, m.counts)
	assert.Equal(t, preview.users, m.users)
	assert.ElementsMatch(t, []int{11, 12}, m.accountIDs)
	assert.Equal(t, []int{plan.Id}, m.planIDs)
	assert.Equal(t, map[int]struct{}{11: {}, 18: {}}, m.grantUsers)
	users[0].Group, users[1].Group = "pro", "专线"
	plan.UpgradeGroup, plan.DowngradeGroup = "pro", "专线"
	subs[0].UpgradeGroup, subs[0].DowngradeGroup = "pro", "专线"
	subs[1].PrevUserGroup = "pro"
	codes[0].GroupName, codes[1].GroupName = "pro", "pro"
	codes[1].Benefits[0].GroupName, codes[1].Benefits[1].GroupName = "pro", "专线"
	codes[2].Benefits[1].GroupName = "pro"
	grants[0].GroupName, grants[1].GroupName = "pro", "专线"
	checkStored()
}

func TestGroupRenameAccountsRejectsExistingTargetsExceptForRepair(t *testing.T) {
	for _, tc := range []struct {
		name   string
		target any
	}{
		{"account", &User{Username: "existing", AffCode: "existing", Group: "pro"}},
		{"plan", &SubscriptionPlan{DowngradeGroup: "pro"}},
		{"active subscription", &UserSubscription{UserId: 3, Status: "active", EndTime: common.GetTimestamp() + 3600, PrevUserGroup: "pro"}},
		{"activity", &ActivityCode{Code: "active", GroupName: "pro"}},
		{"benefit", &ActivityCode{Code: "nested", Type: ActivityCodeTypeBenefit, GroupName: "other", Benefits: ActivityBenefits{{GroupName: "other"}, {GroupName: "pro"}}}},
		{"valid grant", &ActivityGrant{UserId: 3, GroupName: "pro", Status: ActivityGrantStatusActive}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := groupAccountTestDB(t)
			user := User{Username: "source", AffCode: "source", Group: "vip"}
			require.NoError(t, db.Create(&user).Error)
			require.NoError(t, db.Create(tc.target).Error)
			req := GroupRenameRequest{Renames: []GroupRename{{OldGroup: "vip", NewGroup: "pro"}}}
			for _, apply := range []bool{false, true} {
				m, err := newGroupMigration(req)
				require.NoError(t, err)
				m.apply = apply
				require.Error(t, db.Transaction(m.migrateAccounts))
				require.NoError(t, db.First(&user, user.Id).Error)
				assert.Equal(t, "vip", user.Group)
			}
			req.Repair = true
			repair, err := newGroupMigration(req)
			require.NoError(t, err)
			repair.apply = true
			require.NoError(t, db.Transaction(repair.migrateAccounts))
			require.NoError(t, db.First(&user, user.Id).Error)
			assert.Equal(t, "pro", user.Group)
			assert.Equal(t, []int{user.Id}, repair.accountIDs)
		})
	}
}

func TestGroupRenameAccountsRepairRefusesToMergeEntitlements(t *testing.T) {
	for _, tc := range []struct {
		name string
		rows any
	}{
		{"plan downgrade", &SubscriptionPlan{UpgradeGroup: "vip", DowngradeGroup: "pro"}},
		{"revert after subscription", &UserSubscription{Status: "active", EndTime: common.GetTimestamp() + 3600, UpgradeGroup: "pro", PrevUserGroup: "vip"}},
		{"benefits", &ActivityCode{Type: ActivityCodeTypeBenefit, GroupName: "vip", Benefits: ActivityBenefits{
			{Key: "one", GroupName: "vip", Scope: ActivityBenefitScopeGroup},
			{Key: "two", GroupName: "pro", Scope: ActivityBenefitScopeGroup},
		}}},
		{"user grants", &[]ActivityGrant{
			{UserId: 42, Status: ActivityGrantStatusActive, GroupName: "vip", RpmLimit: 1},
			{UserId: 42, Status: ActivityGrantStatusActive, GroupName: "pro", RpmLimit: 100},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := groupAccountTestDB(t)
			require.NoError(t, db.Create(tc.rows).Error)
			m, err := newGroupMigration(GroupRenameRequest{Repair: true, Renames: []GroupRename{{OldGroup: "vip", NewGroup: "pro"}}})
			require.NoError(t, err)
			require.Error(t, db.Transaction(m.migrateAccounts))
		})
	}
}
