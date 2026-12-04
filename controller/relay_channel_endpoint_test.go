package controller

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChannelEndpointFallbackBillsSelectedChannelOnce(t *testing.T) {
	db := setupProcessChannelErrorDB(t)
	require.NoError(t, db.AutoMigrate(&model.Token{}, &model.UserBonusGrant{}))
	service.InitHttpClient()
	batch, export, logs := common.BatchUpdateEnabled, common.DataExportEnabled, common.LogConsumeEnabled
	retries, countTokens := common.RetryTimes, constant.CountToken
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })
	common.BatchUpdateEnabled, common.DataExportEnabled, common.LogConsumeEnabled = false, false, true
	common.RetryTimes, constant.CountToken = 0, false
	modelRatios, completionRatios := ratio_setting.ModelRatio2JSONString(), ratio_setting.CompletionRatio2JSONString()
	t.Cleanup(func() {
		common.BatchUpdateEnabled, common.DataExportEnabled, common.LogConsumeEnabled = batch, export, logs
		common.RetryTimes, constant.CountToken = retries, countTokens
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(modelRatios))
		require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(completionRatios))
	})
	const product = "endpoint-test-v1"
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"endpoint-test-v1":1}`))
	require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(`{"endpoint-test-v1":1}`))
	const balance = 1000000
	user := model.User{Username: "endpoint-test", Group: "default", Quota: balance}
	require.NoError(t, db.Create(&user).Error)
	token := model.Token{UserId: user.Id, Key: "client-token", RemainQuota: balance, Group: "default"}
	require.NoError(t, db.Create(&token).Error)

	type upstreamCall struct{ path, auth, templated, body string }
	primaryCalls, fallbackCalls := make(chan upstreamCall, 8), make(chan upstreamCall, 8)
	var primaryStatus atomic.Int32
	const reply = `{"id":"chat-1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"delivered"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":4,"total_tokens":14}}`
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		primaryCalls <- upstreamCall{r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("X-Provider-Key"), string(body)}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set(common.RequestIdKey, "primary-request")
		status := int(primaryStatus.Load())
		w.WriteHeader(status)
		// A gateway can return a normal-looking body with a failing HTTP status.
		if status != http.StatusOK && status != http.StatusBadGateway {
			_, _ = io.WriteString(w, `{"error":{"message":"primary unavailable","code":"rate_limit"}}`)
			return
		}
		_, _ = io.WriteString(w, reply)
	}))
	t.Cleanup(primary.Close)
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		fallbackCalls <- upstreamCall{r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("X-Provider-Key"), string(body)}
		if strings.Contains(string(body), `"stream":true`) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, `data: {"id":"chat-1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","content":"delivered"}}]}

data: {"id":"chat-1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":4,"total_tokens":14}}

data: [DONE]

`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, reply)
	}))
	t.Cleanup(backup.Close)
	ch := model.Channel{Type: constant.ChannelTypeOpenAI, Name: "primary", Group: "default", Models: product,
		BaseURL: &primary.URL, Key: "primary-key", FallbackEnabled: true, FallbackBaseURL: backup.URL + "/backup", FallbackKey: "backup-key",
		ModelMapping:      common.GetPointer(`{"endpoint-test-v1":"upstream-model"}`),
		HeaderOverride:    common.GetPointer(`{"Authorization":"Bearer primary-static-key","X-Provider-Key":"{api_key}"}`),
		StatusCodeMapping: common.GetPointer(`{"429":"200"}`),
	}
	ch.SetSetting(dto.ChannelSettings{ModelGroupRatios: map[string]*float64{product: common.GetPointer(2.0)}})
	require.NoError(t, db.Create(&ch).Error)

	cases := []struct {
		status                int
		mapping, wantFallback string
	}{
		{http.StatusTooManyRequests, `{"endpoint-*":"wildcard","endpoint-test-v1":"backup-model","backup-model":"not-chained"}`, "backup-model"}, // 429 mapped to 200 still retries
		{http.StatusBadGateway, `{"different-source":"other"}`, "upstream-model"},                                                                // unmatched: inherit primary mapping
		{http.StatusServiceUnavailable, "", "upstream-model"},                                                                                    // legacy streaming fallback
		{http.StatusNoContent, `{"*":"other","endpoint-*":"backup-prefix"}`, "backup-prefix"},                                                    // sync chat requires 200
		{http.StatusOK, `{"endpoint-test-v1":"never-sent"}`, ""},
	}
	for _, tc := range cases {
		status := tc.status
		ch.FallbackModelMapping = tc.mapping
		primaryStatus.Store(int32(status))
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		body := `{"model":"endpoint-test-v1","messages":[{"role":"user","content":"hello"}]}`
		if status == http.StatusServiceUnavailable {
			body = `{"model":"endpoint-test-v1","messages":[{"role":"user","content":"hello"}],"stream":true}`
		}
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set("id", user.Id)
		c.Set("token_id", token.Id)
		c.Set("token_key", token.Key)
		c.Set("group", "default")
		c.Set("user_group", "default")
		c.Set("specific_channel_id", "1") // a channel's own backup works even when cross-channel retries are forbidden
		common.SetContextKey(c, constant.ContextKeyActivityGrants, []service.ActivityView{})
		common.SetContextKey(c, constant.ContextKeyUserSetting, dto.UserSetting{BillingPreference: "wallet_only"})
		session := service.BeginActivityConcurrencySession(c)
		require.Nil(t, middleware.SetupContextForSelectedChannel(c, &ch, product))
		Relay(c, types.RelayFormatOpenAI)
		session.Release()
		common.CleanupBodyStorage(c)
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		require.Contains(t, recorder.Body.String(), "delivered")
		assert.NotContains(t, recorder.Body.String(), "primary unavailable")
		if status == http.StatusServiceUnavailable {
			assert.Contains(t, recorder.Body.String(), "data: [DONE]")
		}
		require.Len(t, primaryCalls, 1)
		primaryCall := <-primaryCalls
		assert.Equal(t, "Bearer primary-static-key", primaryCall.auth)
		assert.Equal(t, "primary-key", primaryCall.templated)
		var primaryBody map[string]any
		require.NoError(t, common.UnmarshalJsonStr(primaryCall.body, &primaryBody))
		assert.Equal(t, "upstream-model", primaryBody["model"])
		if tc.wantFallback == "" {
			require.Empty(t, fallbackCalls)
			continue
		}
		require.Len(t, fallbackCalls, 1)
		call := <-fallbackCalls
		assert.Equal(t, "/backup/v1/chat/completions", call.path)
		assert.Equal(t, "Bearer backup-key", call.auth)
		assert.Equal(t, "backup-key", call.templated)
		var fallbackBody map[string]any
		require.NoError(t, common.UnmarshalJsonStr(call.body, &fallbackBody))
		primaryBody["model"] = tc.wantFallback
		assert.Equal(t, primaryBody, fallbackBody)
	}
	var rows []model.Log
	require.NoError(t, db.Where("type = ?", model.LogTypeConsume).Order("id").Find(&rows).Error)
	require.Len(t, rows, len(cases))
	const charge = (10 + 4) * 2
	for i, row := range rows {
		assert.Equal(t, charge, row.Quota)
		assert.Equal(t, ch.Id, row.ChannelId)
		assert.Equal(t, product, row.ModelName)
		assert.Equal(t, "default", row.Group)
		if cases[i].wantFallback != "" {
			assert.Contains(t, row.Other, `"channel_endpoint_fallback":true`)
			assert.Empty(t, row.UpstreamRequestId)
		} else {
			assert.NotContains(t, row.Other, "channel_endpoint_fallback")
		}
	}
	require.NoError(t, db.First(&ch, ch.Id).Error)
	require.NoError(t, db.First(&user, user.Id).Error)
	require.NoError(t, db.First(&token, token.Id).Error)
	assert.EqualValues(t, len(cases)*charge, ch.UsedQuota)
	assert.Equal(t, len(cases), user.RequestCount)
	assert.Equal(t, balance-len(cases)*charge, user.Quota)
	assert.Equal(t, balance-len(cases)*charge, token.RemainQuota)
}

func TestChannelProbeReportsTheLastAttemptedEndpoint(t *testing.T) {
	db := setupProcessChannelErrorDB(t)
	require.NoError(t, db.AutoMigrate(&model.ActivityGrant{}))
	user := model.User{Username: "probe-user", Group: "default"}
	require.NoError(t, db.Create(&user).Error)
	service.InitHttpClient()
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "primary unavailable", http.StatusServiceUnavailable)
	}))
	t.Cleanup(primary.Close)
	var backupCalls atomic.Int32
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		backupCalls.Add(1)
		assert.Equal(t, "Bearer probe-backup-key", r.Header.Get("Authorization"))
		var request dto.GeneralOpenAIRequest
		if assert.NoError(t, common.DecodeJson(r.Body, &request)) {
			assert.Equal(t, "probe-backup-model", request.Model)
		}
		http.Error(w, "backup rejected key", http.StatusUnauthorized)
	}))
	t.Cleanup(backup.Close)
	ch := &model.Channel{Id: 7, Type: constant.ChannelTypeOpenAI, BaseURL: &primary.URL, Key: "probe-primary-key", FallbackBaseURL: backup.URL, FallbackKey: "probe-backup-key"}
	result := testChannel(context.Background(), ch, user.Id, "probe-model", "", false)
	require.NotNil(t, result.newAPIError)
	assert.Equal(t, http.StatusServiceUnavailable, result.newAPIError.StatusCode)
	assert.Zero(t, backupCalls.Load())
	ch.FallbackEnabled = true
	ch.FallbackModelMapping = `{"probe-model":"probe-backup-model"}` // no primary mapping required
	result = testChannel(context.Background(), ch, user.Id, "probe-model", "", false)
	require.NotNil(t, result.newAPIError)
	assert.Equal(t, http.StatusUnauthorized, result.newAPIError.StatusCode)
	assert.EqualValues(t, 1, backupCalls.Load())
}

func TestChannelEndpointFallbackRequiresUncommittedHTTPRejection(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		status, frames           int
		written, canceled, retry bool
	}{
		{name: "local error", status: 0},
		{name: "already accepted", status: http.StatusAccepted},
		{name: "upstream produced a frame", status: http.StatusBadGateway, frames: 1},
		{name: "client response committed", status: http.StatusBadGateway, written: true},
		{name: "client disconnected", status: http.StatusBadGateway, canceled: true},
		{name: "rejected before output", status: http.StatusUnauthorized, retry: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil).WithContext(ctx)
			if tc.written {
				c.Writer.Flush()
			}
			if tc.canceled {
				cancel()
			}
			info := &relaycommon.RelayInfo{ReceivedResponseCount: tc.frames, ChannelMeta: &relaycommon.ChannelMeta{ChannelId: 12, UpstreamStatusCode: tc.status}}
			assert.Equal(t, tc.retry, info.TryChannelFallback(c, "https://backup.example", "backup-key"))
			if tc.retry {
				assert.False(t, info.TryChannelFallback(c, "https://backup.example", "backup-key"), "ordinary retries cannot repeatedly invoke the same backup")
			}
		})
	}
}
