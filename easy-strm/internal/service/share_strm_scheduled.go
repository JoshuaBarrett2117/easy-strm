package service

import (
	"context"
	"easy-strm/internal/dao"
	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
	"fmt"
)

// ShareReconciliationCheckpointStore 扩展现有消费协议，原子记录全量完成及待办准备，不新增持久模型。
type ShareReconciliationCheckpointStore interface {
	ShareExportCheckpointStore
	CompleteReconciliation(context.Context, domain.ShareExportInput, string) error
}

// ShareStrmScheduledService 编排显式全量准备与作品边界续跑，持有一次 owner 锁，不在重启时主动运行。
type ShareStrmScheduledService struct {
	worker *ShareStrmIncrementalService
	store  ShareReconciliationCheckpointStore
	full   func(context.Context, domain.ShareExportInput, string) error
}

type shareScheduledMetadataContext struct{}

func (s *ShareStrmService) updateExportMetadata(ctx context.Context, id string, metadata map[string]interface{}) error {
	if s.tasks == nil {
		return nil
	}
	if accumulated, ok := ctx.Value(shareScheduledMetadataContext{}).(map[string]interface{}); ok {
		for key, value := range metadata {
			accumulated[key] = value
		}
		return s.tasks.UpdateMetadataContext(ctx, id, shareStrmMetricMetadata(accumulated))
	}
	return s.tasks.UpdateMetadataContext(ctx, id, shareStrmMetricMetadata(metadata))
}

// NewShareStrmScheduledService 复用分享导出和检查点，构造过程不连接数据库或启动任务。
func NewShareStrmScheduledService(exporter *ShareStrmService, store ShareReconciliationCheckpointStore) *ShareStrmScheduledService {
	runner := &ShareStrmScheduledService{worker: NewShareStrmIncrementalService(exporter, store), store: store}
	runner.full = runner.reconcile
	return runner
}

func (s *ShareStrmScheduledService) input(ctx context.Context) (domain.ShareExportInput, string, error) {
	input, err := s.store.ReadInput(ctx)
	if err != nil {
		return input, "", err
	}
	if input.ProtocolVersion != 1 || (input.BaselineState != "required" && input.BaselineState != "building" && input.BaselineState != "ready") {
		return input, "", fmt.Errorf("分享检查点协议或阶段无效，请检查数据库迁移状态")
	}
	if err = validateShareStrmSettings(&input.Settings); err != nil {
		return input, "", err
	}
	input.Settings.OutputPath, err = NormalizeStrmOutputPath(input.Settings.OutputPath)
	if err != nil {
		return input, "", err
	}
	fingerprint, err := shareExportFingerprint(input)
	return input, fingerprint, err
}

func shareReconciliationReason(input domain.ShareExportInput, fingerprint string) string {
	if !input.LegacyOutputsReconciled {
		return "历史输出凭证不可信，强制全量对账"
	}
	if input.BaselineState == "required" {
		return "检查点要求全量对账"
	}
	if input.PreparedRevision != input.ConfigRevision {
		return "配置版本未完成对账"
	}
	if input.Fingerprint != fingerprint {
		return "输出配置指纹不可信"
	}
	return ""
}

// Run 消费可信增量或执行手动全量；增量缺少可信基线时自动先跑一次全量对账再继续消费待办。
func (s *ShareStrmScheduledService) Run(ctx context.Context, requested, id string) (runErr error) {
	ctx = logger.WithTaskID(ctx, id)
	entry := logger.WithContext(ctx, "share_scheduled")
	defer logScheduledLifecycle(ctx, entry, requested)(&runErr)
	if err := s.validateRun(requested, id); err != nil {
		return err
	}
	ctx, err := s.checkPreconditions(ctx, id)
	if err != nil {
		return err
	}
	input, fingerprint, output, err := s.lockOutput(ctx, id)
	if err != nil {
		return err
	}
	defer output.Store.Close()

	plan := planScheduledRun(requested, input, fingerprint)
	if plan.autoReconciliation {
		entry.Log(logger.INFO, "缺少基线，已自动执行全量对账", logger.Fields{"event": "auto_reconciliation", "reason": plan.reason, "baseline_state": input.BaselineState, "resume": plan.resume}, nil)
	}
	if plan.needsFullPreparation() {
		if input, fingerprint, err = s.requireBaseline(ctx, input, fingerprint, output); err != nil {
			return err
		}
	}
	if ctx, err = s.recordRunStart(ctx, id, plan.metadata(input, output)); err != nil {
		return err
	}
	ctx = s.worker.exporter.Coordinator().batchContext(ctx, id)
	if plan.effective == "reconciliation" {
		ctx = context.WithValue(ctx, shareExplicitFullContext{}, true)
	}
	ctx = context.WithValue(ctx, shareExportOutputContext{}, output)
	if plan.needsFullPreparation() {
		if ctx, err = s.prepareFull(ctx, input, id); err != nil {
			return err
		}
	}
	return s.worker.runPrepared(ctx, id, input, fingerprint, output)
}

// logScheduledLifecycle 记录调度开始，并返回在结束时按结果记录完成日志的函数。
func logScheduledLifecycle(ctx context.Context, entry *logger.Logger, requested string) func(*error) {
	origin := "scheduled"
	if logger.RequestID(ctx) != "" {
		origin = "http"
	}
	entry.Log(logger.INFO, "分享调度导出开始", logger.Fields{"event": "scheduled_start", "requested_mode": requested, "origin": origin}, nil)
	return func(runErr *error) {
		level := logger.INFO
		if *runErr != nil {
			level = logger.ERROR
		}
		entry.Log(level, "分享调度导出结束", logger.Fields{"event": "scheduled_complete", "requested_mode": requested}, *runErr)
	}
}

func (s *ShareStrmScheduledService) validateRun(requested, id string) error {
	if s == nil || s.store == nil || s.worker == nil || s.worker.exporter == nil || s.worker.exporter.exportDB == nil || id == "" {
		return fmt.Errorf("分享调度导出未初始化或任务ID为空")
	}
	if requested != "incremental" && requested != "reconciliation" {
		return fmt.Errorf("分享导出模式无效")
	}
	return nil
}

// checkPreconditions 检查选择表、检查点表、水位线可读，以及数据库连接数足以同时持有输出锁。
func (s *ShareStrmScheduledService) checkPreconditions(ctx context.Context, id string) (context.Context, error) {
	if selections, ok := s.worker.exporter.store.(shareSelectionExportStore); ok {
		if err := selections.CheckSelectionSchema(ctx); err != nil {
			return ctx, err
		}
		ctx = context.WithValue(ctx, shareSelectionSchemaCheckedContext{}, true)
	}
	if err := s.worker.cancelled(ctx, id); err != nil {
		return ctx, err
	}
	if err := s.store.CheckSchema(ctx); err != nil {
		return ctx, err
	}
	if reader, ok := s.store.(interface {
		ReadWatermark(context.Context) (*domain.ShareIncrementalWatermark, error)
	}); ok {
		if _, err := reader.ReadWatermark(ctx); err != nil {
			return ctx, err
		}
	}
	if s.worker.exporter.exportDB.Stats().MaxOpenConnections == 1 {
		return ctx, fmt.Errorf("分享调度导出需要至少两个数据库连接")
	}
	return ctx, nil
}

// lockOutput 获取输出目录锁，并在持锁后重读输入，确认输出路径未在等待期间变化。
func (s *ShareStrmScheduledService) lockOutput(ctx context.Context, id string) (domain.ShareExportInput, string, *StrmOutput, error) {
	input, _, err := s.input(ctx)
	if err != nil {
		return input, "", nil, err
	}
	output, err := waitStrmOutput(ctx, s.worker.exporter.exportDB, input.Settings.OutputPath, "share:default", id, func() bool { return s.worker.cancelled(ctx, id) != nil }, false)
	if err != nil {
		return input, "", nil, err
	}
	input, fingerprint, err := s.rereadInput(ctx, output)
	if err != nil {
		output.Store.Close()
		return input, "", nil, err
	}
	return input, fingerprint, output, nil
}

// rereadInput 重新检查表结构并读取输入，输出路径与已持有的输出锁不一致时视为配置已变化。
func (s *ShareStrmScheduledService) rereadInput(ctx context.Context, output *StrmOutput) (domain.ShareExportInput, string, error) {
	if err := s.store.CheckSchema(ctx); err != nil {
		return domain.ShareExportInput{}, "", err
	}
	input, fingerprint, err := s.input(ctx)
	if err != nil {
		return input, "", err
	}
	if output.Root != input.Settings.OutputPath {
		return input, "", dao.ErrShareExportChanged
	}
	return input, fingerprint, nil
}

// scheduledRunPlan 是请求模式经基线可信度判断后的实际执行方式。
type scheduledRunPlan struct {
	requested, effective, reason string
	resume, autoReconciliation   bool
}

// planScheduledRun 缺少可信基线时，增量自动升级为一次全量对账（与手动“全量对账”同一路径），完成后继续消费作品待办；
// 基线已准备（building）且可信时只续跑未完成作品，不重复全量。
func planScheduledRun(requested string, input domain.ShareExportInput, fingerprint string) scheduledRunPlan {
	plan := scheduledRunPlan{requested: requested, effective: requested, reason: shareReconciliationReason(input, fingerprint)}
	plan.resume = plan.reason == "" && input.BaselineState == "building"
	if requested == "incremental" && (plan.reason != "" || input.BaselineState != "ready") {
		plan.effective, plan.autoReconciliation = "reconciliation", true
		if plan.reason == "" {
			plan.reason = "基线未完成"
		}
	}
	return plan
}

func (p scheduledRunPlan) needsFullPreparation() bool {
	return p.effective == "reconciliation" && !p.resume
}

func (p scheduledRunPlan) metadata(input domain.ShareExportInput, output *StrmOutput) map[string]interface{} {
	metadata := map[string]interface{}{
		"share_export": true, "incremental": p.effective == "incremental", "requested_mode": p.requested, "effective_mode": p.effective,
		"fallback_reason": p.reason, "recovery": "", "phase": "consuming", "output_path": output.Root, "config_revision": input.ConfigRevision,
	}
	if p.autoReconciliation {
		metadata["auto_reconciliation"] = true
	}
	switch {
	case p.resume:
		metadata["recovery"] = "继续已准备版本的未完成作品，不重复全量或种子"
	case p.needsFullPreparation():
		metadata["recovery"] = "全量准备；未准备完成的中断会在下次调度重试"
		metadata["phase"] = "preparing"
	}
	return metadata
}

// requireBaseline 全量准备前把基线置为 required，并重读输入。
func (s *ShareStrmScheduledService) requireBaseline(ctx context.Context, input domain.ShareExportInput, fingerprint string, output *StrmOutput) (domain.ShareExportInput, string, error) {
	if input.BaselineState == "required" {
		return input, fingerprint, nil
	}
	if err := s.store.RequireBaseline(ctx); err != nil {
		return input, fingerprint, err
	}
	latest, latestFingerprint, err := s.input(ctx)
	if err != nil {
		return input, fingerprint, err
	}
	if latest.Settings.OutputPath != output.Root {
		return latest, latestFingerprint, dao.ErrShareExportChanged
	}
	return latest, latestFingerprint, nil
}

// recordRunStart 把已累积的任务元数据放入上下文，并写入本次执行的模式与阶段。
func (s *ShareStrmScheduledService) recordRunStart(ctx context.Context, id string, metadata map[string]interface{}) (context.Context, error) {
	tasks := s.worker.exporter.tasks
	if tasks == nil {
		return ctx, nil
	}
	task, err := tasks.Get(id)
	if err != nil {
		return ctx, err
	}
	if task == nil {
		return ctx, fmt.Errorf("分享调度任务不存在")
	}
	accumulated, _ := task["metadata"].(map[string]interface{})
	if accumulated == nil {
		accumulated = map[string]interface{}{}
	}
	ctx = context.WithValue(ctx, shareScheduledMetadataContext{}, accumulated)
	return ctx, s.worker.exporter.updateExportMetadata(ctx, id, metadata)
}

// prepareFull 执行全量准备，完成后标记选择已准备，后续按作品消费。
func (s *ShareStrmScheduledService) prepareFull(ctx context.Context, input domain.ShareExportInput, id string) (context.Context, error) {
	if err := s.worker.cancelled(ctx, id); err != nil {
		return ctx, err
	}
	if err := s.full(ctx, input, id); err != nil {
		return ctx, err
	}
	ctx = context.WithValue(ctx, shareSelectionPreparedContext{}, true)
	if s.worker.exporter.tasks == nil {
		return ctx, nil
	}
	return ctx, s.worker.exporter.updateExportMetadata(ctx, id, map[string]interface{}{"phase": "consuming", "full_export_completed": true, "prepared_revision": input.ConfigRevision, "recovery": "全量已准备，按作品消费；中断后只恢复未完成待办"})
}

func (s *ShareStrmScheduledService) reconcile(ctx context.Context, input domain.ShareExportInput, id string) error {
	output, _ := ctx.Value(shareExportOutputContext{}).(*StrmOutput)
	if output == nil {
		return fmt.Errorf("全量对账缺少输出 owner 锁")
	}
	if err := output.prepareSnapshot(ctx); err != nil {
		return err
	}
	fingerprint, err := shareExportFingerprint(input)
	if err != nil {
		return err
	}
	ctx = context.WithValue(ctx, shareReconciliationCompletionContext{}, func(ctx context.Context) error {
		return s.store.CompleteReconciliation(ctx, input, fingerprint)
	})
	if err = s.worker.exporter.export(ctx, input.Settings, domain.ShareLibraryQuery{}, id); err != nil {
		return err
	}
	if tasks := s.worker.exporter.tasks; tasks != nil {
		return s.worker.exporter.updateExportMetadata(ctx, id, map[string]interface{}{"reconciliation_unseen_outputs": output.Unseen()})
	}
	return nil
}

// RegisterShareStrmCronHandlers 注册定时增量与仅手动全量入口，两者共享执行互斥。
func RegisterShareStrmCronHandlers(cron *CronService, exporter *ShareStrmService) {
	runner := NewShareStrmScheduledService(exporter, dao.NewShareExportCheckpointDAO(exporter.exportDB))
	for _, mode := range []string{"incremental", "reconciliation"} {
		key, name := "share_strm_incremental_export", "分享库 STRM 增量导出（每日多次）"
		expression := "0 */6 * * *"
		if mode == "reconciliation" {
			key, name = "share_strm_full_reconciliation", "分享库 STRM 全量对账（仅手动）"
			expression = ""
		}
		cron.Register(CronHandler{Key: key, Name: name, DefaultCron: expression, Parameters: []CronParameter{}, ManualOnly: mode == "reconciliation", Execute: func(ctx context.Context, task *domain.CronTask, id string) (string, error) {
			if err := runner.Run(ctx, mode, id); err != nil {
				return "", err
			}
			return "分享库 STRM 导出完成，实际模式与恢复原因见任务详情", nil
		}})
	}
}
