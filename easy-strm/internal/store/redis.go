package store

import (
	"context"
	"easy-strm/internal/config"
	pkglogger "easy-strm/internal/pkg/logger"
	"fmt"
	"time"

	"github.com/go-redis/redis/v8"
)

var redisClient *redis.Client
var ctx = context.Background()

// InitRedis 连接 Redis 并做一次 PING。
func InitRedis(config *config.Config) error {
	pkglogger.Debug("Connecting to Redis at %s:%d", config.Redis.Host, config.Redis.Port)
	// 创建Redis客户端
	redisClient = redis.NewClient(&redis.Options{
		Addr:     fmt.Sprintf("%s:%d", config.Redis.Host, config.Redis.Port),
		Password: config.Redis.Password,
		DB:       0, // 使用默认DB
	})

	// 测试连接
	_, err := redisClient.Ping(ctx).Result()
	if err != nil {
		pkglogger.Error("Failed to connect to Redis: %v", err)
		return err
	}

	pkglogger.Debug("Redis connected successfully")
	return nil
}

// SetToken 设置JWT token到Redis
func SetToken(userID int, token string) error {
	key := fmt.Sprintf("easy_strm:token:%d", userID)
	pkglogger.Debug("Setting token for user %d in Redis", userID)
	// 设置token过期时间为24小时
	err := redisClient.Set(ctx, key, token, 24*time.Hour).Err()
	if err != nil {
		pkglogger.Error("Failed to set token for user %d: %v", userID, err)
	}
	return err
}

// GetToken 从Redis获取JWT token
func GetToken(userID int) (string, error) {
	key := fmt.Sprintf("easy_strm:token:%d", userID)
	pkglogger.Debug("Getting token for user %d from Redis", userID)
	token, err := redisClient.Get(ctx, key).Result()
	if err != nil {
		pkglogger.Debug("Token for user %d not found: %v", userID, err)
	}
	return token, err
}

// MigrateRedisKeys 迁移旧的Redis key到新的key格式（添加easy_strm前缀）
func MigrateRedisKeys() error {
	pkglogger.Info("Starting Redis key migration...")

	migratedCount := 0

	oldNewKeyPairs := []struct {
		oldPattern string
		newPrefix  string
	}{
		{"token:*", "easy_strm:token:"},
		{"strm:task:*", "easy_strm:task:"},
	}

	for _, pair := range oldNewKeyPairs {
		keys, err := redisClient.Keys(ctx, pair.oldPattern).Result()
		if err != nil {
			pkglogger.Debug("No keys found for pattern %s: %v", pair.oldPattern, err)
			continue
		}

		for _, oldKey := range keys {
			var newKey string
			if pair.oldPattern == "token:*" {
				newKey = "easy_strm:" + oldKey
			} else if pair.oldPattern == "strm:task:*" {
				newKey = "easy_strm:task:" + oldKey[len("strm:task:"):]
			}

			exists, err := redisClient.Exists(ctx, newKey).Result()
			if err != nil {
				pkglogger.Warn("Failed to check if new key %s exists: %v", newKey, err)
				continue
			}

			if exists > 0 {
				pkglogger.Debug("New key %s already exists, skipping migration of %s", newKey, oldKey)
				redisClient.Del(ctx, oldKey)
				continue
			}

			ttl, err := redisClient.TTL(ctx, oldKey).Result()
			if err != nil {
				pkglogger.Warn("Failed to get TTL for key %s: %v", oldKey, err)
				ttl = -1
			}

			value, err := redisClient.Get(ctx, oldKey).Result()
			if err != nil {
				pkglogger.Warn("Failed to get value for key %s: %v", oldKey, err)
				continue
			}

			if ttl > 0 {
				err = redisClient.Set(ctx, newKey, value, ttl).Err()
			} else {
				err = redisClient.Set(ctx, newKey, value, 0).Err()
			}

			if err != nil {
				pkglogger.Error("Failed to set new key %s: %v", newKey, err)
				continue
			}

			redisClient.Del(ctx, oldKey)
			pkglogger.Debug("Migrated key: %s -> %s", oldKey, newKey)
			migratedCount++
		}
	}

	if migratedCount > 0 {
		pkglogger.Info("Redis key migration completed, %d keys migrated", migratedCount)
	} else {
		pkglogger.Info("No Redis keys needed migration")
	}

	return nil
}
