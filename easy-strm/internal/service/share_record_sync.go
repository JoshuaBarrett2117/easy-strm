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
	"sync"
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
func (s *ShareRecordService) StartBatchSync(ctx context.Context, recordIDs []int) (string, error) {
	if len(recordIDs) == 0 {
		return "", fmt.Errorf("请至少选择一个分享")
	}
	if s.tasks == nil {
		return "", fmt.Errorf("任务服务未初始化")
	}
	// 规范化集合，让单条、批量、乱序及重复 ID 的同一请求复用活动任务。
	recordIDs = append([]int(nil), recordIDs...)
	sort.Ints(recordIDs)
	unique := recordIDs[:0]
	for _, id := range recordIDs {
		if id <= 0 {
			return "", fmt.Errorf("分享ID无效")
		}
		if len(unique) == 0 || unique[len(unique)-1] != id {
			unique = append(unique, id)
		}
	}
	recordIDs = unique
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
		taskCtx, cancel := newShareTaskContext(batchCtx, settings.TimeoutMinutes)
		defer cancel()
		defer s.tasks.RemoveCancel(taskID)
		s.tasks.RegisterCancel(taskID, cancel)
		_ = s.tasks.UpdateStatusContext(taskCtx, taskID, "running")
		success, failed, files, skipped := 0, 0, 0, 0
		syncedRecordIDs := make([]int, 0, len(recordIDs))
		processedRecordIDs := make([]int, 0, len(recordIDs))
		type syncResult struct {
			id, count, masked int
			err               error
		}
		jobs := make(chan int)
		results := make(chan syncResult, len(recordIDs))
		var wg sync.WaitGroup
		workers := settings.SyncWorkers
		if workers > len(recordIDs) {
			workers = len(recordIDs)
		}
		if workers < 1 {
			workers = 1
		}
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for id := range jobs {
					if taskCtx.Err() != nil || s.tasks.IsCancelledContext(taskCtx, taskID) {
						continue
					}
					count, masked, err := s.SyncShareFiles(taskCtx, id)
					results <- syncResult{id: id, count: count, masked: masked, err: err}
				}
			}()
		}
		go func() {
			defer close(results)
			defer wg.Wait()
			for _, id := range recordIDs {
				select {
				case jobs <- id:
				case <-taskCtx.Done():
					close(jobs)
					return
				}
			}
			close(jobs)
		}()
		processed := 0
		for result := range results {
			processed++
			recordID := result.id
			processedRecordIDs = append(processedRecordIDs, recordID)
			_ = s.tasks.UpdateMetadataContext(taskCtx, taskID, map[string]interface{}{"phase": "同步分享文件", "current_share_id": recordID, "current_index": processed, "total_shares": len(recordIDs), "worker_count": workers})
			if len(recordIDs) == 1 {
				_ = s.tasks.UpdateMetadataContext(taskCtx, taskID, map[string]interface{}{"share_id": recordID, "file_count": result.count, "masked_directories": result.masked})
			}
			if errors.Is(result.err, ErrShareUnitSkipped) || errors.Is(result.err, sql.ErrNoRows) {
				skipped++
			} else if result.err != nil {
				logger.WithContext(taskCtx, "share_sync").Log(logger.ERROR, "分享同步失败", logger.Fields{"share_id": recordID}, result.err)
				if len(recordIDs) == 1 {
					_ = s.tasks.SetErrorContext(taskCtx, taskID, result.err.Error())
					return
				}
				failed++
			} else {
				success++
				files += result.count
				syncedRecordIDs = append(syncedRecordIDs, recordID)
			}
			_ = s.tasks.UpdateProgressContext(taskCtx, taskID, len(recordIDs), processed, success, failed)
			_ = s.tasks.UpdateMetadataContext(taskCtx, taskID, map[string]interface{}{"phase": "同步分享文件", "current_share_id": recordID, "current_index": processed, "total_shares": len(recordIDs), "worker_count": workers, "record_ids": recordIDs, "processed_share_ids": processedRecordIDs, "synced_share_ids": syncedRecordIDs})
		}
		if taskCtx.Err() != nil {
			s.finishShareTaskContext(taskCtx, taskID, taskCtx.Err(), settings.TimeoutMinutes)
			return
		}
		sort.Ints(syncedRecordIDs)
		_ = s.tasks.UpdateMetadataContext(taskCtx, taskID, map[string]interface{}{"phase": "同步完成", "total_shares": len(recordIDs), "synced_shares": success, "synced_share_ids": syncedRecordIDs, "failed_shares": failed, "skipped": skipped, "file_count": files})
		if failed > 0 {
			_ = s.tasks.SetErrorContext(taskCtx, taskID, fmt.Sprintf("同步完成，但有 %d 个分享失败", failed))
			return
		}
		_ = s.tasks.UpdateStatusContext(taskCtx, taskID, "completed")
	}()
	return taskID, nil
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
