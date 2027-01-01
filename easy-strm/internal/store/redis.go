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
	pkglogger.Debug("Connecting to Redis at %s:%d db=%d", config.Redis.Host, config.Redis.Port, config.Redis.DB)
	redisClient = redis.NewClient(redisOptions(config.Redis))

	// 测试连接
	_, err := redisClient.Ping(ctx).Result()
	if err != nil {
		pkglogger.Error("Failed to connect to Redis: %v", err)
		return err
	}

	pkglogger.Debug("Redis connected successfully")
	return nil
}

// redisOptions 按配置组装客户端参数：地址、密码、库号（默认 0）与连接池上限（0 用 go-redis 默认值）。
func redisOptions(c config.RedisConfig) *redis.Options {
	opts := &redis.Options{
		Addr:     fmt.Sprintf("%s:%d", c.Host, c.Port),
		Password: c.Password,
		DB:       c.DB,
	}
	if c.PoolSize > 0 {
		opts.PoolSize = c.PoolSize
	}
	return opts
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
