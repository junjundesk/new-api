package middleware

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCDNIPCandidatesRequireExplicitTrustedPeerAndOptIn(t *testing.T) {
	previous := common.LogCDNIPCandidatesEnabled.Load()
	t.Cleanup(func() { common.LogCDNIPCandidatesEnabled.Store(previous) })
	t.Setenv("TRUSTED_PROXY_HEADERS", "X-Forwarded-For")
	for _, tc := range []struct {
		name, proxies, peer, clientIP string
		enabled, captures             bool
	}{
		{"disabled", "10.0.0.1", "10.0.0.1:80", "198.51.100.1", false, false},
		{"private compatibility default", "", "10.0.0.1:80", "198.51.100.1", true, false},
		{"none", "none", "10.0.0.1:80", "10.0.0.1", true, false},
		{"spoofed forwarded trusted IP", "198.51.100.1", "10.0.0.1:80", "10.0.0.1", true, false},
		{"explicit address", "10.0.0.1", "10.0.0.1:80", "198.51.100.1", true, true},
		{"explicit CIDR", "2001:db8::/64", "[2001:db8::1]:80", "198.51.100.1", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("TRUSTED_PROXIES", tc.proxies)
			common.LogCDNIPCandidatesEnabled.Store(tc.enabled)
			router := gin.New()
			require.NoError(t, ConfigureTrustedProxies(router))
			router.Use(CaptureClientIP())
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = tc.peer
			req.Header.Set("X-Forwarded-For", "198.51.100.1")
			req.Header.Set("X-CDN-IP", "203.0.113.4")
			router.GET("/", func(c *gin.Context) {
				c.Request.Header.Set("X-CDN-IP", "203.0.113.99")
				assert.Equal(t, tc.clientIP, common.RequestClientIP(c))
				got := common.RequestCDNIPCandidates(c)
				if tc.captures {
					assert.Equal(t, []common.CDNIPCandidate{{Header: "X-Cdn-Ip", IP: "203.0.113.4"}}, got)
				} else {
					assert.Empty(t, got)
				}
				c.Status(http.StatusNoContent)
			})
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			require.Equal(t, http.StatusNoContent, w.Code)
		})
	}
}

func TestCDNIPCandidatesPreserveConflictsAndRejectNonLiterals(t *testing.T) {
	h := http.Header{
		"X-edge-IP":       {"2001:0db8::2", "198.51.100.1", "2001:db8::2"},
		"Another-Ip":      {"192.0.2.1"},
		"X-Forwarded-For": {"198.51.100.8"},
		"X-Bad-Ip":        {"[::1]", "fe80::1%eth0", "192.0.2.1:80", "192.0.2.1, 192.0.2.2", "client.example", " 192.0.2.1", "192.0.2.0/24"},
	}
	assert.Equal(t, []common.CDNIPCandidate{
		{Header: "Another-Ip", IP: "192.0.2.1"}, {Header: "X-Edge-Ip", IP: "198.51.100.1"}, {Header: "X-Edge-Ip", IP: "2001:db8::2"},
	}, cdnIPCandidates(h))
	for i := 0; i < 32; i++ {
		h.Set(fmt.Sprintf("X-Ip-%d", i), "192.0.2.1")
	}
	assert.Empty(t, cdnIPCandidates(h), "do not silently select from an oversized set")
}
