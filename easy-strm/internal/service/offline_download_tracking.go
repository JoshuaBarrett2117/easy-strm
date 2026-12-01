package service

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	driver "github.com/SheltonZhu/115driver/pkg/driver"
	"github.com/google/uuid"

	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
)

// listAllOfflineTasks 分页拉取115离线任务列表（最多 offlineListMaxPage 页），
// 返回任务列表与是否已完整拉取（complete 用于判断任务是否“已移除”）
func (s *OfflineDownloadService) listAllOfflineTasks(cloud115ID int, cookie string) ([]*driver.OfflineTask, bool, error) {
	return s.listAllOfflineTasksContext(context.Background(), cloud115ID, cookie)
}

func (s *OfflineDownloadService) listAllOfflineTasksContext(ctx context.Context, cloud115ID int, cookie string) ([]*driver.OfflineTask, bool, error) {
	tasks := make([]*driver.OfflineTask, 0)
	for page := int64(1); page <= offlineListMaxPage; page++ {
		if err := ctx.Err(); err != nil {
			return tasks, false, err
		}
		resp, err := s.client.ListOfflineTasks(page, cloud115ID, cookie)
		if err != nil {
			return tasks, false, err
		}
		tasks = append(tasks, resp.Tasks...)
		if len(resp.Tasks) == 0 || resp.PageCount <= page {
			return tasks, true, nil
		}
	}
	return tasks, false, nil
}

// findMatchedOfflineTask 在115离线任务列表中定位与提交链接匹配的现有任务。
// 优先按链接精确匹配，其次按链接中可解析的资源hash匹配。
func findMatchedOfflineTask(tasks []*driver.OfflineTask, url string) *driver.OfflineTask {
	target := strings.ToLower(strings.TrimSpace(url))
	targetHash := extractOfflineUrlHash(target)
	var fallback *driver.OfflineTask
	for _, t := range tasks {
		if t == nil {
			continue
		}
		if strings.ToLower(strings.TrimSpace(t.Url)) == target {
			return t
		}
		if targetHash != "" && strings.EqualFold(strings.TrimSpace(t.InfoHash), targetHash) && fallback == nil {
			fallback = t
		}
	}
	return fallback
}

// extractOfflineUrlHash 从链接中解析资源hash用于匹配现有115离线任务。
// magnet 链接取 btih 值，ed2k 链接取第四段hash；无法解析时返回空串。
func extractOfflineUrlHash(u string) string {
	lower := strings.ToLower(u)
	if strings.HasPrefix(lower, "magnet:") {
		start := strings.Index(lower, "btih:")
		if start < 0 {
			return ""
		}
		hash := lower[start+len("btih:"):]
		if end := strings.Index(hash, "&"); end >= 0 {
			hash = hash[:end]
		}
		return strings.TrimSpace(hash)
	}
	if strings.HasPrefix(lower, "ed2k://") {
		parts := strings.Split(lower, "|")
		if len(parts) >= 4 {
			return strings.TrimSpace(parts[3])
		}
	}
	return ""
}

// firstOfflineRejectReason 返回逐链接结果中第一个非空拒绝原因，用于整体失败时的错误提示
func firstOfflineRejectReason(results []domain.OfflineDownloadUrlResult) string {
	for _, r := range results {
		if !r.Accepted && strings.TrimSpace(r.Message) != "" {
			return r.Message
		}
	}
	return ""
}

// ==================== 状态跟踪 ====================

// trackBatch 在goroutine中跟踪一个提交批次的115离线下载进度
// 终态条件：批次内全部任务到达终态、任务被取消、ctx结束或超过最长跟踪时长。
func (s *OfflineDownloadService) trackBatch(ctx context.Context, taskId string, cloud115ID int, cookie string, targetID int) {
	defer func() {
		if r := recover(); r != nil {
			logger.Errorf("OfflineDownload | taskId=%s | action=track | panic=%v", taskId, r)
			s.taskDAO.SetError(taskId, fmt.Sprintf("云下载跟踪异常中断: %v", r))
		}
	}()

	startTime := time.Now()
	logger.Debugf("OfflineDownload | taskId=%s | action=track | start | cloud115Id=%d", taskId, cloud115ID)

	if done := s.refreshBatchProgress(ctx, taskId, cloud115ID, cookie, targetID); done {
		return
	}

	ticker := time.NewTicker(offlinePollInterval)
	defer ticker.Stop()
	deadline := startTime.Add(offlinePollTimeout)

	for {
		select {
		case <-ctx.Done():
			logger.Debugf("OfflineDownload | taskId=%s | action=track | ctxDone", taskId)
			return
		case <-ticker.C:
		}

		if s.taskDAO.IsCancelled(taskId) {
			logger.Infof("OfflineDownload | taskId=%s | action=track | cancelled", taskId)
			return
		}

		if done := s.refreshBatchProgress(ctx, taskId, cloud115ID, cookie, targetID); done {
			logger.Infof("OfflineDownload | taskId=%s | action=track | done | duration=%s", taskId, time.Since(startTime).String())
			return
		}

		if time.Now().After(deadline) {
			logger.Warnf("OfflineDownload | taskId=%s | action=track | timeout=%s", taskId, offlinePollTimeout.String())
			s.taskDAO.UpdateStatus(taskId, domain.TaskStatusCompleted)
			s.noteTrackingTimeout(taskId)
			return
		}
	}
}

// refreshBatchProgress 同步账号离线状态并汇总本批次进度到任务中心
// 返回 true 表示批次内全部任务已到达终态（任务中心状态已置为终态）。
func (s *OfflineDownloadService) refreshBatchProgress(ctx context.Context, taskId string, cloud115ID int, cookie string, targetID int) bool {
	if _, err := s.SyncAccountOfflineTasks(ctx, cloud115ID, cookie, true); err != nil {
		logger.Warnf("OfflineDownload | taskId=%s | action=track | syncErr=%v", taskId, err)
	}

	records, err := s.recordDAO.GetByTaskID(ctx, taskId)
	if err != nil {
		logger.Warnf("OfflineDownload | taskId=%s | action=track | queryRecordsErr=%v", taskId, err)
		return false
	}

	total, done, success, failed := 0, 0, 0, 0
	for _, rec := range records {
		if rec.InfoHash == "" {
			// 未被115接受的链接不进入跟踪进度（落库时已是failed）
			continue
		}
		total++
		switch rec.Status {
		case domain.OfflineStatusCompleted:
			done++
			success++
			// 目标账号与下载账号不同且下载完成时，自动执行跨账号秒传。
			if targetID > 0 && targetID != cloud115ID {
				s.updateOfflineSteps(taskId, "115云下载", "success", "下载完成，准备跨账号秒传")
				s.updateOfflineSteps(taskId, "跨账号秒传", "running", "正在创建并执行文件移动任务")
				if err := s.transferCompletedRecord(ctx, rec, cloud115ID, targetID); err != nil {
					logger.Warnf("OfflineDownload | taskId=%s | recordId=%d | rapidTransferErr=%v", taskId, rec.ID, err)
					s.updateOfflineSteps(taskId, "跨账号秒传", "failed", err.Error())
				} else {
					s.updateOfflineSteps(taskId, "跨账号秒传", "success", "文件已秒传到目标账号")
				}
			}
		case domain.OfflineStatusFailed, domain.OfflineStatusRemoved, domain.OfflineStatusCancelled:
			done++
			failed++
		}
	}

	if total > 0 {
		s.taskDAO.UpdateProgress(taskId, total, done, success, failed)
	}
	if total == 0 || done < total {
		return false
	}

	finalStatus := domain.TaskStatusCompleted
	if failed == total {
		finalStatus = domain.TaskStatusFailed
	}
	s.taskDAO.UpdateStatus(taskId, finalStatus)
	return true
}

func (s *OfflineDownloadService) updateOfflineSteps(taskID, name, status, message string) {
	task, err := s.taskDAO.Get(taskID)
	if err != nil || task == nil {
		return
	}
	metadata, _ := task["metadata"].(map[string]interface{})
	if metadata == nil {
		metadata = map[string]interface{}{}
	}
	steps, _ := metadata["steps"].([]interface{})
	if steps == nil {
		if typed, ok := metadata["steps"].([]map[string]interface{}); ok {
			steps = make([]interface{}, len(typed))
			for i := range typed {
				steps[i] = typed[i]
			}
		}
	}
	for _, raw := range steps {
		if step, ok := raw.(map[string]interface{}); ok && step["name"] == name {
			step["status"], step["message"] = status, message
		}
	}
	metadata["steps"] = steps
	_ = s.taskDAO.UpdateMetadata(taskID, metadata)
}

func (s *OfflineDownloadService) transferCompletedRecord(ctx context.Context, rec domain.OfflineDownloadTask, sourceID, targetID int) error {
	client, ok := s.client.(offlineRapidTransferClient)
	if !ok || rec.SaveDirID == "" {
		return nil
	}
	source, err := s.cloud115DAO.GetByID(sourceID)
	if err != nil || source == nil {
		return err
	}
	target, err := s.cloud115DAO.GetByID(targetID)
	if err != nil || target == nil {
		return err
	}
	cid, err := strconv.Atoi(rec.SaveDirID)
	if err != nil {
		return err
	}
	listing, err := client.GetFileList(cid, 0, 0, 1000, sourceID, source.Cookie)
	if err != nil {
		return err
	}
	var file *driver.FileInfo
	for i := range listing.Files {
		if strings.TrimSpace(rec.Name) != "" && listing.Files[i].Name == rec.Name {
			file = &listing.Files[i]
			break
		}
	}
	// 115 离线任务有时不返回文件名；目录中只有一个新文件时可安全回退匹配。
	if file == nil && len(listing.Files) == 1 {
		file = &listing.Files[0]
	}
	if file == nil {
		return fmt.Errorf("下载完成文件尚未出现在目录中")
	}
	targetPath := offlineDefaultDir
	if task, _ := s.taskDAO.Get(rec.TaskId); task != nil {
		if metadata, ok := task["metadata"].(map[string]interface{}); ok {
			if configured, ok := metadata["directory"].(string); ok && strings.TrimSpace(configured) != "" {
				targetPath = configured
			}
		}
	}
	targetDir, err := s.client.MkdirAll115(targetPath, targetID, target.Cookie)
	if err != nil {
		return err
	}
	transferTaskID := "transfer-" + uuid.New().String()
	if err := s.taskDAO.Create(transferTaskID, string(domain.TaskTypeFileTransfer), "115跨账号秒传 - "+file.Name); err != nil {
		return err
	}
	s.taskDAO.UpdateMetadata(transferTaskID, map[string]interface{}{"source_cloud115_id": sourceID, "target_cloud115_id": targetID, "file_name": file.Name})
	s.taskDAO.UpdateStatus(transferTaskID, domain.TaskStatusRunning)
	_, err = client.RapidTransferFileByMetadata(file.FileID, file.PickCode, file.Sha1, int64(file.Size), sourceID, source.Cookie, targetDir, targetID, target.Cookie, file.Name)
	if err != nil {
		s.taskDAO.SetError(transferTaskID, err.Error())
	} else {
		s.taskDAO.UpdateProgress(transferTaskID, 1, 1, 1, 0)
		s.taskDAO.UpdateStatus(transferTaskID, domain.TaskStatusCompleted)
	}
	_ = ctx
	return err
}

// noteTrackingTimeout 在任务元数据中记录跟踪超时说明（不改变任务终态）
func (s *OfflineDownloadService) noteTrackingTimeout(taskId string) {
	metadata := map[string]interface{}{}
	if task, _ := s.taskDAO.Get(taskId); task != nil {
		if m, ok := task["metadata"].(map[string]interface{}); ok && m != nil {
			metadata = m
		}
	}
	metadata["note"] = "跟踪超时结束：下载任务仍在115侧进行，请在云下载记录列表查看最新状态"
	s.taskDAO.UpdateMetadata(taskId, metadata)
}
