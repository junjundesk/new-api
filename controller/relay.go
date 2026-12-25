package controller

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/QuantumNous/new-api/relay"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	hosttypes "github.com/QuantumNous/new-api/types"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/samber/lo"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

func relayHandler(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	var err *types.NewAPIError
	switch info.RelayMode {
	case relayconstant.RelayModeImagesGenerations, relayconstant.RelayModeImagesEdits:
		err = relay.ImageHelper(c, info)
	case relayconstant.RelayModeAudioSpeech:
		fallthrough
	case relayconstant.RelayModeAudioTranslation:
		fallthrough
	case relayconstant.RelayModeAudioTranscription:
		err = relay.AudioHelper(c, info)
	case relayconstant.RelayModeRerank:
		err = relay.RerankHelper(c, info)
	case relayconstant.RelayModeEmbeddings:
		err = relay.EmbeddingHelper(c, info)
	case relayconstant.RelayModeResponses, relayconstant.RelayModeResponsesCompact:
		err = relay.ResponsesHelper(c, info)
	case relayconstant.RelayModeAlphaSearch:
		err = relay.AlphaSearchHelper(c, info)
	default:
		err = relay.TextHelper(c, info)
	}
	return err
}

func geminiRelayHandler(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	var err *types.NewAPIError
	if strings.Contains(c.Request.URL.Path, "embed") {
		err = relay.GeminiEmbeddingHandler(c, info)
	} else {
		err = relay.GeminiHelper(c, info)
	}
	return err
}

type relayAttemptOptions struct {
	reprice bool
	tokens  int
	meta    *types.TokenCountMeta
}

type relayAttemptResult struct {
	channel *model.Channel
	err     *types.NewAPIError
	// channelFailure marks an error returned by the upstream handler. Billing
	// and body-read errors also return a channel, but they are not channel
	// failures and must not disable or blame that channel.
	channelFailure bool
}

// runRelayAttempt executes one channel attempt: select channel, optionally
// reprice for the new model/group, prepare billing, then dispatch the relay.
func runRelayAttempt(c *gin.Context, relayFormat types.RelayFormat, relayInfo *relaycommon.RelayInfo,
	retryParam *service.RetryParam, opts relayAttemptOptions) (result relayAttemptResult) {
	if constant.StreamTimingSamplePercent > 0 {
		if timing := relaycommon.BeginStreamAttempt(c, relayFormat); timing != nil {
			defer func() {
				timing.Finish()
				channelID, status := 0, http.StatusOK
				if result.channel != nil {
					channelID = result.channel.Id
				}
				if result.err != nil {
					status = result.err.StatusCode
				}
				logger.LogInfo(c, timing.Summary(channelID, status))
			}()
		}
	}
	channel, channelErr := getChannel(c, relayInfo, retryParam)
	if channelErr != nil {
		return relayAttemptResult{err: channelErr}
	}
	addUsedChannel(c, channel.Id)

	if opts.reprice {
		// A fallback target can live in another group and use another model.
		// Channel settings must already describe the selected channel here,
		// otherwise group and channel-specific ratios would come from the
		// previous attempt.
		relayInfo.PriceData = hosttypes.PriceData{}
		relayInfo.TieredBillingSnapshot = nil
		relayInfo.BillingRequestInput = nil
		if _, priceErr := helper.ModelPriceHelper(c, relayInfo, opts.tokens, opts.meta); priceErr != nil {
			return relayAttemptResult{
				channel: channel,
				err:     types.NewError(priceErr, types.ErrorCodeModelPriceError, types.ErrOptionWithStatusCode(http.StatusBadRequest), types.ErrOptionWithSkipRetry()),
			}
		}
	}

	if billingErr := service.PrepareBillingForSelectedChannel(c, relayInfo); billingErr != nil {
		return relayAttemptResult{channel: channel, err: billingErr}
	}

	// Rebuild the provider request (including signatures, converted bodies and
	// multipart boundaries), but keep the channel selection and reservation.
	isStream, requestPath, modelName := relayInfo.IsStream, relayInfo.RequestURLPath, relayInfo.OriginModelName
	contentType := c.Request.Header.Get("Content-Type")
	result = dispatchRelayRequest(c, relayFormat, relayInfo, channel)
	if result.err == nil || !result.channelFailure {
		return result
	}
	baseURL, key, enabled := channel.GetFallbackEndpoint()
	if !enabled || types.IsSkipRetryError(service.NormalizeViolationFeeError(result.err)) || !relayInfo.TryChannelFallback(c, baseURL, key) {
		return result
	}
	logger.LogWarn(c, fmt.Sprintf("渠道 #%d 主上游返回 HTTP %d，使用渠道兜底地址重试", channel.Id, relayInfo.UpstreamStatusCode))
	service.ReportBaseURLFailure(channel.Id, relayInfo.ChannelBaseUrl)
	relayInfo.IsStream, relayInfo.RequestURLPath, relayInfo.OriginModelName = isStream, requestPath, modelName
	relayInfo.LastError = result.err
	relayInfo.RetryIndex++
	if contentType != "" {
		c.Request.Header.Set("Content-Type", contentType)
	}
	return dispatchRelayRequest(c, relayFormat, relayInfo, channel)
}

func dispatchRelayRequest(c *gin.Context, relayFormat types.RelayFormat, relayInfo *relaycommon.RelayInfo, channel *model.Channel) relayAttemptResult {
	// Every attempt rebuilds the provider request from the client's original format.
	relayInfo.ResetReasoningEffortForAttempt()
	relayInfo.RequestConversionChain = append(relayInfo.RequestConversionChain[:0], relayFormat)
	relayInfo.FinalRequestRelayFormat = ""
	bodyStorage, bodyErr := common.GetBodyStorage(c)
	if bodyErr != nil {
		// Ensure consistent 413 for oversized bodies even when error occurs later (e.g., retry path)
		if common.IsRequestBodyTooLargeError(bodyErr) || errors.Is(bodyErr, common.ErrRequestBodyTooLarge) {
			return relayAttemptResult{channel: channel, err: types.NewErrorWithStatusCode(bodyErr, types.ErrorCodeReadRequestBodyFailed, http.StatusRequestEntityTooLarge, types.ErrOptionWithSkipRetry())}
		}
		return relayAttemptResult{channel: channel, err: types.NewErrorWithStatusCode(bodyErr, types.ErrorCodeReadRequestBodyFailed, http.StatusBadRequest, types.ErrOptionWithSkipRetry())}
	}
	c.Request.Body = io.NopCloser(bodyStorage)

	var relayErr *types.NewAPIError
	switch relayFormat {
	case types.RelayFormatOpenAIRealtime:
		relayErr = relay.WssHelper(c, relayInfo)
	case types.RelayFormatClaude:
		relayErr = relay.ClaudeHelper(c, relayInfo)
	case types.RelayFormatGemini:
		relayErr = geminiRelayHandler(c, relayInfo)
	default:
		relayErr = relayHandler(c, relayInfo)
	}
	return relayAttemptResult{channel: channel, err: relayErr, channelFailure: relayErr != nil}
}

func Relay(c *gin.Context, relayFormat types.RelayFormat) {

	requestId := c.GetString(common.RequestIdKey)
	//group := common.GetContextKeyString(c, constant.ContextKeyUsingGroup)
	//originalModel := common.GetContextKeyString(c, constant.ContextKeyOriginalModel)

	var (
		newAPIError *types.NewAPIError
		ws          *websocket.Conn
	)

	if relayFormat == types.RelayFormatOpenAIRealtime {
		var err error
		ws, err = upgrader.Upgrade(c.Writer, c.Request, nil)
		if err != nil {
			helper.WssError(c, ws, types.NewError(err, types.ErrorCodeGetChannelFailed, types.ErrOptionWithSkipRetry()).ToOpenAIError())
			return
		}
		defer ws.Close()
	}

	defer func() {
		if newAPIError != nil {
			logger.LogError(c, fmt.Sprintf("relay error: %s", common.LocalLogPreview(newAPIError.Error())))
			service.ApplyErrorMapping(newAPIError)
			newAPIError.SetMessage(common.MessageWithRequestId(newAPIError.Error(), requestId))
			switch relayFormat {
			case types.RelayFormatOpenAIRealtime:
				helper.WssError(c, ws, newAPIError.ToOpenAIError())
			case types.RelayFormatClaude:
				c.JSON(newAPIError.StatusCode, gin.H{
					"type":  "error",
					"error": newAPIError.ToClaudeError(),
				})
			default:
				c.JSON(newAPIError.StatusCode, gin.H{
					"error": newAPIError.ToOpenAIError(),
				})
			}
		}
	}()

	request, err := helper.GetAndValidateRequest(c, relayFormat)
	if err != nil {
		// Map "request body too large" to 413 so clients can handle it correctly
		if common.IsRequestBodyTooLargeError(err) || errors.Is(err, common.ErrRequestBodyTooLarge) {
			newAPIError = types.NewErrorWithStatusCode(err, types.ErrorCodeReadRequestBodyFailed, http.StatusRequestEntityTooLarge, types.ErrOptionWithSkipRetry())
		} else {
			newAPIError = types.NewError(err, types.ErrorCodeInvalidRequest)
		}
		return
	}

	relaycommon.MarkIngressStage(c, relaycommon.IngressStageParsed)

	relayInfo, err := relaycommon.GenRelayInfo(c, relayFormat, request, ws)
	if err != nil {
		newAPIError = types.NewError(err, types.ErrorCodeGenRelayInfoFailed)
		return
	}

	relayInfo.Fallback = helper.BuildFallbackState(c, relayInfo)

	if !relayInfo.IsStream {
		billingGroup := common.GetContextKeyString(c, constant.ContextKeyAutoGroup)
		if billingGroup == "" {
			billingGroup = relayInfo.TokenGroup
		}
		if common.IsNonStreamingForbidden(billingGroup) {
			logger.LogWarn(c, fmt.Sprintf("分组 %s 禁止非流式请求，已拒绝", billingGroup))
			newAPIError = types.NewErrorWithStatusCode(
				fmt.Errorf("非流式请求已被禁止，请使用流式 (stream) 访问该分组"),
				types.ErrorCodeAccessDenied,
				http.StatusForbidden,
				types.ErrOptionWithSkipRetry(),
			)
			return
		}
	}

	needSensitiveCheck := setting.ShouldCheckPromptSensitive()
	needCountToken := constant.CountToken
	// Avoid building huge CombineText (strings.Join) when token counting and sensitive check are both disabled.
	var meta *types.TokenCountMeta
	if needSensitiveCheck || needCountToken {
		meta = request.GetTokenCountMeta()
	} else {
		meta = fastTokenCountMetaForPricing(request)
	}

	if needSensitiveCheck && meta != nil {
		contains, words := service.CheckSensitiveText(meta.CombineText)
		if contains {
			logger.LogWarn(c, fmt.Sprintf("user sensitive words detected: %s", strings.Join(words, ", ")))
			newAPIError = types.NewError(err, types.ErrorCodeSensitiveWordsDetected)
			return
		}
	}

	tokens, err := service.EstimateRequestToken(c, meta, relayInfo)
	if err != nil {
		newAPIError = types.NewError(err, types.ErrorCodeCountTokenFailed)
		return
	}

	relayInfo.SetEstimatePromptTokens(tokens)
	relaycommon.MarkIngressStage(c, relaycommon.IngressStageTokens)

	priceData, err := helper.ModelPriceHelper(c, relayInfo, tokens, meta)
	if err != nil {
		newAPIError = types.NewError(err, types.ErrorCodeModelPriceError, types.ErrOptionWithStatusCode(http.StatusBadRequest))
		return
	}

	// common.SetContextKey(c, constant.ContextKeyTokenCountMeta, meta)

	if priceData.FreeModel {
		logger.LogInfo(c, fmt.Sprintf("模型 %s 免费，跳过预扣费", relayInfo.OriginModelName))
	} else {
		newAPIError = service.PreConsumeBilling(c, priceData.QuotaToPreConsume, relayInfo)
		if newAPIError != nil {
			return
		}
	}

	relaycommon.MarkIngressStage(c, relaycommon.IngressStageBilled)

	defer func() {
		// Only return quota if downstream failed and quota was actually pre-consumed
		if newAPIError != nil {
			newAPIError = service.NormalizeViolationFeeError(newAPIError)
			if relayInfo.Billing != nil {
				relayInfo.Billing.Refund(c)
			}
			service.ChargeViolationFeeIfNeeded(c, relayInfo, newAPIError)
		}
	}()

	retryParam := &service.RetryParam{
		Ctx:         c,
		TokenGroup:  relayInfo.TokenGroup,
		ModelName:   relayInfo.OriginModelName,
		RequestPath: c.Request.URL.Path,
		Retry:       common.GetPointer(0),
	}
	retryLimit := relayRetryLimit(c, relayInfo)
	relayInfo.RetryIndex = 0
	relayInfo.LastError = nil

	baseURLChannelID := 0
	for ; retryParam.GetRetry() <= retryLimit; retryParam.IncreaseRetry() {
		relayInfo.RetryIndex = retryParam.GetRetry()
		attemptStart := time.Now()
		result := runRelayAttempt(c, relayFormat, relayInfo, retryParam, relayAttemptOptions{})
		if result.err == nil {
			// A previous failed attempt must not make the outer error/refund
			// defers run after a successful streamed retry.
			newAPIError = nil
			relayInfo.LastError = nil
			if ttfb := relayInfo.FirstResponseTime.Sub(attemptStart); ttfb > 0 && !relayInfo.UsingChannelFallback {
				service.ReportBaseURLSuccess(relayInfo.ChannelId, relayInfo.ChannelBaseUrl, ttfb)
			}
			return
		}
		newAPIError = result.err
		if result.channel == nil {
			logger.LogError(c, newAPIError.Error())
			break
		}
		if !result.channelFailure {
			break
		}
		channel := result.channel
		if channel.Id != baseURLChannelID {
			relayInfo.TriedBaseURLs = nil
			baseURLChannelID = channel.Id
		}

		newAPIError = service.NormalizeViolationFeeError(newAPIError)
		relayInfo.LastError = newAPIError

		// 这次失败之后是否还会继续尝试（候选回退或渠道级重试）。用户侧日志
		// 只保留该请求最终结果，被后续尝试取代的中间失败对用户隐藏。
		failoverToNextCandidate := helper.ShouldFailoverToNextModelCandidate(c, relayInfo, newAPIError)
		continueAfterThisAttempt := failoverToNextCandidate
		if !continueAfterThisAttempt && retryParam.GetRetry() < retryLimit {
			continueAfterThisAttempt = shouldRetry(c, newAPIError, retryLimit-retryParam.GetRetry())
		}
		// 已经向客户端输出内容，或上游已经返回过数据/usage 时不再重试：
		// 重发会拼接重复内容，并让上游对已经产生的那部分重复计费。
		if failoverToNextCandidate || continueAfterThisAttempt {
			if relayAttemptProducedOutput(c, relayInfo) {
				failoverToNextCandidate = false
				continueAfterThisAttempt = false
			}
		}

		// 模型映射配置了多个候选模型时，先在同一渠道内换下一个候选重试，
		// 候选全部用尽后再回到常规的渠道级重试。候选进度按渠道记录，
		// 换到其它渠道时自动从第一个候选重新开始。
		if failoverToNextCandidate && helper.AdvanceModelCandidate(relayInfo) {
			processChannelError(c, relayInfo, *types.NewChannelError(channel.Id, channel.Type, channel.Name, channel.ChannelInfo.IsMultiKey, common.GetContextKeyString(c, constant.ContextKeyChannelKey), channel.GetAutoBan()), newAPIError, true)
			logger.LogInfo(c, fmt.Sprintf("模型映射候选失败，切换下一个候选模型（channel #%d）：%s -> %s", channel.Id, relayInfo.UpstreamModelName, helper.CurrentModelCandidate(relayInfo)))
			retryParam.SetPinnedChannel(channel)
			retryParam.ResetRetryNextTry()
			continue
		}

		// 同一渠道配置了多个 API 地址时，先在同一渠道内换地址重试；此时不记录
		// 渠道错误也不触发渠道级禁用，避免单个地址故障连带禁用整个渠道。
		if !failoverToNextCandidate && tryFailoverChannelBaseURL(c, relayInfo, channel, newAPIError, retryParam) {
			continue
		}

		processChannelError(c, relayInfo, *types.NewChannelError(channel.Id, channel.Type, channel.Name, channel.ChannelInfo.IsMultiKey, common.GetContextKeyString(c, constant.ContextKeyChannelKey), channel.GetAutoBan()), newAPIError, continueAfterThisAttempt)
		retryParam.ClearPinnedChannel()

		if !continueAfterThisAttempt {
			break
		}
	}

	if newAPIError != nil && helper.ShouldTryFallback(c, relayInfo, newAPIError) {
		lastErr, used := runFallbackAttempts(c, relayFormat, relayInfo, tokens, meta)
		if used {
			// 成功的兜底请求必须清掉错误，否则外层 defer 会退款。
			newAPIError = nil
			relayInfo.LastError = nil
			return
		}
		if lastErr != nil {
			newAPIError = lastErr
			relayInfo.LastError = lastErr
		}
	}

	useChannel := c.GetStringSlice("use_channel")
	if len(useChannel) > 1 {
		retryLogStr := fmt.Sprintf("重试：%s", strings.Trim(strings.Join(strings.Fields(fmt.Sprint(useChannel)), "->"), "[]"))
		logger.LogInfo(c, retryLogStr)
	}
	if newAPIError != nil {
		gopool.Go(func() {
			perfmetrics.RecordRelaySample(relayInfo, perfmetrics.RelaySampleInput{})
		})
	}
}

var upgrader = websocket.Upgrader{
	Subprotocols: []string{"realtime"}, // WS 握手支持的协议，如果有使用 Sec-WebSocket-Protocol，则必须在此声明对应的 Protocol TODO add other protocol
	CheckOrigin: func(r *http.Request) bool {
		return true // 允许跨域
	},
}

func addUsedChannel(c *gin.Context, channelId int) {
	useChannel := c.GetStringSlice("use_channel")
	useChannel = append(useChannel, fmt.Sprintf("%d", channelId))
	c.Set("use_channel", useChannel)
}

// relayRetryLimit bounds retries for the current request. A channel chain needs
// one full retry budget per candidate group; for a models-type chain the
// candidates are only the rows that provide the request model (mapping already
// applied, matching the selection path).
func relayRetryLimit(c *gin.Context, info *relaycommon.RelayInfo) int {
	maxRetry := common.RetryTimes
	modelName := ""
	if info != nil {
		modelName = info.OriginModelName
	}
	groups, isChain, err := service.GetRequestChannelChainGroups(c, modelName)
	if isChain && err == nil && len(groups) > 0 {
		chainLimit := len(groups) * (common.RetryTimes + 1)
		if chainLimit > maxRetry {
			maxRetry = chainLimit
		}
	}
	return maxRetry
}

func fastTokenCountMetaForPricing(request dto.Request) *types.TokenCountMeta {
	if request == nil {
		return &types.TokenCountMeta{}
	}
	meta := &types.TokenCountMeta{
		TokenType: types.TokenTypeTokenizer,
	}
	switch r := request.(type) {
	case *dto.GeneralOpenAIRequest:
		maxCompletionTokens := lo.FromPtrOr(r.MaxCompletionTokens, uint(0))
		maxTokens := lo.FromPtrOr(r.MaxTokens, uint(0))
		if maxCompletionTokens > maxTokens {
			meta.MaxTokens = int(maxCompletionTokens)
		} else {
			meta.MaxTokens = int(maxTokens)
		}
	case *dto.OpenAIResponsesRequest:
		meta.MaxTokens = int(lo.FromPtrOr(r.MaxOutputTokens, uint(0)))
	case *dto.ClaudeRequest:
		meta.MaxTokens = int(lo.FromPtr(r.MaxTokens))
	case *dto.ImageRequest:
		// Pricing for image requests depends on ImagePriceRatio; safe to compute even when CountToken is disabled.
		return r.GetTokenCountMeta()
	default:
		// Best-effort: leave CombineText empty to avoid large allocations.
	}
	return meta
}

func getChannel(c *gin.Context, info *relaycommon.RelayInfo, retryParam *service.RetryParam) (*model.Channel, *types.NewAPIError) {
	if info.ChannelMeta == nil {
		autoBan := c.GetBool("auto_ban")
		autoBanInt := 1
		if !autoBan {
			autoBanInt = 0
		}
		// 不重新选渠道：分组沿用当前上下文，活动限流检查幂等（同组不重复计数/占用）。
		if limitErr := service.ActivityLimitGuard(c, ""); limitErr != nil {
			return nil, activityLimitToAPIError(limitErr)
		}
		if selected, ok := common.GetContextKeyType[*model.Channel](c, constant.ContextKeySelectedChannel); ok && selected != nil {
			return selected, nil
		}
		return &model.Channel{
			Id:      c.GetInt("channel_id"),
			Type:    c.GetInt("channel_type"),
			Name:    c.GetString("channel_name"),
			AutoBan: &autoBanInt,
		}, nil
	}
	channel, selectGroup, err := service.CacheGetRandomSatisfiedChannel(retryParam)
	if err != nil {
		if errors.Is(err, service.ErrChannelChainModelNotAvailable) {
			return nil, types.NewError(fmt.Errorf("%s", i18n.T(c, i18n.MsgChannelChainModelNotAvailable, map[string]any{"Model": info.OriginModelName})), types.ErrorCodeModelNotFound, types.ErrOptionWithSkipRetry())
		}
		return nil, types.NewError(fmt.Errorf("获取分组 %s 下模型 %s 的可用渠道失败（retry）: %s", selectGroup, info.OriginModelName, err.Error()), types.ErrorCodeGetChannelFailed, types.ErrOptionWithSkipRetry())
	}
	if channel == nil {
		return nil, types.NewError(fmt.Errorf("分组 %s 下模型 %s 的可用渠道不存在（retry）", selectGroup, info.OriginModelName), types.ErrorCodeGetChannelFailed, types.ErrOptionWithSkipRetry())
	}

	newAPIError := middleware.SetupContextForSelectedChannel(c, channel, info.OriginModelName)
	if newAPIError != nil {
		return nil, newAPIError
	}
	// 重试/跨组 fallback/auto 换组后实际分组可能变化：对新分组各检查一次，同组不重复。
	if limitErr := service.ActivityLimitGuard(c, selectGroup); limitErr != nil {
		return nil, activityLimitToAPIError(limitErr)
	}
	info.PriceData.GroupRatioInfo = helper.HandleGroupRatio(c, info)
	return channel, nil
}

// activityLimitToAPIError 把活动限流拒绝转换为 relay 错误：不重试（重试仍会被拒），
// 状态码保持 429（额度用尽）或 503（暂时无法验证限制）。
func activityLimitToAPIError(limitErr *service.ActivityLimitError) *types.NewAPIError {
	return types.NewError(limitErr, types.ErrorCode(limitErr.Code),
		types.ErrOptionWithStatusCode(limitErr.StatusCode), types.ErrOptionWithSkipRetry())
}

func shouldRetry(c *gin.Context, openaiErr *types.NewAPIError, retryTimes int) bool {
	if openaiErr == nil {
		return false
	}
	// 客户端已断开时重试没有意义，还会放大上游计费。
	if c != nil && c.Request != nil && c.Request.Context().Err() != nil {
		return false
	}
	if service.ShouldSkipRetryAfterChannelAffinityFailure(c) {
		return false
	}
	if c != nil && common.GetContextKeyInt(c, constant.ContextKeyExternalKeyID) != 0 {
		return false
	}
	if types.IsChannelError(openaiErr) {
		return true
	}
	if types.IsSkipRetryError(openaiErr) {
		return false
	}
	if retryTimes <= 0 {
		return false
	}
	if _, ok := c.Get("specific_channel_id"); ok {
		return false
	}
	code := openaiErr.StatusCode
	if code >= 200 && code < 300 {
		return false
	}
	if code < 100 || code > 599 {
		return true
	}
	if operation_setting.IsAlwaysSkipRetryCode(openaiErr.GetErrorCode()) {
		return false
	}
	return operation_setting.ShouldRetryByStatusCode(code)
}

// relayAttemptProducedOutput 报告本次请求是否已经产生不可回滚的输出：
// 已向客户端写出字节，或已从上游收到过流式数据（上游可能已经据此计费）。
// 命中时禁止重试，避免重复输出与重复计费。
func relayAttemptProducedOutput(c *gin.Context, info *relaycommon.RelayInfo) bool {
	if c != nil && c.Writer != nil && c.Writer.Written() {
		return true
	}
	return info != nil && (info.SendResponseCount > 0 || info.ReceivedResponseCount > 0)
}

// tryFailoverChannelBaseURL 在同一渠道内切换到下一个可用 API 地址重试。
// 只有渠道级错误才换地址；换地址后由分发器读取地址覆盖键，下一次尝试直接使用。
func tryFailoverChannelBaseURL(c *gin.Context, relayInfo *relaycommon.RelayInfo, channel *model.Channel, newAPIError *types.NewAPIError, retryParam *service.RetryParam) bool {
	if newAPIError == nil || !types.IsChannelError(newAPIError) || relayInfo.UsingChannelFallback {
		return false
	}
	current := relayInfo.ChannelBaseUrl
	if current == "" {
		return false
	}
	service.ReportBaseURLFailure(channel.Id, current)
	if relayAttemptProducedOutput(c, relayInfo) || (c.Request != nil && c.Request.Context().Err() != nil) {
		return false
	}
	tried := relayInfo.TriedBaseURLs
	alreadyTried := false
	for _, item := range tried {
		if item == current {
			alreadyTried = true
			break
		}
	}
	if !alreadyTried {
		tried = append(tried, current)
	}
	relayInfo.TriedBaseURLs = tried
	next, ok := service.NextBaseURL(channel.Id, current, tried)
	if !ok {
		return false
	}
	common.SetContextKey(c, constant.ContextKeyChannelBaseURLOverride, next)
	retryParam.SetPinnedChannel(channel)
	retryParam.ResetRetryNextTry()
	logger.LogInfo(c, fmt.Sprintf("渠道 #%d 地址 %s 请求失败，切换备用地址 %s 重试", channel.Id, current, next))
	return true
}

// processChannelError 记录渠道错误并视情况禁用渠道。errorLogAdminOnly 置位时
// 错误日志仅管理员可见：该次失败已被同一请求的后续尝试取代，用户侧的日志列表
// 只保留这次请求的最终结果（成功消费日志或最后一次失败日志）。
func processChannelError(c *gin.Context, info *relaycommon.RelayInfo, channelError types.ChannelError, err *types.NewAPIError, errorLogAdminOnly bool) {
	logger.LogError(c, fmt.Sprintf("channel error (channel #%d, status code: %d): %s", channelError.ChannelId, err.StatusCode, common.LocalLogPreview(err.Error())))
	// 不要使用context获取渠道信息，异步处理时可能会出现渠道信息不一致的情况
	// do not use context to get channel info, there may be inconsistent channel info when processing asynchronously
	usingFallback := common.GetContextKeyBool(c, constant.ContextKeyUsingChannelFallback)
	// A bad backup credential is not a bad primary key (or key-pool member).
	if !usingFallback && service.ShouldDisableChannel(err) && channelError.AutoBan {
		gopool.Go(func() {
			service.DisableChannel(channelError, err.ErrorWithStatusCode())
		})
	}

	if constant.ErrorLogEnabled && types.IsRecordErrorLog(err) {
		// 保存错误日志到mysql中
		userId := c.GetInt("id")
		tokenName := c.GetString("token_name")
		modelName := c.GetString("original_model")
		tokenId := c.GetInt("token_id")
		userGroup := c.GetString("group")
		channelId := c.GetInt("channel_id")
		other := make(map[string]interface{})
		if c.Request != nil && c.Request.URL != nil {
			other["request_path"] = c.Request.URL.Path
		}
		other["error_type"] = err.GetErrorType()
		other["error_code"] = err.GetErrorCode()
		other["status_code"] = err.StatusCode
		other["channel_id"] = channelId
		other["channel_name"] = c.GetString("channel_name")
		other["channel_type"] = c.GetInt("channel_type")
		adminInfo := make(map[string]interface{})
		adminInfo["use_channel"] = c.GetStringSlice("use_channel")
		if usingFallback {
			adminInfo["channel_endpoint_fallback"] = true
		}
		isMultiKey := common.GetContextKeyBool(c, constant.ContextKeyChannelIsMultiKey)
		if isMultiKey {
			adminInfo["is_multi_key"] = true
			adminInfo["multi_key_index"] = common.GetContextKeyInt(c, constant.ContextKeyChannelMultiKeyIndex)
		}
		service.AppendChannelAffinityAdminInfo(c, adminInfo)
		if info != nil {
			service.AppendFallbackInfo(other, adminInfo, info.Fallback)
			service.AppendReasoningEffort(other, info)
			// The ingress format alone is not evidence of a native upstream request
			// when route matching or conversion failed before dispatch.
			if len(info.RequestConversionChain) > 1 || (info.ChannelMeta != nil && info.UpstreamStatusCode != 0) {
				service.AppendRequestConversionChain(info, other)
			}
		}
		if mappedStatus, mappedMessage, matched := operation_setting.MatchErrorMapping(err.StatusCode, err.Error()); matched {
			other["mapped_error"] = fmt.Sprintf("status_code=%d, %s", mappedStatus, mappedMessage)
			other["mapped_status_code"] = mappedStatus
			adminInfo["error_mapped"] = true
		}
		other["admin_info"] = adminInfo
		startTime := common.GetContextKeyTime(c, constant.ContextKeyRequestStartTime)
		if startTime.IsZero() {
			startTime = time.Now()
		}
		useTimeSeconds := int(time.Since(startTime).Seconds())
		model.RecordErrorLog(c, model.RecordErrorLogParams{
			UserId:         userId,
			ChannelId:      channelId,
			ModelName:      modelName,
			TokenName:      tokenName,
			Content:        err.MaskSensitiveErrorWithStatusCode(),
			TokenId:        tokenId,
			UseTimeSeconds: useTimeSeconds,
			IsStream:       common.GetContextKeyBool(c, constant.ContextKeyIsStream),
			Group:          userGroup,
			Other:          other,
			AdminOnly:      errorLogAdminOnly,
		})
	}

}

func RelayMidjourney(c *gin.Context) {
	relayInfo, err := relaycommon.GenRelayInfo(c, types.RelayFormatMjProxy, nil, nil)

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"description": fmt.Sprintf("failed to generate relay info: %s", err.Error()),
			"type":        "upstream_error",
			"code":        4,
		})
		return
	}

	var mjErr *taskdto.MidjourneyResponse
	switch relayInfo.RelayMode {
	case relayconstant.RelayModeMidjourneyNotify:
		mjErr = relay.RelayMidjourneyNotify(c)
	case relayconstant.RelayModeMidjourneyTaskFetch, relayconstant.RelayModeMidjourneyTaskFetchByCondition:
		mjErr = relay.RelayMidjourneyTask(c, relayInfo.RelayMode)
	case relayconstant.RelayModeMidjourneyTaskImageSeed:
		mjErr = relay.RelayMidjourneyTaskImageSeed(c)
	case relayconstant.RelayModeSwapFace:
		mjErr = relay.RelaySwapFace(c, relayInfo)
	default:
		mjErr = relay.RelayMidjourneySubmit(c, relayInfo)
	}
	//err = relayMidjourneySubmit(c, relayMode)
	log.Println(mjErr)
	if mjErr != nil {
		statusCode := http.StatusBadRequest
		if mjErr.Code == 30 {
			mjErr.Result = "当前分组负载已饱和，请稍后再试，或升级账户以提升服务质量。"
			statusCode = http.StatusTooManyRequests
		}
		rawDescription := fmt.Sprintf("%s %s", mjErr.Description, mjErr.Result)
		channelId := c.GetInt("channel_id")
		logger.LogError(c, fmt.Sprintf("relay error (channel #%d, status code %d): %s", channelId, statusCode, rawDescription))
		clientStatus, clientDescription, matched := operation_setting.MatchErrorMapping(statusCode, rawDescription)
		if !matched {
			clientStatus = statusCode
			clientDescription = rawDescription
		}
		c.JSON(clientStatus, gin.H{
			"description": clientDescription,
			"type":        "upstream_error",
			"code":        mjErr.Code,
		})
	}
}

func RelayNotImplemented(c *gin.Context) {
	err := types.OpenAIError{
		Message: "API not implemented",
		Type:    "new_api_error",
		Param:   "",
		Code:    "api_not_implemented",
	}
	c.JSON(http.StatusNotImplemented, gin.H{
		"error": err,
	})
}

func RelayNotFound(c *gin.Context) {
	err := types.OpenAIError{
		Message: fmt.Sprintf("Invalid URL (%s %s)", c.Request.Method, c.Request.URL.Path),
		Type:    "invalid_request_error",
		Param:   "",
		Code:    "",
	}
	c.JSON(http.StatusNotFound, gin.H{
		"error": err,
	})
}

func RelayTaskFetch(c *gin.Context) {
	relayInfo, err := relaycommon.GenRelayInfo(c, types.RelayFormatTask, nil, nil)
	if err != nil {
		c.JSON(http.StatusInternalServerError, &taskdto.TaskError{
			Code:       "gen_relay_info_failed",
			Message:    err.Error(),
			StatusCode: http.StatusInternalServerError,
		})
		return
	}
	if taskErr := relay.RelayTaskFetch(c, relayInfo.RelayMode); taskErr != nil {
		respondTaskError(c, taskErr)
	}
}

func RelayTask(c *gin.Context) {
	relayInfo, err := relaycommon.GenRelayInfo(c, types.RelayFormatTask, nil, nil)
	if err != nil {
		c.JSON(http.StatusInternalServerError, &taskdto.TaskError{
			Code:       "gen_relay_info_failed",
			Message:    err.Error(),
			StatusCode: http.StatusInternalServerError,
		})
		return
	}

	originEndpoint, taskErr := relay.ResolveOriginTask(c, relayInfo)
	if taskErr != nil {
		respondTaskError(c, taskErr)
		return
	}

	var result *relay.TaskSubmitResult
	defer func() {
		if taskErr != nil && relayInfo.Billing != nil {
			relayInfo.Billing.Refund(c)
		}
	}()

	retryParam := &service.RetryParam{
		Ctx:         c,
		TokenGroup:  relayInfo.TokenGroup,
		ModelName:   relayInfo.OriginModelName,
		RequestPath: c.Request.URL.Path,
		Retry:       common.GetPointer(0),
	}
	retryLimit := relayRetryLimit(c, relayInfo)

	for ; retryParam.GetRetry() <= retryLimit; retryParam.IncreaseRetry() {
		var channel *model.Channel

		if lockedCh, ok := relayInfo.LockedChannel.(*model.Channel); ok && lockedCh != nil {
			channel = lockedCh
			if setupErr := middleware.SetupContextForSelectedChannel(c, channel, relayInfo.OriginModelName); setupErr != nil {
				taskErr = service.TaskErrorWrapperLocal(setupErr.Err, "setup_locked_channel_failed", http.StatusInternalServerError)
				break
			}
			if originEndpoint != nil {
				relaycommon.UseChannelFallback(c, originEndpoint.BaseURL, originEndpoint.Key)
			}
			// 任务提交是 HTTP 期请求：并发槽只在本次 HTTP 请求期间持有，
			// 请求结束即释放，异步任务执行不再占用活动并发额度。
			if limitErr := service.ActivityLimitGuard(c, relayInfo.UsingGroup); limitErr != nil {
				taskErr = service.TaskErrorWrapperLocal(limitErr, limitErr.Code, limitErr.StatusCode)
				break
			}
		} else {
			var channelErr *types.NewAPIError
			channel, channelErr = getChannel(c, relayInfo, retryParam)
			if channelErr != nil {
				logger.LogError(c, channelErr.Error())
				taskErr = service.TaskErrorWrapperLocal(channelErr.Err, "get_channel_failed", http.StatusInternalServerError)
				break
			}
		}

		addUsedChannel(c, channel.Id)
		bodyStorage, bodyErr := common.GetBodyStorage(c)
		if bodyErr != nil {
			if common.IsRequestBodyTooLargeError(bodyErr) || errors.Is(bodyErr, common.ErrRequestBodyTooLarge) {
				taskErr = service.TaskErrorWrapperLocal(bodyErr, "read_request_body_failed", http.StatusRequestEntityTooLarge)
			} else {
				taskErr = service.TaskErrorWrapperLocal(bodyErr, "read_request_body_failed", http.StatusBadRequest)
			}
			break
		}
		c.Request.Body = io.NopCloser(bodyStorage)

		result, taskErr = relay.RelayTaskSubmit(c, relayInfo, channel)
		if taskErr == nil {
			break
		}

		if taskErr.LocalError {
			break
		}
		// Neither an ambiguous transport failure nor a malformed 2xx response is
		// evidence a job was rejected. Don't replay via another model/channel.
		canRetry := originEndpoint == nil && relayInfo.UpstreamStatusCode >= http.StatusMultipleChoices &&
			!relayAttemptProducedOutput(c, relayInfo) && c.Request.Context().Err() == nil
		apiErr := types.NewOpenAIError(taskErr.Error, types.ErrorCodeBadResponseStatusCode, taskErr.StatusCode)
		failoverToNextCandidate := canRetry && helper.ShouldFailoverToNextModelCandidate(c, relayInfo, apiErr)
		retryChannel := canRetry && shouldRetryTaskRelay(c, channel.Id, taskErr, retryLimit-retryParam.GetRetry())
		processChannelError(c, relayInfo,
			*types.NewChannelError(channel.Id, channel.Type, channel.Name, relayInfo.ChannelIsMultiKey,
				common.GetContextKeyString(c, constant.ContextKeyChannelKey), channel.GetAutoBan()),
			apiErr, failoverToNextCandidate || retryChannel)

		if failoverToNextCandidate && helper.AdvanceModelCandidate(relayInfo) {
			logger.LogInfo(c, fmt.Sprintf("模型映射候选失败，切换下一个候选模型（channel #%d）：%s -> %s", channel.Id, relayInfo.UpstreamModelName, helper.CurrentModelCandidate(relayInfo)))
			retryParam.SetPinnedChannel(channel)
			retryParam.ResetRetryNextTry()
			continue
		}
		retryParam.ClearPinnedChannel()
		if !retryChannel {
			break
		}
	}

	useChannel := c.GetStringSlice("use_channel")
	if len(useChannel) > 1 {
		retryLogStr := fmt.Sprintf("重试：%s", strings.Trim(strings.Join(strings.Fields(fmt.Sprint(useChannel)), "->"), "[]"))
		logger.LogInfo(c, retryLogStr)
	}

	// ── 成功：结算 + 日志 + 插入任务 ──
	if taskErr == nil {
		if settleErr := service.SettleBilling(c, relayInfo, result.Quota); settleErr != nil {
			common.SysError("settle task billing error: " + settleErr.Error())
		}
		service.LogTaskConsumption(c, relayInfo)

		task := model.InitTask(result.Platform, relayInfo)
		task.PrivateData.UpstreamTaskID = result.UpstreamTaskID
		task.PrivateData.BillingSource = relayInfo.BillingSource
		task.PrivateData.SubscriptionId = relayInfo.SubscriptionId
		task.PrivateData.TokenId = relayInfo.TokenId
		task.PrivateData.NodeName = common.NodeName
		task.PrivateData.RequestIP = common.RequestClientIP(c)
		task.PrivateData.CDNIPCandidates = common.RequestCDNIPCandidates(c)
		task.PrivateData.BillingContext = &model.TaskBillingContext{
			Version:           1,
			GroupRatioSource:  relayInfo.PriceData.GroupRatioInfo.Source,
			ChannelModelRatio: relayInfo.PriceData.GroupRatioInfo.ChannelModelRatio,
			ModelPrice:        relayInfo.PriceData.ModelPrice,
			GroupRatio:        relayInfo.PriceData.GroupRatioInfo.GroupRatio,
			ModelRatio:        relayInfo.PriceData.ModelRatio,
			OtherRatios:       relayInfo.PriceData.OtherRatios(),
			OriginModelName:   relayInfo.OriginModelName,
			PerCallBilling:    common.StringsContains(constant.TaskPricePatches, relayInfo.OriginModelName) || relayInfo.PriceData.UsePrice,
			ModelFreeRule:     relayInfo.PriceData.ModelFreeRule,
		}
		task.Quota = result.Quota
		task.Data = result.TaskData
		task.Action = relayInfo.Action
		if insertErr := task.Insert(); insertErr != nil {
			common.SysError("insert task error: " + insertErr.Error())
		}
	}

	if taskErr != nil && !c.Writer.Written() {
		respondTaskError(c, taskErr)
	}
}

// respondTaskError 统一输出 Task 错误响应（含错误码映射与 429 限流提示改写）
func respondTaskError(c *gin.Context, taskErr *taskdto.TaskError) {
	if !service.ApplyTaskErrorMapping(taskErr) {
		// 本地限流拒绝（活动 RPM/并发）说明的是额度而不是上游饱和，不改写文案。
		if taskErr.StatusCode == http.StatusTooManyRequests && !taskErr.LocalError {
			taskErr.Message = "当前分组上游负载已饱和，请稍后再试"
		}
	}
	c.JSON(taskErr.StatusCode, taskErr)
}

func shouldRetryTaskRelay(c *gin.Context, channelId int, taskErr *taskdto.TaskError, retryTimes int) bool {
	if taskErr == nil {
		return false
	}
	if service.ShouldSkipRetryAfterChannelAffinityFailure(c) {
		return false
	}
	if retryTimes <= 0 {
		return false
	}
	if _, ok := c.Get("specific_channel_id"); ok {
		return false
	}
	if taskErr.StatusCode == http.StatusTooManyRequests {
		return true
	}
	if taskErr.StatusCode == 307 {
		return true
	}
	if taskErr.StatusCode/100 == 5 {
		// 超时不重试
		if operation_setting.IsAlwaysSkipRetryStatusCode(taskErr.StatusCode) {
			return false
		}
		return true
	}
	if taskErr.StatusCode == http.StatusBadRequest {
		return false
	}
	if taskErr.StatusCode == 408 {
		// azure处理超时不重试
		return false
	}
	if taskErr.LocalError {
		return false
	}
	if taskErr.StatusCode/100 == 2 {
		return false
	}
	return true
}
