package model

import (
	"errors"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
)

func tokenCacheKey(key string) string {
	return "token:" + common.GenerateHMAC(key)
}

func cacheSetToken(token Token) error {
	key := tokenCacheKey(token.Key)
	token.Clean()
	return common.RedisHSetObj(key, &token, time.Duration(common.RedisKeyCacheSeconds())*time.Second)
}

func cacheDeleteToken(key string) error {
	return common.RedisDelKey(tokenCacheKey(key))
}

func cacheIncrTokenQuota(key string, increment int64) error {
	return common.RedisHIncrBy(tokenCacheKey(key), constant.TokenFiledRemainQuota, increment)
}

func cacheDecrTokenQuota(key string, decrement int64) error {
	return cacheIncrTokenQuota(key, -decrement)
}

func cacheSetTokenField(key string, field string, value string) error {
	return common.RedisHSetField(tokenCacheKey(key), field, value)
}

// CacheGetTokenByKey 从缓存中获取 token，如果缓存中不存在，则从数据库中获取
func cacheGetTokenByKey(key string) (*Token, error) {
	if !common.RedisEnabled {
		return nil, errors.New("redis is not enabled")
	}
	var token Token
	err := common.RedisHGetObj(tokenCacheKey(key), &token)
	if err != nil {
		return nil, err
	}
	token.Key = key
	return &token, nil
}
