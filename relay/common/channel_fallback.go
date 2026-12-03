package common

import (
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/gin-gonic/gin"
)

// UseChannelFallback changes only the upstream connection for this request.
// The channel ID, model mapping, group and billing session remain the primary's.
func UseChannelFallback(c *gin.Context, baseURL, key string) {
	common.SetContextKey(c, constant.ContextKeyUsingChannelFallback, true)
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, baseURL)
	common.SetContextKey(c, constant.ContextKeyChannelKey, key)
	common.SetContextKey(c, constant.ContextKeyChannelIsMultiKey, false)
	common.SetContextKey(c, constant.ContextKeyChannelMultiKeyIndex, 0)
	c.Set(common.UpstreamRequestIdKey, "")
}

// TryChannelFallback accepts only an explicit HTTP rejection, not a local
// failure, an ambiguous timeout, or an error parsing an already accepted result.
func (info *RelayInfo) TryChannelFallback(c *gin.Context, baseURL, key string) bool {
	if info.ChannelMeta == nil || info.UsingChannelFallback || baseURL == "" || key == "" {
		return false
	}
	status := info.UpstreamStatusCode
	if status < http.StatusMultipleChoices || c.Request.Context().Err() != nil {
		return false
	}
	if c.Writer.Written() || info.SendResponseCount > 0 || info.ReceivedResponseCount > 0 {
		return false
	}
	if _, tried := info.triedChannelFallback[info.ChannelId]; tried {
		return false
	}
	if info.triedChannelFallback == nil {
		info.triedChannelFallback = make(map[int]struct{})
	}
	info.triedChannelFallback[info.ChannelId] = struct{}{}
	UseChannelFallback(c, baseURL, key)
	return true
}
