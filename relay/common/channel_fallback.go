package common

import (
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
)

const primaryKeyBeforeFallback = "channel_key_before_fallback"

// Only the fallback's own credentials may be used. Keep the fields private:
// the override engine serializes its condition context, including this policy.
type fallbackHeaderPolicy struct {
	primaryKey string
	clientKey  string
	authNames  map[string]bool
}

func newFallbackHeaderPolicy(primaryKey, clientKey string, meta *ChannelMeta) fallbackHeaderPolicy {
	p := fallbackHeaderPolicy{primaryKey: primaryKey, clientKey: clientKey, authNames: make(map[string]bool)}
	// Provider-defined auth names need not contain "key" or "token".
	if cfg := meta.ChannelOtherSettings.AdvancedCustom; cfg != nil {
		for _, route := range cfg.Routes {
			if auth := route.Auth; auth != nil && strings.TrimSpace(auth.Type) == dto.AdvancedCustomAuthTypeHeader {
				p.authNames[normalizeHeaderContextKey(auth.Name)] = true
			}
		}
	}
	for name, value := range meta.HeadersOverride {
		if template, ok := value.(string); ok && strings.Contains(template, "{api_key}") {
			p.authNames[normalizeHeaderContextKey(name)] = true
		}
	}
	return p
}

func (p *fallbackHeaderPolicy) allows(name, value string, configured bool) bool {
	name = normalizeHeaderContextKey(name)
	canonical := strings.ReplaceAll(name, "_", "-")
	switch canonical {
	case "host", "content-length", "accept-encoding", "connection", "keep-alive", "te", "trailer", "transfer-encoding", "upgrade",
		"proxy-authorization", "proxy-authenticate", "cookie", "cookie2", "set-cookie":
		return false
	}
	if strings.HasPrefix(canonical, "sec-websocket-") {
		return false
	}
	value = strings.TrimSpace(value)
	// A provider may put its key in an otherwise unremarkable custom header.
	// For short dummy keys, match only the whole value (e.g. key "1" must
	// not suppress an ordinary version header containing "v1").
	for _, secret := range []string{p.primaryKey, p.clientKey} {
		if secret != "" && (value == secret || (len(secret) >= 8 && strings.Contains(value, secret))) {
			return false
		}
	}
	// Only operator templates may interpolate a key. A passthrough value
	// containing template syntax must not become a template when copied by a rule.
	if strings.Contains(value, "{api_key}") {
		return configured && !strings.Contains(value, "{client_header:")
	}
	if !configured && strings.Contains(value, "{client_header:") {
		return false
	}
	if p.authNames[name] || canonical == "chatgpt-account-id" || canonical == "cf-access-client-id" {
		return false
	}
	if scheme, _, ok := strings.Cut(value, " "); ok {
		switch strings.ToLower(scheme) {
		case "bearer", "basic", "digest", "negotiate", "token", "apikey", "api-key", "aws4-hmac-sha256":
			return false
		}
	}
	switch canonical {
	case "idempotency-key", "x-idempotency-key", "cache-key", "x-cache-key":
		return true // request identifiers, not credentials
	}
	for part := range strings.SplitSeq(canonical, "-") {
		switch part {
		case "authorization", "auth", "authentication", "key", "apikey", "accesskey", "token", "accesstoken", "authtoken", "jwt", "bearer",
			"secret", "clientsecret", "password", "passwd", "credential", "credentials", "signature", "cookie":
			return false
		}
	}
	return true
}

// AllowsClientHeader applies the credential boundary before expanding a
// wildcard, resolving a client_header reference, or renaming an incoming header.
func (info *RelayInfo) AllowsClientHeader(name, value string) bool {
	return info.ChannelMeta == nil || !info.UsingChannelFallback || info.fallbackHeaders.allows(name, value, false)
}

// UseChannelFallback switches endpoints within the selected channel. The relay
// can now apply a fallback-only upstream name; channel and billing identity stay put.
func UseChannelFallback(c *gin.Context, baseURL, key string) {
	c.Set(primaryKeyBeforeFallback, common.GetContextKeyString(c, constant.ContextKeyChannelKey))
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
