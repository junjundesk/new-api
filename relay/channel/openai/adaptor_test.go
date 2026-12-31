package openai

import (
	"testing"

	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAdaptorGetRequestURLWithV1BaseURL(t *testing.T) {
	adaptor := &Adaptor{}
	tests := []struct {
		name        string
		baseURL     string
		requestPath string
		relayMode   int
		relayFormat types.RelayFormat
		want        string
	}{
		{
			name:        "chat completions with /v1 base",
			baseURL:     "https://maas-api.antdigital.com/v1",
			requestPath: "/v1/chat/completions",
			relayMode:   relayconstant.RelayModeChatCompletions,
			relayFormat: types.RelayFormatOpenAI,
			want:        "https://maas-api.antdigital.com/v1/chat/completions",
		},
		{
			name:        "chat completions with trailing slash /v1 base",
			baseURL:     "https://maas-api.antdigital.com/v1/",
			requestPath: "/v1/chat/completions",
			relayMode:   relayconstant.RelayModeChatCompletions,
			relayFormat: types.RelayFormatOpenAI,
			want:        "https://maas-api.antdigital.com/v1/chat/completions",
		},
		{
			name:        "responses with /v1 base",
			baseURL:     "https://maas-api.antdigital.com/v1",
			requestPath: "/v1/responses",
			relayMode:   relayconstant.RelayModeResponses,
			relayFormat: types.RelayFormatOpenAIResponses,
			want:        "https://maas-api.antdigital.com/v1/responses",
		},
		{
			name:        "embeddings with /v1 base",
			baseURL:     "https://maas-api.antdigital.com/v1",
			requestPath: "/v1/embeddings",
			relayMode:   relayconstant.RelayModeEmbeddings,
			relayFormat: types.RelayFormatEmbedding,
			want:        "https://maas-api.antdigital.com/v1/embeddings",
		},
		{
			name:        "images with /v1 base",
			baseURL:     "https://maas-api.antdigital.com/v1",
			requestPath: "/v1/images/generations",
			relayMode:   relayconstant.RelayModeImagesGenerations,
			relayFormat: types.RelayFormatOpenAIImage,
			want:        "https://maas-api.antdigital.com/v1/images/generations",
		},
		{
			name:        "claude messages converted to chat with /v1 base",
			baseURL:     "https://maas-api.antdigital.com/v1",
			requestPath: "/v1/messages",
			relayMode:   relayconstant.RelayModeChatCompletions,
			relayFormat: types.RelayFormatClaude,
			want:        "https://maas-api.antdigital.com/v1/chat/completions",
		},
		{
			name:        "claude messages converted to chat with bare base",
			baseURL:     "https://maas-api.antdigital.com",
			requestPath: "/v1/messages",
			relayMode:   relayconstant.RelayModeChatCompletions,
			relayFormat: types.RelayFormatClaude,
			want:        "https://maas-api.antdigital.com/v1/chat/completions",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := &relaycommon.RelayInfo{
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelType:    constant.ChannelTypeOpenAI,
					ChannelBaseUrl: tt.baseURL,
				},
				RequestURLPath: tt.requestPath,
				RelayMode:      tt.relayMode,
				RelayFormat:    tt.relayFormat,
			}
			got, err := adaptor.GetRequestURL(info)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
