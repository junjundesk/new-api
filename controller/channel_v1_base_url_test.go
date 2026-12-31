package controller

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenAIChannelAcceptsBaseURLWithV1(t *testing.T) {
	db := setupProcessChannelErrorDB(t)
	require.NoError(t, db.AutoMigrate(&model.ActivityGrant{}))
	user := model.User{Username: "v1-base-url-user", Group: "default"}
	require.NoError(t, db.Create(&user).Error)
	service.InitHttpClient()

	for _, suffix := range []string{"/v1", "/v1/"} {
		t.Run(suffix, func(t *testing.T) {
			var mu sync.Mutex
			var paths []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				paths = append(paths, r.URL.Path)
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/v1/models":
					_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"v1-test-model","object":"model"}]}`))
				default:
					_, _ = w.Write([]byte(`{"id":"chatcmpl-1","object":"chat.completion","created":1700000000,"model":"v1-test-model","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}`))
				}
			}))
			t.Cleanup(server.Close)

			baseURL := server.URL + suffix
			channel := &model.Channel{
				Type:    constant.ChannelTypeOpenAI,
				Name:    "v1-base-url",
				Key:     "sk-test",
				BaseURL: &baseURL,
				Models:  "v1-test-model",
			}

			models, err := fetchChannelUpstreamModelIDs(channel)
			require.NoError(t, err)
			assert.Equal(t, []string{"v1-test-model"}, models)

			for _, endpointType := range []string{"", string(constant.EndpointTypeEmbeddings), string(constant.EndpointTypeAnthropic)} {
				result := testChannel(context.Background(), channel, user.Id, "v1-test-model", endpointType, false)
				require.Nil(t, result.localErr, "endpoint %q local error: %v", endpointType, result.localErr)
				require.Nil(t, result.newAPIError, "endpoint %q upstream error: %v", endpointType, result.newAPIError)
			}

			mu.Lock()
			defer mu.Unlock()
			assert.Equal(t, []string{
				"/v1/models",
				"/v1/chat/completions",
				"/v1/embeddings",
				"/v1/chat/completions",
			}, paths)
		})
	}
}
