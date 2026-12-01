package store

import (
	"easy-strm/internal/dao"
	pkglogger "easy-strm/internal/pkg/logger"
	"fmt"
)

func GetSystemConfigByKey(key string) (*SystemConfig, error) {
	if key == "share_strm_incremental_watermark" {
		return nil, nil
	}
	pkglogger.Debug("Getting system config by key: %s", key)
	config := &SystemConfig{}
	err := db.QueryRow("SELECT id, config_key, config_val, create_time, update_time FROM t_system_config WHERE config_key = $1", key).Scan(
		&config.ID, &config.ConfigKey, &config.ConfigVal, &config.CreateTime, &config.UpdateTime)
	if err != nil {
		pkglogger.Debug("System config not found by key: %s", key)
		return nil, err
	}
	pkglogger.Debug("Found system config by key %s", key)
	return config, nil
}

// UpsertSystemConfig 创建或更新系统配置

func UpsertSystemConfig(key, value string) (*SystemConfig, error) {
	if key == "share_strm_incremental_watermark" {
		return nil, fmt.Errorf("内部水位不可通过配置接口修改")
	}
	defer dao.InvalidateSystemConfigCache(db)
	pkglogger.Debug("Upserting system config: %s", key)
	config := &SystemConfig{}
	err := db.QueryRow(`
		INSERT INTO t_system_config (config_key, config_val)
		VALUES ($1, $2)
		ON CONFLICT (config_key) DO UPDATE SET config_val = $2
		RETURNING id, config_key, config_val, create_time, update_time
	`, key, value).Scan(&config.ID, &config.ConfigKey, &config.ConfigVal, &config.CreateTime, &config.UpdateTime)
	if err != nil {
		pkglogger.Error("Failed to upsert system config %s: %v", key, err)
		return nil, err
	}
	pkglogger.Info("Upserted system config: %s", key)
	return config, nil
}
