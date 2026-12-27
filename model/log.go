package model

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/types"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/gin-gonic/gin"

	"gorm.io/gorm"
)

func applyExplicitLogTextFilter(tx *gorm.DB, column string, value string) (*gorm.DB, error) {
	if value == "" {
		return tx, nil
	}
	if strings.Contains(value, "%") {
		condition, pattern, err := buildLogLikeCondition(column, value)
		if err != nil {
			return nil, err
		}
		return tx.Where(condition, pattern), nil
	}
	return tx.Where(column+" = ?", value), nil
}

func buildLogLikeCondition(column string, value string) (string, string, error) {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		pattern, err := sanitizeClickHouseLikePattern(value)
		if err != nil {
			return "", "", err
		}
		return column + " LIKE ?", pattern, nil
	}

	pattern, err := sanitizeLikePattern(value)
	if err != nil {
		return "", "", err
	}
	return column + " LIKE ? ESCAPE '!'", pattern, nil
}

func sanitizeClickHouseLikePattern(input string) (string, error) {
	input = strings.ReplaceAll(input, `\`, `\\`)
	input = strings.ReplaceAll(input, `_`, `\_`)

	if err := validateLikePattern(input); err != nil {
		return "", err
	}
	return input, nil
}

type Log struct {
	Id               int    `json:"id" gorm:"index:idx_created_at_id,priority:2;index:idx_user_id_id,priority:2"`
	UserId           int    `json:"user_id" gorm:"index;index:idx_user_id_id,priority:1"`
	CreatedAt        int64  `json:"created_at" gorm:"bigint;index:idx_created_at_id,priority:1;index:idx_created_at_type"`
	Type             int    `json:"type" gorm:"index:idx_created_at_type"`
	Content          string `json:"content"`
	Username         string `json:"username" gorm:"index;index:index_username_model_name,priority:2;default:''"`
	TokenName        string `json:"token_name" gorm:"index;default:''"`
	ModelName        string `json:"model_name" gorm:"index;index:index_username_model_name,priority:1;default:''"`
	Quota            int    `json:"quota" gorm:"default:0"`
	PromptTokens     int    `json:"prompt_tokens" gorm:"default:0"`
	CompletionTokens int    `json:"completion_tokens" gorm:"default:0"`
	UseTime          int    `json:"use_time" gorm:"default:0"`
	IsStream         bool   `json:"is_stream"`
	AdminOnly        bool   `json:"-"` // 仅管理员可见：同一请求中被后续尝试取代的中间失败记录
	ChannelId        int    `json:"channel" gorm:"index"`
	ChannelName      string `json:"channel_name" gorm:"->"`
	// ChannelGroups are the channel's current groups, resolved on admin reads
	// only; never stored with the log.
	ChannelGroups     []string `json:"channel_groups,omitempty" gorm:"-"`
	ExternalKeyID     int      `json:"external_key_id,omitempty" gorm:"not null;default:0"`
	TokenId           int      `json:"token_id" gorm:"default:0;index"`
	Group             string   `json:"group" gorm:"index"`
	Ip                string   `json:"ip" gorm:"index;default:''"`
	RequestId         string   `json:"request_id,omitempty" gorm:"type:varchar(64);index:idx_logs_request_id;default:''"`
	UpstreamRequestId string   `json:"upstream_request_id,omitempty" gorm:"type:varchar(128);index:idx_logs_upstream_request_id;default:''"`
	Other             string   `json:"other"`
}

// don't use iota, avoid change log type value
const (
	LogTypeUnknown = 0
	LogTypeTopup   = 1
	LogTypeConsume = 2
	LogTypeManage  = 3
	LogTypeSystem  = 4
	LogTypeError   = 5
	LogTypeRefund  = 6
	LogTypeLogin   = 7
)

func ensureLogRequestId(log *Log) {
	if log != nil && log.RequestId == "" {
		log.RequestId = common.NewRequestId()
	}
}

// resolveLogGroupName converts an internal user channel-chain reference into
// the chain name used in the usage-log UI. Keep the original value when the
// chain cannot be loaded so logging remains best-effort and never hides the
// underlying group identifier.
func resolveLogGroupName(userId int, group string) string {
	chainId, ok := ParseUserChannelChain(group)
	if !ok {
		return group
	}
	if name, ok := cachedUserChannelChainName(userId, chainId); ok {
		return name
	}
	return group
}

// resolveLogGroupNameFromContext prefers the chain snapshot already loaded for
// this request so the consume-log path does not query the chain table again.
func resolveLogGroupNameFromContext(c *gin.Context, userId int, group string) string {
	chainId, ok := ParseUserChannelChain(group)
	if !ok {
		return group
	}
	if c != nil {
		if chain, ok := common.GetContextKeyType[*UserChannelChain](c, constant.ContextKeyChannelChainDefinition); ok && chain != nil && chain.ChainId == chainId && chain.Name != "" {
			return chain.Name
		}
	}
	return resolveLogGroupName(userId, group)
}

const (
	logWriteQueueSize   = 8192
	logWriteBatchSize   = 200
	logWriteFlushPeriod = 100 * time.Millisecond
)

// logWriteRequest carries either a log to persist or a flush barrier that is
// acknowledged after every previously queued log has been written.
type logWriteRequest struct {
	log   *Log
	db    *gorm.DB
	flush chan struct{}
}

var (
	logWriteQueue   = make(chan logWriteRequest, logWriteQueueSize)
	logWriterOnce   sync.Once
	logWriterActive atomic.Bool
)

func startLogWriter() {
	logWriterOnce.Do(func() {
		logWriterActive.Store(true)
		gopool.Go(logWriteLoop)
	})
}

func logWriteLoop() {
	batch := make([]*Log, 0, logWriteBatchSize)
	var batchDB *gorm.DB
	ticker := time.NewTicker(logWriteFlushPeriod)
	defer ticker.Stop()
	flushBatch := func() {
		if len(batch) == 0 {
			return
		}
		writeLogBatch(batchDB, batch)
		batch = batch[:0]
		batchDB = nil
	}
	appendLog := func(req logWriteRequest) {
		if req.log == nil {
			return
		}
		// The log database can change between tests; never write a batch to a
		// different database than the one that accepted it.
		if batchDB != nil && req.db != nil && req.db != batchDB {
			flushBatch()
		}
		if batchDB == nil {
			batchDB = req.db
		}
		batch = append(batch, req.log)
		if len(batch) >= logWriteBatchSize {
			flushBatch()
		}
	}
	for {
		select {
		case req := <-logWriteQueue:
			appendLog(req)
			if req.flush != nil {
				pending := []chan struct{}{req.flush}
			drain:
				for {
					select {
					case next := <-logWriteQueue:
						appendLog(next)
						if next.flush != nil {
							pending = append(pending, next.flush)
						}
					default:
						break drain
					}
				}
				flushBatch()
				for _, ch := range pending {
					close(ch)
				}
			}
		case <-ticker.C:
			flushBatch()
		}
	}
}

func writeLogBatch(db *gorm.DB, batch []*Log) {
	if db == nil {
		db = LOG_DB
	}
	if db == nil {
		return
	}
	for _, log := range batch {
		ensureLogRequestId(log)
	}
	if err := db.CreateInBatches(batch, len(batch)).Error; err != nil {
		common.SysLog("failed to batch insert logs: " + err.Error())
		for _, log := range batch {
			if err := db.Create(log).Error; err != nil {
				common.SysLog("failed to record log: " + err.Error())
			}
		}
	}
}

// FlushPendingLogs waits until every log queued before the call is persisted.
// Read paths and shutdown call it so batching never hides a just-written log.
func FlushPendingLogs() {
	if !logWriterActive.Load() {
		return
	}
	done := make(chan struct{})
	logWriteQueue <- logWriteRequest{flush: done}
	<-done
}

var logTypePtr = reflect.TypeOf(&Log{})
var logFlushHooks sync.Map // *gorm.DB -> struct{}

// ensureLogFlushHook makes any read of the logs table wait for queued writes.
// Queries on other tables keep running while logs are still batched, and
// queries inside a transaction are skipped to avoid waiting on that
// transaction's own connection.
func ensureLogFlushHook() {
	if LOG_DB == nil {
		return
	}
	if _, ok := logFlushHooks.Load(LOG_DB); ok {
		return
	}
	logFlushHooks.Store(LOG_DB, struct{}{})
	flush := func(tx *gorm.DB) {
		if tx == nil || tx.Statement == nil {
			return
		}
		if _, inTx := tx.Statement.ConnPool.(*sql.Tx); inTx {
			return
		}
		table := tx.Statement.Table
		isLogsQuery := table == "logs"
		if !isLogsQuery && tx.Statement.Model != nil {
			t := reflect.TypeOf(tx.Statement.Model)
			isLogsQuery = t == logTypePtr || (t.Kind() == reflect.Slice && t.Elem() == logTypePtr)
		}
		if !isLogsQuery && tx.Statement.Dest != nil {
			t := reflect.TypeOf(tx.Statement.Dest)
			isLogsQuery = t == logTypePtr || (t.Kind() == reflect.Slice && t.Elem() == logTypePtr) || (t.Kind() == reflect.Ptr && t.Elem() == logTypePtr)
		}
		if !isLogsQuery {
			return
		}
		FlushPendingLogs()
	}
	LOG_DB.Callback().Query().Before("gorm:query").Register("newapi:flush_pending_logs", flush)
	LOG_DB.Callback().Row().Before("gorm:row").Register("newapi:flush_pending_logs_row", flush)
}

func createLog(log *Log) error {
	ensureLogRequestId(log)
	startLogWriter()
	ensureLogFlushHook()
	select {
	case logWriteQueue <- logWriteRequest{log: log, db: LOG_DB}:
		return nil
	default:
		// Queue is full: fall back to a synchronous write so logs are never lost.
		return LOG_DB.Create(log).Error
	}
}

// recordIpLogEnabled reports whether the user opted into IP logging. Auth
// middleware already attaches the user setting to the request context, so the
// hot path avoids a per-request Redis/DB lookup.
func recordIpLogEnabled(c *gin.Context, userId int) bool {
	if c != nil {
		if setting, ok := common.GetContextKeyType[dto.UserSetting](c, constant.ContextKeyUserSetting); ok {
			return setting.RecordIpLog
		}
	}
	setting, err := GetUserSetting(userId, false)
	return err == nil && setting.RecordIpLog
}

func clickHouseLogOrder(prefix string) string {
	return prefix + "created_at desc, " + prefix + "request_id desc"
}

func assignDisplayLogIds(logs []*Log, startIdx int) {
	for i := range logs {
		logs[i].Id = startIdx + i + 1
	}
}

func formatLogs(logs []*Log, startIdx int, includeAdminInfo bool) {
	for i := range logs {
		logs[i].ChannelName = ""
		var otherMap map[string]interface{}
		otherMap, _ = common.StrToMap(logs[i].Other)
		if otherMap != nil && !includeAdminInfo {
			// Remove admin-only debug fields.
			delete(otherMap, "admin_info")
			// Remove operation-audit details (operator/route info), admin-only.
			delete(otherMap, "audit_info")
			// Remove channel model mapping. Current logs nest it under
			// admin_info (already removed above); these top-level keys are the
			// legacy location and must not reach non-admin viewers either.
			delete(otherMap, "is_model_mapped")
			delete(otherMap, "upstream_model_name")
			if mappedErr, ok := otherMap["mapped_error"].(string); ok && mappedErr != "" {
				logs[i].Content = mappedErr
				if mappedStatus, exists := otherMap["mapped_status_code"]; exists {
					otherMap["status_code"] = mappedStatus
				}
			}
			delete(otherMap, "mapped_error")
			delete(otherMap, "mapped_status_code")
			// delete(otherMap, "reject_reason")
			// delete(otherMap, "stream_status")
		}
		logs[i].Other = common.MapToJsonStr(otherMap)
	}
	assignDisplayLogIds(logs, startIdx)
}

func formatUserLogs(logs []*Log, startIdx int) {
	formatLogs(logs, startIdx, false)
}

func attachRequestIPForAdmin(other map[string]interface{}, requestIP string, candidates []common.CDNIPCandidate) map[string]interface{} {
	if other == nil {
		other = map[string]interface{}{}
	}
	adminInfo, ok := other["admin_info"].(map[string]interface{})
	if !ok || adminInfo == nil {
		adminInfo = map[string]interface{}{}
		other["admin_info"] = adminInfo
	}
	adminInfo["request_ip"] = requestIP
	if len(candidates) > 0 {
		adminInfo[common.CDNIPCandidatesKey] = candidates
	}
	return other
}

func requestClientIP(c *gin.Context) string {
	return common.RequestClientIP(c)
}

// applyUserVisibleLogFilter 过滤掉仅管理员可见的日志行（同一次请求中已被后续
// 尝试取代的中间失败记录）。新增 admin_only 列之前写入的历史行该列为 NULL，
// 按可见处理；ClickHouse 走独立的建表语句，该列是 UInt8 且不可为空，直接比较。
func applyUserVisibleLogFilter(tx *gorm.DB) *gorm.DB {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		return tx.Where("admin_only = 0")
	}
	return tx.Where("admin_only = ? OR admin_only IS NULL", false)
}

func GetLogByTokenId(tokenId int) (logs []*Log, err error) {
	FlushPendingLogs()
	order := "id desc"
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		order = clickHouseLogOrder("")
	}
	err = applyUserVisibleLogFilter(LOG_DB.Model(&Log{}).Where("token_id = ? AND external_key_id = 0", tokenId)).Order(order).Limit(common.MaxRecentItems).Find(&logs).Error
	formatUserLogs(logs, 0)
	return logs, err
}

func RecordLog(userId int, logType int, content string) {
	if logType == LogTypeConsume && !common.LogConsumeEnabled {
		return
	}
	username, _ := GetUsernameById(userId, false)
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      logType,
		Content:   content,
	}
	err := createLog(log)
	if err != nil {
		common.SysLog("failed to record log: " + err.Error())
	}
}

// RecordLogWithAdminInfo 记录操作日志，并将管理员相关信息存入 Other.admin_info，
func RecordLogWithAdminInfo(userId int, logType int, content string, adminInfo map[string]interface{}) {
	if logType == LogTypeConsume && !common.LogConsumeEnabled {
		return
	}
	username, _ := GetUsernameById(userId, false)
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      logType,
		Content:   content,
	}
	if len(adminInfo) > 0 {
		other := map[string]interface{}{
			"admin_info": adminInfo,
		}
		log.Other = common.MapToJsonStr(other)
	}
	if err := createLog(log); err != nil {
		common.SysLog("failed to record log: " + err.Error())
	}
}

// buildOpField 构建语言无关的操作描述（写入 Other.op）。
// 前端依据 action(稳定操作标识) + params(结构化参数) 在渲染期用 i18n 本地化展示，
// 因此不在数据库中存储自然语言句子。
func buildOpField(action string, params map[string]interface{}) map[string]interface{} {
	op := map[string]interface{}{
		"action": action,
	}
	if len(params) > 0 {
		op["params"] = params
	}
	return op
}

// RecordAccountLog 记录用户本人的账户事件（登录、注册等）功能日志。
// username 由调用方传入（流程已持有用户对象），避免额外的数据库查询。
// content 为英文兜底文本（用于导出）；action+params 供前端本地化渲染。
// extra 可携带 login_method、user_agent 等附加信息（普通用户可见）。
func RecordAccountLog(userId int, username string, logType int, content string, ip string, action string, params map[string]interface{}, extra map[string]interface{}) {
	other := map[string]interface{}{}
	for k, v := range extra {
		other[k] = v
	}
	other["op"] = buildOpField(action, params)
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      logType,
		Content:   content,
		Ip:        ip,
		Other:     common.MapToJsonStr(other),
	}
	if err := createLog(log); err != nil {
		common.SysLog("failed to record account log: " + err.Error())
	}
}

// RecordLoginLog 记录用户登录成功的审计日志（type=LogTypeLogin）。
func RecordLoginLog(userId int, username string, content string, ip string, action string, params map[string]interface{}, extra map[string]interface{}) {
	RecordAccountLog(userId, username, LogTypeLogin, content, ip, action, params, extra)
}

// RecordOperationAuditLog 记录管理/高危操作审计日志（type=LogTypeManage）。
// logUserId 为日志归属者，管理审计日志应归属实际操作者；目标资源/用户放入
// action params。username 内部按 logUserId 查询。content 为英文兜底文本（供导出使用）。
// action+params 写入 Other.op，供前端本地化渲染（普通用户可见，不含敏感信息）。
// adminInfo 存放操作者身份（写入 Other.admin_info，普通用户查询时剥离）；
// auditInfo 存放路由/方法/结果等中间件兜底信息（写入 Other.audit_info，普通用户查询时剥离）。
func RecordOperationAuditLog(logUserId int, content string, ip string, action string, params map[string]interface{}, adminInfo map[string]interface{}, auditInfo map[string]interface{}) {
	username, _ := GetUsernameById(logUserId, false)
	other := map[string]interface{}{
		"op": buildOpField(action, params),
	}
	if len(adminInfo) > 0 {
		other["admin_info"] = adminInfo
	}
	if len(auditInfo) > 0 {
		other["audit_info"] = auditInfo
	}
	log := &Log{
		UserId:    logUserId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      LogTypeManage,
		Content:   content,
		Ip:        ip,
		Other:     common.MapToJsonStr(other),
	}
	if err := createLog(log); err != nil {
		common.SysLog("failed to record operation audit log: " + err.Error())
	}
}

func RecordTopupLog(userId int, content string, callerIp string, paymentMethod string, callbackPaymentMethod string) {
	username, _ := GetUsernameById(userId, false)
	adminInfo := map[string]interface{}{
		"server_ip":               common.GetIp(),
		"node_name":               common.NodeName,
		"caller_ip":               callerIp,
		"payment_method":          paymentMethod,
		"callback_payment_method": callbackPaymentMethod,
		"version":                 common.Version,
	}
	other := map[string]interface{}{
		"admin_info": adminInfo,
	}
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      LogTypeTopup,
		Content:   content,
		Ip:        callerIp,
		Other:     common.MapToJsonStr(other),
	}
	err := createLog(log)
	if err != nil {
		common.SysLog("failed to record topup log: " + err.Error())
	}
}

type RecordErrorLogParams struct {
	UserId         int
	ChannelId      int
	ModelName      string
	TokenName      string
	Content        string
	TokenId        int
	UseTimeSeconds int
	IsStream       bool
	Group          string
	Other          map[string]interface{}
	// AdminOnly 置位时该日志仅管理员可见：同一次请求中已被后续尝试取代的中间
	// 失败记录不写入用户的日志列表（见 applyUserVisibleLogFilter）。
	AdminOnly bool
}

func RecordErrorLog(c *gin.Context, params RecordErrorLogParams) {
	if common.DebugEnabled {
		logger.LogDebug(c, "record error log: userId=%d, channelId=%d, modelName=%s, tokenName=%s, content=%s", params.UserId, params.ChannelId, params.ModelName, params.TokenName, common.LocalLogPreview(params.Content))
	}
	username := c.GetString("username")
	requestId := c.GetString(common.RequestIdKey)
	upstreamRequestId := c.GetString(common.UpstreamRequestIdKey)
	requestIP := requestClientIP(c)
	other := attachRequestIPForAdmin(params.Other, requestIP, common.RequestCDNIPCandidates(c))
	common.AttachRequestSourceToOther(other, c.Request)
	common.AttachClientInfoToOther(other, c.GetHeader("User-Agent"))
	otherStr := common.MapToJsonStr(other)
	// 判断是否需要记录 IP
	needRecordIp := recordIpLogEnabled(c, params.UserId)
	log := &Log{
		UserId:           params.UserId,
		Username:         username,
		CreatedAt:        common.GetTimestamp(),
		Type:             LogTypeError,
		ExternalKeyID:    common.GetContextKeyInt(c, constant.ContextKeyExternalKeyID),
		Content:          params.Content,
		PromptTokens:     0,
		CompletionTokens: 0,
		TokenName:        params.TokenName,
		ModelName:        params.ModelName,
		Quota:            0,
		ChannelId:        params.ChannelId,
		TokenId:          params.TokenId,
		UseTime:          params.UseTimeSeconds,
		IsStream:         params.IsStream,
		AdminOnly:        params.AdminOnly,
		Group:            resolveLogGroupNameFromContext(c, params.UserId, params.Group),
		Ip: func() string {
			if needRecordIp {
				return requestIP
			}
			return ""
		}(),
		RequestId:         requestId,
		UpstreamRequestId: upstreamRequestId,
		Other:             otherStr,
	}
	err := createLog(log)
	if err != nil {
		logger.LogError(c, "failed to record log: "+err.Error())
	} else if log.ExternalKeyID != 0 && !params.AdminOnly {
		common.SetContextKey(c, constant.ContextKeyExternalErrorLogged, true)
	}
}

type RecordConsumeLogParams struct {
	ChannelId        int                    `json:"channel_id"`
	PromptTokens     int                    `json:"prompt_tokens"`
	CompletionTokens int                    `json:"completion_tokens"`
	ModelName        string                 `json:"model_name"`
	TokenName        string                 `json:"token_name"`
	Quota            int                    `json:"quota"`
	Content          string                 `json:"content"`
	TokenId          int                    `json:"token_id"`
	UseTimeSeconds   int                    `json:"use_time_seconds"`
	IsStream         bool                   `json:"is_stream"`
	Group            string                 `json:"group"`
	Other            map[string]interface{} `json:"other"`
}

func RecordConsumeLog(c *gin.Context, userId int, params RecordConsumeLogParams) {
	if !common.LogConsumeEnabled {
		return
	}
	if common.DebugEnabled {
		logger.LogDebug(c, "record consume log: userId=%d, params=%s", userId, common.GetJsonString(params))
	}
	username := c.GetString("username")
	requestId := c.GetString(common.RequestIdKey)
	upstreamRequestId := c.GetString(common.UpstreamRequestIdKey)
	createdAt := common.GetTimestamp()
	requestIP := requestClientIP(c)
	params.Other = attachRequestIPForAdmin(params.Other, requestIP, common.RequestCDNIPCandidates(c))
	common.AttachRequestSourceToOther(params.Other, c.Request)
	otherStr := common.MapToJsonStr(params.Other)
	group := resolveLogGroupNameFromContext(c, userId, params.Group)
	// 判断是否需要记录 IP
	needRecordIp := recordIpLogEnabled(c, userId)
	log := &Log{
		UserId:           userId,
		Username:         username,
		CreatedAt:        createdAt,
		Type:             LogTypeConsume,
		ExternalKeyID:    common.GetContextKeyInt(c, constant.ContextKeyExternalKeyID),
		Content:          params.Content,
		PromptTokens:     params.PromptTokens,
		CompletionTokens: params.CompletionTokens,
		TokenName:        params.TokenName,
		ModelName:        params.ModelName,
		Quota:            params.Quota,
		ChannelId:        params.ChannelId,
		TokenId:          params.TokenId,
		UseTime:          params.UseTimeSeconds,
		IsStream:         params.IsStream,
		Group:            group,
		Ip: func() string {
			if needRecordIp {
				return requestIP
			}
			return ""
		}(),
		RequestId:         requestId,
		UpstreamRequestId: upstreamRequestId,
		Other:             otherStr,
	}
	err := createLog(log)
	if err != nil {
		logger.LogError(c, "failed to record log: "+err.Error())
	}
	if common.DataExportEnabled {
		// Cache rate denominator: Anthropic reports prompt tokens that exclude
		// cache reads and writes, so those are added back; OpenAI/Gemini already
		// include cached tokens in the prompt total. This mirrors the usage-log
		// UI so both pages agree on the same rate.
		cacheTokens := numberFromOther(params.Other, "cache_tokens")
		cacheCreationTokens := cacheWriteTokensTotalFromOther(params.Other)
		cacheInputTokens := params.PromptTokens
		if boolFromOther(params.Other, "claude") {
			cacheInputTokens += cacheTokens + cacheCreationTokens
		}
		LogQuotaData(QuotaDataLogParams{
			UserID:              userId,
			Username:            username,
			ModelName:           params.ModelName,
			Quota:               params.Quota,
			CreatedAt:           createdAt,
			TokenUsed:           params.PromptTokens + params.CompletionTokens,
			UseGroup:            group,
			TokenID:             params.TokenId,
			ChannelID:           params.ChannelId,
			NodeName:            common.NodeName,
			CacheTokens:         cacheTokens,
			CacheCreationTokens: cacheCreationTokens,
			CacheInputTokens:    cacheInputTokens,
		})
	}
}

type RecordTaskBillingLogParams struct {
	UserId          int
	LogType         int
	Content         string
	ChannelId       int
	ModelName       string
	Quota           int
	TokenId         int
	Group           string
	Other           map[string]interface{}
	RequestIP       string
	CDNIPCandidates []common.CDNIPCandidate
	NodeName        string // 任务发起节点；为空时回退当前节点
}

func RecordTaskBillingLog(params RecordTaskBillingLogParams) {
	if params.LogType == LogTypeConsume && !common.LogConsumeEnabled {
		return
	}
	username, _ := GetUsernameById(params.UserId, false)
	tokenName := ""
	if params.TokenId > 0 {
		if token, err := GetTokenById(params.TokenId); err == nil {
			tokenName = token.Name
		}
	}
	createdAt := common.GetTimestamp()
	other := params.Other
	if params.RequestIP != "" {
		other = attachRequestIPForAdmin(other, params.RequestIP, params.CDNIPCandidates)
	}
	needRecordIP := false
	if settingMap, err := GetUserSetting(params.UserId, false); err == nil {
		needRecordIP = settingMap.RecordIpLog
	}
	group := resolveLogGroupName(params.UserId, params.Group)
	log := &Log{
		UserId:    params.UserId,
		Username:  username,
		CreatedAt: createdAt,
		Type:      params.LogType,
		Content:   params.Content,
		TokenName: tokenName,
		ModelName: params.ModelName,
		Quota:     params.Quota,
		ChannelId: params.ChannelId,
		TokenId:   params.TokenId,
		Group:     group,
		Ip: func() string {
			if needRecordIP {
				return params.RequestIP
			}
			return ""
		}(),
		Other: common.MapToJsonStr(other),
	}
	err := createLog(log)
	if err != nil {
		common.SysLog("failed to record task billing log: " + err.Error())
	}
	if params.LogType == LogTypeConsume && common.DataExportEnabled {
		nodeName := params.NodeName
		if nodeName == "" {
			nodeName = common.NodeName
		}
		LogQuotaData(QuotaDataLogParams{
			UserID:    params.UserId,
			Username:  username,
			ModelName: params.ModelName,
			Quota:     params.Quota,
			CreatedAt: createdAt,
			UseGroup:  group,
			TokenID:   params.TokenId,
			ChannelID: params.ChannelId,
			NodeName:  nodeName,
		})
	}
}

// 日志分组把 logs 表按“记录的是什么”分成两类，供两个页面各自查询：
// usage   使用日志：消耗与异常（消费 / 错误 / 退款 / 未知）
// account 用户日志：账户与操作（充值 / 管理 / 系统 / 登录）
const (
	LogGroupUsage    = "usage"
	LogGroupAccount  = "account"
	LogGroupExternal = "external"
)

var logGroupTypes = map[string][]int{
	LogGroupUsage:   {LogTypeUnknown, LogTypeConsume, LogTypeError, LogTypeRefund},
	LogGroupAccount: {LogTypeTopup, LogTypeManage, LogTypeSystem, LogTypeLogin},
}

// applyLogGroupFilter 把查询限定在某个日志分组内。分组与显式 type 同时生效（取交集）：
// 分组决定这个页面能看到哪些类型的日志，显式 type 只在该分组内进一步收窄，
// 因此带旧链接（如使用日志页 ?type=7）也不会串出另一组的记录。
func applyLogGroupFilter(tx *gorm.DB, logType int, logGroup string) *gorm.DB {
	if types, ok := logGroupTypes[logGroup]; ok {
		tx = tx.Where("logs.type IN ?", types)
	}
	if logType != LogTypeUnknown {
		tx = tx.Where("logs.type = ?", logType)
	}
	return tx
}

// Only the admin listing/stat endpoints can select the external scope. The
// source is stamped at write time and survives key revocation or channel deletion.
func applyLogSourceFilter(tx *gorm.DB, logGroup string, externalKeyID int) *gorm.DB {
	if logGroup != LogGroupExternal {
		return tx.Where("logs.external_key_id = 0")
	}
	if externalKeyID > 0 {
		// Include > 0 so SQLite/PostgreSQL prove the bound lookup matches the partial index.
		return tx.Where("logs.external_key_id > 0 AND logs.external_key_id = ?", externalKeyID)
	}
	return tx.Where("logs.external_key_id > 0")
}

func GetAllLogs(logType int, logGroup string, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, startIdx int, num int, channel int, group string, requestId string, upstreamRequestId string, externalKeyID int) (logs []*Log, total int64, err error) {
	FlushPendingLogs()
	tx := applyLogGroupFilter(applyLogSourceFilter(LOG_DB, logGroup, externalKeyID), logType, logGroup)

	if tx, err = applyExplicitLogTextFilter(tx, "logs.model_name", modelName); err != nil {
		return nil, 0, err
	}
	if tx, err = applyExplicitLogTextFilter(tx, "logs.username", username); err != nil {
		return nil, 0, err
	}
	if tokenName != "" {
		tx = tx.Where("logs.token_name = ?", tokenName)
	}
	if requestId != "" {
		tx = tx.Where("logs.request_id = ?", requestId)
	}
	if upstreamRequestId != "" {
		tx = tx.Where("logs.upstream_request_id = ?", upstreamRequestId)
	}
	if startTimestamp != 0 {
		tx = tx.Where("logs.created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("logs.created_at <= ?", endTimestamp)
	}
	if channel != 0 {
		tx = tx.Where("logs.channel_id = ?", channel)
	}
	if group != "" {
		tx = tx.Where("logs."+logGroupCol+" = ?", group)
	}
	err = tx.Model(&Log{}).Count(&total).Error
	if err != nil {
		return nil, 0, err
	}
	order := "logs.created_at desc, logs.id desc"
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		order = clickHouseLogOrder("logs.")
	}
	err = tx.Order(order).Limit(num).Offset(startIdx).Find(&logs).Error
	if err != nil {
		return nil, 0, err
	}
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		assignDisplayLogIds(logs, startIdx)
	}

	if err = fillLogChannelInfo(logs); err != nil {
		return logs, total, err
	}

	return logs, total, err
}

// fillLogChannelInfo resolves every channel referenced by the page's logs: the
// display name shown next to the channel id, and the channel's current groups,
// which the channel column links to so the link always lands on a group whose
// channel list contains that channel. The group a log records is the token's
// billing group and may not contain the channel (chain names, "auto", channel
// tests, pinned channels, or a channel moved since). Both values are
// admin-facing only (the frontend renders the channel column for admins
// alone), and both the all-users listing and the admin's self scope need them.
func fillLogChannelInfo(logs []*Log) error {
	channelIds := types.NewSet[int]()
	for _, log := range logs {
		if log.ChannelId != 0 {
			channelIds.Add(log.ChannelId)
		}
	}
	if channelIds.Len() == 0 {
		return nil
	}

	channelMap := make(map[int]*Channel, channelIds.Len())
	if common.MemoryCacheEnabled {
		// Cache get channel
		for _, channelId := range channelIds.Items() {
			if cacheChannel, err := CacheGetChannel(channelId); err == nil {
				channelMap[channelId] = cacheChannel
			}
		}
	} else {
		// Bulk query channels from DB
		var channels []*Channel
		if err := DB.Table("channels").Select("id, name, "+commonGroupCol).Where("id IN ?", channelIds.Items()).Find(&channels).Error; err != nil {
			return err
		}
		for _, channel := range channels {
			channelMap[channel.Id] = channel
		}
	}

	for i := range logs {
		channel, ok := channelMap[logs[i].ChannelId]
		if !ok {
			logs[i].ChannelName = ""
			continue
		}
		logs[i].ChannelName = channel.Name
		logs[i].ChannelGroups = channel.GetGroups()
	}
	return nil
}

const logSearchCountLimit = 10000

func GetUserLogs(userId int, logType int, logGroup string, startTimestamp int64, endTimestamp int64, modelName string, tokenName string, startIdx int, num int, group string, requestId string, upstreamRequestId string, includeAdminInfo bool) (logs []*Log, total int64, err error) {
	FlushPendingLogs()
	if logGroup == LogGroupExternal {
		return []*Log{}, 0, nil
	}
	tx := applyLogGroupFilter(LOG_DB.Where("logs.user_id = ? AND logs.external_key_id = 0", userId), logType, logGroup)
	if !includeAdminInfo {
		tx = applyUserVisibleLogFilter(tx)
	}

	if tx, err = applyExplicitLogTextFilter(tx, "logs.model_name", modelName); err != nil {
		return nil, 0, err
	}
	if tokenName != "" {
		tx = tx.Where("logs.token_name = ?", tokenName)
	}
	if requestId != "" {
		tx = tx.Where("logs.request_id = ?", requestId)
	}
	if upstreamRequestId != "" {
		tx = tx.Where("logs.upstream_request_id = ?", upstreamRequestId)
	}
	if startTimestamp != 0 {
		tx = tx.Where("logs.created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("logs.created_at <= ?", endTimestamp)
	}
	if group != "" {
		tx = tx.Where("logs."+logGroupCol+" = ?", group)
	}
	err = tx.Model(&Log{}).Limit(logSearchCountLimit).Count(&total).Error
	if err != nil {
		common.SysError("failed to count user logs: " + err.Error())
		return nil, 0, errors.New("查询日志失败")
	}
	order := "logs.id desc"
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		order = clickHouseLogOrder("logs.")
	}
	err = tx.Order(order).Limit(num).Offset(startIdx).Find(&logs).Error
	if err != nil {
		common.SysError("failed to search user logs: " + err.Error())
		return nil, 0, errors.New("查询日志失败")
	}

	formatLogs(logs, startIdx, includeAdminInfo)
	// The channel column is an admin view; non-admin callers keep the blank
	// channel name they have always received and get no channel groups.
	if includeAdminInfo {
		if err = fillLogChannelInfo(logs); err != nil {
			return logs, total, err
		}
	}
	return logs, total, err
}

type Stat struct {
	Quota int `json:"quota"`
	Rpm   int `json:"rpm"`
	Tpm   int `json:"tpm"`
}

func SumUsedQuota(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, channel int, group, logGroup string, externalKeyID int) (stat Stat, err error) {
	FlushPendingLogs()
	tx := applyLogSourceFilter(LOG_DB.Table("logs"), logGroup, externalKeyID).Select("COALESCE(sum(quota), 0) quota")

	// 为rpm和tpm创建单独的查询
	rpmTpmQuery := applyLogSourceFilter(LOG_DB.Table("logs"), logGroup, externalKeyID).Select("count(*) rpm, COALESCE(sum(prompt_tokens), 0) + COALESCE(sum(completion_tokens), 0) tpm")

	if tx, err = applyExplicitLogTextFilter(tx, "username", username); err != nil {
		return stat, err
	}
	if rpmTpmQuery, err = applyExplicitLogTextFilter(rpmTpmQuery, "username", username); err != nil {
		return stat, err
	}
	if tokenName != "" {
		tx = tx.Where("token_name = ?", tokenName)
		rpmTpmQuery = rpmTpmQuery.Where("token_name = ?", tokenName)
	}
	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at <= ?", endTimestamp)
	}
	if tx, err = applyExplicitLogTextFilter(tx, "model_name", modelName); err != nil {
		return stat, err
	}
	if rpmTpmQuery, err = applyExplicitLogTextFilter(rpmTpmQuery, "model_name", modelName); err != nil {
		return stat, err
	}
	if channel != 0 {
		tx = tx.Where("channel_id = ?", channel)
		rpmTpmQuery = rpmTpmQuery.Where("channel_id = ?", channel)
	}
	if group != "" {
		tx = tx.Where(logGroupCol+" = ?", group)
		rpmTpmQuery = rpmTpmQuery.Where(logGroupCol+" = ?", group)
	}

	tx = tx.Where("type = ?", LogTypeConsume)
	rpmTpmQuery = rpmTpmQuery.Where("type = ?", LogTypeConsume)

	// 只统计最近60秒的rpm和tpm
	rpmTpmQuery = rpmTpmQuery.Where("created_at >= ?", time.Now().Add(-60*time.Second).Unix())

	// 执行查询
	if err := tx.Scan(&stat).Error; err != nil {
		common.SysError("failed to query log stat: " + err.Error())
		return stat, errors.New("查询统计数据失败")
	}
	if err := rpmTpmQuery.Scan(&stat).Error; err != nil {
		common.SysError("failed to query rpm/tpm stat: " + err.Error())
		return stat, errors.New("查询统计数据失败")
	}

	return stat, nil
}

func SumUsedToken(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string) (token int) {
	FlushPendingLogs()
	tx := LOG_DB.Table("logs").Select("COALESCE(sum(prompt_tokens), 0) + COALESCE(sum(completion_tokens), 0)")
	if username != "" {
		tx = tx.Where("username = ?", username)
	}
	if tokenName != "" {
		tx = tx.Where("token_name = ?", tokenName)
	}
	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at <= ?", endTimestamp)
	}
	if modelName != "" {
		tx = tx.Where("model_name = ?", modelName)
	}
	tx.Where("type = ?", LogTypeConsume).Scan(&token)
	return token
}

func CountOldLog(ctx context.Context, targetTimestamp int64) (int64, error) {
	FlushPendingLogs()
	var total int64
	if err := LOG_DB.WithContext(ctx).Model(&Log{}).Where("created_at < ?", targetTimestamp).Count(&total).Error; err != nil {
		return 0, err
	}
	return total, nil
}

func DeleteOldLogBatch(ctx context.Context, targetTimestamp int64, limit int) (int64, error) {
	FlushPendingLogs()
	if limit <= 0 {
		limit = 100
	}
	if nil != ctx.Err() {
		return 0, ctx.Err()
	}

	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		// ClickHouse DELETE is a heavy mutation that rewrites data parts, so
		// per-batch mutations would be pathologically slow. Remove all matching
		// rows in a single synchronous mutation regardless of limit; the reported
		// count lets the caller's progress loop complete in one pass.
		total, err := CountOldLog(ctx, targetTimestamp)
		if err != nil {
			return 0, err
		}
		if total == 0 {
			return 0, nil
		}
		if err := LOG_DB.WithContext(ctx).Exec(
			"ALTER TABLE logs DELETE WHERE created_at < ? SETTINGS mutations_sync = 1",
			targetTimestamp,
		).Error; err != nil {
			return 0, err
		}
		return total, nil
	}

	result := LOG_DB.WithContext(ctx).Where("created_at < ?", targetTimestamp).Limit(limit).Delete(&Log{})
	if nil != result.Error {
		return 0, result.Error
	}
	return result.RowsAffected, nil
}
