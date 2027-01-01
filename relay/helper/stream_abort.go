package helper

import (
	"fmt"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/gin-gonic/gin"
)

// statusClientClosedRequest 是 nginx 约定的「客户端主动关闭请求」状态码，
// Go 标准库没有对应常量。
const statusClientClosedRequest = 499

// AbortedBeforeOutputError 在流式请求被中断、且上游没有产出任何数据时返回错误。
// 请求 context 被取消（客户端断开，或网关因并发租约丢失取消请求）后，
// scanner 以 client_gone 收尾并返回空 usage，放行下去会被记成 ¥0 的消费日志；
// 返回错误后由 controller 记录错误日志并退还预扣费。
//
// 已收到或已转发过上游数据的请求不在此列：那部分输出已经交付、上游可能已计费，
// 仍按消费日志结算。保活 ping 不计入输出。
func AbortedBeforeOutputError(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	if c == nil || c.Request == nil || info == nil || info.StreamStatus == nil {
		return nil
	}
	if c.Request.Context().Err() == nil {
		return nil
	}
	if info.ReceivedResponseCount > 0 || info.SendResponseCount > 0 {
		return nil
	}
	return types.NewErrorWithStatusCode(
		fmt.Errorf("请求在上游返回任何数据前被中断（客户端断开连接或请求被取消），%s", info.StreamStatus.Summary()),
		types.ErrorCodeClientDisconnected,
		statusClientClosedRequest,
		// 客户端已断开：重试只会放大上游计费；跳过重试同时保证不会禁用渠道。
		types.ErrOptionWithSkipRetry(),
	)
}
