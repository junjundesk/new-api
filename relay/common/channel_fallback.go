package common

import (
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/gin-gonic/gin"
)

// UseChannelFallback switches endpoints within the selected channel. The relay
// can now apply a fallback-only upstream name; channel and billing identity stay put.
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
	// Some synchronous protocols require exactly 200 (e.g. 204 has no chat
	// result). Never replay a successful task submission or a failed parse of
	// an accepted response just because its HTTP status happened to be 2xx.
	if status <= http.StatusOK || (status < http.StatusMultipleChoices && !info.UpstreamStatusRejected) || c.Request.Context().Err() != nil {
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
