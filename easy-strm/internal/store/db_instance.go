package store

import (
	"database/sql"

	"github.com/go-redis/redis/v8"
)

// DB 返回 InitDB 建立的 PostgreSQL 连接池；未初始化时为 nil。
func DB() *sql.DB { return db }

// Redis 返回 InitRedis 建立的 Redis 客户端；未初始化时为 nil。
func Redis() *redis.Client { return redisClient }

// SetDB 替换进程连接池并返回原值，仅供测试注入隔离库或模拟未初始化。
func SetDB(database *sql.DB) *sql.DB {
	previous := db
	db = database
	return previous
}

// SetRedis 替换进程 Redis 客户端并返回原值，仅供测试使用。
func SetRedis(client *redis.Client) *redis.Client {
	previous := redisClient
	redisClient = client
	return previous
}
