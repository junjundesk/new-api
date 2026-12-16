package helper

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResponsesPersistentReasoning(t *testing.T) {
	const base = `{"model":"gpt-6.3-astra","input":"hi",`
	for _, tt := range []struct {
		name, fields, want, wantErr string
	}{
		{
			name:   "native mode preserves clock, summary and previous response",
			fields: `"reasoning":{"experimental":{"persistent":{"deadline":"24h"}},"summary":"auto"},"previous_response_id":"resp_1","tools":[{"type":"clock"},{"type":"web_search"}]`,
			want:   `"reasoning":{"experimental":{"persistent":{"deadline":"24h"}},"summary":"auto"},"previous_response_id":"resp_1","tools":[{"type":"clock"},{"type":"web_search"}]`,
		},
		{
			name:   "boolean shorthand adds clock without replacing other tools",
			fields: `"reasoning":{"persistent":true},"stream":false,"tools":[{"type":"function","name":"lookup"}]`,
			want:   `"reasoning":{"experimental":{"persistent":{"deadline":"24h"}}},"stream":false,"tools":[{"type":"function","name":"lookup"},{"type":"clock"}]`,
		},
		{
			name:   "effort shortcut enables persistent mode for streams",
			fields: `"reasoning":{"effort":"persistent"},"stream":true`,
			want:   `"reasoning":{"experimental":{"persistent":{"deadline":"24h"}}},"stream":true,"tools":[{"type":"clock"}]`,
		},
		{
			name:   "disabled shortcut keeps fixed effort",
			fields: `"reasoning":{"persistent":false,"effort":"max"}`,
			want:   `"reasoning":{"effort":"max"}`,
		},
		{name: "conflicting effort", fields: `"reasoning":{"effort":"high","experimental":{"persistent":{"deadline":"24h"}}}`, wantErr: "reasoning.effort"},
		{name: "missing deadline", fields: `"reasoning":{"experimental":{"persistent":{}}}`, wantErr: "deadline"},
		{name: "invalid deadline", fields: `"reasoning":{"experimental":{"persistent":{"deadline":"48h"}}}`, wantErr: "deadline"},
		{name: "invalid tools", fields: `"reasoning":{"persistent":true},"tools":{}`, wantErr: "tools"},
		{name: "unsupported truncation", fields: `"reasoning":{"persistent":true},"truncation":"auto"`, wantErr: "truncation"},
		{name: "unsupported conversation", fields: `"reasoning":{"persistent":true},"conversation":"conv_1"`, wantErr: "conversation"},
		{name: "no background settlement", fields: `"reasoning":{"persistent":true},"background":true`, wantErr: "background"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(base+tt.fields+`}`))
			c.Request.Header.Set("Content-Type", "application/json")
			t.Cleanup(func() { common.CleanupBodyStorage(c) })
			request, err := GetAndValidateResponsesRequest(c)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			body, err := common.Marshal(request)
			require.NoError(t, err)
			assert.JSONEq(t, base+tt.want+`}`, string(body))
		})
	}
}
