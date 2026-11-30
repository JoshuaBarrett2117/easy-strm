package main

import (
	"easy-strm/internal/dao"
	"easy-strm/internal/service"
)

// sharedTasks 是进程内唯一的任务服务实例：路由（auth.go）、调度器（cron.go）与 main 包内的 STRM 生成都用它，
// 这样运行中任务注册的取消函数对任何入口都可见（此前两个实例各自注册、互相看不到）。
var sharedTasks *service.TaskService

// initSharedTaskService 在 dao.Init / dao.InitTaskHistory 之后调用。
func initSharedTaskService() *service.TaskService {
	sharedTasks = service.NewTaskService(dao.NewTaskRedisDAOWithGlobal())
	return sharedTasks
}

// sharedTaskService 返回共享任务服务；未显式初始化时按当前全局依赖创建（测试与工具入口）。
func sharedTaskService() *service.TaskService {
	if sharedTasks == nil {
		return initSharedTaskService()
	}
	return sharedTasks
}

// taskHistoryRetentionDays 读取系统配置 task_history_retention_days（缺省或非法为 30 天）。
func taskHistoryRetentionDays() int {
	cfg, err := GetSystemConfigByKey(service.TaskHistoryRetentionKey)
	if err != nil || cfg == nil {
		return service.DefaultTaskHistoryRetentionDays
	}
	return service.ParseTaskHistoryRetentionDays(cfg.ConfigVal)
}
