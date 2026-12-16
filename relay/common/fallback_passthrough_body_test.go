package common

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPersistentPassthroughPreservesExtensionsAndFallbackModel(t *testing.T) {
	const original = `{"model":"alias","input":"hi","provider_extension":9007199254740993,"reasoning":{"effort":"persistent","summary":"auto"},"tools":[{"type":"clock"}]}`
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(original))
	c.Request.Header.Set("Content-Type", "application/json")
	defer common.CleanupBodyStorage(c)
	var request dto.OpenAIResponsesRequest
	require.NoError(t, common.UnmarshalJsonStr(original, &request))
	require.NoError(t, request.NormalizePersistentReasoning())
	info := GenRelayInfoResponses(c, &request)
	info.ChannelMeta = &ChannelMeta{FallbackModelOverride: true, UpstreamModelName: "backup"}
	body, err := NewPassthroughBody(c, info)
	require.NoError(t, err)
	out, err := io.ReadAll(body)
	require.NoError(t, err)
	assert.Contains(t, string(out), `"provider_extension":9007199254740993`)
	assert.JSONEq(t, `{"model":"backup","input":"hi","provider_extension":9007199254740993,"reasoning":{"experimental":{"persistent":{"deadline":"24h"}},"summary":"auto"},"tools":[{"type":"clock"}]}`, string(out))
	assert.Equal(t, "persistent", info.ReasoningEffort)
}

func TestFallbackPassthroughPreservesUnknownJSONAndClientBody(t *testing.T) {
	const original = `{"model":"alias","input":{"model":"embedded"},"provider_extension":9007199254740993}`
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(original))
	c.Request.Header.Set("Content-Type", "application/json")
	defer common.CleanupBodyStorage(c)
	info := &RelayInfo{ChannelMeta: &ChannelMeta{UsingChannelFallback: true, FallbackModelOverride: true, UpstreamModelName: "backup"}}
	body, err := NewPassthroughBody(c, info)
	require.NoError(t, err)
	out, err := io.ReadAll(body)
	require.NoError(t, err)
	assert.Equal(t, `{"model":"backup","input":{"model":"embedded"},"provider_extension":9007199254740993}`, string(out))

	info.FallbackModelOverride = false
	body, err = NewPassthroughBody(c, info)
	require.NoError(t, err)
	out, err = io.ReadAll(body)
	require.NoError(t, err)
	assert.Equal(t, original, string(out))
}

func TestFallbackPassthroughMultipartPreservesAttachmentsAndBoundary(t *testing.T) {
	var source bytes.Buffer
	form := multipart.NewWriter(&source)
	require.NoError(t, form.WriteField("model", "client-name"))
	require.NoError(t, form.WriteField("provider_setting", "value"))
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", `form-data; name="extra_file"; filename="data.bin"`)
	header.Set("Content-Type", "application/octet-stream")
	header.Set("X-Attachment-Id", "original")
	part, err := form.CreatePart(header)
	require.NoError(t, err)
	_, err = part.Write([]byte{0, 0xff, 42})
	require.NoError(t, err)
	require.NoError(t, form.Close())

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/edits", &source)
	c.Request.Header.Set("Content-Type", form.FormDataContentType())
	defer common.CleanupBodyStorage(c)
	info := &RelayInfo{ChannelMeta: &ChannelMeta{UsingChannelFallback: true, FallbackModelOverride: true, UpstreamModelName: "backup-image"}}
	body, err := NewPassthroughBody(c, info)
	require.NoError(t, err)
	assert.Equal(t, form.FormDataContentType(), c.GetHeader("Content-Type"))
	data, err := multipart.NewReader(body, form.Boundary()).ReadForm(4096)
	require.NoError(t, err)
	defer data.RemoveAll()
	assert.Equal(t, []string{"backup-image"}, data.Value["model"])
	assert.Equal(t, []string{"value"}, data.Value["provider_setting"])
	require.Len(t, data.File["extra_file"], 1)
	attachment := data.File["extra_file"][0]
	assert.Equal(t, "data.bin", attachment.Filename)
	assert.Equal(t, "original", attachment.Header.Get("X-Attachment-Id"))
	f, err := attachment.Open()
	require.NoError(t, err)
	defer f.Close()
	payload, err := io.ReadAll(f)
	require.NoError(t, err)
	assert.Equal(t, []byte{0, 0xff, 42}, payload)
}
