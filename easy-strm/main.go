// easy-strm 后端入口：只负责按顺序装配进程依赖并启动 HTTP 服务。
// 业务代码在 internal/ 下：app（路由装配与 HTTP 中间件）、scheduler（统一调度与 115 STRM 生成）、
// cloud115（115 客户端）、store（PostgreSQL/Redis 连接与旧版数据访问函数）、netproxy、config、applog。
package main

import (
	"context"

	"easy-strm/internal/app"
	"easy-strm/internal/applog"
	"easy-strm/internal/cloud115"
	"easy-strm/internal/config"
	"easy-strm/internal/dao"
	pkglogger "easy-strm/internal/pkg/logger"
	"easy-strm/internal/scheduler"
	"easy-strm/internal/service"
	"easy-strm/internal/store"
)

func main() {
	// 初始化Windows控制台UTF-8编码
	initWindowsConsole()

	cfg := config.Load()
	applog.Init(cfg)
	r := app.NewRouter()
	pkglogger.WithContext(nil, "startup").Log(pkglogger.INFO, "配置加载完成", pkglogger.Fields{"event": "startup"}, nil)

	// 创建115 open客户端
	client := cloud115.NewClient(cfg)
	pkglogger.Info("Created 115 open client")

	// 初始化数据库连接（含 goose 迁移）
	if err := store.InitDB(cfg); err != nil {
		pkglogger.Error("Failed to initialize database: error_type=%T", err)
		return
	}
	pkglogger.Info("Database connected successfully")

	if err := store.InitRedis(cfg); err != nil {
		pkglogger.Error("Failed to initialize Redis: %v", err)
		return
	}
	pkglogger.Info("Redis connected successfully")

	// 确保 admin 用户存在且为管理员角色
	if err := store.SeedAdmin(); err != nil {
		pkglogger.Error("Failed to seed admin user: %v", err)
	}

	// 初始化 DAO 层（在所有服务与路由创建之前）
	dao.Init(store.DB(), store.Redis())
	dao.InitDAO(store.DB())
	// 任务体系：终态任务归档到 t_task_history；全进程共用一个 TaskService。
	dao.InitTaskHistory(store.DB())
	// STRM 签名密钥在任何生成与播放之前载入内存；之后签名/校验不再访问数据库。
	if err := service.InitStrmSigning(dao.NewSystemConfigDAO()); err != nil {
		pkglogger.Error("STRM 签名初始化失败，本次运行不签名也不校验: %v", err)
	}
	tasks := app.NewSharedTaskService()
	go tasks.ArchiveTerminalTasks(true) // 补写升级前 Redis 中已结束的任务
	maintenanceCtx, stopMaintenance := context.WithCancel(context.Background())
	defer stopMaintenance()
	tasks.StartHistoryMaintenance(maintenanceCtx, app.TaskHistoryRetentionDays)

	// 统一调度器：此时只注册内置处理器，不装载任务
	sched := scheduler.New(tasks)

	deps := app.Deps{Config: cfg, Client: client, Tasks: tasks, Scheduler: sched}
	app.SetupPublicRoutes(r, deps)
	embyProxyService := app.SetupProtectedRoutes(r, deps)
	defer embyProxyService.Close()

	// 业务处理器全部注册后再装载，避免任务未注册或调度引擎未启动。
	if err := sched.LoadTasksFromDB(); err != nil {
		pkglogger.Error("定时任务装载异常，请检查任务配置及数据库: %v", err)
	}
	defer sched.Stop()

	app.Serve(r, embyProxyService.Close)
}
