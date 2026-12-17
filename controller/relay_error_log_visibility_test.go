package controller

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"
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

func TestChannelErrorLogsRecordConversionForEachAttempt(t *testing.T) {
	db := setupProcessChannelErrorDB(t)
	user := model.User{Username: "conversion-test", Group: "default"}
	require.NoError(t, db.Create(&user).Error)
	service.InitHttpClient()
	settings := model_setting.GetGlobalSettings()
	previous := *settings
	settings.PassThroughRequestEnabled = false
	settings.ChatCompletionsToResponsesPolicy.Enabled = false
	t.Cleanup(func() { *settings = previous })

	const chatPath = "/v1/chat/completions"
	calls := make(chan string, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls <- r.URL.Path
		if r.URL.Path == chatPath {
			var body map[string]any
			if assert.NoError(t, common.DecodeJson(r.Body, &body)) {
				assert.Equal(t, []any{
					map[string]any{"role": "system", "content": "rules"},
					map[string]any{"role": "user", "content": "hello"},
				}, body["messages"])
				assert.NotContains(t, body, "input")
				assert.NotContains(t, body, "system")
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, `{"error":{"code":"quota_exceeded","message":"Credits has no remaining quota"}}`)
	}))
	t.Cleanup(upstream.Close)

	for _, tc := range []struct {
		format                       types.RelayFormat
		path, label, converter, body string
	}{
		{types.RelayFormatOpenAIResponses, "/v1/responses", "OpenAI Responses", relayconvert.ConverterOpenAIResponsesToOpenAIChat,
			`{"model":"test-model","instructions":"rules","input":"hello","stream":true}`},
		{types.RelayFormatClaude, "/v1/messages", "Claude Messages", relayconvert.ConverterClaudeMessagesToOpenAIChat,
			`{"model":"test-model","system":"rules","messages":[{"role":"user","content":"hello"}],"max_tokens":16,"stream":true}`},
	} {
		t.Run(tc.label, func(t *testing.T) {
			ctx := newChannelErrorTestContext(user.Id, 1, "test", tc.path)
			ctx.Request = httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
			ctx.Request.Header.Set("Content-Type", "application/json")
			ctx.Set(common.RequestIdKey, tc.label)
			ctx.Set("original_model", "test-model")
			t.Cleanup(func() { common.CleanupBodyStorage(ctx) })
			req, err := helper.GetAndValidateRequest(ctx, tc.format)
			require.NoError(t, err)
			info, err := relaycommon.GenRelayInfo(ctx, tc.format, req, nil)
			require.NoError(t, err)

			for i, attempt := range []struct {
				route dto.AdvancedCustomRoute
				chain []any
			}{
				{dto.AdvancedCustomRoute{IncomingPath: tc.path, UpstreamPath: chatPath, Converter: tc.converter}, []any{tc.label, "OpenAI Compatible"}},
				{dto.AdvancedCustomRoute{IncomingPath: tc.path, UpstreamPath: tc.path, Converter: relayconvert.ConverterNone}, []any{tc.label}},
				{dto.AdvancedCustomRoute{IncomingPath: chatPath, UpstreamPath: chatPath, Converter: relayconvert.ConverterNone}, nil},
			} {
				ch := model.Channel{Id: i + 1, Type: constant.ChannelTypeAdvancedCustom, Name: "test", BaseURL: &upstream.URL, Key: "test-key"}
				ch.SetOtherSettings(dto.ChannelOtherSettings{AdvancedCustom: &dto.AdvancedCustomConfig{Routes: []dto.AdvancedCustomRoute{attempt.route}}})
				require.Nil(t, middleware.SetupContextForSelectedChannel(ctx, &ch, "test-model"))
				result := dispatchRelayRequest(ctx, tc.format, info, &ch)
				require.NotNil(t, result.err)
				if attempt.chain == nil {
					require.Empty(t, calls, "an unmatched route must fail before dispatch")
					assert.Equal(t, types.ErrorCodeConvertRequestFailed, result.err.GetErrorCode())
				} else {
					require.Len(t, calls, 1)
					assert.Equal(t, attempt.route.UpstreamPath, <-calls)
					assert.Equal(t, http.StatusTooManyRequests, result.err.StatusCode)
					assert.Equal(t, types.ErrorCode("quota_exceeded"), result.err.GetErrorCode())
				}
				processChannelError(ctx, info, *types.NewChannelError(ch.Id, ch.Type, ch.Name, false, "", false), result.err, false)

				var row model.Log
				require.NoError(t, db.Where("request_id = ? AND channel_id = ?", tc.label, ch.Id).First(&row).Error)
				other, err := common.StrToMap(row.Other)
				require.NoError(t, err)
				assert.Equal(t, tc.path, other["request_path"])
				if attempt.chain == nil {
					assert.NotContains(t, other, "request_conversion")
				} else {
					assert.Equal(t, attempt.chain, other["request_conversion"])
				}
			}
		})
	}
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
		{
			name: "deepseek thinking disabled", path: "/v1/chat/completions", format: types.RelayFormatOpenAI,
			body: `{"model":"deepseek-flash","messages":[{"role":"user","content":"hi"}],"thinking":{"type":"disabled"}}`, want: "disabled",
		},
		{
			name: "compatible nested effort", path: "/v1/chat/completions", format: types.RelayFormatOpenAI,
			body: `{"model":"deepseek-flash","messages":[{"role":"user","content":"hi"}],"reasoning":{"effort":"high","enabled":true}}`, want: "high",
		},
		{
			name: "qwen thinking explicitly off", path: "/v1/responses", format: types.RelayFormatOpenAIResponses,
			body: `{"model":"qwen-test","input":"hi","enable_thinking":false}`, want: "disabled",
		},
		{
			name: "chat template enables thinking", path: "/v1/chat/completions", format: types.RelayFormatOpenAI,
			body: `{"model":"qwen-test","messages":[{"role":"user","content":"hi"}],"chat_template_kwargs":{"enable_thinking":true}}`, want: "enabled",
		},
		{
			name: "Ollama think level", path: "/v1/chat/completions", format: types.RelayFormatOpenAI,
			body: `{"model":"ollama-test","messages":[{"role":"user","content":"hi"}],"think":"low"}`, want: "low",
		},
		{
			name: "invalid toggle is not an explicit false", path: "/v1/chat/completions", format: types.RelayFormatOpenAI,
			body: `{"model":"qwen-test","messages":[{"role":"user","content":"hi"}],"enable_thinking":"false"}`,
		},
		{
			name: "native Claude adaptive with effort", path: "/v1/messages", format: types.RelayFormatClaude,
			body: `{"model":"claude-test","messages":[{"role":"user","content":"hi"}],"max_tokens":64,"thinking":{"type":"adaptive"},"output_config":{"effort":"max"}}`, want: "max",
		},
		{
			name: "native Claude adaptive without an effort level", path: "/v1/messages", format: types.RelayFormatClaude,
			body: `{"model":"claude-test","messages":[{"role":"user","content":"hi"}],"max_tokens":64,"thinking":{"type":"adaptive"}}`, want: "adaptive",
		},
		{
			name: "native Gemini thinking level", path: "/v1beta/models/gemini-test:generateContent", format: types.RelayFormatGemini,
			body: `{"contents":[{"parts":[{"text":"hi"}]}],"generationConfig":{"thinkingConfig":{"thinkingLevel":"HIGH"}}}`, want: "high",
		},
		{
			name: "native Gemini zero budget", path: "/v1beta/models/gemini-test:generateContent", format: types.RelayFormatGemini,
			body: `{"contents":[{"parts":[{"text":"hi"}]}],"generationConfig":{"thinkingConfig":{"thinking_budget":0}}}`, want: "disabled",
		},
		{
			name: "returning thoughts alone does not specify effort", path: "/v1beta/models/gemini-test:generateContent", format: types.RelayFormatGemini,
			body: `{"contents":[{"parts":[{"text":"hi"}]}],"generationConfig":{"thinkingConfig":{"includeThoughts":true}}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			userID := 940003 + i
			ctx := newChannelErrorTestContext(userID, 22, "test-channel", tc.path)
			ctx.Request = httptest.NewRequest("POST", tc.path, strings.NewReader(tc.body))
			ctx.Request.Header.Set("Content-Type", "application/json")
			t.Cleanup(func() { common.CleanupBodyStorage(ctx) })
			modelName := gjson.Get(tc.body, "model").String()
			if tc.format == types.RelayFormatGemini {
				modelName = "gemini-test"
			}
			common.SetContextKey(ctx, constant.ContextKeyOriginalModel, modelName)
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
