package middleware

import (
	"compress/gzip"
	"io"
	"net/http"
	"sync"

	"github.com/QuantumNous/new-api/constant"
	"github.com/andybalholm/brotli"
	"github.com/gin-gonic/gin"
	"github.com/klauspost/compress/zstd"
)

type readCloser struct {
	io.Reader
	closeFn func() error
}

func (rc *readCloser) Close() error {
	if rc.closeFn != nil {
		return rc.closeFn()
	}
	return nil
}

// gzipReaderPool / zstdDecoderPool 复用解压器：两者初始化都会分配可观的内部
// 状态，而中转请求体解压每个请求都会发生，池化后只做一次 Reset。
var (
	gzipReaderPool  sync.Pool
	zstdDecoderPool sync.Pool
)

func acquireGzipReader(source io.Reader) (*gzip.Reader, error) {
	if pooled := gzipReaderPool.Get(); pooled != nil {
		reader := pooled.(*gzip.Reader)
		if err := reader.Reset(source); err != nil {
			gzipReaderPool.Put(reader)
			return nil, err
		}
		return reader, nil
	}
	return gzip.NewReader(source)
}

func releaseGzipReader(reader *gzip.Reader) {
	if reader == nil {
		return
	}
	_ = reader.Close()
	gzipReaderPool.Put(reader)
}

func acquireZstdDecoder(source io.Reader) (*zstd.Decoder, error) {
	if pooled := zstdDecoderPool.Get(); pooled != nil {
		decoder := pooled.(*zstd.Decoder)
		if err := decoder.Reset(source); err != nil {
			zstdDecoderPool.Put(decoder)
			return nil, err
		}
		return decoder, nil
	}
	return zstd.NewReader(source)
}

func releaseZstdDecoder(decoder *zstd.Decoder) {
	if decoder == nil {
		return
	}
	// Reset(nil) drops the reference to the previous reader without closing the
	// decoder, so it can be handed out again by the pool.
	_ = decoder.Reset(nil)
	zstdDecoderPool.Put(decoder)
}

func DecompressRequestMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Body == nil || c.Request.Method == http.MethodGet {
			c.Next()
			return
		}
		maxMB := constant.MaxRequestBodyMB
		if maxMB <= 0 {
			maxMB = 32
		}
		maxBytes := int64(maxMB) << 20

		origBody := c.Request.Body
		wrapMaxBytes := func(body io.ReadCloser) io.ReadCloser {
			return http.MaxBytesReader(c.Writer, body, maxBytes)
		}
		decompressed := false

		switch c.GetHeader("Content-Encoding") {
		case "gzip":
			gzipReader, err := acquireGzipReader(origBody)
			if err != nil {
				_ = origBody.Close()
				c.AbortWithStatus(http.StatusBadRequest)
				return
			}
			// Replace the request body with the decompressed data, and enforce a max size (post-decompression).
			c.Request.Body = wrapMaxBytes(&readCloser{
				Reader: gzipReader,
				closeFn: func() error {
					releaseGzipReader(gzipReader)
					return origBody.Close()
				},
			})
			decompressed = true
		case "br":
			reader := brotli.NewReader(origBody)
			c.Request.Body = wrapMaxBytes(&readCloser{
				Reader: reader,
				closeFn: func() error {
					return origBody.Close()
				},
			})
			decompressed = true
		case "zstd":
			reader, err := acquireZstdDecoder(origBody)
			if err != nil {
				_ = origBody.Close()
				c.AbortWithStatus(http.StatusBadRequest)
				return
			}
			c.Request.Body = wrapMaxBytes(&readCloser{
				Reader: reader,
				closeFn: func() error {
					releaseZstdDecoder(reader)
					return origBody.Close()
				},
			})
			decompressed = true
		default:
			// Even for uncompressed bodies, enforce a max size to avoid huge request allocations.
			c.Request.Body = wrapMaxBytes(origBody)
		}

		if decompressed {
			c.Request.Header.Del("Content-Encoding")
		}

		// Continue processing the request
		c.Next()
	}
}
