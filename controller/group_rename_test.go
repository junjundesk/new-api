package controller

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestGroupRenamePreviewsBeforeMigratingAndAuditsOnlyConfirmedChanges(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	oldDB, oldLog, oldOptions := model.DB, model.LOG_DB, common.OptionMap
	oldRedis, oldMemory, oldType := common.RedisEnabled, common.MemoryCacheEnabled, common.MainDatabaseType()
	oldRatio := ratio_setting.GroupRatio2JSONString()
	t.Cleanup(func() {
		model.DB, model.LOG_DB, common.OptionMap = oldDB, oldLog, oldOptions
		common.RedisEnabled, common.MemoryCacheEnabled = oldRedis, oldMemory
		common.SetMainDatabaseType(oldType)
		model.InitDatabaseColumnNames()
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(oldRatio))
	})
	model.DB, model.LOG_DB, common.OptionMap = db, db, make(map[string]string)
	common.RedisEnabled, common.MemoryCacheEnabled = false, false
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	model.InitDatabaseColumnNames()
	require.NoError(t, db.AutoMigrate(&model.Option{}, &model.User{}, &model.Log{}, &model.Channel{}, &model.Ability{},
		&model.Token{}, &model.UserChannelChain{}, &model.SubscriptionPlan{}, &model.UserSubscription{}, &model.ActivityCode{}, &model.ActivityGrant{}))
	require.NoError(t, model.UpdateOption("GroupRatio", `{"legacy":1}`))
	require.NoError(t, db.Create(&model.User{Id: 17, Username: "owner", Role: common.RoleRootUser}).Error)
	require.NoError(t, db.Create(&model.Token{UserId: 19, Group: "legacy", Key: "example-never-return-this-key"}).Error)
	require.NoError(t, db.Create(&model.Channel{Key: "example-upstream", Models: "model", Group: "legacy"}).Error)
	type response struct {
		Success bool                    `json:"success"`
		Message string                  `json:"message"`
		Data    model.GroupRenameImpact `json:"data"`
	}
	post := func(path string, handler gin.HandlerFunc, body any) response {
		t.Helper()
		data, err := common.Marshal(body)
		require.NoError(t, err)
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequest(http.MethodPost, path, bytes.NewReader(data))
		ctx.Request.Header.Set("Content-Type", "application/json")
		ctx.Set("id", 17)
		ctx.Set("role", common.RoleRootUser)
		handler(ctx)
		require.Equal(t, http.StatusOK, recorder.Code)
		assert.NotContains(t, recorder.Body.String(), "example-")
		var result response
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &result))
		return result
	}
	pair := model.GroupRename{OldGroup: "legacy", NewGroup: "modern"}
	legacy := post("/api/channel/rename_group", RenameChannelGroup, pair)
	require.False(t, legacy.Success, "an old client must not move only the channels of a priced group")
	const path = "/api/option/group_rename"
	req := model.GroupRenameRequest{Renames: []model.GroupRename{pair}}
	preview := post(path, RenameGroups, req)
	require.True(t, preview.Success, preview.Message)
	require.NotEmpty(t, preview.Data.PreviewID)
	assert.Equal(t, 1, preview.Data.Channels)
	assert.Equal(t, 1, preview.Data.Tokens)
	var count int64
	require.NoError(t, db.Model(&model.Log{}).Count(&count).Error)
	assert.Zero(t, count)
	req.PreviewID = preview.Data.PreviewID
	result := post(path, RenameGroups, req)
	require.True(t, result.Success, result.Message)
	var log model.Log
	require.NoError(t, db.First(&log).Error)
	assert.Equal(t, 17, log.UserId)
	assert.Contains(t, log.Other, "option.group_rename")
	assert.Contains(t, log.Other, "modern")
	assert.NotContains(t, log.Other, "example-")
	assert.NotContains(t, log.Other, preview.Data.PreviewID)
	assert.False(t, post(path, RenameGroups, req).Success)
	require.NoError(t, db.Model(&model.Log{}).Count(&count).Error)
	assert.EqualValues(t, 1, count)
}
