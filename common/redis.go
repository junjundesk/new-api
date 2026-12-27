package common

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"sync"
	"time"

	"github.com/go-redis/redis/v8"
	"gorm.io/gorm"
)

var RDB *redis.Client
var RedisEnabled = true

// redisOpTimeout bounds every Redis round trip so a slow or unreachable server
// can never pin a request goroutine indefinitely.
const redisOpTimeout = 3 * time.Second

func redisContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), redisOpTimeout)
}

// redisStructField describes one struct field for the Redis hash codec. The
// metadata is computed once per type instead of on every HGETALL/HSET.
type redisStructField struct {
	index int
	name  string
	kind  reflect.Kind
	skip  bool
}

var redisStructFieldsCache sync.Map // reflect.Type -> []redisStructField

func redisStructFields(t reflect.Type) []redisStructField {
	if cached, ok := redisStructFieldsCache.Load(t); ok {
		return cached.([]redisStructField)
	}
	fields := make([]redisStructField, 0, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		fields = append(fields, redisStructField{
			index: i,
			name:  field.Name,
			kind:  field.Type.Kind(),
			skip:  field.Type.String() == "gorm.DeletedAt",
		})
	}
	redisStructFieldsCache.Store(t, fields)
	return fields
}

var (
	redisIncrPreserveTTLScript = redis.NewScript(`
local ttl = redis.call('TTL', KEYS[1])
if ttl <= 0 then
  return 0
end
redis.call('INCRBY', KEYS[1], ARGV[1])
redis.call('EXPIRE', KEYS[1], ttl)
return 1
`)
	redisHIncrPreserveTTLScript = redis.NewScript(`
local ttl = redis.call('TTL', KEYS[1])
if ttl <= 0 then
  return 0
end
redis.call('HINCRBY', KEYS[1], ARGV[1], ARGV[2])
redis.call('EXPIRE', KEYS[1], ttl)
return 1
`)
	redisHSetFieldPreserveTTLScript = redis.NewScript(`
local ttl = redis.call('TTL', KEYS[1])
if ttl <= 0 then
  return 0
end
redis.call('HSET', KEYS[1], ARGV[1], ARGV[2])
redis.call('EXPIRE', KEYS[1], ttl)
return 1
`)
)

func RedisKeyCacheSeconds() int {
	return SyncFrequency
}

// InitRedisClient This function is called after init()
func InitRedisClient() (err error) {
	if os.Getenv("REDIS_CONN_STRING") == "" {
		RedisEnabled = false
		SysLog("REDIS_CONN_STRING not set, Redis is not enabled")
		return nil
	}
	if os.Getenv("SYNC_FREQUENCY") == "" {
		SysLog("SYNC_FREQUENCY not set, use default value 60")
		SyncFrequency = 60
	}
	SysLog("Redis is enabled")
	opt, err := redis.ParseURL(os.Getenv("REDIS_CONN_STRING"))
	if err != nil {
		FatalLog("failed to parse Redis connection string: " + err.Error())
	}
	opt.PoolSize = GetEnvOrDefault("REDIS_POOL_SIZE", 100)
	RDB = redis.NewClient(opt)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err = RDB.Ping(ctx).Result()
	if err != nil {
		FatalLog("Redis ping test failed: " + err.Error())
	}
	if DebugEnabled {
		SysLog(fmt.Sprintf("Redis connected to %s", opt.Addr))
		SysLog(fmt.Sprintf("Redis database: %d", opt.DB))
	}
	return err
}

func ParseRedisOption() *redis.Options {
	opt, err := redis.ParseURL(os.Getenv("REDIS_CONN_STRING"))
	if err != nil {
		FatalLog("failed to parse Redis connection string: " + err.Error())
	}
	return opt
}

func RedisSet(key string, value string, expiration time.Duration) error {
	if DebugEnabled {
		SysLog(fmt.Sprintf("Redis SET: key=%s, value=%s, expiration=%v", key, value, expiration))
	}
	ctx, cancel := redisContext()
	defer cancel()
	return RDB.Set(ctx, key, value, expiration).Err()
}

func RedisGet(key string) (string, error) {
	if DebugEnabled {
		SysLog(fmt.Sprintf("Redis GET: key=%s", key))
	}
	ctx, cancel := redisContext()
	defer cancel()
	val, err := RDB.Get(ctx, key).Result()
	return val, err
}

//func RedisExpire(key string, expiration time.Duration) error {
//	ctx := context.Background()
//	return RDB.Expire(ctx, key, expiration).Err()
//}
//
//func RedisGetEx(key string, expiration time.Duration) (string, error) {
//	ctx := context.Background()
//	return RDB.GetSet(ctx, key, expiration).Result()
//}

func RedisDel(key string) error {
	if DebugEnabled {
		SysLog(fmt.Sprintf("Redis DEL: key=%s", key))
	}
	ctx, cancel := redisContext()
	defer cancel()
	return RDB.Del(ctx, key).Err()
}

func RedisDelKey(key string) error {
	if DebugEnabled {
		SysLog(fmt.Sprintf("Redis DEL Key: key=%s", key))
	}
	ctx, cancel := redisContext()
	defer cancel()
	return RDB.Del(ctx, key).Err()
}

func RedisHSetObj(key string, obj interface{}, expiration time.Duration) error {
	if DebugEnabled {
		SysLog(fmt.Sprintf("Redis HSET: key=%s, obj=%+v, expiration=%v", key, obj, expiration))
	}
	ctx, cancel := redisContext()
	defer cancel()

	v := reflect.ValueOf(obj).Elem()
	fields := redisStructFields(v.Type())
	data := make(map[string]interface{}, len(fields))
	for _, field := range fields {
		if field.skip {
			continue
		}
		value := v.Field(field.index)
		if value.Kind() == reflect.Ptr {
			if value.IsNil() {
				data[field.name] = ""
				continue
			}
			value = value.Elem()
		}
		if value.Kind() == reflect.Bool {
			data[field.name] = strconv.FormatBool(value.Bool())
			continue
		}
		data[field.name] = fmt.Sprintf("%v", value.Interface())
	}

	txn := RDB.TxPipeline()
	txn.HSet(ctx, key, data)

	// 只有在 expiration 大于 0 时才设置过期时间
	if expiration > 0 {
		txn.Expire(ctx, key, expiration)
	}

	_, err := txn.Exec(ctx)
	if err != nil {
		return fmt.Errorf("failed to execute transaction: %w", err)
	}
	return nil
}

func RedisHGetObj(key string, obj interface{}) error {
	if DebugEnabled {
		SysLog(fmt.Sprintf("Redis HGETALL: key=%s", key))
	}
	ctx, cancel := redisContext()
	defer cancel()

	result, err := RDB.HGetAll(ctx, key).Result()
	if err != nil {
		return fmt.Errorf("failed to load hash from Redis: %w", err)
	}

	if len(result) == 0 {
		return fmt.Errorf("key %s not found in Redis", key)
	}

	// Handle both pointer and non-pointer values
	val := reflect.ValueOf(obj)
	if val.Kind() != reflect.Ptr {
		return fmt.Errorf("obj must be a pointer to a struct, got %T", obj)
	}

	v := val.Elem()
	if v.Kind() != reflect.Struct {
		return fmt.Errorf("obj must be a pointer to a struct, got pointer to %T", v.Interface())
	}

	for _, field := range redisStructFields(v.Type()) {
		if field.skip {
			continue
		}
		value, ok := result[field.name]
		if !ok {
			continue
		}
		fieldValue := v.Field(field.index)

		// Handle pointer types
		if fieldValue.Kind() == reflect.Ptr {
			if value == "" {
				continue
			}
			if fieldValue.IsNil() {
				fieldValue.Set(reflect.New(fieldValue.Type().Elem()))
			}
			fieldValue = fieldValue.Elem()
		}

		// Enhanced type handling for Token struct
		switch fieldValue.Kind() {
		case reflect.String:
			fieldValue.SetString(value)
		case reflect.Int, reflect.Int64:
			intValue, err := strconv.ParseInt(value, 10, 64)
			if err != nil {
				return fmt.Errorf("failed to parse int field %s: %w", field.name, err)
			}
			fieldValue.SetInt(intValue)
		case reflect.Bool:
			boolValue, err := strconv.ParseBool(value)
			if err != nil {
				return fmt.Errorf("failed to parse bool field %s: %w", field.name, err)
			}
			fieldValue.SetBool(boolValue)
		case reflect.Struct:
			// Special handling for gorm.DeletedAt
			if fieldValue.Type().String() == "gorm.DeletedAt" {
				if value != "" {
					timeValue, err := time.Parse(time.RFC3339, value)
					if err != nil {
						return fmt.Errorf("failed to parse DeletedAt field %s: %w", field.name, err)
					}
					fieldValue.Set(reflect.ValueOf(gorm.DeletedAt{Time: timeValue, Valid: true}))
				}
			}
		default:
			return fmt.Errorf("unsupported field type: %s for field %s", fieldValue.Kind(), field.name)
		}
	}

	return nil
}

// RedisIncr Add this function to handle atomic increments
func RedisIncr(key string, delta int64) error {
	if DebugEnabled {
		SysLog(fmt.Sprintf("Redis INCR: key=%s, delta=%d", key, delta))
	}
	ctx, cancel := redisContext()
	defer cancel()
	// Single round trip: only keys that already carry a TTL are incremented,
	// and the original TTL is preserved.
	return redisIncrPreserveTTLScript.Run(ctx, RDB, []string{key}, delta).Err()
}

func RedisHIncrBy(key, field string, delta int64) error {
	if DebugEnabled {
		SysLog(fmt.Sprintf("Redis HINCRBY: key=%s, field=%s, delta=%d", key, field, delta))
	}
	ctx, cancel := redisContext()
	defer cancel()
	return redisHIncrPreserveTTLScript.Run(ctx, RDB, []string{key}, field, delta).Err()
}

func RedisHSetField(key, field string, value interface{}) error {
	if DebugEnabled {
		SysLog(fmt.Sprintf("Redis HSET field: key=%s, field=%s, value=%v", key, field, value))
	}
	ctx, cancel := redisContext()
	defer cancel()
	return redisHSetFieldPreserveTTLScript.Run(ctx, RDB, []string{key}, field, value).Err()
}
