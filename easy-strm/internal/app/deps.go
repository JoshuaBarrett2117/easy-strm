package app

import (
	"easy-strm/internal/cloud115"
	"easy-strm/internal/config"
	"easy-strm/internal/scheduler"
	"easy-strm/internal/service"
)

// Deps 是路由装配需要的进程级依赖，由 main 按初始化顺序构造后传入：
// 配置 → 日志 → PostgreSQL/Redis（含迁移）→ dao.Init → 共享 TaskService → Scheduler → 路由。
type Deps struct {
	Config    *config.Config
	Client    *cloud115.Client
	Tasks     *service.TaskService
	Scheduler *scheduler.Scheduler
}
