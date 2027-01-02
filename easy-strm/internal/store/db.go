package store

import (
	"context"
	"database/sql"
	"easy-strm/internal/config"
	pkglogger "easy-strm/internal/pkg/logger"
	"fmt"
	"strings"
	"time"

	"easy-strm/internal/dbmigrate"

	_ "github.com/lib/pq"
)

var db *sql.DB

// playbackDB 播放取链专用的小连接池（与主池同库），避免后台任务占满主池时播放请求排队。
var playbackDB *sql.DB

// applyPool 按配置设置连接池；非正数沿用默认值。
func applyPool(database *sql.DB, pool config.PostgreSQLPoolConfig) config.PostgreSQLPoolConfig {
	defaults := config.DefaultPostgreSQLPool()
	if pool.MaxOpenConns <= 0 {
		pool.MaxOpenConns = defaults.MaxOpenConns
	}
	if pool.MaxIdleConns <= 0 {
		pool.MaxIdleConns = defaults.MaxIdleConns
	}
	if pool.MaxIdleConns > pool.MaxOpenConns {
		pool.MaxIdleConns = pool.MaxOpenConns
	}
	if pool.ConnMaxLifetimeSec <= 0 {
		pool.ConnMaxLifetimeSec = defaults.ConnMaxLifetimeSec
	}
	if pool.ConnMaxIdleTimeSec <= 0 {
		pool.ConnMaxIdleTimeSec = defaults.ConnMaxIdleTimeSec
	}
	database.SetMaxOpenConns(pool.MaxOpenConns)
	database.SetMaxIdleConns(pool.MaxIdleConns)
	database.SetConnMaxLifetime(time.Duration(pool.ConnMaxLifetimeSec) * time.Second)
	database.SetConnMaxIdleTime(time.Duration(pool.ConnMaxIdleTimeSec) * time.Second)
	return pool
}

// PlaybackDB 返回播放专用连接池；未单独建立时回落主池。
func PlaybackDB() *sql.DB {
	if playbackDB != nil {
		return playbackDB
	}
	return db
}

// buildPostgresDSN 将禁用并行查询作为启动参数，覆盖池扩容、连接替换及其上的事务，不影响其他应用。
func buildPostgresDSN(config *config.Config) string {
	return fmt.Sprintf("host=%s port=%d user=%s password=%s dbname=%s sslmode=disable client_encoding=UTF8 max_parallel_workers_per_gather=0",
		quotePostgresDSNValue(config.PostgreSQL.Host),
		config.PostgreSQL.Port,
		quotePostgresDSNValue(config.PostgreSQL.User),
		quotePostgresDSNValue(config.PostgreSQL.Password),
		quotePostgresDSNValue(config.PostgreSQL.Database),
	)
}

// quotePostgresDSNValue 按 lib/pq 规则转义反斜杠和单引号，防止空白或配置值改变连接参数。
func quotePostgresDSNValue(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, `'`, `\'`)
	return "'" + value + "'"
}

// InitDB 连接 PostgreSQL 并执行嵌入二进制的版本化迁移（internal/dbmigrate）。
// 结构变更只能通过新增 internal/dbmigrate/migrations/NNNNN_xxx.sql 完成，不要在这里内联 DDL。
func InitDB(config *config.Config) error {
	connStr := buildPostgresDSN(config)

	pkglogger.Debug("Connecting to database")

	var err error
	db, err = sql.Open("postgres", connStr)
	if err != nil {
		pkglogger.Error("Failed to open database connection: error_type=%T", err)
		return err
	}

	if err = db.Ping(); err != nil {
		pkglogger.Error("Failed to ping database: error_type=%T", err)
		return err
	}
	pool := applyPool(db, config.PostgreSQL.Pool)
	if n := config.PostgreSQL.Pool.PlaybackConns; n > 0 {
		if playbackDB, err = sql.Open("postgres", connStr); err != nil {
			return err
		}
		// 播放池常驻空闲连接且不按空闲时间回收，取链时不需要新建连接。
		playbackDB.SetMaxOpenConns(n)
		playbackDB.SetMaxIdleConns(n)
		playbackDB.SetConnMaxLifetime(time.Duration(pool.ConnMaxLifetimeSec) * time.Second)
		if err = playbackDB.Ping(); err != nil {
			pkglogger.Error("Failed to ping playback database pool: error_type=%T", err)
			return err
		}
	}
	pkglogger.Info("Database pool: max_open=%d max_idle=%d lifetime=%ds idle_time=%ds playback=%d", pool.MaxOpenConns, pool.MaxIdleConns, pool.ConnMaxLifetimeSec, pool.ConnMaxIdleTimeSec, config.PostgreSQL.Pool.PlaybackConns)

	if err = dbmigrate.Up(context.Background(), db); err != nil {
		pkglogger.Error("Database migration failed: %v", err)
		return err
	}
	pkglogger.Info("Database initialized successfully")
	return nil
}
