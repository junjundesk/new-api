package model

import (
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func groupBindingTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&Channel{}, &Ability{}, &UserChannelChain{}, &Token{}))
	return db
}

func TestGroupRenameBindingsPreviewAndApply(t *testing.T) {
	db := groupBindingTestDB(t)
	req := GroupRenameRequest{Renames: []GroupRename{
		{OldGroup: "专线%_!", NewGroup: "新专线"},
		{OldGroup: "A&B", NewGroup: "Plus"},
	}}
	channels := []Channel{
		{Group: "专线%_!, default,A&B,专线%_!", Models: "alpha,beta", Status: common.ChannelStatusEnabled, Key: "channel-a", Weight: common.GetPointer(uint(17)), Priority: common.GetPointer(int64(3)), Tag: common.GetPointer("A&B")},
		{Group: "A&B", Models: "alpha", Status: common.ChannelStatusManuallyDisabled, Key: "channel-b"},
		{Group: "专线ab!,A&B2", Models: "Plus", Key: "channel-c"},
	}
	require.NoError(t, db.Create(&channels).Error)
	for i := range channels {
		require.NoError(t, channels[i].AddAbilities(db))
	}
	chains := []UserChannelChain{
		{UserId: 11, ChainId: "legacy", Name: "A&B", Groups: `["default","专线%_!"]`},
		{UserId: 12, ChainId: "models", Name: "models", Type: UserChannelChainTypeModels},
	}
	require.NoError(t, chains[1].SetItems([]UserChannelChainItem{
		{Group: "A&B", Models: []string{"A&B", "Plus"}},
		{Group: "default", Models: []string{"alpha"}},
	}))
	require.NoError(t, db.Create(&chains).Error)
	tokens := []Token{
		{UserId: 11, Key: "direct", Name: "A&B", Group: "专线%_!", ModelLimitsEnabled: true, ModelLimits: "A&B", UsedQuota: 42, RemainQuota: 100, ExpiredTime: 2000000000},
		{UserId: 12, Key: "auto", Group: "auto", AutoGroups: `["A\u0026B","default","专线%_!"]`, CrossGroupRetry: true},
		{UserId: 11, Key: "by-chain", Group: "chain:legacy"},
		{UserId: 12, Key: "by-model", Group: "chain:models", FallbackModels: `[{"source_model":"A&B","group":"专线%_!","model":""}]`},
		{UserId: 13, Key: "fallback", Group: "default", FallbackEnabled: true, FallbackModels: `[{"group":"A&B","model":"专线%_!"}]`},
		{UserId: 13, Key: "draft", Group: "default", FallbackModels: `[{"group":"A&B","model":""}]`},
		{UserId: 14, Key: "other", Group: "A&B2", FallbackModels: `[{"group":"default","model":"Plus"}]`},
		{UserId: 15, Key: "external", Group: "A&B", ExternalChannelId: channels[0].Id},
		{UserId: 16, Key: "wrong-owner", Group: "chain:legacy"},
		{UserId: 17, Key: "deleted", Group: "A&B"},
	}
	require.NoError(t, db.Create(&tokens).Error)
	require.NoError(t, db.Delete(&tokens[9]).Error)
	var before []Token
	require.NoError(t, db.Unscoped().Order("id").Find(&before).Error)

	preview, err := newGroupMigration(req)
	require.NoError(t, err)
	require.NoError(t, db.Transaction(preview.migrateBindings))
	assert.Equal(t, 2, preview.counts.Channels)
	assert.Equal(t, 2, preview.counts.Chains)
	assert.Equal(t, 6, preview.counts.Tokens)
	assert.Equal(t, map[int]struct{}{11: {}, 12: {}, 13: {}}, preview.users)
	var after []Token
	require.NoError(t, db.Unscoped().Order("id").Find(&after).Error)
	assert.Equal(t, before, after)
	var savedChains []UserChannelChain
	require.NoError(t, db.Order("id").Find(&savedChains).Error)
	assert.Equal(t, chains, savedChains)
	var saved Channel
	require.NoError(t, db.First(&saved, channels[0].Id).Error)
	assert.Equal(t, channels[0].Group, saved.Group)

	m, err := newGroupMigration(req)
	require.NoError(t, err)
	m.apply = true
	require.NoError(t, db.Transaction(m.migrateBindings))
	assert.Equal(t, preview.counts, m.counts)
	assert.Equal(t, preview.users, m.users)
	var savedChannels []Channel
	require.NoError(t, db.Order("id").Find(&savedChannels).Error)
	require.Len(t, savedChannels, 3)
	assert.Equal(t, "新专线,default,Plus", savedChannels[0].Group)
	assert.Equal(t, "Plus", savedChannels[1].Group)
	assert.Equal(t, channels[2].Group, savedChannels[2].Group)
	var abilities []Ability
	require.NoError(t, db.Where("channel_id = ?", channels[0].Id).Find(&abilities).Error)
	var routes []string
	for _, a := range abilities {
		routes = append(routes, a.Group+":"+a.Model)
		assert.True(t, a.Enabled)
		assert.Equal(t, uint(17), a.Weight)
		assert.Equal(t, channels[0].Priority, a.Priority)
		assert.Equal(t, channels[0].Tag, a.Tag)
	}
	assert.ElementsMatch(t, []string{"新专线:alpha", "新专线:beta", "default:alpha", "default:beta", "Plus:alpha", "Plus:beta"}, routes)
	var disabled Ability
	require.NoError(t, db.Where("channel_id = ?", channels[1].Id).First(&disabled).Error)
	assert.Equal(t, "Plus", disabled.Group)
	assert.False(t, disabled.Enabled)

	require.NoError(t, db.Order("id").Find(&savedChains).Error)
	require.Len(t, savedChains, 2)
	assert.JSONEq(t, `["default","新专线"]`, savedChains[0].Groups)
	assert.Equal(t, "A&B", savedChains[0].Name)
	assert.JSONEq(t, `["Plus","default"]`, savedChains[1].Groups)
	assert.JSONEq(t, `[{"group":"Plus","models":["A&B","Plus"]},{"group":"default","models":["alpha"]}]`, savedChains[1].Items)
	require.NoError(t, db.Unscoped().Order("id").Find(&after).Error)
	require.Len(t, after, len(before))
	before[0].Group = "新专线"
	assert.JSONEq(t, `["Plus","default","新专线"]`, after[1].AutoGroups)
	before[1].AutoGroups = after[1].AutoGroups
	for i, expected := range map[int]string{
		3: `[{"source_model":"A&B","group":"新专线","model":""}]`,
		4: `[{"group":"Plus","model":"专线%_!"}]`,
		5: `[{"group":"Plus","model":""}]`,
	} {
		assert.JSONEq(t, expected, after[i].FallbackModels)
		before[i].FallbackModels = after[i].FallbackModels
	}
	// Compare all other columns, including quotas, status and unchanged bindings.
	assert.Equal(t, before, after)
}

func TestGroupRenameBindingsDoesNotSkipKeysAsUpdatedRowsLeaveTheQuery(t *testing.T) {
	db := groupBindingTestDB(t)
	// Group-only keys disappear from the source predicate after each update.
	// The last page must still be migrated.
	tokens := make([]Token, 501)
	for i := range tokens {
		tokens[i] = Token{UserId: 4, Group: "old", Key: "sample-" + strconv.Itoa(i)}
	}
	require.NoError(t, db.CreateInBatches(&tokens, 25).Error)
	m, err := newGroupMigration(GroupRenameRequest{Renames: []GroupRename{{OldGroup: "old", NewGroup: "new"}}})
	require.NoError(t, err)
	m.apply = true
	require.NoError(t, db.Transaction(m.migrateBindings))
	var keys []string
	require.NoError(t, db.Model(&Token{}).Where(commonGroupCol+" = ?", "new").Pluck("key", &keys).Error)
	assert.Len(t, keys, len(tokens))
	assert.Equal(t, len(tokens), m.counts.Tokens)
	assert.Len(t, m.users, 1)
}

func TestGroupRenameBindingsRejectOrphanTarget(t *testing.T) {
	for _, tc := range []struct {
		name string
		row  any
	}{
		{"channel", &Channel{Group: "new", Models: "model-x"}},
		{"chain", &UserChannelChain{ChainId: "existing", Groups: `["new"]`}},
		{"direct", &Token{Group: "new"}},
		{"auto", &Token{Group: "auto", AutoGroups: `["new"]`}},
		{"fallback draft", &Token{Group: "default", FallbackModels: `[{"group":"new","model":""}]`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := groupBindingTestDB(t)
			require.NoError(t, db.Create(tc.row).Error)
			m, err := newGroupMigration(GroupRenameRequest{Renames: []GroupRename{{OldGroup: "old", NewGroup: "new"}}})
			require.NoError(t, err)
			require.Error(t, db.Transaction(m.migrateBindings))
		})
	}
}

func TestGroupRenameBindingsRepairKeepsFirstGroupAndPreservesOrder(t *testing.T) {
	db := groupBindingTestDB(t)
	channel := Channel{Group: "old,default,new", Models: "model-x"}
	require.NoError(t, db.Create(&channel).Error)
	token := Token{UserId: 12, Group: "auto", AutoGroups: `["new","default","old"]`, Key: "chain-auto"}
	require.NoError(t, db.Create(&token).Error)
	req := GroupRenameRequest{Repair: true, Renames: []GroupRename{{OldGroup: "old", NewGroup: "new"}}}
	m, err := newGroupMigration(req)
	require.NoError(t, err)
	m.apply = true
	require.NoError(t, db.Transaction(m.migrateBindings))
	require.NoError(t, db.First(&channel, channel.Id).Error)
	assert.Equal(t, "new,default", channel.Group)
	require.NoError(t, db.First(&token, token.Id).Error)
	assert.JSONEq(t, `["new","default"]`, token.AutoGroups)
	second, err := newGroupMigration(req)
	require.NoError(t, err)
	require.NoError(t, db.Transaction(second.migrateBindings))
	assert.Zero(t, second.counts.Tokens)
	assert.Zero(t, second.counts.Channels)
}

func TestGroupRenameBindingsRejectAmbiguousOrInvalidRowsAtomically(t *testing.T) {
	for _, tc := range []struct {
		name string
		row  any
	}{
		{"channel too long", &Channel{Group: strings.Repeat("中", 61) + ",a", Models: "x"}},
		{"groups chain collision", &UserChannelChain{ChainId: "chain1", Groups: `["a","new"]`}},
		{"model chain collision", &UserChannelChain{ChainId: "chain2", Type: UserChannelChainTypeModels, Groups: `["a","new"]`, Items: `[{"group":"a","models":["x"]},{"group":"new","models":["y"]}]`}},
		{"malformed auto", &Token{Key: "secret-test-value", Group: "auto", AutoGroups: `["a","broken-json"`}},
		{"duplicate active fallback", &Token{Group: "default", FallbackEnabled: true, FallbackModels: `[{"group":"a","model":"x"},{"group":"new","model":"x"}]`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := groupBindingTestDB(t)
			channel := Channel{Group: "a", Models: "alpha"}
			require.NoError(t, db.Create(&channel).Error)
			require.NoError(t, channel.AddAbilities(db))
			require.NoError(t, db.Create(tc.row).Error)
			for _, apply := range []bool{false, true} {
				m, err := newGroupMigration(GroupRenameRequest{Repair: true, Renames: []GroupRename{{OldGroup: "a", NewGroup: "new"}}})
				require.NoError(t, err)
				m.apply = apply
				err = db.Transaction(m.migrateBindings)
				require.Error(t, err)
				assert.NotContains(t, err.Error(), "secret-test-value")
				assert.NotContains(t, err.Error(), "broken-json")
				require.NoError(t, db.First(&channel, channel.Id).Error)
				assert.Equal(t, "a", channel.Group)
				var ability Ability
				require.NoError(t, db.Where("channel_id = ?", channel.Id).First(&ability).Error)
				assert.Equal(t, "a", ability.Group)
			}
		})
	}
}
