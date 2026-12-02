package common

import (
	"sync/atomic"

	"github.com/gin-gonic/gin"
)

// LogCDNIPCandidatesEnabled enables diagnostics only, not client-IP resolution.
var LogCDNIPCandidatesEnabled atomic.Bool

const CDNIPCandidatesKey = "cdn_ip_candidates"

type CDNIPCandidate struct {
	Header string `json:"header"`
	IP     string `json:"ip"`
}

// RequestCDNIPCandidates returns the immutable ingress snapshot. Never use a
// candidate for authentication, rate limits, or the user-visible IP field.
func RequestCDNIPCandidates(c *gin.Context) []CDNIPCandidate {
	if c == nil {
		return nil
	}
	v, _ := c.Get(CDNIPCandidatesKey)
	candidates, _ := v.([]CDNIPCandidate)
	return candidates
}
