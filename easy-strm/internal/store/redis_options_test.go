package store

import (
	"testing"

	"easy-strm/internal/config"
)

func TestRedisOptionsUsesConfiguredDBAndPool(t *testing.T) {
	opts := redisOptions(config.RedisConfig{Host: "192.168.31.12", Port: 16380, Password: "p", DB: 2, PoolSize: 20})
	if opts.Addr != "192.168.31.12:16380" || opts.Password != "p" || opts.DB != 2 || opts.PoolSize != 20 {
		t.Fatalf("unexpected options: addr=%s db=%d pool=%d", opts.Addr, opts.DB, opts.PoolSize)
	}
	if def := redisOptions(config.RedisConfig{Host: "h", Port: 6379}); def.DB != 0 || def.PoolSize != 0 {
		t.Fatalf("默认应为 DB 0、go-redis 默认连接池: db=%d pool=%d", def.DB, def.PoolSize)
	}
}
