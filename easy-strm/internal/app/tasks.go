package app

import (
	"easy-strm/internal/dao"
	"easy-strm/internal/service"
	"easy-strm/internal/store"
)

// NewSharedTaskService 创建进程内唯一的任务服务实例，须在 dao.Init / dao.InitTaskHistory 之后调用。
// main 把同一实例交给路由（Deps.Tasks）与调度器（scheduler.New），运行中任务注册的取消函数对任何入口都可见。
// 不要在别处再新建 TaskService（TestSharedTaskServiceIsSingleton 会检查源码）。
func NewSharedTaskService() *service.TaskService {
	return service.NewTaskService(dao.NewTaskRedisDAOWithGlobal())
}

// TaskHistoryRetentionDays 读取系统配置 task_history_retention_days（缺省或非法为 30 天）。
func TaskHistoryRetentionDays() int {
	cfg, err := store.GetSystemConfigByKey(service.TaskHistoryRetentionKey)
	if err != nil || cfg == nil {
		return service.DefaultTaskHistoryRetentionDays
	}
	return service.ParseTaskHistoryRetentionDays(cfg.ConfigVal)
}
