package service

import (
	"context"
	"database/sql"
	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// SyncShareFiles 完整解析一个分享，并在成功遍历后原子刷新文件可用状态。
func (s *ShareRecordService) SyncShareFiles(ctx context.Context, recordID int) (int, int, error) {
	if _, ok := ctx.Value(shareSubmissionContext{}).(uint64); !ok {
		ctx = s.Coordinator().batchContext(ctx, ownerOf(ctx))
	}
	settings, err := s.unitSettings(ctx)
	if err != nil {
		return 0, 0, err
	}
	release, err := s.Coordinator().acquire(ctx, []int{recordID}, shareResource{key: shareKey(recordID)}, shareResource{key: fmt.Sprintf("sync:%d", recordID), exclusive: true}, shareResource{key: "budget:sync", limit: settings.SyncWorkers})
	if err != nil {
		return 0, 0, err
	}
	defer release()

	if s.parser == nil {
		return 0, 0, fmt.Errorf("分享解析服务未初始化")
	}
	record, err := s.dao.GetRecord(ctx, recordID)
	if err != nil {
		return 0, 0, err
	}
	parsed, err := s.parseRecordShare(ctx, record)
	if err != nil {
		return 0, 0, err
	}
	selected := selectShareMediaFiles(parsed.Files)
	files := make([]domain.ShareMedia, 0, len(selected))
	for _, file := range selected {
		name := file.Path
		if strings.TrimSpace(name) == "" {
			name = file.Name
		}
		files = append(files, domain.ShareMedia{ShareID: recordID, RemoteFileID: file.Fid, FileName: name, FileSize: file.Size, SHA1: file.Sha1, PickCode: file.PickCode, MetadataSource: domain.MetadataSourceAuto, Available: true})
	}
	token := fmt.Sprintf("share-%d-%d", recordID, time.Now().UnixNano())
	ids, err := s.dao.SyncResourceIDs(ctx, recordID)
	if err != nil {
		return 0, 0, err
	}
	resources := []shareResource{{key: fmt.Sprintf("sync-commit:%d", recordID), exclusive: true}}
	for _, id := range ids {
		resources = append(resources, shareResource{key: fileKey(id), exclusive: true})
	}
	commitRelease, err := s.Coordinator().acquire(ctx, nil, resources...)
	if err != nil {
		return 0, 0, err
	}
	defer commitRelease()
	files = s.Coordinator().filterSyncFiles(ctx, recordID, files)
	count, err := s.dao.SyncFiles(ctx, recordID, token, files, record.Version)
	return count, len(parsed.MaskedDirectories), err
}

// StartRecordSync 创建单分享文件同步任务；识别任务不会隐式调用本流程。
func (s *ShareRecordService) StartRecordSync(ctx context.Context, recordID int) (string, error) {
	return s.StartBatchSync(ctx, []int{recordID})
}

// StartBatchSync 创建分享文件同步任务，不同分享共用并发预算，同一分享串行扫描。
// 同一组分享（忽略顺序与重复）已有活动任务时复用该任务。
func (s *ShareRecordService) StartBatchSync(ctx context.Context, recordIDs []int) (string, error) {
	if len(recordIDs) == 0 {
		return "", fmt.Errorf("请至少选择一个分享")
	}
	if s.tasks == nil {
		return "", fmt.Errorf("任务服务未初始化")
	}
	recordIDs, err := normalizeShareIDs(recordIDs)
	if err != nil {
		return "", err
	}
	key := "sync:" + fmt.Sprint(recordIDs)
	settings, err := s.GetTaskSettings()
	if err != nil {
		return "", err
	}
	taskID := fmt.Sprintf("share_sync_%d", time.Now().UnixNano())
	title := "批量同步分享文件"
	if len(recordIDs) == 1 {
		title = "同步分享文件"
	}
	id, created, err := s.Coordinator().registerRequest(ctx, key, taskID, func() error { return s.tasks.CreateContext(ctx, taskID, "share_sync", title) })
	if err != nil {
		return "", err
	}
	if !created {
		return id, nil
	}
	batchCtx := context.WithValue(s.Coordinator().batchContext(logger.WithTaskID(context.WithoutCancel(ctx), taskID), taskID), shareTaskSettingsContext{}, settings)
	_ = s.tasks.UpdateMetadataContext(batchCtx, taskID, map[string]interface{}{"record_ids": recordIDs, "phase": "准备同步"})
	go func() {
		defer s.Coordinator().finishRequest(key, taskID)
		s.runBatchSync(batchCtx, taskID, recordIDs, settings)
	}()
	return taskID, nil
}

// normalizeShareIDs 排序去重，让单条、批量、乱序及重复 ID 的同一请求复用活动任务。
func normalizeShareIDs(recordIDs []int) ([]int, error) {
	sorted := append([]int(nil), recordIDs...)
	sort.Ints(sorted)
	unique := sorted[:0]
	for _, id := range sorted {
		if id <= 0 {
			return nil, fmt.Errorf("分享ID无效")
		}
		if len(unique) == 0 || unique[len(unique)-1] != id {
			unique = append(unique, id)
		}
	}
	return unique, nil
}

// shareSyncOutcome 是单个分享的同步结果。
type shareSyncOutcome struct {
	id, count, masked int
	err               error
}

func (s *ShareRecordService) runBatchSync(batchCtx context.Context, taskID string, recordIDs []int, settings ShareTaskSettings) {
	ctx, cancel := newShareTaskContext(batchCtx, settings.TimeoutMinutes)
	defer cancel()
	defer s.tasks.RemoveCancel(taskID)
	s.tasks.RegisterCancel(taskID, cancel)
	_ = s.tasks.UpdateStatusContext(ctx, taskID, "running")

	workers := boundedWorkerCount(settings.SyncWorkers, len(recordIDs))
	progress := &batchSyncProgress{tasks: s.tasks, taskID: taskID, recordIDs: recordIDs, workers: workers,
		synced: make([]int, 0, len(recordIDs)), processedIDs: make([]int, 0, len(recordIDs))}
	skip := func() bool { return s.tasks.IsCancelledContext(ctx, taskID) }
	outcomes := runBoundedWorkers(ctx, recordIDs, workers, skip, func(id int) shareSyncOutcome {
		count, masked, err := s.SyncShareFiles(ctx, id)
		return shareSyncOutcome{id: id, count: count, masked: masked, err: err}
	})
	for outcome := range outcomes {
		if stop := progress.record(ctx, outcome); stop {
			return
		}
	}
	if ctx.Err() != nil {
		s.finishShareTaskContext(ctx, taskID, ctx.Err(), settings.TimeoutMinutes)
		return
	}
	progress.finish(ctx)
}

// batchSyncProgress 汇总批量同步计数，并把每个分享的进度写入任务中心。
type batchSyncProgress struct {
	tasks                           *TaskService
	taskID                          string
	recordIDs                       []int
	workers                         int
	processed                       int
	success, failed, files, skipped int
	synced, processedIDs            []int
}

// record 记录一个分享的结果；单分享任务失败时直接标记任务失败并返回 stop=true。
func (p *batchSyncProgress) record(ctx context.Context, outcome shareSyncOutcome) (stop bool) {
	p.processed++
	p.processedIDs = append(p.processedIDs, outcome.id)
	single := len(p.recordIDs) == 1
	_ = p.tasks.UpdateMetadataContext(ctx, p.taskID, p.currentMetadata(outcome.id, nil))
	if single {
		_ = p.tasks.UpdateMetadataContext(ctx, p.taskID, map[string]interface{}{"share_id": outcome.id, "file_count": outcome.count, "masked_directories": outcome.masked})
	}
	switch {
	case errors.Is(outcome.err, ErrShareUnitSkipped) || errors.Is(outcome.err, sql.ErrNoRows):
		p.skipped++
	case outcome.err != nil:
		logger.WithContext(ctx, "share_sync").Log(logger.ERROR, "分享同步失败", logger.Fields{"share_id": outcome.id}, outcome.err)
		if single {
			_ = p.tasks.SetErrorContext(ctx, p.taskID, outcome.err.Error())
			return true
		}
		p.failed++
	default:
		p.success++
		p.files += outcome.count
		p.synced = append(p.synced, outcome.id)
	}
	_ = p.tasks.UpdateProgressContext(ctx, p.taskID, len(p.recordIDs), p.processed, p.success, p.failed)
	_ = p.tasks.UpdateMetadataContext(ctx, p.taskID, p.currentMetadata(outcome.id, map[string]interface{}{
		"record_ids": p.recordIDs, "processed_share_ids": p.processedIDs, "synced_share_ids": p.synced,
	}))
	return false
}

func (p *batchSyncProgress) currentMetadata(shareID int, extra map[string]interface{}) map[string]interface{} {
	metadata := map[string]interface{}{"phase": "同步分享文件", "current_share_id": shareID, "current_index": p.processed, "total_shares": len(p.recordIDs), "worker_count": p.workers}
	for key, value := range extra {
		metadata[key] = value
	}
	return metadata
}

func (p *batchSyncProgress) finish(ctx context.Context) {
	sort.Ints(p.synced)
	_ = p.tasks.UpdateMetadataContext(ctx, p.taskID, map[string]interface{}{"phase": "同步完成", "total_shares": len(p.recordIDs), "synced_shares": p.success, "synced_share_ids": p.synced, "failed_shares": p.failed, "skipped": p.skipped, "file_count": p.files})
	if p.failed > 0 {
		_ = p.tasks.SetErrorContext(ctx, p.taskID, fmt.Sprintf("同步完成，但有 %d 个分享失败", p.failed))
		return
	}
	_ = p.tasks.UpdateStatusContext(ctx, p.taskID, "completed")
}

// RetryBatchSyncTaskContext 重新派发同步任务时保留 HTTP 入口标识，仍只继续未完成分享。
func (s *ShareRecordService) RetryBatchSyncTaskContext(ctx context.Context, taskID string, task map[string]interface{}) (string, error) {
	metadata, _ := task["metadata"].(map[string]interface{})
	if metadata == nil {
		return "", fmt.Errorf("任务缺少分享同步参数")
	}
	idsRaw, ok := metadata["record_ids"].([]interface{})
	if !ok {
		if ids, ok2 := metadata["record_ids"].([]int); ok2 {
			return s.StartBatchSync(ctx, ids)
		}
		return "", fmt.Errorf("任务缺少分享ID，无法继续")
	}
	ids := make([]int, 0, len(idsRaw))
	for _, value := range idsRaw {
		id, ok := value.(float64)
		if !ok || int(id) <= 0 {
			return "", fmt.Errorf("任务分享ID无效")
		}
		ids = append(ids, int(id))
	}
	if len(ids) == 0 {
		return "", fmt.Errorf("任务没有可继续的分享")
	}
	processed := make(map[int]struct{})
	if raw, ok := metadata["processed_share_ids"].([]interface{}); ok {
		for _, value := range raw {
			if id, valid := value.(float64); valid {
				processed[int(id)] = struct{}{}
			}
		}
	} else if raw, ok := metadata["processed_share_ids"].([]int); ok {
		for _, id := range raw {
			processed[id] = struct{}{}
		}
	}
	remaining := ids[:0]
	for _, id := range ids {
		if _, done := processed[id]; !done {
			remaining = append(remaining, id)
		}
	}
	if len(remaining) == 0 {
		return "", fmt.Errorf("任务中的分享均已处理，无需继续")
	}
	return s.StartBatchSync(ctx, remaining)
}
