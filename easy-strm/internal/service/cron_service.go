package service

import (
	"context"
	"easy-strm/internal/dao"
	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/robfig/cron/v3"
)

// CronParameter 描述处理器表单参数。
type CronParameter struct {
	Type    string `json:"type,omitempty"`
	Key     string `json:"key"`
	Label   string `json:"label"`
	Default int    `json:"default"`
}

// CronHandler 将稳定标识绑定到实际代码方法。
type CronHandler struct {
	Key         string          `json:"key"`
	Name        string          `json:"name"`
	DefaultCron string          `json:"default_cron,omitempty"`
	Parameters  []CronParameter `json:"parameters"`
	// ManualOnly 为 true 时只允许手动触发：即使任务启用且配置了 cron，也不进入调度器、不计算下次运行时间。
	ManualOnly bool                                                            `json:"manual_only,omitempty"`
	Execute    func(context.Context, *domain.CronTask, string) (string, error) `json:"-"`
}

// CronService 统一配置、调度和执行状态。
type CronService struct {
	cronTaskDAO *dao.CronTaskDAO
	engine      *cron.Cron
	mu          sync.Mutex
	entries     map[int]cron.EntryID
	running     map[string]string
	handlers    map[string]CronHandler
	tasks       *TaskService
}

// NewCronService 创建未启动的调度服务。
func NewCronService(d *dao.CronTaskDAO) *CronService {
	return &CronService{cronTaskDAO: d, engine: cron.New(), entries: map[int]cron.EntryID{}, running: map[string]string{}, handlers: map[string]CronHandler{}}
}

// SetTaskService 注入任务中心。
func (s *CronService) SetTaskService(t *TaskService) { s.tasks = t }

// Register 在启动前注册处理器。
func (s *CronService) Register(h CronHandler) { s.handlers[h.Key] = h }

// Handlers 返回稳定顺序的配置目录。
func (s *CronService) Handlers() []CronHandler {
	out := make([]CronHandler, 0, len(s.handlers))
	for _, h := range s.handlers {
		out = append(out, h)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// ParseCron 接受五段或六段表达式，按配置时区解释。
func ParseCron(expr, zone string) (cron.Schedule, error) {
	if zone == "" {
		zone = "Local"
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return nil, fmt.Errorf("时区无效: %w", err)
	}
	fields := strings.Fields(expr)
	if len(fields) == 5 {
		expr = "0 " + expr
	} else if len(fields) != 6 {
		return nil, fmt.Errorf("Cron需要五段或六段")
	}
	schedule, err := cron.NewParser(cron.Second | cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow).Parse(expr)
	if err != nil {
		return nil, fmt.Errorf("Cron无效: %w", err)
	}
	schedule.(*cron.SpecSchedule).Location = loc
	return schedule, nil
}

// CronInt 读取已校验的整数参数。
func CronInt(p map[string]interface{}, key string) int {
	switch n := p[key].(type) {
	case float64:
		return int(n)
	case int:
		return n
	}
	return 0
}

// ValidateDefinition 在写库前验证完整配置。
func (s *CronService) ValidateDefinition(t *domain.CronTask) error {
	if strings.TrimSpace(t.TaskName) == "" {
		return fmt.Errorf("请输入任务名称")
	}
	h, ok := s.handlers[t.Handler]
	if !ok {
		return fmt.Errorf("处理器未注册")
	}
	if t.Timezone == "" {
		t.Timezone = "Local"
	}
	if t.Status == "" {
		t.Status = "enabled"
	}
	if t.Status != "enabled" && t.Status != "disabled" {
		return fmt.Errorf("任务状态无效")
	}
	if _, err := ParseCron(t.CronExpr, t.Timezone); err != nil {
		return err
	}
	if t.Params == nil {
		t.Params = map[string]interface{}{}
	}
	allowed := map[string]bool{}
	for _, p := range h.Parameters {
		allowed[p.Key] = true
		if p.Type == "boolean" {
			if v, ok := t.Params[p.Key]; ok {
				if _, valid := v.(bool); !valid {
					return fmt.Errorf("%s必须为布尔值", p.Label)
				}
			} else {
				t.Params[p.Key] = false
			}
			continue
		}
		raw, exists := t.Params[p.Key]
		if !exists {
			raw = float64(p.Default)
			t.Params[p.Key] = raw
		}
		var n float64
		switch v := raw.(type) {
		case float64:
			n = v
		case int:
			n = float64(v)
		default:
			return fmt.Errorf("%s必须是正整数", p.Label)
		}
		if n < 1 || n > 2147483647 || n != float64(int(n)) {
			return fmt.Errorf("%s必须是正整数", p.Label)
		}
	}
	for key := range t.Params {
		if !allowed[key] {
			return fmt.Errorf("未知处理器参数: %s", key)
		}
	}
	t.Cloud115ID = 0
	t.StrmConfigID = 0
	if t.Handler == "full_generate" || t.Handler == "incremental_sync" {
		t.Cloud115ID = CronInt(t.Params, "cloud115_id")
		t.StrmConfigID = CronInt(t.Params, "strm_config_id")
		if err := s.cronTaskDAO.ValidateStrm(t.StrmConfigID, t.Cloud115ID); err != nil {
			return err
		}
	}
	t.TaskType = t.Handler
	if t.Handler == "cleanup_directories" {
		if err := validateCleanupTargets(t.CleanupTargets, s.cronTaskDAO.ValidateCleanupAccount); err != nil {
			return err
		}
	} else if len(t.CleanupTargets) > 0 {
		return fmt.Errorf("仅定时清空目录支持清空目标")
	}
	return nil
}

// Save 保存配置并立即替换调度。
func (s *CronService) Save(t *domain.CronTask) (*domain.CronTask, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t.ID > 0 {
		old, err := s.GetByID(t.ID)
		if err != nil {
			return nil, err
		}
		if old == nil {
			return nil, fmt.Errorf("任务不存在")
		}
		t.TaskKey = old.TaskKey
		t.Builtin = old.Builtin
		t.LastRunTime = old.LastRunTime
		t.LastRunStatus = old.LastRunStatus
		t.LastRunMessage = old.LastRunMessage
		if (old.Builtin || old.Handler == "cleanup_directories") && old.Handler != t.Handler {
			return nil, fmt.Errorf("内置任务不能更换处理器")
		}
	}
	if err := s.ValidateDefinition(t); err != nil {
		return nil, err
	}
	if t.TaskKey == "" {
		t.TaskKey = fmt.Sprintf("task:%d", time.Now().UnixNano())
	}
	if err := s.cronTaskDAO.SaveDefinition(t); err != nil {
		return nil, err
	}
	if err := s.replaceLocked(t); err != nil {
		return nil, err
	}
	return t, nil
}
func (s *CronService) replaceLocked(t *domain.CronTask) error {
	schedule, err := ParseCron(t.CronExpr, t.Timezone)
	if err != nil {
		return err
	}
	_, ok := s.handlers[t.Handler]
	if !ok {
		return fmt.Errorf("处理器未注册: %s", t.Handler)
	}
	if entry, ok := s.entries[t.ID]; ok {
		s.engine.Remove(entry)
		delete(s.entries, t.ID)
	}
	t.NextRunTime = nil
	if t.Status == "enabled" && !s.manualOnly(t.Handler) {
		id := t.ID
		s.entries[id] = s.engine.Schedule(schedule, cron.FuncJob(func() {
			if _, err := s.Run(id, "scheduled"); err != nil {
				logger.Errorf("任务%d启动失败: %v", id, err)
			}
		}))
		next := schedule.Next(time.Now())
		t.NextRunTime = &next
	}
	return s.cronTaskDAO.UpdateNextRun(t.ID, t.NextRunTime)
}

// AddTask 同步STRM旧入口写入的任务。
func (s *CronService) AddTask(t *domain.CronTask) error {
	if err := s.cronTaskDAO.Hydrate(t); err != nil {
		return err
	}
	if t.Handler == "" {
		t.Handler = t.TaskType
		t.Params = map[string]interface{}{"cloud115_id": t.Cloud115ID, "strm_config_id": t.StrmConfigID}
		_, err := s.Save(t)
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.replaceLocked(t)
}

// removeLocked 移除调度；调用方必须持有 mu。
func (s *CronService) removeLocked(id int) {
	if entry, ok := s.entries[id]; ok {
		s.engine.Remove(entry)
		delete(s.entries, id)
	}
}

// reloadConfigLocked 重新装载某个 STRM 配置关联的任务；调用方必须持有 mu。
func (s *CronService) reloadConfigLocked(configID int) error {
	ids, err := s.cronTaskDAO.GetByConfig(configID)
	if err != nil {
		return err
	}
	for _, id := range ids {
		t, err := s.GetByID(id)
		if err != nil {
			return err
		}
		if err := s.replaceLocked(t); err != nil {
			return err
		}
	}
	return nil
}

// GetNextRunTime 获取下次执行时间。
func (s *CronService) GetNextRunTime(id int) *time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if entry, ok := s.entries[id]; ok {
		n := s.engine.Entry(entry).Next
		if !n.IsZero() {
			return &n
		}
	}
	return nil
}

// LoadTasksFromDB 装载配置并启动，不补跑停机期间的周期。
func (s *CronService) LoadTasksFromDB() error {
	if err := s.cronTaskDAO.RecoverRuns(); err != nil {
		return err
	}
	list, err := s.GetAll()
	if err != nil {
		return err
	}
	var loadErrors []error
	for _, t := range list {
		if err = s.AddTask(t); err != nil {
			loadErrors = append(loadErrors, fmt.Errorf("任务%d装载失败: %w", t.ID, err))
			if e := s.cronTaskDAO.UpdateRunInfo(t.ID, t.LastRunTime, nil, "failed", err.Error()); e != nil {
				loadErrors = append(loadErrors, e)
			}
		}
	}
	s.engine.Start()
	return errors.Join(loadErrors...)
}

// Stop 停止后续调度。
func (s *CronService) Stop() { s.engine.Stop() }

// AcquireStrmExecution 让配置页直接生成、任务恢复和定时处理器共用配置互斥。
// 同一执行ID由调度服务预先占用时不重复释放，由外层执行器负责收尾。
func (s *CronService) AcquireStrmExecution(configID int, taskID string) (func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := fmt.Sprintf("strm:%d", configID)
	if owner := s.running[key]; owner != "" {
		if owner == taskID {
			return func() {}, nil
		}
		return nil, fmt.Errorf("该STRM配置正在执行，请等待当前任务结束")
	}
	s.running[key] = taskID
	return func() {
		s.mu.Lock()
		if s.running[key] == taskID {
			delete(s.running, key)
		}
		s.mu.Unlock()
	}, nil
}

// WaitStrmExecution 等待同一 STRM 配置的前序执行结束。
// 定时任务允许在同一时刻触发多个实例，但同一配置仍必须串行写入。
func (s *CronService) WaitStrmExecution(ctx context.Context, configID int, taskID string) (func(), error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if s.tasks != nil && s.tasks.IsCancelled(taskID) {
			return nil, context.Canceled
		}
		release, err := s.AcquireStrmExecution(configID, taskID)
		if err == nil {
			return release, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func cronShareMode(handler string) string {
	switch handler {
	case "share_strm_incremental_export":
		return "incremental"
	case "share_strm_full_reconciliation":
		return "reconciliation"
	default:
		return ""
	}
}

func cronTaskKind(handler string) string {
	if handler == "full_generate" || cronShareMode(handler) != "" {
		return "strm_generate"
	}
	if handler == "incremental_sync" || handler == "behavior_sync" {
		return "incremental_sync"
	}
	return "cleanup"
}

// Run 统一手动和定时触发，返回任务中心执行ID。
func (s *CronService) Run(id int, trigger string) (string, error) {
	return s.RunContext(context.Background(), id, trigger)
}

// RunContext 手动执行保留 HTTP 标识；调度执行以密码学随机任务标识关联，禁止定时全量。
// 同一任务、同一 STRM 配置或分享库导出互斥：被占用时记录一次“跳过”执行而不排队。
func (s *CronService) RunContext(parent context.Context, id int, trigger string) (string, error) {
	run, err := s.reserveRun(id, trigger)
	if err != nil || run == nil {
		return "", err
	}
	if run.blockedBy != "" {
		return s.recordSkippedRun(parent, run)
	}
	return s.startRun(parent, run)
}

// cronRun 描述一次已通过校验的执行：任务、处理器、互斥键与占用情况。
type cronRun struct {
	service   *CronService
	id        int
	trigger   string
	task      *domain.CronTask
	handler   CronHandler
	taskID    string
	keys      []string
	mode      string
	blockedBy string
}

// reserveRun 在锁内校验任务并尝试占用互斥键；返回 nil, nil 表示无需执行（已停用的定时触发）。
func (s *CronService) reserveRun(id int, trigger string) (*cronRun, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, err := s.GetByID(id)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, fmt.Errorf("任务不存在")
	}
	if s.manualOnly(t.Handler) && trigger != "manual" {
		name := s.handlers[t.Handler].Name
		if name == "" {
			name = t.TaskName
		}
		return nil, fmt.Errorf("%s仅允许手动触发，禁止定时运行", name)
	}
	if trigger == "scheduled" && t.Status != "enabled" {
		return nil, nil
	}
	h, ok := s.handlers[t.Handler]
	if !ok || h.Execute == nil {
		return nil, fmt.Errorf("处理器不可用")
	}
	if s.tasks == nil {
		return nil, fmt.Errorf("任务中心未初始化")
	}
	generated, err := uuid.NewV7()
	if err != nil {
		return nil, err
	}
	run := &cronRun{
		service: s, id: id, trigger: trigger, task: t, handler: h,
		taskID: fmt.Sprintf("cron_%d_%s", id, generated.String()), mode: cronShareMode(t.Handler),
	}
	run.keys = cronRunLockKeys(id, t, run.mode)
	run.blockedBy = s.claimRunKeysLocked(run.keys, run.taskID)
	return run, nil
}

// cronRunLockKeys 返回执行需要独占的键：任务自身、目录清理、STRM 配置与分享库导出。
func cronRunLockKeys(id int, t *domain.CronTask, mode string) []string {
	keys := []string{fmt.Sprintf("task:%d", id)}
	if t.Handler == "cleanup_directories" {
		keys = append(keys, "cleanup_directories")
	}
	if t.StrmConfigID > 0 {
		keys = append(keys, fmt.Sprintf("strm:%d", t.StrmConfigID))
	}
	if mode != "" {
		keys = append(keys, "share:default:scheduled")
	}
	return keys
}

// claimRunKeysLocked 全部键空闲时一次性占用并返回空串；否则不占用，返回最后一个占用者的任务 ID。
func (s *CronService) claimRunKeysLocked(keys []string, taskID string) string {
	blockedBy := ""
	for _, key := range keys {
		if holder := s.running[key]; holder != "" {
			blockedBy = holder
		}
	}
	if blockedBy != "" {
		return blockedBy
	}
	for _, key := range keys {
		s.running[key] = taskID
	}
	return ""
}

// release 释放本次执行占用的互斥键。
func (r *cronRun) release() {
	r.service.mu.Lock()
	defer r.service.mu.Unlock()
	for _, key := range r.keys {
		if r.service.running[key] == r.taskID {
			delete(r.service.running, key)
		}
	}
}

func (r *cronRun) baseMetadata() map[string]interface{} {
	return map[string]interface{}{
		"cron_task_key": r.task.TaskKey, "cron_task_id": r.id, "cron_handler": r.task.Handler, "trigger_type": r.trigger,
		"share_export": r.mode != "", "requested_mode": r.mode,
	}
}

// recordSkippedRun 互斥冲突时登记一次已完成的“跳过”执行，便于在任务中心追溯。
func (s *CronService) recordSkippedRun(parent context.Context, run *cronRun) (string, error) {
	reason := "同一任务或STRM配置正在运行，跳过此次触发"
	if run.mode != "" {
		reason = "分享库增量导出或全量对账正在运行，互斥跳过此次触发"
	}
	metadata := run.baseMetadata()
	for key, value := range map[string]interface{}{"effective_mode": "skipped", "outcome": "skipped", "skip_reason": reason, "blocked_by_task_id": run.blockedBy, "message": reason} {
		metadata[key] = value
	}
	steps := []func() error{
		func() error { return s.cronTaskDAO.StartRun(run.id, run.taskID, run.trigger, "skipped") },
		func() error { return s.cronTaskDAO.FinishRun(run.taskID, "skipped", reason) },
		func() error {
			return s.tasks.CreateContext(parent, run.taskID, cronTaskKind(run.task.Handler), run.task.TaskName+"（跳过）")
		},
		func() error { return s.tasks.UpdateMetadataContext(parent, run.taskID, metadata) },
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return "", err
		}
	}
	return run.taskID, s.tasks.UpdateStatusContext(parent, run.taskID, "completed")
}

// startRun 登记执行记录与任务中心条目，然后在后台协程中执行处理器。
func (s *CronService) startRun(parent context.Context, run *cronRun) (string, error) {
	if err := s.cronTaskDAO.StartRun(run.id, run.taskID, run.trigger, "pending"); err != nil {
		run.release()
		return "", err
	}
	if err := s.tasks.CreateContext(parent, run.taskID, cronTaskKind(run.task.Handler), run.task.TaskName); err != nil {
		run.release()
		_ = s.cronTaskDAO.FinishRun(run.taskID, "failed", err.Error())
		return "", err
	}
	ctx, cancel := context.WithCancel(logger.WithTaskID(context.WithoutCancel(parent), run.taskID))
	entry := logger.WithContext(ctx, "cron")
	entry.Log(logger.DEBUG, "调度任务开始", logger.Fields{"event": "cron_start", "trigger": run.trigger, "handler": run.task.Handler}, nil)
	s.tasks.RegisterCancel(run.taskID, cancel)
	metadata := run.baseMetadata()
	metadata["effective_mode"] = ""
	if err := s.tasks.UpdateMetadataContext(ctx, run.taskID, metadata); err != nil {
		cancel()
		s.tasks.RemoveCancel(run.taskID)
		run.release()
		_ = s.tasks.SetErrorContext(context.WithoutCancel(ctx), run.taskID, err.Error())
		_ = s.cronTaskDAO.FinishRun(run.taskID, "failed", err.Error())
		return run.taskID, err
	}
	go s.executeRun(ctx, cancel, entry, run)
	return run.taskID, nil
}

// cronRunOutcome 记录执行结果；handlerMessage 是处理器自身返回的说明，取消时优先保留。
type cronRunOutcome struct {
	status, message, handlerMessage string
}

func (o *cronRunOutcome) fail(message string) {
	o.status, o.message = "failed", message
}

// executeRun 在后台执行处理器，并在结束（含 panic、取消）时统一落盘结果。
func (s *CronService) executeRun(ctx context.Context, cancel context.CancelFunc, entry *logger.Logger, run *cronRun) {
	defer cancel()
	defer s.tasks.RemoveCancel(run.taskID)
	defer run.release()
	startedAt := time.Now()
	outcome := &cronRunOutcome{status: "success"}
	defer func() {
		if v := recover(); v != nil {
			outcome.fail(fmt.Sprint(v))
			outcome.handlerMessage = ""
		}
		s.finishRun(ctx, entry, run, startedAt, outcome)
	}()

	if s.isRunCancelled(ctx, run.taskID) {
		return
	}
	if err := s.cronTaskDAO.MarkRunStarted(run.taskID); err != nil {
		outcome.fail(err.Error())
		return
	}
	if err := s.tasks.UpdateStatusContext(ctx, run.taskID, "running"); err != nil {
		outcome.fail(err.Error())
		return
	}
	_ = s.cronTaskDAO.UpdateRunInfo(run.id, &startedAt, s.GetNextRunTime(run.id), "running", "")
	if s.tasks.IsCancelledContext(ctx, run.taskID) {
		return
	}
	message, err := run.handler.Execute(ctx, run.task, run.taskID)
	outcome.message, outcome.handlerMessage = message, message
	if err == nil {
		return
	}
	outcome.status = "failed"
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		outcome.status = "cancelled"
	}
	if outcome.message == "" {
		outcome.message = err.Error()
	}
}

func (s *CronService) isRunCancelled(ctx context.Context, taskID string) bool {
	return ctx.Err() != nil || s.tasks.IsCancelledContext(ctx, taskID)
}

// finishRun 根据最终状态更新任务中心、执行记录与调度信息，并记录结束日志。
func (s *CronService) finishRun(ctx context.Context, entry *logger.Logger, run *cronRun, startedAt time.Time, outcome *cronRunOutcome) {
	if s.isRunCancelled(ctx, run.taskID) {
		outcome.status = "cancelled"
		if outcome.handlerMessage == "" {
			outcome.message = "任务已取消"
		}
	}
	persistCtx := context.WithoutCancel(ctx)
	switch outcome.status {
	case "failed":
		_ = s.tasks.SetErrorContext(persistCtx, run.taskID, outcome.message)
	case "cancelled":
		_ = s.tasks.UpdateStatusContext(persistCtx, run.taskID, "cancelled")
	default:
		_ = s.tasks.UpdateStatusContext(persistCtx, run.taskID, "completed")
	}
	if err := s.cronTaskDAO.FinishRun(run.taskID, outcome.status, outcome.message); err != nil {
		entry.Log(logger.ERROR, "保存执行记录失败", nil, err)
	}
	if err := s.cronTaskDAO.UpdateRunInfo(run.id, &startedAt, s.GetNextRunTime(run.id), outcome.status, outcome.message); err != nil {
		entry.Log(logger.ERROR, "保存调度状态失败", nil, err)
	}
	level := logger.INFO
	fields := logger.Fields{"event": "cron_complete", "status": outcome.status, "handler": run.task.Handler, "duration_ms": time.Since(startedAt).Milliseconds()}
	if outcome.status == "failed" {
		level = logger.WARN
		// 失败原因原先只写进 t_cron_task_run.message；日志里带上（截断），只看日志即可定位。
		fields["error"] = truncateCronLogMessage(outcome.message, cronLogMessageLimit)
	}
	entry.Log(level, "调度任务结束", fields, nil)
}

// cronLogMessageLimit 失败原因写入日志时的最大字符数（按 rune 截断）。
const cronLogMessageLimit = 500

func truncateCronLogMessage(message string, limit int) string {
	runes := []rune(message)
	if len(runes) <= limit {
		return message
	}
	return string(runes[:limit]) + "…"
}

// GetByID 返回通用配置。
func (s *CronService) GetByID(id int) (*domain.CronTask, error) {
	t, err := s.cronTaskDAO.GetByID(id)
	if err != nil || t == nil {
		return t, err
	}
	err = s.cronTaskDAO.Hydrate(t)
	s.markManualOnly(t)
	return t, err
}

// markManualOnly 按处理器标记“仅手动”任务：这类任务不进调度器，界面显示“仅手动”而不是启用状态。
func (s *CronService) markManualOnly(t *domain.CronTask) {
	if t != nil {
		t.ManualOnly = s.manualOnly(t.Handler)
	}
}

// manualOnly 分享库全量对账无论处理器如何注册都只允许手动（防止定时全量）。
func (s *CronService) manualOnly(handler string) bool {
	return s.handlers[handler].ManualOnly || handler == "share_strm_full_reconciliation"
}

// GetAll 返回任务配置列表。
func (s *CronService) GetAll() ([]*domain.CronTask, error) {
	list, err := s.cronTaskDAO.GetAll()
	if err != nil {
		return nil, err
	}
	for _, t := range list {
		if err = s.cronTaskDAO.Hydrate(t); err != nil {
			return nil, err
		}
		s.markManualOnly(t)
	}
	return list, nil
}

// Delete 删除用户任务，内置任务仅允许停用。
func (s *CronService) Delete(id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, e := s.GetByID(id)
	if e != nil {
		return e
	}
	if t == nil {
		return fmt.Errorf("任务不存在")
	}
	if t.Builtin {
		return fmt.Errorf("内置任务只能停用，不能删除")
	}
	if e = s.cronTaskDAO.Delete(id); e != nil {
		return e
	}
	s.removeLocked(id)
	return nil
}

// Runs 返回执行历史分页。
func (s *CronService) Runs(id, page, size int) (domain.ShareLibraryPage, error) {
	return s.cronTaskDAO.Runs(id, page, size)
}
