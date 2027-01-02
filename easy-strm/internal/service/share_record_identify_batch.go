package service

import (
	"context"
	"database/sql"
	"easy-strm/internal/dao"
	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// StartBatchIdentify 创建后台识别任务并立即返回任务 ID。
func (s *ShareRecordService) StartBatchIdentify(ctx context.Context, ids []int, retry bool, recordIDs []int, pendingOnly ...bool) (string, error) {
	return s.startIdentifyTask(ctx, ids, retry, recordIDs, pendingOnly...)
}

// StartRecordIdentify 为单条分享创建识别任务，并只处理该分享下的全部媒体。
func (s *ShareRecordService) StartRecordIdentify(ctx context.Context, recordID int, pendingOnly ...bool) (string, error) {
	onlyPending := len(pendingOnly) > 0 && pendingOnly[0]
	onlyFailed := len(pendingOnly) > 1 && pendingOnly[1]
	if onlyPending && onlyFailed {
		return "", fmt.Errorf("待识别与失败筛选不能同时启用")
	}
	return s.startIdentifyTask(ctx, nil, !onlyPending, []int{recordID}, onlyPending, onlyFailed)
}

func (s *ShareRecordService) startIdentifyTask(ctx context.Context, ids []int, retry bool, recordIDs []int, pendingOnly ...bool) (string, error) {
	if s.tasks == nil {
		return "", fmt.Errorf("任务服务未初始化")
	}
	settings, err := s.GetTaskSettings()
	if err != nil {
		return "", err
	}
	ids, recordIDs = sortedShareIDs(ids), sortedShareIDs(recordIDs)
	onlyPending := len(pendingOnly) > 0 && pendingOnly[0]
	onlyFailed := len(pendingOnly) > 1 && pendingOnly[1]
	key := fmt.Sprintf("identify:%v:%v:%t:%t:%t", ids, recordIDs, retry, onlyPending, onlyFailed)
	taskID := fmt.Sprintf("share_identify_%d", time.Now().UnixNano())
	id, created, err := s.Coordinator().registerRequest(ctx, key, taskID, func() error { return s.tasks.CreateContext(ctx, taskID, "share_identify", "分享媒体批量识别") })
	if err != nil {
		return "", err
	}
	if !created {
		return id, nil
	}
	batchCtx := context.WithValue(s.Coordinator().batchContext(logger.WithTaskID(context.WithoutCancel(ctx), taskID), taskID), shareTaskSettingsContext{}, settings)
	_ = s.tasks.UpdateMetadataContext(ctx, taskID, map[string]interface{}{"record_ids": recordIDs, "phase": "准备媒体列表", "current_file": "", "retry_failed": retry, "steps": []map[string]interface{}{{"name": "准备媒体列表", "status": "running"}, {"name": "识别媒体", "status": "pending"}, {"name": "汇总结果", "status": "pending"}}})
	go func() {
		defer s.Coordinator().finishRequest(key, taskID)
		s.runBatchIdentify(batchCtx, taskID, ids, retry, recordIDs, pendingOnly...)
	}()
	return taskID, nil
}

func (s *ShareRecordService) runBatchIdentify(ctx context.Context, taskID string, ids []int, retry bool, recordIDs []int, pendingOnly ...bool) {
	ctx = logger.WithTaskID(ctx, taskID)
	filter := shareIdentifySelection{retry: retry, pendingOnly: len(pendingOnly) > 0 && pendingOnly[0], failedOnly: len(pendingOnly) > 1 && pendingOnly[1]}
	if _, ok := ctx.Value(shareEpochContext{}).(map[int]uint64); !ok {
		ctx = s.Coordinator().batchContext(ctx, taskID)
	}
	settings, settingsErr := s.unitSettings(ctx)
	if settingsErr != nil {
		_ = s.tasks.SetErrorContext(ctx, taskID, settingsErr.Error())
		return
	}
	ctx, cancel := newShareTaskContext(ctx, settings.TimeoutMinutes)
	ctx = withShareWorkRound(context.WithValue(ctx, shareTaskSettingsContext{}, settings), retry)
	defer cancel()
	defer s.tasks.RemoveCancel(taskID)
	defer s.recoverIdentifyPanic(ctx, taskID)
	s.tasks.RegisterCancel(taskID, cancel)
	_ = s.tasks.UpdateStatusContext(ctx, taskID, "running")
	logger.WithContext(ctx, "share_identify").Log(logger.INFO, "分享识别开始", logger.Fields{"event": "identify_start", "record_ids": recordIDs, "media_ids": ids, "retry": retry}, nil)

	records, err := s.prepareIdentifyRecords(ctx, taskID, ids, recordIDs, filter)
	if err != nil {
		_ = s.tasks.SetErrorContext(ctx, taskID, err.Error())
		return
	}
	plan := collectIdentifyItems(ctx, records, filter)
	progress := &batchIdentifyProgress{tasks: s.tasks, taskID: taskID, timeoutMinutes: settings.TimeoutMinutes, cancelledShares: plan.cancelledShares, retry: retry, total: len(plan.items)}
	progress.start(ctx, plan.masked)

	workers := identifyWorkerCount(settings, len(plan.items))
	if aiAssistForced(ctx) {
		workers = min(workers, shareAIIdentifyWorkers)
	}
	for outcome := range s.identifyConcurrently(ctx, taskID, plan.items, workers, retry) {
		progress.record(ctx, outcome, workers)
	}
	if ctx.Err() != nil {
		s.finishShareTaskContext(ctx, taskID, ctx.Err(), settings.TimeoutMinutes)
		return
	}
	sort.Ints(progress.identifiedFileIDs)
	if aiAssistForced(ctx) {
		if failures := s.logAIIdentifyResult(ctx, progress); len(failures) > 0 {
			progress.sticky["ai_failures"] = failures
		}
	}
	switch status := identifyFinalStatus(progress.success, progress.failed); status {
	case domain.TaskStatusFailed:
		progress.summarize(ctx, "completed")
		_ = s.tasks.SetErrorContext(ctx, taskID, fmt.Sprintf("识别完成，但 %d 项全部失败", progress.failed))
	case domain.TaskStatusPartialSuccess:
		// 部分成功不自动导出（未全部识别的作品等待 cron_81 处理脏作品），失败项写入 failed_items 便于导出与复核。
		progress.summarize(ctx, "completed")
		_ = s.tasks.UpdateStatusContext(ctx, taskID, status)
	default:
		for key, value := range s.autoExportIdentified(ctx, progress.identifiedFileIDs) {
			progress.sticky[key] = value
		}
		progress.summarize(ctx, "completed")
		_ = s.tasks.UpdateStatusContext(ctx, taskID, status)
	}
	logger.WithContext(ctx, "share_identify").Log(logger.INFO, "分享识别完成", logger.Fields{"event": "identify_complete", "success": progress.success, "failed": progress.failed, "skipped": progress.skipped}, nil)
}

// identifyFinalStatus 批量识别终态：有失败且无成功为 failed，成功与失败并存为 partial_success，否则 completed。
// 与任务中心展示状态（domain.TaskDisplayStatus）一致，避免原始状态 failed 而展示为部分成功。
func identifyFinalStatus(success, failed int) string {
	switch {
	case failed > 0 && success > 0:
		return domain.TaskStatusPartialSuccess
	case failed > 0:
		return domain.TaskStatusFailed
	default:
		return domain.TaskStatusCompleted
	}
}

// shareIdentifySelection 描述本次批量识别挑选媒体的方式。
type shareIdentifySelection struct {
	retry, pendingOnly, failedOnly bool
}

func (s *ShareRecordService) recoverIdentifyPanic(ctx context.Context, taskID string) {
	if recovered := recover(); recovered != nil {
		message := fmt.Sprintf("分享识别任务异常中断: %v", recovered)
		logger.WithContext(ctx, "share_identify").Log(logger.ERROR, "分享识别任务异常中断", nil, fmt.Errorf("%v", recovered))
		_ = s.tasks.SetErrorContext(ctx, taskID, message)
	}
}

// prepareIdentifyRecords 读取待识别媒体及其同分享上下文，并预热剧集输入与作品身份种子。
func (s *ShareRecordService) prepareIdentifyRecords(ctx context.Context, taskID string, ids, recordIDs []int, filter shareIdentifySelection) ([]domain.ShareRecord, error) {
	preparationStart := time.Now()
	records, err := s.dao.ListIdentifyMedia(ctx, dao.ShareIdentifyFilter{RecordIDs: recordIDs, MediaIDs: ids, PendingOnly: filter.pendingOnly, FailedOnly: filter.retry || filter.failedOnly, ForceRefresh: bypassShareRecognitionCache(ctx)})
	if err != nil {
		return nil, err
	}
	contextIDs := make([]int, 0, len(records))
	for _, record := range records {
		contextIDs = append(contextIDs, record.ID)
	}
	_ = s.tasks.MergeMetadataContext(ctx, taskID, map[string]interface{}{"record_ids": contextIDs})
	evidence, err := s.dao.ListIdentifyContext(ctx, contextIDs)
	if err != nil {
		return nil, err
	}
	prepareShareEpisodeInputs(ctx, evidence)
	if s.tmdb != nil {
		s.tmdb.seedShareWorks(ctx, evidence)
	}
	observeShareMetric(ctx, "db_prepare", time.Since(preparationStart))
	return records, nil
}

// identifyItemPlan 是筛选后的待识别媒体，以及被跳过的已取消分享数与脱敏目录数。
type identifyItemPlan struct {
	items           []domain.ShareMedia
	cancelledShares int
	masked          int
}

func collectIdentifyItems(ctx context.Context, records []domain.ShareRecord, filter shareIdentifySelection) identifyItemPlan {
	plan := identifyItemPlan{items: make([]domain.ShareMedia, 0)}
	cancelled := map[int]bool{}
	for _, record := range records {
		if record.ShareCancelled || cancelled[record.ID] {
			cancelled[record.ID] = true
			continue
		}
		for _, media := range record.Media {
			media.ShareID = record.ID
			if !media.Available || media.Status == "ignored" {
				continue
			}
			if isMaskedSharePath(media.FileName) {
				plan.masked++
				logger.WithContext(ctx, "share_identify").Log(logger.DEBUG, "跳过已有脱敏媒体", logger.Fields{"directory": media.FileName}, nil)
				continue
			}
			if shouldIdentifyShareMedia(media, record.MediaType, filter.retry, filter.pendingOnly, filter.failedOnly) {
				media.MediaType = record.MediaType
				plan.items = append(plan.items, media)
			}
		}
	}
	plan.cancelledShares = len(cancelled)
	return plan
}

// identifyWorkerCount 取配置的并发数（优先 WorkerCount），并限制在 [1, 待识别数] 之间。
func identifyWorkerCount(settings ShareTaskSettings, items int) int {
	workers := settings.WorkerCount
	if workers < 1 {
		workers = settings.IdentifyWorkers
	}
	return boundedWorkerCount(workers, items)
}

// identifyConcurrently 以固定数量的工作协程识别媒体；取消后不再派发新任务。
func (s *ShareRecordService) identifyConcurrently(ctx context.Context, taskID string, items []domain.ShareMedia, workers int, retry bool) <-chan shareIdentifyOutcome {
	skip := func() bool { return s.tasks.IsCancelledContext(ctx, taskID) }
	return runBoundedWorkers(ctx, items, workers, skip, func(media domain.ShareMedia) shareIdentifyOutcome {
		ok, reason, err := s.identifyOneDetailed(ctx, media, retry)
		return shareIdentifyOutcome{media: media, ok: ok, err: err, reason: reason}
	})
}

// shareIdentifyFailedItemLimit 任务元数据中保留的失败项上限，避免超大任务撑大 Redis/PG 任务记录。
const shareIdentifyFailedItemLimit = 1000

// shareIdentifyVolatileMetadata 每次进度写入都会重算的元数据键；其余键（ai_forced、record_ids 等）在写入间保留。
var shareIdentifyVolatileMetadata = map[string]bool{"phase": true, "current_file": true, "steps": true, "success": true, "failed": true, "skipped": true, "worker_count": true}

// batchIdentifyProgress 汇总批量识别计数，并把进度与步骤状态写入任务中心。
type batchIdentifyProgress struct {
	tasks                    *TaskService
	taskID                   string
	timeoutMinutes           int
	cancelledShares          int
	retry                    bool
	total, processed         int
	success, failed, skipped int
	identifiedFileIDs        []int
	failedItems              []map[string]interface{}
	// sticky 是任务元数据中需要跨写入保留的键（UpdateMetadata 整体覆盖元数据）。
	sticky    map[string]interface{}
	lastFlush time.Time
}

// shareIdentifyProgressInterval 批量识别进度写入任务中心的最小间隔。
const shareIdentifyProgressInterval = time.Second

func (p *batchIdentifyProgress) start(ctx context.Context, masked int) {
	p.sticky = map[string]interface{}{}
	if task, err := p.tasks.GetContext(ctx, p.taskID); err == nil && task != nil {
		if metadata, ok := task["metadata"].(map[string]interface{}); ok {
			for key, value := range metadata {
				if !shareIdentifyVolatileMetadata[key] {
					p.sticky[key] = value
				}
			}
		}
	}
	p.sticky["masked"] = masked
	_ = p.tasks.UpdateProgressContext(ctx, p.taskID, p.total, 0, 0, 0)
	if p.total == 0 {
		// 没有待识别媒体时任务仍是正常完成，进度应显示100%，避免出现“完成但0%”的误导状态。
		_ = p.tasks.UpdateProgressPercentContext(ctx, p.taskID, 100)
	}
	_ = p.tasks.UpdateMetadataContext(ctx, p.taskID, p.baseMetadata("识别媒体", "", map[string]interface{}{
		"retry_failed": p.retry, "steps": identifySteps("running", "", "pending"),
	}))
}

func (p *batchIdentifyProgress) record(ctx context.Context, outcome shareIdentifyOutcome, workers int) {
	p.processed++
	switch {
	case errors.Is(outcome.err, ErrShareUnitSkipped) || errors.Is(outcome.err, sql.ErrNoRows):
		p.skipped++
	case outcome.err != nil || !outcome.ok:
		p.failed++
		p.addFailedItem(ctx, outcome)
	default:
		p.success++
		p.identifiedFileIDs = append(p.identifiedFileIDs, outcome.media.ID)
	}
	// 进度按时间节流：每秒最多写一次（最后一个文件总会写），避免每个文件两次任务读改写。
	if p.processed < p.total && time.Since(p.lastFlush) < shareIdentifyProgressInterval {
		return
	}
	p.lastFlush = time.Now()
	_ = p.tasks.UpdateProgressContext(ctx, p.taskID, p.total, p.processed, p.success, p.failed)
	_ = p.tasks.UpdateMetadataContext(ctx, p.taskID, p.baseMetadata("识别媒体", outcome.media.FileName, map[string]interface{}{
		"retry_failed": p.retry, "worker_count": workers,
		"steps": identifySteps("running", fmt.Sprintf("正在处理 %d/%d", p.processed, p.total), "pending"),
	}))
}

// addFailedItem 记录单个失败媒体（媒体 ID、分享 ID、文件名、原因），超过上限只计数。
func (p *batchIdentifyProgress) addFailedItem(ctx context.Context, outcome shareIdentifyOutcome) {
	if len(p.failedItems) >= shareIdentifyFailedItemLimit {
		return
	}
	reason := strings.TrimSpace(outcome.reason)
	if reason == "" && outcome.err != nil {
		reason = outcome.err.Error()
	}
	if reason == "" {
		reason = "识别失败"
	}
	item := map[string]interface{}{
		"file_id": strconv.Itoa(outcome.media.ID), "media_id": outcome.media.ID, "share_id": outcome.media.ShareID,
		"file_name": outcome.media.FileName, "category": "identify_failed", "reason": reason,
	}
	if aiAssistForced(ctx) {
		item["ai_used"] = true
	}
	p.failedItems = append(p.failedItems, item)
}

// summarize 写入汇总阶段的计数与失败项；summaryStatus 为汇总步骤自身的状态。
func (p *batchIdentifyProgress) summarize(ctx context.Context, summaryStatus string) {
	extra := map[string]interface{}{
		"success": p.success, "failed": p.failed, "skipped": p.skipped, "steps": identifySteps("completed", "", summaryStatus),
		"result_summary": fmt.Sprintf("成功 %d，失败 %d，跳过 %d", p.success, p.failed, p.skipped),
	}
	if len(p.failedItems) > 0 {
		items := make([]interface{}, len(p.failedItems))
		for i, item := range p.failedItems {
			items[i] = item
		}
		extra["failed_items"] = items
		if p.failed > len(p.failedItems) {
			extra["failed_items_truncated"] = true
		}
	}
	_ = p.tasks.UpdateMetadataContext(ctx, p.taskID, p.baseMetadata("汇总结果", "", extra))
}

func (p *batchIdentifyProgress) baseMetadata(phase, currentFile string, extra map[string]interface{}) map[string]interface{} {
	metadata := map[string]interface{}{}
	for key, value := range p.sticky {
		metadata[key] = value
	}
	metadata["timeout_minutes"], metadata["cancelled_shares"] = p.timeoutMinutes, p.cancelledShares
	metadata["phase"], metadata["current_file"] = phase, currentFile
	for key, value := range extra {
		metadata[key] = value
	}
	return metadata
}

// identifySteps 生成“准备 → 识别 → 汇总”三步状态；identifyMessage 非空时附在识别步骤上。
func identifySteps(identifyStatus, identifyMessage, summaryStatus string) []map[string]interface{} {
	identify := map[string]interface{}{"name": "识别媒体", "status": identifyStatus}
	if identifyMessage != "" {
		identify["message"] = identifyMessage
	}
	return []map[string]interface{}{
		{"name": "准备媒体列表", "status": "completed"},
		identify,
		{"name": "汇总结果", "status": summaryStatus},
	}
}

// autoExportIdentified 识别全部成功后为新识别的文件自动导出 STRM，返回需写入任务元数据的导出结果；
// 导出失败只记录，不影响识别结果。
func (s *ShareRecordService) autoExportIdentified(ctx context.Context, fileIDs []int) map[string]interface{} {
	autoExport := s.autoExport
	if s.autoExportContext != nil {
		autoExport = func(ids []int) (string, bool, error) { return s.autoExportContext(ctx, ids) }
	}
	if autoExport == nil || len(fileIDs) == 0 {
		return nil
	}
	exportID, started, err := autoExport(fileIDs)
	switch {
	case err != nil:
		logger.WithContext(ctx, "share_identify").Log(logger.WARN, "自动导出 STRM 失败", nil, err)
		return map[string]interface{}{"strm_export_error": err.Error()}
	case started:
		return map[string]interface{}{"strm_export_task_id": exportID, "strm_export_file_count": len(fileIDs)}
	}
	return nil
}
