package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	driver "github.com/SheltonZhu/115driver/pkg/driver"

	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
)

// SyncAccountOfflineTasks 拉取115离线任务列表并刷新该账号下本地活跃记录的状态
// force 为 false 时受限频控制（offlineSyncMinGap）；返回是否实际执行了同步。
func (s *OfflineDownloadService) SyncAccountOfflineTasks(ctx context.Context, cloud115ID int, cookie string, force bool) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	s.syncMu.Lock()
	if s.syncing == nil {
		s.syncing = make(map[int]*offlineSyncAttempt)
	}
	if running := s.syncing[cloud115ID]; running != nil {
		s.syncMu.Unlock()
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-running.done:
			return running.ran, running.err
		}
	}
	running := &offlineSyncAttempt{done: make(chan struct{})}
	s.syncing[cloud115ID] = running
	s.syncMu.Unlock()
	running.ran, running.err = s.syncAccountOfflineTasks(ctx, cloud115ID, cookie, force)
	s.syncMu.Lock()
	delete(s.syncing, cloud115ID)
	close(running.done)
	s.syncMu.Unlock()
	return running.ran, running.err
}

func (s *OfflineDownloadService) syncAccountOfflineTasks(ctx context.Context, cloud115ID int, cookie string, force bool) (bool, error) {
	if !force {
		s.syncMu.Lock()
		last, ok := s.lastSync[cloud115ID]
		s.syncMu.Unlock()
		if ok && time.Since(last) < offlineSyncMinGap {
			return false, nil
		}
	}

	if strings.TrimSpace(cookie) == "" {
		account, err := s.offlineAccount(ctx, cloud115ID)
		if err != nil || account == nil {
			return false, fmt.Errorf("115账号不存在")
		}
		cookie = account.Cookie
	}
	if strings.TrimSpace(cookie) == "" {
		return false, fmt.Errorf("115账号未登录或Cookie已失效")
	}

	// 分页拉取115离线任务列表，建立info_hash索引
	allTasks, complete, err := s.listAllOfflineTasksContext(ctx, cloud115ID, cookie)
	if err != nil {
		return false, err
	}
	taskByHash := make(map[string]*driver.OfflineTask, len(allTasks))
	for _, t := range allTasks {
		if t != nil && t.InfoHash != "" {
			taskByHash[t.InfoHash] = t
		}
	}

	active, err := s.recordDAO.GetActiveByAccount(ctx, cloud115ID)
	if err != nil {
		return false, err
	}
	for _, rec := range active {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if rec.InfoHash == "" {
			continue
		}
		t, ok := taskByHash[rec.InfoHash]
		if !ok {
			// 仅在完整拉取列表后才判定为已移除，避免分页截断误判
			if complete {
				if err := s.recordDAO.UpdateStatus(ctx, rec.ID, domain.OfflineStatusRemoved, "任务已不在115离线列表中"); err != nil {
					logger.Warnf("OfflineDownload | action=sync | recordId=%d | markRemovedErr=%v", rec.ID, err)
				}
			}
			continue
		}
		status, errMsg := mapOfflineTaskStatus(t)
		name := t.Name
		if name == "" {
			name = rec.Name
		}
		if err := s.recordDAO.UpdateByHash(ctx, cloud115ID, rec.InfoHash, name, t.Size, status, clampPercent(t.Percent), errMsg); err != nil {
			logger.Warnf("OfflineDownload | action=sync | cloud115Id=%d | hash=%s | updateErr=%v", cloud115ID, rec.InfoHash, err)
		}
	}

	s.syncMu.Lock()
	s.lastSync[cloud115ID] = time.Now()
	s.syncMu.Unlock()
	return true, nil
}

// ==================== 记录查询与删除 ====================

// List 分页查询云下载记录
// 对存在未完成任务的账号触发限频状态同步，同步发生后刷新当前页数据并回填账号名称。
func (s *OfflineDownloadService) List(ctx context.Context, cloud115ID int, status string, page, pageSize int) (*domain.OfflineDownloadTaskListResponse, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}

	records, total, err := s.recordDAO.List(ctx, cloud115ID, status, page, pageSize)
	if err != nil {
		return nil, err
	}

	// 收集需要同步状态的账号：查询指定的账号 + 当前页存在未完成任务的账号
	accountIDs := make(map[int]struct{})
	if cloud115ID > 0 {
		accountIDs[cloud115ID] = struct{}{}
	}
	for _, rec := range records {
		if rec.Status == domain.OfflineStatusPending || rec.Status == domain.OfflineStatusDownloading {
			accountIDs[rec.Cloud115ID] = struct{}{}
		}
	}
	synced := false
	for id := range accountIDs {
		ran, syncErr := s.SyncAccountOfflineTasks(ctx, id, "", false)
		if syncErr != nil {
			logger.Warnf("OfflineDownload | action=list | syncErr | cloud115Id=%d | err=%v", id, syncErr)
			continue
		}
		if ran {
			synced = true
		}
	}
	if synced {
		if refreshed, refreshedTotal, refreshErr := s.recordDAO.List(ctx, cloud115ID, status, page, pageSize); refreshErr == nil {
			records, total = refreshed, refreshedTotal
		}
	}

	s.fillAccountNames(records)
	s.invalidateOfflineSnapshots()
	return &domain.OfflineDownloadTaskListResponse{Data: records, Total: total}, nil
}

// DeleteRecord 删除云下载记录；记录对应真实115离线任务且账号可用时，先删除115侧任务
// deleteFiles 为 true 时同时删除已下载完成的云端文件
func (s *OfflineDownloadService) DeleteRecord(ctx context.Context, id int64, deleteFiles bool) error {
	rec, err := s.recordDAO.GetByID(ctx, id)
	if err != nil {
		return fmt.Errorf("查询云下载记录失败: %v", err)
	}
	if rec == nil {
		return fmt.Errorf("云下载记录不存在")
	}

	if rec.InfoHash != "" && rec.Status != domain.OfflineStatusRemoved {
		account, accErr := s.cloud115DAO.GetByID(rec.Cloud115ID)
		if accErr == nil && account != nil && strings.TrimSpace(account.Cookie) != "" {
			if err := s.client.DeleteOfflineTasks([]string{rec.InfoHash}, deleteFiles, rec.Cloud115ID, account.Cookie); err != nil {
				return err
			}
		}
	}

	if err := s.recordDAO.Delete(ctx, id); err != nil {
		return fmt.Errorf("删除云下载记录失败: %v", err)
	}
	s.invalidateOfflineSnapshots()
	logger.Infof("OfflineDownload | action=delete | recordId=%d | hash=%s | deleteFiles=%v", id, rec.InfoHash, deleteFiles)
	return nil
}

// ==================== 辅助函数 ====================

// fillAccountNames 批量回填账号名称，账号已删除时展示兜底文案
func (s *OfflineDownloadService) fillAccountNames(records []domain.OfflineDownloadTask) {
	s.fillAccountNamesContext(context.Background(), records)
}

func (s *OfflineDownloadService) fillAccountNamesContext(ctx context.Context, records []domain.OfflineDownloadTask) {
	if len(records) == 0 {
		return
	}
	names := make(map[int]string)
	for i := range records {
		id := records[i].Cloud115ID
		name, ok := names[id]
		if !ok {
			name = "账号已删除"
			if account, err := s.offlineAccount(ctx, id); err == nil && account != nil {
				name = account.Name
			}
			names[id] = name
		}
		records[i].AccountName = name
	}
}
