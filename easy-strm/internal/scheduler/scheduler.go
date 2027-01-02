package scheduler

import (
	"context"
	"fmt"
	"strings"
	"sync"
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
	// 整理后自动生成与索引回填的进程内状态（防抖、单飞），首次使用时创建。
	postOnce sync.Once
	post     *postOrganizeState
	// dirTreeStop 目录树文件定期清理的停止信号。
	dirTreeStop chan struct{}
	// indexRebuild 手动“重建增量索引”的进度（进程内，最近一次）。
	indexRebuild behaviorIndexRebuild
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

// registerBuiltinHandlers 注册内置定时任务处理器；每个处理器的构造各自独立，便于单独阅读与测试。
func (s *Scheduler) registerBuiltinHandlers() {
	cloud115Service := service.NewCloud115Service(dao.NewCloud115DAO())
	cleanup := service.NewDirectoryCleanupService(cleanup115Client{}, dao.NewCloud115DAO().GetByID)
	handlers := []service.CronHandler{
		{Key: "cleanup_directories", Name: "定时清空目录", DefaultCron: "0 0 3 * * *", Parameters: []service.CronParameter{}, Execute: cleanup.Execute},
		{Key: "cooling_recovery", Name: "账号冷却恢复", Parameters: []service.CronParameter{}, Execute: func(ctx context.Context, t *domain.CronTask, id string) (string, error) {
			return "账号冷却检查完成", cloud115Service.CheckAndRecoverCoolingAccounts()
		}},
		s.strmHandler("full_generate"),
		s.strmHandler("incremental_sync"),
		{Key: "log_cleanup", Name: "日志清理", Parameters: []service.CronParameter{}, Execute: runLogCleanup},
		{Key: "identify_cache_cleanup", Name: "识别缓存清理", Parameters: []service.CronParameter{{Key: "keep_days", Label: "保留天数", Default: 30}}, Execute: runIdentifyCacheCleanup},
		{
			Key:         "behavior_sync",
			Name:        "115操作事件增量同步",
			DefaultCron: "0 */10 * * * *",
			Parameters:  []service.CronParameter{{Key: "max_events", Label: "单配置单次最多处理事件数", Default: 500}},
			Execute:     runBehaviorSync,
		},
	}
	for _, handler := range handlers {
		s.cron.Register(handler)
	}
}

// strmHandler 构造 STRM 全量生成或增量同步处理器；两者共享 115 账号与 STRM 配置参数。
func (s *Scheduler) strmHandler(kind string) service.CronHandler {
	params := []service.CronParameter{{Key: "cloud115_id", Label: "115账号ID"}, {Key: "strm_config_id", Label: "STRM输出ID"}}
	name := "STRM增量同步"
	if kind == "full_generate" {
		name = "STRM全量生成"
		params = append(params, service.CronParameter{Key: "clear_before_generate", Label: "生成前清空目标目录全部内容", Type: "boolean"})
	}
	return service.CronHandler{Key: kind, Name: name, Parameters: params, Execute: s.runStrmTask}
}

// runStrmTask 按任务的处理器类型执行 STRM 全量生成或增量同步。
func (s *Scheduler) runStrmTask(ctx context.Context, t *domain.CronTask, id string) (string, error) {
	cfg, cloud, err := loadStrmTaskTargets(t)
	if err != nil {
		return "", err
	}
	if t.Handler == "full_generate" {
		cfg.ClearBeforeGenerate, _ = t.Params["clear_before_generate"].(bool)
		r, err := s.RunFullStrmGenerate(cfg, cloud, id)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("生成%d个STRM文件", r.Total), nil
	}
	r, err := s.RunIncrementalSync(cfg, cloud, id)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("新增%d，删除%d，跳过%d", r.Added, r.Deleted, r.Skipped), nil
}

func loadStrmTaskTargets(t *domain.CronTask) (*domain.StrmConfig, *store.Cloud115, error) {
	cfg, err := store.GetStrmConfigByID(t.StrmConfigID)
	if err != nil {
		return nil, nil, err
	}
	if cfg == nil {
		return nil, nil, fmt.Errorf("STRM配置不存在")
	}
	cloud, err := store.GetCloud115ByID(t.Cloud115ID)
	if err != nil {
		return nil, nil, err
	}
	if cloud == nil {
		return nil, nil, fmt.Errorf("115账号不存在")
	}
	return cfg, cloud, nil
}

// runLogCleanup 按系统配置的保留天数（无效时用日志服务默认值）清理旧日志。
func runLogCleanup(ctx context.Context, t *domain.CronTask, id string) (string, error) {
	if !applog.Initialized() {
		return "", fmt.Errorf("日志服务未初始化")
	}
	days := applog.KeepDays()
	cfg, err := store.GetSystemConfigByKey("log_save_day_limit")
	if err != nil {
		return "", err
	}
	if cfg != nil {
		var value int
		if _, err = fmt.Sscanf(cfg.ConfigVal, "%d", &value); err == nil && value > 0 {
			days = value
		}
	}
	return "日志清理完成", applog.CleanOldLogs(applog.Dir(), days)
}

func runIdentifyCacheCleanup(ctx context.Context, t *domain.CronTask, id string) (string, error) {
	n, err := dao.NewIdentifyCacheDAO().DeleteOlderThan(service.CronInt(t.Params, "keep_days"))
	return fmt.Sprintf("已清理%d条缓存", n), err
}

// runBehaviorSync 依次同步每个启用了操作事件增量同步的 STRM 配置，未到各自周期的配置跳过。
func runBehaviorSync(ctx context.Context, t *domain.CronTask, id string) (string, error) {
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
	syncService := newBehaviorSyncService()
	parts := make([]string, 0, len(schedules))
	failed := make([]string, 0)
	ran := 0
	for _, schedule := range schedules {
		if ctx.Err() != nil {
			break
		}
		// 按配置各自周期节流：未到周期跳过，避免一个全局任务把每个配置都打满。
		if behaviorScheduleNotDue(schedule) {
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
}

func newBehaviorSyncService() *service.BehaviorSyncService {
	behaviorStore := dao.NewBehaviorDAO(store.DB())
	// 每轮调度新建：同轮多个配置共享事件分页与路径解析结果，轮与轮之间不复用。
	remote := service.NewBehaviorRemoteMemo(service.NewBehaviorHTTPClient(netproxy.NewHTTPClient(30 * time.Second)))
	emby := service.NewEmbyService(dao.NewSystemConfigDAO(), dao.NewEmbyServerDAO(store.DB()), netproxy.NewHTTPClient(15*time.Second))
	refresher := service.NewEmbyBehaviorRefresher(emby)
	return service.NewBehaviorSyncService(behaviorStore, remote, refresher, func() string { return config.Get().ServerURL })
}

// LoadTasksFromDB 统一装载任务并启动调度（须在全部处理器注册后调用）。
func (s *Scheduler) LoadTasksFromDB() error {
	s.startDirTreeCleanup()
	return s.cron.LoadTasksFromDB()
}

// Stop 停止调度。
func (s *Scheduler) Stop() {
	if s != nil && s.dirTreeStop != nil {
		close(s.dirTreeStop)
		s.dirTreeStop = nil
	}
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

// behaviorScheduleNotDue 配置设置了同步周期且距上次运行未满一个周期（扣除容差）。
// last_run_at 在本轮运行结束时才写入（比开始晚几秒到几十秒），而 cron 每轮准点触发：
// 不留容差时与周期相同的 cron 每隔一轮就会“未到周期”，实际节奏翻倍。
func behaviorScheduleNotDue(schedule domain.BehaviorSyncSchedule) bool {
	return behaviorScheduleNotDueAt(schedule, time.Now())
}

func behaviorScheduleNotDueAt(schedule domain.BehaviorSyncSchedule, now time.Time) bool {
	if schedule.Interval <= 0 || schedule.LastRunAt == nil {
		return false
	}
	interval := time.Duration(schedule.Interval) * time.Second
	return now.Sub(*schedule.LastRunAt) < interval-behaviorScheduleTolerance(interval)
}

// behaviorScheduleTolerance 默认 60 秒；周期很短时取周期的四分之一，避免容差吞掉整个周期。
func behaviorScheduleTolerance(interval time.Duration) time.Duration {
	if tolerance := interval / 4; tolerance < time.Minute {
		return tolerance
	}
	return time.Minute
}
