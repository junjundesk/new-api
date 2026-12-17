package common

import (
	"bytes"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/url"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/sjson"
)

// NewPassthroughBody preserves provider-specific fields when the fallback endpoint
// needs a different model. The cached client body and Content-Type belong to all
// attempts and must not be replaced. Native Gemini carries its model in the URL.
func NewPassthroughBody(c *gin.Context, info *RelayInfo) (io.Reader, error) {
	storage, err := common.GetBodyStorage(c)
	if err != nil {
		return nil, err
	}
	responses, _ := info.Request.(*dto.OpenAIResponsesRequest)
	persistent := responses != nil && responses.Reasoning.IsPersistent()
	effort := info.forcedReasoningEffort()
	format := info.GetFinalRequestRelayFormat()
	if format == "" {
		format = info.RelayFormat
	}
	if !info.FallbackModelOverride && !persistent && effort == "" {
		return common.NewReplayableBodyReader(storage), nil
	}
	contentType := c.ContentType()
	if contentType != "multipart/form-data" {
		data, err := storage.Bytes()
		if err != nil {
			return nil, err
		}
		if contentType == "application/x-www-form-urlencoded" {
			fields, err := url.ParseQuery(string(data))
			if err != nil {
				return nil, err
			}
			fields.Set("model", info.UpstreamModelName)
			return strings.NewReader(fields.Encode()), nil
		}
		if persistent {
			data, err = dto.WithResponsesReasoning(data, "persistent")
			if err != nil {
				return nil, err
			}
		}
		if effort != "" && strings.Contains(contentType, "json") {
			data, err = ApplyReasoningEffortToBody(data, format, info.UpstreamModelName, effort)
			if err != nil {
				return nil, err
			}
			if format == types.RelayFormatOpenAI ||
				format == types.RelayFormatOpenAIResponses ||
				format == types.RelayFormatClaude ||
				format == types.RelayFormatGemini {
				info.SetReasoningEffort(effort)
			}
		}
		if info.FallbackModelOverride && format != types.RelayFormatGemini {
			data, err = sjson.SetBytes(data, "model", info.UpstreamModelName)
			if err != nil {
				return nil, err
			}
		}
		return bytes.NewReader(data), nil
	}

	// Preserve the original boundary, part headers, filenames and unknown parts.
	// Re-encoding through a provider's image DTO can discard extra attachments.
	_, params, err := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	if err := writer.SetBoundary(params["boundary"]); err != nil {
		return nil, fmt.Errorf("invalid multipart boundary: %w", err)
	}
	if err := writer.WriteField("model", info.UpstreamModelName); err != nil {
		return nil, err
	}
	raw, err := storage.NewReader()
	if err != nil {
		return nil, err
	}
	defer raw.Close()
	reader := multipart.NewReader(raw, writer.Boundary())
	for {
		part, err := reader.NextRawPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if part.FormName() == "model" && part.FileName() == "" {
			continue
		}
		dst, err := writer.CreatePart(part.Header)
		if err != nil {
			return nil, err
		}
		if _, err := io.Copy(dst, part); err != nil {
			return nil, err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return &buf, nil
}

// NewOutboundJSONBody wraps the already-marshaled upstream request body into a
// BodyStorage. When disk cache is enabled and the payload exceeds the configured
// threshold, the data is written to a temp file and the original []byte can be
// GC'd, significantly reducing the heap residency while waiting for the
// upstream provider to respond (the dominant cost for large base64 payloads).
//
// In memory mode the underlying memoryStorage reuses the same backing array,
// so this is equivalent to bytes.NewReader(data) in terms of memory usage.
//
// The caller MUST invoke closer.Close() once the upstream call has finished
// (typically via defer) to release the disk file / memory accounting.
//
// The returned body exposes its size and replay capability without exposing
// io.Closer. Request construction uses that metadata to populate ContentLength
// and GetBody, while the caller retains ownership of the underlying storage
// through the separately returned closer.
func NewOutboundJSONBody(data []byte) (body common.ReplayableBody, closer io.Closer, err error) {
	storage, err := common.CreateBodyStorage(data)
	if err != nil {
		return nil, nil, err
	}
	return common.NewReplayableBodyReader(storage), storage, nil
}
