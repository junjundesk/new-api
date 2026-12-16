package controller

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"gorm.io/gorm"
)

// setupProcessChannelErrorDB 提供 processChannelError 依赖的最小环境：日志表
// （含 admin_only 列）、用户表、渠道表（管理员读日志时按渠道补齐名称与分组）
// 与错误日志总开关。ErrorLogEnabled 是包级变量，测试结束后恢复，避免影响其它用例。
func setupProcessChannelErrorDB(t *testing.T) *gorm.DB {
	t.Helper()
	previousDB := model.DB
	previousLogDB := model.LOG_DB
	previousEnabled := constant.ErrorLogEnabled
	previousRedisEnabled := common.RedisEnabled
	previousMainDBType := common.MainDatabaseType()
	previousLogDBType := common.LogDatabaseType()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	model.InitDatabaseColumnNames()
	require.NoError(t, db.AutoMigrate(&model.Log{}, &model.User{}, &model.Channel{}))
	model.DB = db
	model.LOG_DB = db
	constant.ErrorLogEnabled = true
	common.RedisEnabled = false

	t.Cleanup(func() {
		model.DB = previousDB
		model.LOG_DB = previousLogDB
		constant.ErrorLogEnabled = previousEnabled
		common.RedisEnabled = previousRedisEnabled
		common.SetDatabaseTypes(previousMainDBType, previousLogDBType)
		model.InitDatabaseColumnNames()
		sqlDB, err := db.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

// newChannelErrorTestContext 构造 processChannelError 需要的请求上下文，字段
// 与 relay 路径上中间件写入的 context key 保持一致。
func newChannelErrorTestContext(userId int, channelId int, channelName string, requestPath string) *gin.Context {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set("id", userId)
	c.Set("token_name", "test-token")
	c.Set("original_model", "deepseek-flash")
	c.Set("token_id", 1)
	c.Set("group", "default")
	c.Set("channel_id", channelId)
	c.Set("channel_name", channelName)
	c.Request = httptest.NewRequest("POST", requestPath, nil)
	return c
}

func TestReasoningEffortVisibleInUserLogs(t *testing.T) {
	setupProcessChannelErrorDB(t)
	logs, export := common.LogConsumeEnabled, common.DataExportEnabled
	common.LogConsumeEnabled, common.DataExportEnabled = true, false
	t.Cleanup(func() { common.LogConsumeEnabled, common.DataExportEnabled = logs, export })

	for i, tc := range []struct {
		name, path, body, resolved, want string
		format                           types.RelayFormat
	}{
		{
			name: "native persistent responses", path: "/v1/responses", format: types.RelayFormatOpenAIResponses,
			body: `{"model":"gpt-6.3-astra","input":"hi","reasoning":{"experimental":{"persistent":{"deadline":"24h"}}}}`, want: "persistent",
		},
		{
			name: "chat passthrough", path: "/v1/chat/completions", format: types.RelayFormatOpenAI,
			body: `{"model":"gpt-6.3-astra","messages":[{"role":"user","content":"hi"}],"reasoning_effort":"persistent"}`, want: "persistent",
		},
		{
			name: "fixed effort passthrough", path: "/v1/responses", format: types.RelayFormatOpenAIResponses,
			body: `{"model":"gpt-6.3-astra","input":"hi","reasoning":{"effort":"xhigh"}}`, want: "xhigh",
		},
		{
			name: "persistent model suffix", path: "/v1/responses", format: types.RelayFormatOpenAIResponses,
			body: `{"model":"gpt-6.3-astra-persistent","input":"hi"}`, want: "persistent",
		},
		{
			name: "resolved effort overrides request", path: "/v1/chat/completions", format: types.RelayFormatOpenAI,
			body:     `{"model":"gpt-6.3-astra","messages":[{"role":"user","content":"hi"}],"reasoning_effort":"persistent"}`,
			resolved: "high", want: "high",
		},
		{
			name: "no explicit reasoning", path: "/v1/responses", format: types.RelayFormatOpenAIResponses,
			body: `{"model":"gpt-6.3-astra","input":"hi"}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			userID := 940003 + i
			ctx := newChannelErrorTestContext(userID, 22, "test-channel", tc.path)
			ctx.Request = httptest.NewRequest("POST", tc.path, strings.NewReader(tc.body))
			ctx.Request.Header.Set("Content-Type", "application/json")
			t.Cleanup(func() { common.CleanupBodyStorage(ctx) })
			common.SetContextKey(ctx, constant.ContextKeyOriginalModel, gjson.Get(tc.body, "model").String())
			common.SetContextKey(ctx, constant.ContextKeyChannelSetting, dto.ChannelSettings{PassThroughBodyEnabled: tc.resolved == ""})
			req, err := helper.GetAndValidateRequest(ctx, tc.format)
			require.NoError(t, err)
			info, err := relaycommon.GenRelayInfo(ctx, tc.format, req, nil)
			require.NoError(t, err)
			info.InitChannelMeta(ctx)
			if tc.resolved != "" {
				info.SetReasoningEffort(tc.resolved)
			}

			model.RecordConsumeLog(ctx, userID, model.RecordConsumeLogParams{
				ModelName: info.OriginModelName, Other: service.GenerateTextOtherInfo(ctx, info, 1, 1, 1, 0, 1, 0, 1),
			})
			upstreamErr := types.NewOpenAIError(fmt.Errorf("model unavailable"), types.ErrorCodeBadResponseStatusCode, 404)
			processChannelError(ctx, info, *types.NewChannelError(22, 1, "test-channel", false, "", false), upstreamErr, false)

			rows, _, err := model.GetUserLogs(userID, model.LogTypeUnknown, "", 0, 0, "", "", 0, 2, "", "", "", false)
			require.NoError(t, err)
			require.Len(t, rows, 2)
			assert.ElementsMatch(t, []int{model.LogTypeConsume, model.LogTypeError}, []int{rows[0].Type, rows[1].Type})
			for _, row := range rows {
				other, err := common.StrToMap(row.Other)
				require.NoError(t, err)
				assert.NotContains(t, other, "admin_info")
				if tc.want == "" {
					assert.NotContains(t, other, "reasoning_effort")
				} else {
					assert.Equal(t, tc.want, other["reasoning_effort"], "log type %d", row.Type)
				}
			}
		})
	}
}

// TestProcessChannelErrorMarksSupersededAttemptsAdminOnly 验证同一次请求中已被
// 后续尝试取代的中间失败只写管理员可见日志，而最终失败对用户可见。
func TestProcessChannelErrorMarksSupersededAttemptsAdminOnly(t *testing.T) {
	db := setupProcessChannelErrorDB(t)
	const userId = 940001

	intermediate := newChannelErrorTestContext(userId, 11, "cn-channel", "/v1/chat/completions")
	intermediateErr := types.NewOpenAIError(fmt.Errorf("model unavailable"), types.ErrorCodeBadResponseStatusCode, 404)
	processChannelError(intermediate, nil, *types.NewChannelError(11, 1, "cn-channel", false, "", true), intermediateErr, true)

	final := newChannelErrorTestContext(userId, 12, "global-channel", "/v1/chat/completions")
	finalErr := types.NewOpenAIError(fmt.Errorf("model unavailable"), types.ErrorCodeBadResponseStatusCode, 404)
	processChannelError(final, nil, *types.NewChannelError(12, 1, "global-channel", false, "", true), finalErr, false)

	var rows []model.Log
	require.NoError(t, db.Where("user_id = ?", userId).Order("id asc").Find(&rows).Error)
	require.Len(t, rows, 2)

	assert.True(t, rows[0].AdminOnly, "superseded intermediate attempt must be admin-only")
	assert.Equal(t, 11, rows[0].ChannelId)
	assert.False(t, rows[1].AdminOnly, "the final failed attempt stays visible to the user")
	assert.Equal(t, 12, rows[1].ChannelId)

	// 用户侧查询只能看到最终失败；管理员侧两条都在。
	userLogs, total, err := model.GetUserLogs(userId, model.LogTypeUnknown, "", 0, 0, "", "", 0, 20, "", "", "", false)
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	require.Len(t, userLogs, 1)
	assert.Equal(t, 12, userLogs[0].ChannelId)

	adminLogs, total, err := model.GetUserLogs(userId, model.LogTypeUnknown, "", 0, 0, "", "", 0, 20, "", "", "", true)
	require.NoError(t, err)
	assert.Equal(t, int64(2), total)
	assert.Len(t, adminLogs, 2)
}

func TestProcessChannelErrorHidesMappedReasonFromUserLogs(t *testing.T) {
	setupProcessChannelErrorDB(t)
	restore := operation_setting.SetErrorMappingForTest(true, []operation_setting.ErrorMappingRule{
		{
			Enabled:       true,
			StatusCode:    502,
			TargetMessage: "上游不可用 请联系管理员",
		},
	})
	t.Cleanup(restore)

	const userId = 940002
	ctx := newChannelErrorTestContext(userId, 21, "upstream-channel", "/v1/chat/completions")
	upstreamErr := types.NewOpenAIError(fmt.Errorf("上游服务返回了无效响应或当前不可用。请重试。"), types.ErrorCodeBadResponseStatusCode, 502)
	processChannelError(ctx, nil, *types.NewChannelError(21, 1, "upstream-channel", false, "", true), upstreamErr, false)

	userLogs, total, err := model.GetUserLogs(userId, model.LogTypeUnknown, "", 0, 0, "", "", 0, 20, "", "", "", false)
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	require.Len(t, userLogs, 1)
	assert.Equal(t, "status_code=502, 上游不可用 请联系管理员", userLogs[0].Content)
	assert.NotContains(t, userLogs[0].Content, "无效响应")
	assert.NotContains(t, userLogs[0].Other, "mapped_error")

	adminLogs, total, err := model.GetUserLogs(userId, model.LogTypeUnknown, "", 0, 0, "", "", 0, 20, "", "", "", true)
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	require.Len(t, adminLogs, 1)
	assert.Contains(t, adminLogs[0].Content, "上游服务返回了无效响应或当前不可用")
}
