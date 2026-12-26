package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupGroupRename(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&Option{}, &Channel{}, &Ability{}, &User{}, &Token{}, &UserChannelChain{},
		&SubscriptionPlan{}, &UserSubscription{}, &ActivityCode{}, &ActivityGrant{}, &Log{}))
	oldDB, oldOptions, oldMemory := DB, common.OptionMap, common.MemoryCacheEnabled
	before := currentGroupOptions()
	DB, common.OptionMap, common.MemoryCacheEnabled = db, make(map[string]string), false
	t.Cleanup(func() {
		for key, value := range before {
			require.NoError(t, updateOptionMap(key, value))
		}
		DB, common.OptionMap, common.MemoryCacheEnabled = oldDB, oldOptions, oldMemory
	})
	require.NoError(t, UpdateOptionsBulk(map[string]string{
		"GroupRatio":       `{"default":1,"gold":0,"silver":2}`,
		"UserUsableGroups": `{"gold":"gold","silver":"S"}`,
		"TopupGroupRatio":  `{"gold":0}`,
		"GroupGroupRatio":  `{"gold":{"silver":0.3},"default":{"gold":0.5}}`,
		"group_ratio_setting.group_special_usable_group": `{"gold":{"+:silver":"gold"},"other":{"-:gold":"","silver":"S"}}`,
		"group_ratio_setting.group_model_descriptions":   `{"gold":{"gold":"gold"}}`,
		"AutoGroups":                 `["silver","gold","default"]`,
		"ModelRequestRateLimitGroup": `{"gold":[10,5]}`,
	}))
	return db
}

func TestGroupRenameAppliesEditsAndReferencesTogether(t *testing.T) {
	db := setupGroupRename(t)
	require.NoError(t, db.Create(&Log{Group: "gold", Quota: 73}).Error)
	req := GroupRenameRequest{
		Renames:  []GroupRename{{"gold", "金"}, {"silver", "银"}},
		Baseline: map[string]string{"GroupRatio": `{ "gold":0, "default":1, "silver":2 }`, "UserUsableGroups": `{"gold":"gold","silver":"S"}`},
		Options:  map[string]string{"GroupRatio": `{"default":1,"金":0,"银":1.5}`, "UserUsableGroups": `{"金":"Gold","银":"S"}`},
	}
	preview, err := RenameGroups(req)
	require.NoError(t, err)
	require.NotEmpty(t, preview.PreviewID)
	assert.True(t, ratio_setting.ContainsGroupRatio("gold"))
	assert.False(t, ratio_setting.ContainsGroupRatio("金"))
	req.PreviewID = preview.PreviewID
	result, err := RenameGroups(req)
	require.NoError(t, err)
	assert.False(t, result.CacheWarning)
	assert.Equal(t, 0.0, ratio_setting.GetGroupRatio("金"))
	assert.Equal(t, 1.5, ratio_setting.GetGroupRatio("银"))
	assert.NotContains(t, ratio_setting.GetGroupRatioCopy(), "gold")
	assert.Equal(t, "Gold", setting.GetUsableGroupDescription("金"))
	assert.True(t, common.IsNonStreamingForbidden("金"))
	assert.Equal(t, []string{"银", "金", "default"}, setting.GetAutoGroups())
	assert.JSONEq(t, `{"金":{"银":0.3},"default":{"金":0.5}}`, ratio_setting.GroupGroupRatio2JSONString())
	assert.JSONEq(t, `{"金":{"+:银":"gold"},"other":{"-:金":"","银":"S"}}`, ratio_setting.GetGroupRatioSetting().GroupSpecialUsableGroup.MarshalJSONString())
	assert.JSONEq(t, `{"金":[10,5]}`, setting.ModelRequestRateLimitGroup2JSONString())
	assert.Equal(t, map[string]string{"gold": "gold"}, ratio_setting.GetGroupModelDescriptions("金"))
	var options []Option
	require.NoError(t, db.Find(&options).Error)
	for _, option := range options {
		assert.JSONEq(t, currentGroupOptions()[option.Key], option.Value, option.Key)
		assert.JSONEq(t, option.Value, common.OptionMap[option.Key], option.Key)
	}
	var log Log
	require.NoError(t, db.First(&log).Error)
	assert.Equal(t, "gold", log.Group)
	assert.Equal(t, 73, log.Quota)
}

func TestGroupRenameRejectsConflictsAndInvalidEdits(t *testing.T) {
	setupGroupRename(t)
	for _, tc := range []struct {
		name string
		req  GroupRenameRequest
	}{
		{"reserved source", GroupRenameRequest{Renames: []GroupRename{{"default", "new"}}}},
		{"reserved target", GroupRenameRequest{Renames: []GroupRename{{"gold", "chain:1"}}}},
		{"auto", GroupRenameRequest{Renames: []GroupRename{{"gold", "auto"}}}},
		{"ambiguous channel", GroupRenameRequest{Renames: []GroupRename{{"gold", "x,y"}}}},
		{"merge", GroupRenameRequest{Renames: []GroupRename{{"gold", "silver"}}}},
		{"swap", GroupRenameRequest{Renames: []GroupRename{{"gold", "silver"}, {"silver", "gold"}}}},
		{"collision", GroupRenameRequest{Renames: []GroupRename{{"gold", "new"}, {"silver", "new"}}}},
		{"live repair source", GroupRenameRequest{Repair: true, Renames: []GroupRename{{"gold", "silver"}}}},
		{"missing repair target", GroupRenameRequest{Repair: true, Renames: []GroupRename{{"old", "missing"}}}},
		{"unsupported option", GroupRenameRequest{Renames: []GroupRename{{"gold", "new"}}, Options: map[string]string{"PasswordLoginEnabled": "false"}, Baseline: map[string]string{"PasswordLoginEnabled": "true"}}},
		{"stale edit", GroupRenameRequest{Renames: []GroupRename{{"gold", "new"}}, Options: map[string]string{"GroupRatio": `{"new":2}`}, Baseline: map[string]string{"GroupRatio": `{"gold":2}`}}},
		{"negative price", GroupRenameRequest{Renames: []GroupRename{{"gold", "new"}}, Options: map[string]string{"GroupRatio": `{"new":-1}`}, Baseline: map[string]string{"GroupRatio": common.OptionMap["GroupRatio"]}}},
		{"null price", GroupRenameRequest{Renames: []GroupRename{{"gold", "new"}}, Options: map[string]string{"GroupRatio": `{"new":null}`}, Baseline: map[string]string{"GroupRatio": common.OptionMap["GroupRatio"]}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := RenameGroups(tc.req)
			require.Error(t, err)
		})
	}
}

func TestGroupRenameRollsBackStalePreviewAndDatabaseFailure(t *testing.T) {
	db := setupGroupRename(t)
	channel := Channel{Name: "test", Key: "test", Models: "model", Group: "gold", Status: common.ChannelStatusEnabled}
	require.NoError(t, db.Create(&channel).Error)
	require.NoError(t, channel.AddAbilities(db))
	req := GroupRenameRequest{Renames: []GroupRename{{"gold", "pro"}}}
	preview, err := RenameGroups(req)
	require.NoError(t, err)
	require.NoError(t, db.Create(&Token{UserId: 9, Key: "unchanged", Group: "gold"}).Error)
	req.PreviewID = preview.PreviewID
	_, err = RenameGroups(req)
	require.Error(t, err, "a new binding must require confirmation of the changed impact")
	req.PreviewID = ""
	preview, err = RenameGroups(req)
	require.NoError(t, err)
	require.Equal(t, 1, preview.Tokens)
	require.NoError(t, db.Exec(`CREATE TRIGGER reject_group_options BEFORE UPDATE ON options BEGIN SELECT RAISE(ABORT, 'option write failed'); END`).Error)
	req.PreviewID = preview.PreviewID
	_, err = RenameGroups(req)
	require.Error(t, err)
	var token Token
	var ability Ability
	require.NoError(t, db.First(&token).Error)
	require.NoError(t, db.First(&ability).Error)
	require.NoError(t, db.First(&channel).Error)
	assert.Equal(t, "gold", channel.Group)
	assert.Equal(t, "gold", ability.Group)
	assert.Equal(t, "gold", token.Group)
	assert.True(t, ratio_setting.ContainsGroupRatio("gold"))
	assert.False(t, ratio_setting.ContainsGroupRatio("pro"))
	var option Option
	require.NoError(t, db.First(&option, Option{Key: "GroupRatio"}).Error)
	assert.JSONEq(t, `{"default":1,"gold":0,"silver":2}`, option.Value)
}

func TestGroupRenameRepairsRetiredNameWithoutRepricingTarget(t *testing.T) {
	db := setupGroupRename(t)
	require.NoError(t, db.Create(&Token{Key: "existing", UserId: 42, Group: "retired", RemainQuota: 31, UsedQuota: 13}).Error)
	require.NoError(t, UpdateOption("AutoGroups", `["retired","silver","gold"]`))
	req := GroupRenameRequest{Renames: []GroupRename{{"retired", "silver"}}, Repair: true}
	preview, err := RenameGroups(req)
	require.NoError(t, err)
	assert.Equal(t, 1, preview.Tokens)
	req.PreviewID = preview.PreviewID
	_, err = RenameGroups(req)
	require.NoError(t, err)
	var token Token
	require.NoError(t, db.First(&token).Error)
	assert.Equal(t, "silver", token.Group)
	assert.Equal(t, "existing", token.Key)
	assert.Equal(t, 31, token.RemainQuota)
	assert.Equal(t, 13, token.UsedQuota)
	assert.Equal(t, 2.0, ratio_setting.GetGroupRatio("silver"))
	assert.Equal(t, []string{"silver", "gold"}, setting.GetAutoGroups())
}

func TestGroupRenameRefreshesOnlyCommittedBindings(t *testing.T) {
	db := setupGroupRename(t)
	useUserCacheMiniRedis(t)
	user := User{Username: "member", Group: "gold", AuthVersion: 3, Quota: 100}
	require.NoError(t, db.Create(&user).Error)
	require.NoError(t, populateUserCache(user))
	token := Token{Key: "personal", Group: "gold", UserId: user.Id}
	require.NoError(t, db.Create(&token).Error)
	require.NoError(t, cacheSetToken(token))
	require.NoError(t, db.Create(&ActivityGrant{UserId: user.Id, Status: ActivityGrantStatusActive, GroupName: "gold"}).Error)
	grants, err := GetActiveActivityGrants(user.Id)
	require.NoError(t, err)
	require.Len(t, grants, 1)
	require.Equal(t, "gold", grants[0].GroupName)
	req := GroupRenameRequest{Renames: []GroupRename{{"gold", "pro"}}}
	preview, err := RenameGroups(req)
	require.NoError(t, err)
	assert.Equal(t, 1, preview.Users)
	req.PreviewID = "expired-preview"
	_, err = RenameGroups(req)
	require.Error(t, err)
	cachedToken, err := cacheGetTokenByKey(token.Key)
	require.NoError(t, err)
	assert.Equal(t, "gold", cachedToken.Group)
	cachedUser, err := cacheGetUserBase(user.Id)
	require.NoError(t, err)
	assert.Equal(t, "gold", cachedUser.Group)
	// An independent quota change must not be overwritten by group refresh.
	require.NoError(t, cacheIncrUserQuota(user.Id, 13))
	req.PreviewID = preview.PreviewID
	result, err := RenameGroups(req)
	require.NoError(t, err)
	assert.False(t, result.CacheWarning)
	_, err = cacheGetTokenByKey(token.Key)
	assert.Error(t, err, "old cached token must be evicted")
	cachedUser, err = cacheGetUserBase(user.Id)
	require.NoError(t, err)
	assert.Equal(t, "pro", cachedUser.Group)
	assert.Equal(t, user.AuthVersion, cachedUser.AuthVersion)
	assert.Equal(t, 113, cachedUser.Quota)
	grants, err = GetActiveActivityGrants(user.Id)
	require.NoError(t, err)
	require.Len(t, grants, 1)
	assert.Equal(t, "pro", grants[0].GroupName)
}

func TestGroupRenameInvalidatesCachedSubscriptionTransition(t *testing.T) {
	db := setupGroupRename(t)
	plan := SubscriptionPlan{Id: 68018, Title: "Plan", UpgradeGroup: "gold"}
	require.NoError(t, db.Create(&plan).Error)
	t.Cleanup(func() { InvalidateSubscriptionPlanCache(plan.Id) })
	before, err := GetSubscriptionPlanById(plan.Id)
	require.NoError(t, err)
	require.Equal(t, "gold", before.UpgradeGroup)
	req := GroupRenameRequest{Renames: []GroupRename{{"gold", "pro"}}}
	preview, err := RenameGroups(req)
	require.NoError(t, err)
	req.PreviewID = preview.PreviewID
	_, err = RenameGroups(req)
	require.NoError(t, err)
	after, err := GetSubscriptionPlanById(plan.Id)
	require.NoError(t, err)
	assert.Equal(t, "pro", after.UpgradeGroup)
}

func TestGroupRenameKeepsPersistedRatioAliasesConsistentAfterReload(t *testing.T) {
	db := setupGroupRename(t)
	// Both names are exported by the settings registry and may be persisted
	// by API clients. A later reload must not restore an old group from either.
	aliases := map[string]string{
		"group_ratio_setting.group_ratio":       "GroupRatio",
		"group_ratio_setting.group_group_ratio": "GroupGroupRatio",
	}
	for alias, key := range aliases {
		require.NoError(t, db.Create(&Option{Key: alias, Value: common.OptionMap[key]}).Error)
	}
	req := GroupRenameRequest{Renames: []GroupRename{{"gold", "pro"}}}
	preview, err := RenameGroups(req)
	require.NoError(t, err)
	req.PreviewID = preview.PreviewID
	_, err = RenameGroups(req)
	require.NoError(t, err)
	loadOptionsFromDatabase()
	for alias, key := range aliases {
		assert.JSONEq(t, common.OptionMap[key], common.OptionMap[alias])
	}
	assert.False(t, ratio_setting.ContainsGroupRatio("gold"))
	assert.True(t, ratio_setting.ContainsGroupRatio("pro"))
	ratio, found := ratio_setting.GetGroupGroupRatio("default", "pro")
	require.True(t, found)
	assert.Equal(t, 0.5, ratio)
}

func TestGroupRenameRejectsConflictingPermissionRepairAndMissingSource(t *testing.T) {
	setupGroupRename(t)
	req := GroupRenameRequest{Renames: []GroupRename{{"retired", "silver"}}, Repair: true}
	_, err := RenameGroups(req)
	require.Error(t, err, "a misspelled old group must not report a successful repair")
	require.NoError(t, UpdateOption(groupPermissionsKey, `{"other":{"-:retired":"","+:silver":"member"}}`))
	_, err = RenameGroups(req)
	require.Error(t, err, "never merge an allow with a deny")
}
