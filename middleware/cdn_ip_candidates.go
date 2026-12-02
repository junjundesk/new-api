package middleware

import (
	"net"
	"net/http"
	"net/netip"
	"sort"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"golang.org/x/net/http/httpguts"
)

func captureCDNIPCandidates(proxies []*net.IPNet) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !common.LogCDNIPCandidatesEnabled.Load() {
			return
		}
		peer, err := netip.ParseAddrPort(c.Request.RemoteAddr)
		if err != nil {
			return
		}
		peerIP := net.IP(peer.Addr().AsSlice())
		for _, prefix := range proxies {
			if prefix.Contains(peerIP) {
				if candidates := cdnIPCandidates(c.Request.Header); len(candidates) > 0 {
					c.Set(common.CDNIPCandidatesKey, candidates)
				}
				return
			}
		}
	}
}

func cdnIPCandidates(headers http.Header) []common.CDNIPCandidate {
	// Drop oversized sets rather than reporting a partial (potentially
	// conflicting) set based on Go's arbitrary header map iteration order.
	if len(headers) > 128 {
		return nil
	}
	seen := make(map[common.CDNIPCandidate]bool)
	var candidates []common.CDNIPCandidate
	for name, values := range headers {
		if len(name) > 64 || !strings.Contains(strings.ToLower(name), "ip") || !httpguts.ValidHeaderFieldName(name) {
			continue
		}
		if len(values) > 16 {
			return nil
		}
		for _, value := range values {
			if len(value) > 45 { // longest bare IPv6 literal with an embedded IPv4
				continue
			}
			addr, err := netip.ParseAddr(value)
			if err != nil || addr.Zone() != "" {
				continue
			}
			candidate := common.CDNIPCandidate{Header: http.CanonicalHeaderKey(name), IP: addr.String()}
			if seen[candidate] {
				continue
			}
			if len(candidates) == 16 {
				return nil
			}
			seen[candidate] = true
			candidates = append(candidates, candidate)
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Header == candidates[j].Header {
			return candidates[i].IP < candidates[j].IP
		}
		return candidates[i].Header < candidates[j].Header
	})
	return candidates
}
