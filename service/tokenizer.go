package service

import (
	"crypto/sha256"
	"sync"
	"sync/atomic"

	"github.com/QuantumNous/new-api/common"
	"github.com/tiktoken-go/tokenizer"
	"github.com/tiktoken-go/tokenizer/codec"
)

// tokenCountCache memoizes exact tokenizer results by (model, text). Repeated
// system prompts and multi-turn prefixes hit the cache instead of re-encoding
// the whole prompt on every request.
const tokenCountCacheMaxEntries = 1024

var (
	tokenCountCache    sync.Map // [32]byte -> int
	tokenCountCacheLen atomic.Int64
)

// tokenEncoderMap won't grow after initialization
var defaultTokenEncoder tokenizer.Codec

// tokenEncoderMap is used to store token encoders for different models
var tokenEncoderMap = make(map[string]tokenizer.Codec)

// tokenEncoderMutex protects tokenEncoderMap for concurrent access
var tokenEncoderMutex sync.RWMutex

func InitTokenEncoders() {
	common.SysLog("initializing token encoders")
	defaultTokenEncoder = codec.NewCl100kBase()
	common.SysLog("token encoders initialized")
}

func getTokenEncoder(model string) tokenizer.Codec {
	// First, try to get the encoder from cache with read lock
	tokenEncoderMutex.RLock()
	if encoder, exists := tokenEncoderMap[model]; exists {
		tokenEncoderMutex.RUnlock()
		return encoder
	}
	tokenEncoderMutex.RUnlock()

	// If not in cache, create new encoder with write lock
	tokenEncoderMutex.Lock()
	defer tokenEncoderMutex.Unlock()

	// Double-check if another goroutine already created the encoder
	if encoder, exists := tokenEncoderMap[model]; exists {
		return encoder
	}

	// Create new encoder
	modelCodec, err := tokenizer.ForModel(tokenizer.Model(model))
	if err != nil {
		// Cache the default encoder for this model to avoid repeated failures
		tokenEncoderMap[model] = defaultTokenEncoder
		return defaultTokenEncoder
	}

	// Cache the new encoder
	tokenEncoderMap[model] = modelCodec
	return modelCodec
}

func getTokenNum(model string, tokenEncoder tokenizer.Codec, text string) int {
	if text == "" {
		return 0
	}
	hasher := sha256.New()
	hasher.Write([]byte(model))
	hasher.Write([]byte{0})
	hasher.Write([]byte(text))
	var key [32]byte
	hasher.Sum(key[:0])
	if cached, ok := tokenCountCache.Load(key); ok {
		return cached.(int)
	}
	tkm, _ := tokenEncoder.Count(text)
	if tokenCountCacheLen.Load() < tokenCountCacheMaxEntries {
		if _, loaded := tokenCountCache.LoadOrStore(key, tkm); !loaded {
			tokenCountCacheLen.Add(1)
		}
	}
	return tkm
}
