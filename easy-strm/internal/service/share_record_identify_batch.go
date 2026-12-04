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
	"sync"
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
	for outcome := range s.identifyConcurrently(ctx, taskID, plan.items, workers, retry) {
		progress.record(ctx, outcome, workers)
	}
	if ctx.Err() != nil {
		s.finishShareTaskContext(ctx, taskID, ctx.Err(), settings.TimeoutMinutes)
		return
	}
	sort.Ints(progress.identifiedFileIDs)
	progress.summarize(ctx, "running")
	if progress.failed > 0 {
		_ = s.tasks.SetErrorContext(ctx, taskID, fmt.Sprintf("识别完成，但有 %d 项失败", progress.failed))
		return
	}
	s.autoExportIdentified(ctx, taskID, progress.identifiedFileIDs)
	progress.summarize(ctx, "completed")
	_ = s.tasks.UpdateStatusContext(ctx, taskID, "completed")
	logger.WithContext(ctx, "share_identify").Log(logger.INFO, "分享识别完成", logger.Fields{"event": "identify_complete", "success": progress.success, "failed": progress.failed}, nil)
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
	_ = s.tasks.UpdateMetadataContext(ctx, taskID, map[string]interface{}{"record_ids": contextIDs})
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
	return max(1, min(workers, items))
}

// identifyConcurrently 以固定数量的工作协程识别媒体；取消后不再派发新任务，结果通道在全部协程退出后关闭。
func (s *ShareRecordService) identifyConcurrently(ctx context.Context, taskID string, items []domain.ShareMedia, workers int, retry bool) <-chan shareIdentifyOutcome {
	jobs := make(chan domain.ShareMedia)
	results := make(chan shareIdentifyOutcome, len(items))
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for media := range jobs {
				if ctx.Err() != nil || s.tasks.IsCancelledContext(ctx, taskID) {
					continue
				}
				ok, err := s.identifyOne(ctx, media, retry)
				results <- shareIdentifyOutcome{media: media, ok: ok, err: err}
			}
		}()
	}
	go func() {
		defer close(results)
		defer wg.Wait()
		defer close(jobs)
		for _, media := range items {
			select {
			case jobs <- media:
			case <-ctx.Done():
				return
			}
		}
	}()
	return results
}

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
}

func (p *batchIdentifyProgress) start(ctx context.Context, masked int) {
	_ = p.tasks.UpdateProgressContext(ctx, p.taskID, p.total, 0, 0, 0)
	_ = p.tasks.UpdateMetadataContext(ctx, p.taskID, map[string]interface{}{"timeout_minutes": p.timeoutMinutes, "cancelled_shares": p.cancelledShares, "masked": masked})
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
	default:
		p.success++
		p.identifiedFileIDs = append(p.identifiedFileIDs, outcome.media.ID)
	}
	_ = p.tasks.UpdateProgressContext(ctx, p.taskID, p.total, p.processed, p.success, p.failed)
	_ = p.tasks.UpdateMetadataContext(ctx, p.taskID, p.baseMetadata("识别媒体", outcome.media.FileName, map[string]interface{}{
		"retry_failed": p.retry, "worker_count": workers,
		"steps": identifySteps("running", fmt.Sprintf("正在处理 %d/%d", p.processed, p.total), "pending"),
	}))
}

// summarize 写入汇总阶段的计数；summaryStatus 为汇总步骤自身的状态。
func (p *batchIdentifyProgress) summarize(ctx context.Context, summaryStatus string) {
	_ = p.tasks.UpdateMetadataContext(ctx, p.taskID, p.baseMetadata("汇总结果", "", map[string]interface{}{
		"success": p.success, "failed": p.failed, "skipped": p.skipped, "steps": identifySteps("completed", "", summaryStatus),
	}))
}

func (p *batchIdentifyProgress) baseMetadata(phase, currentFile string, extra map[string]interface{}) map[string]interface{} {
	metadata := map[string]interface{}{"timeout_minutes": p.timeoutMinutes, "cancelled_shares": p.cancelledShares, "phase": phase, "current_file": currentFile}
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

// autoExportIdentified 识别全部成功后为新识别的文件自动导出 STRM；导出失败只记录，不影响识别结果。
func (s *ShareRecordService) autoExportIdentified(ctx context.Context, taskID string, fileIDs []int) {
	autoExport := s.autoExport
	if s.autoExportContext != nil {
		autoExport = func(ids []int) (string, bool, error) { return s.autoExportContext(ctx, ids) }
	}
	if autoExport == nil || len(fileIDs) == 0 {
		return
	}
	exportID, started, err := autoExport(fileIDs)
	switch {
	case err != nil:
		logger.WithContext(ctx, "share_identify").Log(logger.WARN, "自动导出 STRM 失败", nil, err)
		_ = s.tasks.UpdateMetadataContext(ctx, taskID, map[string]interface{}{"strm_export_error": err.Error()})
	case started:
		_ = s.tasks.UpdateMetadataContext(ctx, taskID, map[string]interface{}{"strm_export_task_id": exportID, "strm_export_file_count": len(fileIDs)})
	}
}
