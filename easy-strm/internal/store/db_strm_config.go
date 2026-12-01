package store

import (
	"database/sql"

	"easy-strm/internal/dao"
	pkglogger "easy-strm/internal/pkg/logger"
)

// GetStrmConfigByID 按 ID 读取 STRM 输出（不存在返回 sql.ErrNoRows）。
func GetStrmConfigByID(id int) (*StrmConfig, error) {
	pkglogger.Debug("Getting strm config by ID: %d", id)
	cfg, err := dao.NewStrmConfigDAO().GetByID(id)
	if err != nil {
		pkglogger.Error("Failed to get strm config by ID %d: %v", id, err)
		return nil, err
	}
	if cfg == nil {
		return nil, sql.ErrNoRows
	}
	return cfg, nil
}

// GetAllStrmConfig 获取所有STRM配置（排序字段经白名单转换，未知字段按 id 排序）。
func GetAllStrmConfig(sortField, sortOrder string) ([]*StrmConfig, error) {
	list, err := dao.NewStrmConfigDAO().GetAll(sortField, sortOrder)
	if err != nil {
		pkglogger.Error("Failed to get all strm configs: %v", err)
	}
	return list, err
}
