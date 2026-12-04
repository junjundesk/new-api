package controller

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// setupRelayChainTestDB installs a throwaway database so the retry budget reads
// the real per-group enabled model directory instead of degrading when no data
// exists.
func setupRelayChainTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	originalDB := model.DB
	originalRetryTimes := common.RetryTimes
	originalMainDBType := common.MainDatabaseType()
	originalLogDBType := common.LogDatabaseType()

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	// The Ability queries filter on the reserved "group" column, so the
	// dialect-specific column names must match this throwaway SQLite database.
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	model.InitDatabaseColumnNames()
	require.NoError(t, db.AutoMigrate(&model.Ability{}))
	model.DB = db

	t.Cleanup(func() {
		model.DB = originalDB
		common.RetryTimes = originalRetryTimes
		common.SetDatabaseTypes(originalMainDBType, originalLogDBType)
		model.InitDatabaseColumnNames()
		sqlDB, err := db.DB()
		if err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

func createRelayChainTestAbility(t *testing.T, db *gorm.DB, channelId int, group, modelName string) {
	t.Helper()
	priority := int64(0)
	require.NoError(t, db.Create(&model.Ability{
		Group:     group,
		Model:     modelName,
		ChannelId: channelId,
		Enabled:   true,
		Priority:  &priority,
		Weight:    100,
	}).Error)
}

// TestRelayRetryLimitCountsMatchedModelChainRows ensures the retry budget of a
// models-type chain covers exactly the rows that currently provide the request
// model, so an unknown model fails fast instead of burning the whole budget.
func TestRelayRetryLimitCountsMatchedModelChainRows(t *testing.T) {
	db := setupRelayChainTestDB(t)
	common.RetryTimes = 1
	createRelayChainTestAbility(t, db, 91011, "vip", "model-x")
	createRelayChainTestAbility(t, db, 91012, "vip", "model-y")
	createRelayChainTestAbility(t, db, 91013, "default", "model-x")

	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	chain := &model.UserChannelChain{
		Id:      91011,
		ChainId: "mdl00002",
		Type:    model.UserChannelChainTypeModels,
	}
	require.NoError(t, chain.SetItems([]model.UserChannelChainItem{
		{Group: "vip", Models: []string{"model-x", "model-y"}},
		{Group: "default", Models: []string{"model-x"}},
	}))
	service.SetRequestChannelChain(ctx, chain)

	// model-x matches both rows: 2 candidates * (RetryTimes + 1) = 4.
	assert.Equal(t, 4, relayRetryLimit(ctx, &relaycommon.RelayInfo{OriginModelName: "model-x"}))
	// model-y matches one row: 1 candidate * (RetryTimes + 1) = 2.
	assert.Equal(t, 2, relayRetryLimit(ctx, &relaycommon.RelayInfo{OriginModelName: "model-y"}))
	// unknown model: resolution fails closed, keep the plain retry budget and
	// let selection return the model-not-available error.
	assert.Equal(t, 1, relayRetryLimit(ctx, &relaycommon.RelayInfo{OriginModelName: "model-unknown"}))
}

// TestRelayRetryLimitKeepsGroupsChainBudget is the regression guard for the
// legacy groups-type chain: its entire group list still supplies one budget per
// group regardless of the request model.
func TestRelayRetryLimitKeepsGroupsChainBudget(t *testing.T) {
	setupRelayChainTestDB(t)
	common.RetryTimes = 0

	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	chain := &model.UserChannelChain{
		Id:      91012,
		ChainId: "grp00002",
		Type:    model.UserChannelChainTypeGroups,
	}
	require.NoError(t, chain.SetGroupList([]string{"vip", "default"}))

	service.SetRequestChannelChain(ctx, chain)
	assert.Equal(t, 2, relayRetryLimit(ctx, &relaycommon.RelayInfo{OriginModelName: "any-model"}))
}

func newTaskFallbackTestContext(t *testing.T, userID int, token model.Token, method, path, contentType string, body io.Reader) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, path, body)
	c.Request.Header.Set("Content-Type", contentType)
	c.Set("id", userID)
	c.Set("token_id", token.Id)
	c.Set("token_key", token.Key)
	c.Set("group", "default")
	c.Set("user_group", "default")
	common.SetContextKey(c, constant.ContextKeyUserSetting, dto.UserSetting{BillingPreference: "wallet_only"})
	common.SetContextKey(c, constant.ContextKeyActivityGrants, []service.ActivityView{})
	session := service.BeginActivityConcurrencySession(c)
	t.Cleanup(session.Release)
	t.Cleanup(func() { common.CleanupBodyStorage(c) })
	return c, w
}

func TestVideoTaskFallbackSubmissionAndFollowups(t *testing.T) {
	db := setupProcessChannelErrorDB(t)
	require.NoError(t, db.AutoMigrate(&model.Task{}, &model.Token{}, &model.UserBonusGrant{}))
	service.InitHttpClient()
	batch, export, logs, cache := common.BatchUpdateEnabled, common.DataExportEnabled, common.LogConsumeEnabled, common.MemoryCacheEnabled
	prices, unit, retries := ratio_setting.ModelPrice2JSONString(), common.QuotaPerUnit, common.RetryTimes
	fetch := system_setting.GetFetchSetting()
	previousFetch, factory := *fetch, service.GetTaskAdaptorFunc
	t.Cleanup(func() {
		common.BatchUpdateEnabled, common.DataExportEnabled, common.LogConsumeEnabled, common.MemoryCacheEnabled = batch, export, logs, cache
		common.QuotaPerUnit, common.RetryTimes = unit, retries
		require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(prices))
		*fetch, service.GetTaskAdaptorFunc = previousFetch, factory
	})
	common.BatchUpdateEnabled, common.DataExportEnabled, common.LogConsumeEnabled, common.MemoryCacheEnabled = false, false, true, false
	common.QuotaPerUnit, common.RetryTimes = 1000, 0
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"video-test":0.5}`))
	fetch.AllowPrivateIp, fetch.AllowedPorts = true, []string{"1-65535"}
	service.GetTaskAdaptorFunc = func(p constant.TaskPlatform) service.TaskPollingAdaptor { return relay.GetTaskAdaptor(p) }

	const balance, charge = 1000000, 4000 // 0.5 × quota unit 1000 × channel ratio 2 × 4 seconds
	user := model.User{Username: "task-owner", Group: "default", Quota: balance}
	require.NoError(t, db.Create(&user).Error)
	token := model.Token{UserId: user.Id, Key: "client-token", RemainQuota: balance}
	require.NoError(t, db.Create(&token).Error)
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Empty(t, r.Header.Get("Authorization"))
		assert.Equal(t, "signature=ok", r.URL.RawQuery)
		_, _ = io.WriteString(w, "video bytes")
	}))
	t.Cleanup(cdn.Close)
	var primaryCalls atomic.Int32
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryCalls.Add(1)
		assert.Equal(t, "Bearer primary", r.Header.Get("Authorization"))
		assert.Equal(t, "mapped-video", r.FormValue("model"))
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(primary.Close)
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer backup", r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/backup/v1/videos":
			assert.Equal(t, "fallback-video", r.FormValue("model"))
			assert.Equal(t, "animate", r.FormValue("prompt"))
			file, _, err := r.FormFile("input_reference")
			if assert.NoError(t, err) {
				data, err := io.ReadAll(file)
				file.Close()
				assert.NoError(t, err)
				assert.Equal(t, "image bytes", string(data))
			}
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"id":"origin-job","status":"queued"}`)
		case "/backup/v1/videos/origin-job":
			_, _ = io.WriteString(w, `{"id":"origin-job","status":"completed"}`)
		case "/backup/v1/videos/origin-job/content":
			http.Redirect(w, r, cdn.URL+"/file?signature=ok", http.StatusFound)
		case "/backup/v1/videos/origin-job/remix":
			_, _ = io.WriteString(w, `{"id":"remixed-job","status":"queued"}`)
		default:
			t.Errorf("unexpected fallback path: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(fallback.Close)
	ch := model.Channel{Type: constant.ChannelTypeSora, Key: "primary", Name: "video", BaseURL: &primary.URL,
		FallbackEnabled: true, FallbackBaseURL: fallback.URL + "/backup", FallbackKey: "backup",
		ModelMapping: common.GetPointer(`{"video-test":"mapped-video"}`), FallbackModelMapping: `{"video-test":"fallback-video"}`}
	ch.SetSetting(dto.ChannelSettings{ModelGroupRatios: map[string]*float64{"video-test": common.GetPointer(2.0)}})
	require.NoError(t, db.Create(&ch).Error)
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	require.NoError(t, form.WriteField("model", "video-test"))
	require.NoError(t, form.WriteField("prompt", "animate"))
	require.NoError(t, form.WriteField("seconds", "4"))
	part, err := form.CreateFormFile("input_reference", "frame.jpg")
	require.NoError(t, err)
	_, err = io.WriteString(part, "image bytes")
	require.NoError(t, err)
	require.NoError(t, form.Close())
	c, w := newTaskFallbackTestContext(t, user.Id, token, http.MethodPost, "/v1/videos", form.FormDataContentType(), &body)
	require.Nil(t, middleware.SetupContextForSelectedChannel(c, &ch, "video-test"))
	RelayTask(c)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var task model.Task
	require.NoError(t, db.Where("user_id = ?", user.Id).First(&task).Error)
	assert.Equal(t, "origin-job", task.GetUpstreamTaskID())
	assert.Contains(t, w.Body.String(), task.TaskID)
	assert.NotContains(t, w.Body.String(), "origin-job")
	assert.Equal(t, charge, task.Quota)
	assert.Equal(t, ch.Id, task.ChannelId)
	assert.Equal(t, "fallback-video", task.Properties.UpstreamModelName)
	assert.Equal(t, ch.FallbackBaseURL, task.PrivateData.FallbackBaseURL)
	assert.Equal(t, ch.FallbackKey, task.PrivateData.Key)
	public, err := common.Marshal(relay.TaskModel2Dto(&task, false))
	require.NoError(t, err)
	assert.NotContains(t, string(public), "backup")
	require.NoError(t, db.First(&user, user.Id).Error)
	require.NoError(t, db.First(&token, token.Id).Error)
	assert.Equal(t, balance-charge, user.Quota)
	assert.Equal(t, balance-charge, token.RemainQuota)
	assert.Equal(t, 1, user.RequestCount)
	var rows []model.Log
	require.NoError(t, db.Where("type = ?", model.LogTypeConsume).Find(&rows).Error)
	require.Len(t, rows, 1)
	assert.Equal(t, charge, rows[0].Quota)
	assert.Contains(t, rows[0].Other, `"channel_endpoint_fallback":true`)

	// Disable the configured fallback and all primary keys; follow-ups must
	// still use the snapshot and the origin provider's job ID.
	require.NoError(t, db.Table("channels").Where("id = ?", ch.Id).Updates(map[string]any{
		"fallback_enabled": false, "fallback_base_url": "", "fallback_key": "", "fallback_model_mapping": "",
		"channel_info": model.ChannelInfo{IsMultiKey: true, MultiKeyStatusList: map[int]int{0: common.ChannelStatusManuallyDisabled}},
	}).Error)
	require.NoError(t, service.UpdateVideoTasks(context.Background(), task.Platform, map[int][]*model.Task{ch.Id: {&task}}))
	require.EqualValues(t, model.TaskStatusSuccess, task.Status)
	content, contentW := newTaskFallbackTestContext(t, user.Id, token, http.MethodGet, "/v1/videos/"+task.TaskID+"/content", "", nil)
	content.AddParam("task_id", task.TaskID)
	VideoProxy(content)
	require.Equal(t, http.StatusOK, contentW.Code, contentW.Body.String())
	assert.Equal(t, "video bytes", contentW.Body.String())
	remix, remixW := newTaskFallbackTestContext(t, user.Id, token, http.MethodPost, "/v1/videos/"+task.TaskID+"/remix", "application/json", strings.NewReader(`{"prompt":"remix"}`))
	remix.AddParam("video_id", task.TaskID)
	RelayTask(remix)
	require.Equal(t, http.StatusOK, remixW.Code, remixW.Body.String())
	var child model.Task
	require.NoError(t, db.Where("action = ?", constant.TaskActionRemix).First(&child).Error)
	assert.Equal(t, "remixed-job", child.GetUpstreamTaskID())
	assert.Equal(t, "fallback-video", child.Properties.UpstreamModelName)
	assert.Equal(t, charge, child.Quota)
	assert.Equal(t, task.PrivateData.FallbackBaseURL, child.PrivateData.FallbackBaseURL)
	assert.Equal(t, task.PrivateData.Key, child.PrivateData.Key)
	assert.EqualValues(t, 1, primaryCalls.Load())
}

func TestVideoTaskDoesNotReplayAnAcceptedResponse(t *testing.T) {
	db := setupProcessChannelErrorDB(t)
	require.NoError(t, db.AutoMigrate(&model.Task{}))
	prices, retries := ratio_setting.ModelPrice2JSONString(), common.RetryTimes
	quotaSetting := operation_setting.GetQuotaSetting()
	preconsumeFree := quotaSetting.EnableFreeModelPreConsume
	t.Cleanup(func() {
		common.RetryTimes, quotaSetting.EnableFreeModelPreConsume = retries, preconsumeFree
		require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(prices))
	})
	quotaSetting.EnableFreeModelPreConsume = false
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"video-test":0}`))
	common.RetryTimes = 2
	var primaryCalls atomic.Int32
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		primaryCalls.Add(1)
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"status":"queued"}`) // no job ID: outcome is ambiguous
	}))
	t.Cleanup(primary.Close)
	fallback := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("unexpected fallback submission") }))
	t.Cleanup(fallback.Close)
	ch := model.Channel{Type: constant.ChannelTypeSora, Id: 8, BaseURL: &primary.URL, Key: "primary", FallbackEnabled: true,
		FallbackKey: "backup", FallbackBaseURL: fallback.URL, ModelMapping: common.GetPointer(`{"video-test":["a","b"]}`)}
	c, w := newTaskFallbackTestContext(t, 1, model.Token{}, http.MethodPost, "/v1/videos", "application/json", strings.NewReader(`{"model":"video-test","prompt":"animate"}`))
	require.Nil(t, middleware.SetupContextForSelectedChannel(c, &ch, "video-test"))
	RelayTask(c)
	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Contains(t, w.Body.String(), "invalid_response")
	assert.EqualValues(t, 1, primaryCalls.Load())
	invalid, invalidW := newTaskFallbackTestContext(t, 1, model.Token{}, http.MethodPost, "/v1/videos", "application/json", strings.NewReader(`{"model":"video-test"}`))
	require.Nil(t, middleware.SetupContextForSelectedChannel(invalid, &ch, "video-test"))
	RelayTask(invalid)
	assert.Equal(t, http.StatusBadRequest, invalidW.Code)
	assert.EqualValues(t, 1, primaryCalls.Load())
}

func TestSunoFallbackContinuationUsesParentAccount(t *testing.T) {
	db := setupProcessChannelErrorDB(t)
	require.NoError(t, db.AutoMigrate(&model.Task{}))
	settings := operation_setting.GetQuotaSetting()
	preconsumeFree, prices := settings.EnableFreeModelPreConsume, ratio_setting.ModelPrice2JSONString()
	t.Cleanup(func() {
		settings.EnableFreeModelPreConsume = preconsumeFree
		require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(prices))
	})
	settings.EnableFreeModelPreConsume = false
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"suno_music":0}`))
	owner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/suno/submit/MUSIC", r.URL.Path)
		assert.Equal(t, "Bearer saved", r.Header.Get("Authorization"))
		var req map[string]any
		if assert.NoError(t, common.DecodeJson(r.Body, &req)) {
			assert.Equal(t, "provider-job", req["task_id"])
			assert.Equal(t, "clip-1", req["continue_clip_id"])
		}
		_, _ = io.WriteString(w, `{"code":"success","data":"child-job"}`)
	}))
	t.Cleanup(owner.Close)
	ch := model.Channel{Type: constant.ChannelTypeSunoAPI, Key: "changed", BaseURL: common.GetPointer("https://primary.invalid")}
	require.NoError(t, db.Create(&ch).Error)
	parent := model.Task{ChannelId: ch.Id, Platform: constant.TaskPlatformSuno, TaskID: "task_parent", UserId: 1,
		PrivateData: model.TaskPrivateData{FallbackBaseURL: owner.URL, Key: "saved", UpstreamTaskID: "provider-job"}}
	require.NoError(t, parent.Insert())
	c, w := newTaskFallbackTestContext(t, parent.UserId, model.Token{}, http.MethodPost, "/suno/submit/music", "application/json", strings.NewReader(`{"continue_clip_id":"clip-1","task_id":"task_parent"}`))
	c.Set("platform", string(constant.TaskPlatformSuno))
	c.AddParam("action", "music")
	require.Nil(t, middleware.SetupContextForSelectedChannel(c, &ch, "suno_music"))
	RelayTask(c)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var child model.Task
	require.NoError(t, db.Where("id <> ?", parent.ID).First(&child).Error)
	assert.Equal(t, "child-job", child.GetUpstreamTaskID())
	assert.Equal(t, parent.PrivateData.FallbackBaseURL, child.PrivateData.FallbackBaseURL)
	assert.Equal(t, parent.PrivateData.Key, child.PrivateData.Key)
	assert.Contains(t, w.Body.String(), child.TaskID)
}

func TestGeminiTaskFallbackFetchAndMediaOrigins(t *testing.T) {
	db := setupProcessChannelErrorDB(t)
	require.NoError(t, db.AutoMigrate(&model.Task{}))
	service.InitHttpClient()
	fetch := system_setting.GetFetchSetting()
	previousFetch, cache := *fetch, common.MemoryCacheEnabled
	t.Cleanup(func() { *fetch, common.MemoryCacheEnabled = previousFetch, cache })
	fetch.AllowPrivateIp, fetch.AllowedPorts, common.MemoryCacheEnabled = true, []string{"1-65535"}, false
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Empty(t, r.Header.Get("x-goog-api-key"))
		assert.Empty(t, r.URL.Query().Get("key"))
		assert.Equal(t, "ok", r.URL.Query().Get("signature"))
		_, _ = io.WriteString(w, "clip")
	}))
	t.Cleanup(cdn.Close)
	const op = "models/veo/operations/123"
	var opCalls atomic.Int32
	var redirectPoll atomic.Bool
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "owner-key", r.Header.Get("x-goog-api-key"))
		if r.URL.Path == "/signed" {
			http.Redirect(w, r, cdn.URL+"/download?signature=ok", http.StatusFound)
			return
		}
		assert.True(t, strings.HasSuffix(r.URL.Path, "/"+op))
		opCalls.Add(1)
		if redirectPoll.Load() {
			http.Redirect(w, r, cdn.URL+"/not-a-media-download", http.StatusFound)
			return
		}
		_, _ = fmt.Fprintf(w, `{"name":%q,"done":true,"response":{"generateVideoResponse":{"generatedVideos":[{"video":{"uri":%q}}]}}}`, op, "http://"+r.Host+"/signed")
	}))
	t.Cleanup(provider.Close)
	ch := model.Channel{Type: constant.ChannelTypeGemini, BaseURL: common.GetPointer("https://primary.invalid"), Key: "primary-key"}
	require.NoError(t, db.Create(&ch).Error)
	task := model.Task{UserId: 1, ChannelId: ch.Id, TaskID: "task_veo", Platform: constant.TaskPlatform(strconv.Itoa(ch.Type)), Status: model.TaskStatusQueued,
		PrivateData: model.TaskPrivateData{FallbackBaseURL: provider.URL, Key: "owner-key", UpstreamTaskID: taskcommon.EncodeLocalTaskID(op)}}
	require.NoError(t, task.Insert())
	c, w := newTaskFallbackTestContext(t, task.UserId, model.Token{}, http.MethodGet, "/v1/videos/"+task.TaskID, "", nil)
	c.Set("relay_mode", relayconstant.RelayModeVideoFetchByID)
	c.AddParam("task_id", task.TaskID)
	RelayTaskFetch(c)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), `"completed"`)
	assert.NotContains(t, w.Body.String(), "owner-key")
	for _, data := range []string{"", fmt.Sprintf(`{"uri":%q}`, cdn.URL+"/download?signature=ok")} {
		if data != "" {
			require.NoError(t, db.Model(&task).Update("data", []byte(data)).Error)
		}
		c, w = newTaskFallbackTestContext(t, task.UserId, model.Token{}, http.MethodGet, "/v1/videos/"+task.TaskID+"/content", "", nil)
		c.AddParam("task_id", task.TaskID)
		VideoProxy(c)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Equal(t, "clip", w.Body.String())
	}
	assert.EqualValues(t, 2, opCalls.Load(), "realtime fetch and uncached content both used the saved endpoint")
	redirectPoll.Store(true)
	resp, err := relay.GetTaskAdaptor(task.Platform).FetchTask(task.UpstreamEndpoint(&ch), map[string]any{"task_id": task.GetUpstreamTaskID()}, "")
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusFound, resp.StatusCode, "authenticated polling must not follow a cross-origin redirect")
}
