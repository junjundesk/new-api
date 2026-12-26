package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGroupRenameKeepsOriginalKeysOnSameChannel(t *testing.T) {
	require.NoError(t, i18n.Init())
	db := setupDistributeChainTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Option{}, &model.User{}, &model.Token{}, &model.UserChannelChain{},
		&model.ActivityGrant{}, &model.ActivityCode{}, &model.SubscriptionPlan{}, &model.UserSubscription{}))
	oldOptions, oldRedis := common.OptionMap, common.RedisEnabled
	oldRatios, oldUsable := ratio_setting.GroupRatio2JSONString(), setting.UserUsableGroups2JSONString()
	t.Cleanup(func() {
		common.OptionMap, common.RedisEnabled = oldOptions, oldRedis
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(oldRatios))
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(oldUsable))
	})
	common.OptionMap, common.RedisEnabled = make(map[string]string), false
	require.NoError(t, model.UpdateOptionsBulk(map[string]string{
		"GroupRatio":       `{"default":1,"专线":2}`,
		"UserUsableGroups": `{"auto":"Auto","专线":"专线"}`,
	}))
	createDistributeChainChannel(t, db, 4808, "专线", "model-x")
	model.InitChannelCache()
	direct := createTokenAuthGroupToken(t, common.RoleCommonUser)
	require.NoError(t, db.Model(direct).Update("group", "专线").Error)
	chain := model.UserChannelChain{UserId: direct.UserId, ChainId: "test-chain", Type: model.UserChannelChainTypeModels}
	require.NoError(t, chain.SetItems([]model.UserChannelChainItem{{Group: "专线", Models: []string{"model-x"}}}))
	require.NoError(t, db.Create(&chain).Error)
	auto, chained := *direct, *direct
	auto.Id, auto.Key, auto.Group, auto.AutoGroups = 0, "autorenamekey", "auto", `["专线"]`
	chained.Id, chained.Key, chained.Group = 0, "chainrenamekey", "chain:"+chain.ChainId
	require.NoError(t, db.Create(&auto).Error)
	require.NoError(t, db.Create(&chained).Error)

	router := gin.New()
	router.POST("/v1/chat/completions", TokenAuth(), ActivityGrantRateLimit(), Distribute(), func(c *gin.Context) {
		channelID, _ := common.GetContextKey(c, constant.ContextKeyChannelId)
		c.JSON(http.StatusOK, gin.H{"channel": channelID})
	})
	checkKeys := func() {
		t.Helper()
		for _, token := range []*model.Token{direct, &auto, &chained} {
			req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"model-x","messages":[{"role":"user","content":"hi"}]}`))
			req.Header.Set("Authorization", "Bearer sk-"+token.Key)
			req.Header.Set("Content-Type", "application/json")
			res := httptest.NewRecorder()
			router.ServeHTTP(res, req)
			require.Equal(t, http.StatusOK, res.Code, "token %d: %s", token.Id, res.Body.String())
			assert.JSONEq(t, `{"channel":4808}`, res.Body.String())
		}
	}
	checkKeys()
	req := model.GroupRenameRequest{Renames: []model.GroupRename{{OldGroup: "专线", NewGroup: "高速专线"}}}
	preview, err := model.RenameGroups(req)
	require.NoError(t, err)
	require.NotEmpty(t, preview.PreviewID)
	assert.Equal(t, 3, preview.Tokens)
	assert.Equal(t, 1, preview.Users)
	assert.Equal(t, 1, preview.Channels)
	assert.Equal(t, 1, preview.Chains)
	checkKeys()

	req.PreviewID = preview.PreviewID
	_, err = model.RenameGroups(req)
	require.NoError(t, err)
	assert.False(t, ratio_setting.ContainsGroupRatio("专线"))
	assert.True(t, ratio_setting.ContainsGroupRatio("高速专线"))
	checkKeys()

	// Reproduce the old dashboard: pricing and channels have moved, but
	// the personal key still points at the retired name.
	require.NoError(t, db.Model(direct).Update("group", "专线").Error)
	denied, _ := callTokenAuth(t, direct)
	require.Equal(t, http.StatusForbidden, denied.Code)
	req.Repair, req.PreviewID = true, ""
	preview, err = model.RenameGroups(req)
	require.NoError(t, err)
	assert.Equal(t, 1, preview.Tokens)
	assert.Zero(t, preview.Channels)
	req.PreviewID = preview.PreviewID
	_, err = model.RenameGroups(req)
	require.NoError(t, err)
	checkKeys()
}
