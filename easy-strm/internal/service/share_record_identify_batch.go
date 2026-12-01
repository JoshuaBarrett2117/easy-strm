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
	onlyPending := len(pendingOnly) > 0 && pendingOnly[0]
	onlyFailed := len(pendingOnly) > 1 && pendingOnly[1]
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
	defer func() {
		if recovered := recover(); recovered != nil {
			message := fmt.Sprintf("分享识别任务异常中断: %v", recovered)
			logger.WithContext(ctx, "share_identify").Log(logger.ERROR, "分享识别任务异常中断", nil, fmt.Errorf("%v", recovered))
			_ = s.tasks.SetErrorContext(ctx, taskID, message)
		}
	}()
	s.tasks.RegisterCancel(taskID, cancel)
	_ = s.tasks.UpdateStatusContext(ctx, taskID, "running")
	logger.WithContext(ctx, "share_identify").Log(logger.INFO, "分享识别开始", logger.Fields{"event": "identify_start", "record_ids": recordIDs, "media_ids": ids, "retry": retry}, nil)
	preparationStart := time.Now()
	records, err := s.dao.ListIdentifyMedia(ctx, dao.ShareIdentifyFilter{RecordIDs: recordIDs, MediaIDs: ids, PendingOnly: onlyPending, FailedOnly: retry || onlyFailed, ForceRefresh: bypassShareRecognitionCache(ctx)})
	if err != nil {
		_ = s.tasks.SetErrorContext(ctx, taskID, err.Error())
		return
	}
	contextIDs := make([]int, 0, len(records))
	for _, record := range records {
		contextIDs = append(contextIDs, record.ID)
	}
	_ = s.tasks.UpdateMetadataContext(ctx, taskID, map[string]interface{}{"record_ids": contextIDs})
	evidence, err := s.dao.ListIdentifyContext(ctx, contextIDs)
	if err != nil {
		_ = s.tasks.SetErrorContext(ctx, taskID, err.Error())
		return
	}
	cancelledShares := make(map[int]bool)
	prepareShareEpisodeInputs(ctx, evidence)
	if s.tmdb != nil {
		s.tmdb.seedShareWorks(ctx, evidence)
	}
	observeShareMetric(ctx, "db_prepare", time.Since(preparationStart))
	items := make([]domain.ShareMedia, 0)
	maskedTotal := 0
	for _, record := range records {
		if record.ShareCancelled || cancelledShares[record.ID] {
			cancelledShares[record.ID] = true
			continue
		}
		for _, media := range record.Media {
			media.ShareID = record.ID
			if !media.Available || media.Status == "ignored" {
				continue
			}
			if isMaskedSharePath(media.FileName) {
				maskedTotal++
				logger.WithContext(ctx, "share_identify").Log(logger.DEBUG, "跳过已有脱敏媒体", logger.Fields{"directory": media.FileName}, nil)
				continue
			}
			if shouldIdentifyShareMedia(media, record.MediaType, retry, onlyPending, onlyFailed) {
				media.MediaType = record.MediaType
				items = append(items, media)
			}
		}
	}
	_ = s.tasks.UpdateProgressContext(ctx, taskID, len(items), 0, 0, 0)
	_ = s.tasks.UpdateMetadataContext(ctx, taskID, map[string]interface{}{"timeout_minutes": settings.TimeoutMinutes, "cancelled_shares": len(cancelledShares), "masked": maskedTotal})
	if len(items) == 0 {
		// 没有待识别媒体时任务仍是正常完成，进度应显示100%，避免出现“完成但0%”的误导状态。
		_ = s.tasks.UpdateProgressPercentContext(ctx, taskID, 100)
	}
	_ = s.tasks.UpdateMetadataContext(ctx, taskID, map[string]interface{}{"timeout_minutes": settings.TimeoutMinutes, "cancelled_shares": len(cancelledShares), "phase": "识别媒体", "current_file": "", "retry_failed": retry, "steps": []map[string]interface{}{{"name": "准备媒体列表", "status": "completed"}, {"name": "识别媒体", "status": "running"}, {"name": "汇总结果", "status": "pending"}}})
	success, failed, skipped := 0, 0, 0
	identifiedFileIDs := make([]int, 0, len(items))
	type identifyResult struct {
		media domain.ShareMedia
		ok    bool
		err   error
	}
	jobs := make(chan domain.ShareMedia)
	results := make(chan identifyResult, len(items))
	var wg sync.WaitGroup
	workers := settings.WorkerCount
	if workers < 1 {
		workers = settings.IdentifyWorkers
	}
	if workers > len(items) {
		workers = len(items)
	}
	if workers < 1 {
		workers = 1
	}
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for media := range jobs {
				if ctx.Err() != nil || s.tasks.IsCancelledContext(ctx, taskID) {
					continue
				}
				ok, err := s.identifyOne(ctx, media, retry)
				results <- identifyResult{media: media, ok: ok, err: err}
			}
		}()
	}
	go func() {
		defer close(results)
		defer wg.Wait()
		for _, media := range items {
			select {
			case jobs <- media:
			case <-ctx.Done():
				close(jobs)
				return
			}
		}
		close(jobs)
	}()
	processed := 0
	for result := range results {
		processed++
		if errors.Is(result.err, ErrShareUnitSkipped) || errors.Is(result.err, sql.ErrNoRows) {
			skipped++
		} else if result.err != nil || !result.ok {
			failed++
		} else {
			success++
			identifiedFileIDs = append(identifiedFileIDs, result.media.ID)
		}
		_ = s.tasks.UpdateProgressContext(ctx, taskID, len(items), processed, success, failed)
		_ = s.tasks.UpdateMetadataContext(ctx, taskID, map[string]interface{}{"timeout_minutes": settings.TimeoutMinutes, "cancelled_shares": len(cancelledShares), "phase": "识别媒体", "current_file": result.media.FileName, "retry_failed": retry, "worker_count": workers, "steps": []map[string]interface{}{{"name": "准备媒体列表", "status": "completed"}, {"name": "识别媒体", "status": "running", "message": fmt.Sprintf("正在处理 %d/%d", processed, len(items))}, {"name": "汇总结果", "status": "pending"}}})
	}
	if ctx.Err() != nil {
		s.finishShareTaskContext(ctx, taskID, ctx.Err(), settings.TimeoutMinutes)
		return
	}
	sort.Ints(identifiedFileIDs)
	_ = s.tasks.UpdateMetadataContext(ctx, taskID, map[string]interface{}{"timeout_minutes": settings.TimeoutMinutes, "cancelled_shares": len(cancelledShares), "phase": "汇总结果", "current_file": "", "success": success, "failed": failed, "skipped": skipped, "steps": []map[string]interface{}{{"name": "准备媒体列表", "status": "completed"}, {"name": "识别媒体", "status": "completed"}, {"name": "汇总结果", "status": "running"}}})
	if failed > 0 {
		_ = s.tasks.SetErrorContext(ctx, taskID, fmt.Sprintf("识别完成，但有 %d 项失败", failed))
		return
	}
	autoExport := s.autoExport
	if s.autoExportContext != nil {
		autoExport = func(ids []int) (string, bool, error) { return s.autoExportContext(ctx, ids) }
	}
	if autoExport != nil && len(identifiedFileIDs) > 0 {
		exportID, started, exportErr := autoExport(identifiedFileIDs)
		if exportErr != nil {
			logger.WithContext(ctx, "share_identify").Log(logger.WARN, "自动导出 STRM 失败", nil, exportErr)
			_ = s.tasks.UpdateMetadataContext(ctx, taskID, map[string]interface{}{"strm_export_error": exportErr.Error()})
		} else if started {
			_ = s.tasks.UpdateMetadataContext(ctx, taskID, map[string]interface{}{"strm_export_task_id": exportID, "strm_export_file_count": len(identifiedFileIDs)})
		}
	}
	_ = s.tasks.UpdateMetadataContext(ctx, taskID, map[string]interface{}{"timeout_minutes": settings.TimeoutMinutes, "cancelled_shares": len(cancelledShares), "phase": "汇总结果", "current_file": "", "success": success, "failed": failed, "skipped": skipped, "steps": []map[string]interface{}{{"name": "准备媒体列表", "status": "completed"}, {"name": "识别媒体", "status": "completed"}, {"name": "汇总结果", "status": "completed"}}})
	_ = s.tasks.UpdateStatusContext(ctx, taskID, "completed")
	logger.WithContext(ctx, "share_identify").Log(logger.INFO, "分享识别完成", logger.Fields{"event": "identify_complete", "success": success, "failed": failed}, nil)
}
