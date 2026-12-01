package main

import (
	"database/sql"
	"easy-strm/internal/dao"
	"easy-strm/internal/service"
	"fmt"
)

func buildFullGenerateCronTaskName(strmConfigID int) string {
	return fmt.Sprintf("STRM全量生成-%d", strmConfigID)
}

func GetStrmConfigByID(id int) (*StrmConfig, error) {
	Debug("Getting strm config by ID: %d", id)
	cfg, err := dao.NewStrmConfigDAO().GetByID(id)
	if err != nil {
		Error("Failed to get strm config by ID %d: %v", id, err)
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
		Error("Failed to get all strm configs: %v", err)
	}
	return list, err
}

// CreateStrmConfig 将旧入口转发给统一Service，避免配置与任务分开提交。
func CreateStrmConfig(cloud int, netPath, localPath, expr, extension, mode string, source, target int, targetDir string, cleanup bool, threshold int, policy string, concurrency int, behaviorSyncEnabled bool, behaviorSyncInterval int) (*StrmConfig, error) {
	return strmWriteService().CreateConfigExt(cloud, netPath, localPath, expr, extension, mode, source, target, targetDir, cleanup, threshold, policy, concurrency, behaviorSyncEnabled, behaviorSyncInterval)
}

// UpdateStrmConfig 将旧入口转发给统一Service。
func UpdateStrmConfig(id, cloud int, netPath, localPath, expr, extension, mode string, source, target int, targetDir string, cleanup bool, threshold int, policy string, concurrency int, behaviorSyncEnabled bool, behaviorSyncInterval int) (*StrmConfig, error) {
	return strmWriteService().UpdateConfigExt(id, cloud, netPath, localPath, expr, extension, mode, source, target, targetDir, cleanup, threshold, policy, concurrency, behaviorSyncEnabled, behaviorSyncInterval)
}

// DeleteStrmConfig 删除配置及全部关联调度。
func DeleteStrmConfig(id int) error { return strmWriteService().DeleteConfig(id) }
func strmWriteService() *service.StrmService {
	s := service.NewStrmService(dao.NewStrmConfigDAO(), dao.NewStrmFileDAO(), dao.NewCronTaskDAO())
	s.SetScheduler(scheduler)
	return s
}
