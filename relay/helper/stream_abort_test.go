package helper

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newAbortTestContext(t *testing.T, canceled bool) *gin.Context {
	t.Helper()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	if canceled {
		ctx, cancel := context.WithCancel(req.Context())
		cancel()
		req = req.WithContext(ctx)
	}
	c.Request = req
	return c
}

func TestAbortedBeforeOutputError(t *testing.T) {
	clientGone := relaycommon.NewStreamStatus()
	clientGone.SetEndReason(relaycommon.StreamEndReasonClientGone, context.Canceled)

	tests := []struct {
		name      string
		canceled  bool
		info      *relaycommon.RelayInfo
		wantError bool
	}{
		{
			name:      "request aborted before any upstream data",
			canceled:  true,
			info:      &relaycommon.RelayInfo{StreamStatus: clientGone},
			wantError: true,
		},
		{
			name:     "request still alive",
			canceled: false,
			info:     &relaycommon.RelayInfo{StreamStatus: relaycommon.NewStreamStatus()},
		},
		{
			name:     "upstream data already received",
			canceled: true,
			info:     &relaycommon.RelayInfo{StreamStatus: clientGone, ReceivedResponseCount: 1},
		},
		{
			name:     "response already forwarded",
			canceled: true,
			info:     &relaycommon.RelayInfo{StreamStatus: clientGone, SendResponseCount: 1},
		},
		{
			name:     "non stream request",
			canceled: true,
			info:     &relaycommon.RelayInfo{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := AbortedBeforeOutputError(newAbortTestContext(t, tt.canceled), tt.info)
			if !tt.wantError {
				assert.Nil(t, err)
				return
			}
			require.NotNil(t, err)
			assert.Equal(t, types.ErrorCodeClientDisconnected, err.GetErrorCode())
			assert.Equal(t, statusClientClosedRequest, err.StatusCode)
			// 客户端已断开：不得重试、不得归咎渠道，但必须记录错误日志。
			assert.True(t, types.IsSkipRetryError(err))
			assert.False(t, types.IsChannelError(err))
			assert.True(t, types.IsRecordErrorLog(err))
		})
	}
}
