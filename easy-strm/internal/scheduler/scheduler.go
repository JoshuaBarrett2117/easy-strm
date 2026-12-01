package scheduler

import (
	"context"
	"fmt"
	"strings"
	"time"

	"easy-strm/internal/applog"
	"easy-strm/internal/config"
	"easy-strm/internal/dao"
	"easy-strm/internal/domain"
	"easy-strm/internal/netproxy"
	pkglogger "easy-strm/internal/pkg/logger"
	"easy-strm/internal/service"
	"easy-strm/internal/store"
)

// Scheduler 是进程内唯一的统一调度器：持有 service.CronService 与共享 TaskService，
// 负责注册内置处理器（STRM 全量/增量、清空目录、冷却恢复、日志/识别缓存清理、115 行为同步）
// 以及 115 STRM 生成入口。由 main 在 dao.Init 之后创建，路由装配后再 LoadTasksFromDB。
type Scheduler struct {
	cron  *service.CronService
	tasks *service.TaskService
}

// New 创建调度器并注册内置处理器；此时不启动调度，也不读取任务。
func New(tasks *service.TaskService) *Scheduler {
	s := &Scheduler{cron: service.NewCronService(dao.NewCronTaskDAO()), tasks: tasks}
	s.cron.SetTaskService(tasks)
	s.registerBuiltinHandlers()
	return s
}

// Cron 返回底层统一调度服务（供控制器、Telegram、待处理汇总等复用同一实例）。
func (s *Scheduler) Cron() *service.CronService { return s.cron }

// RegisterShareStrmHandlers 注册分享 STRM 增量导出与全量对账两个处理器。
func (s *Scheduler) RegisterShareStrmHandlers(exporter *service.ShareStrmService) {
	service.RegisterShareStrmCronHandlers(s.cron, exporter)
}

func (s *Scheduler) registerBuiltinHandlers() {
	scheduler := s.cron
	cloud115Service := service.NewCloud115Service(dao.NewCloud115DAO())
	cleanup := service.NewDirectoryCleanupService(cleanup115Client{}, dao.NewCloud115DAO().GetByID)
	scheduler.Register(service.CronHandler{Key: "cleanup_directories", Name: "定时清空目录", DefaultCron: "0 0 3 * * *", Parameters: []service.CronParameter{}, Execute: cleanup.Execute})
	scheduler.Register(service.CronHandler{Key: "cooling_recovery", Name: "账号冷却恢复", Parameters: []service.CronParameter{}, Execute: func(ctx context.Context, t *domain.CronTask, id string) (string, error) {
		return "账号冷却检查完成", cloud115Service.CheckAndRecoverCoolingAccounts()
	}})
	params := []service.CronParameter{{Key: "cloud115_id", Label: "115账号ID"}, {Key: "strm_config_id", Label: "STRM输出ID"}}
	for _, kind := range []string{"full_generate", "incremental_sync"} {
		handlerParams := append([]service.CronParameter(nil), params...)
		if kind == "full_generate" {
			handlerParams = append(handlerParams, service.CronParameter{Key: "clear_before_generate", Label: "生成前清空目标目录全部内容", Type: "boolean"})
		}
		name := "STRM全量生成"
		if kind == "incremental_sync" {
			name = "STRM增量同步"
		}
		scheduler.Register(service.CronHandler{Key: kind, Name: name, Parameters: handlerParams, Execute: func(ctx context.Context, t *domain.CronTask, id string) (string, error) {
			cfg, e := store.GetStrmConfigByID(t.StrmConfigID)
			if e != nil {
				return "", e
			}
			if cfg == nil {
				return "", fmt.Errorf("STRM配置不存在")
			}
			cloud, e := store.GetCloud115ByID(t.Cloud115ID)
			if e != nil {
				return "", e
			}
			if cloud == nil {
				return "", fmt.Errorf("115账号不存在")
			}
			if t.Handler == "full_generate" {
				cfg.ClearBeforeGenerate, _ = t.Params["clear_before_generate"].(bool)
				r, e := s.RunFullStrmGenerate(cfg, cloud, id)
				if e != nil {
					return "", e
				}
				return fmt.Sprintf("生成%d个STRM文件", r.Total), nil
			}
			r, e := s.RunIncrementalSync(cfg, cloud, id)
			if e != nil {
				return "", e
			}
			return fmt.Sprintf("新增%d，删除%d，跳过%d", r.Added, r.Deleted, r.Skipped), nil
		}})
	}
	scheduler.Register(service.CronHandler{Key: "log_cleanup", Name: "日志清理", Parameters: []service.CronParameter{}, Execute: func(ctx context.Context, t *domain.CronTask, id string) (string, error) {
		if !applog.Initialized() {
			return "", fmt.Errorf("日志服务未初始化")
		}
		days := applog.KeepDays()
		cfg, e := store.GetSystemConfigByKey("log_save_day_limit")
		if e != nil {
			return "", e
		}
		if cfg != nil {
			var value int
			if _, e = fmt.Sscanf(cfg.ConfigVal, "%d", &value); e == nil && value > 0 {
				days = value
			}
		}
		return "日志清理完成", applog.CleanOldLogs(applog.Dir(), days)
	}})
	scheduler.Register(service.CronHandler{Key: "identify_cache_cleanup", Name: "识别缓存清理", Parameters: []service.CronParameter{{Key: "keep_days", Label: "保留天数", Default: 30}}, Execute: func(ctx context.Context, t *domain.CronTask, id string) (string, error) {
		n, e := dao.NewIdentifyCacheDAO().DeleteOlderThan(service.CronInt(t.Params, "keep_days"))
		return fmt.Sprintf("已清理%d条缓存", n), e
	}})
	scheduler.Register(service.CronHandler{
		Key:         "behavior_sync",
		Name:        "115操作事件增量同步",
		DefaultCron: "0 */10 * * * *",
		Parameters: []service.CronParameter{
			{Key: "max_events", Label: "单配置单次最多处理事件数", Default: 500},
		},
		Execute: func(ctx context.Context, t *domain.CronTask, id string) (string, error) {
			limit := service.CronInt(t.Params, "max_events")
			if limit <= 0 {
				limit = 500
			}
			schedules, err := dao.NewStrmConfigDAO().ListBehaviorSyncSchedules()
			if err != nil {
				return "", err
			}
			if len(schedules) == 0 {
				return "无启用的增量同步配置", nil
			}
			store := dao.NewBehaviorDAO(store.DB())
			remote := service.NewBehaviorHTTPClient(netproxy.NewHTTPClient(30 * time.Second))
			emby := service.NewEmbyService(dao.NewSystemConfigDAO(), netproxy.NewHTTPClient(15*time.Second))
			refresher := service.NewEmbyBehaviorRefresher(emby)
			syncService := service.NewBehaviorSyncService(store, remote, refresher, func() string { return config.Get().ServerURL })
			parts := make([]string, 0, len(schedules))
			failed := make([]string, 0)
			ran := 0
			for _, schedule := range schedules {
				if err = ctx.Err(); err != nil {
					break
				}
				// 按配置各自周期节流：未到周期跳过，避免一个全局任务把每个配置都打满。
				if schedule.Interval > 0 && schedule.LastRunAt != nil && time.Since(*schedule.LastRunAt) < time.Duration(schedule.Interval)*time.Second {
					parts = append(parts, fmt.Sprintf("配置%d未到周期", schedule.ID))
					continue
				}
				stats, runErr := syncService.Run(ctx, schedule.ID, limit)
				if runErr != nil {
					failed = append(failed, fmt.Sprintf("配置%d: %v", schedule.ID, runErr))
					continue
				}
				ran++
				parts = append(parts, fmt.Sprintf("配置%d: 拉取%d 命中%d 生成%d 跳过%d", schedule.ID, stats.Fetched, stats.Matched, stats.Generated, stats.Skipped))
			}
			summary := fmt.Sprintf("处理%d个配置；%s", ran, strings.Join(parts, "；"))
			if len(failed) > 0 {
				// 失败原因必须进入执行摘要，否则 last_run_message 只剩空壳，无法定位。
				summary = fmt.Sprintf("%s；失败：%s", summary, strings.Join(failed, "；"))
				return summary, fmt.Errorf("%s", summary)
			}
			return summary, nil
		},
	})
}

// LoadTasksFromDB 统一装载任务并启动调度（须在全部处理器注册后调用）。
func (s *Scheduler) LoadTasksFromDB() error { return s.cron.LoadTasksFromDB() }

// Stop 停止调度。
func (s *Scheduler) Stop() {
	if s != nil && s.cron != nil {
		s.cron.Stop()
	}
}

// Execute 手动执行一次定时任务（定时任务页“立即执行”、Telegram 指令）。
func (s *Scheduler) Execute(task *domain.CronTask) {
	if _, err := s.cron.Run(task.ID, "manual"); err != nil {
		pkglogger.Error("任务启动失败: %v", err)
	}
}
