package service

import (
	"context"
	"fmt"
	"strings"

	driver "github.com/SheltonZhu/115driver/pkg/driver"
	"github.com/google/uuid"

	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
)

// Submit 提交批量云下载请求
// 校验账号与链接后调用115离线下载接口，创建任务中心跟踪任务、持久化记录并启动状态轮询。
// 全部链接均被拒绝时不创建跟踪任务，直接返回错误（拒绝明细已落库）。
func (s *OfflineDownloadService) Submit(ctx context.Context, req domain.OfflineDownloadSubmitRequest) (*domain.OfflineDownloadSubmitResponse, error) {
	urls, invalidUrls := normalizeOfflineUrls(req.Urls)
	if len(urls) == 0 && len(invalidUrls) == 0 {
		return nil, fmt.Errorf("请提供至少一个下载链接")
	}
	if len(urls) == 0 {
		return nil, fmt.Errorf("没有有效的下载链接，仅支持 ed2k/magnet/http/https/ftp 格式")
	}

	targetID := req.Cloud115ID
	executorID := req.DownloadCloud115ID
	if executorID <= 0 {
		executorID = targetID
	}
	account, err := s.cloud115DAO.GetByID(executorID)
	if err != nil || account == nil {
		return nil, fmt.Errorf("115账号不存在")
	}
	if strings.TrimSpace(account.Cookie) == "" {
		return nil, fmt.Errorf("115账号未登录或Cookie已失效")
	}
	if req.DownloadCloud115ID <= 0 && account.AccountType == domain.AccountTypeResource {
		lister, ok := s.cloud115DAO.(offlineAccountLister)
		if !ok {
			return nil, fmt.Errorf("当前账号无云下载权限，无法选择代下载账号")
		}
		accounts, listErr := lister.GetAll("priority", "desc")
		if listErr != nil {
			return nil, fmt.Errorf("选择代下载账号失败: %v", listErr)
		}
		found := false
		for _, candidate := range accounts {
			if candidate == nil || candidate.Status != domain.AccountStatusActive || strings.TrimSpace(candidate.Cookie) == "" {
				continue
			}
			if candidate.AccountType == domain.AccountTypeVIP || candidate.AccountType == domain.AccountTypeBoth {
				account, executorID, found = candidate, candidate.ID, true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("当前账号无云下载权限，未找到可用的VIP代下载账号")
		}
	}

	directory := strings.TrimSpace(req.Directory)
	if directory == "" {
		directory = offlineDefaultDir
	}
	if len(urls)+len(invalidUrls) > offlineBatchSize {
		return s.enqueueLargeSubmission(ctx, executorID, targetID, account, directory, urls, invalidUrls)
	}
	saveDirID, err := s.client.MkdirAll115(directory, executorID, account.Cookie)
	if err != nil || strings.TrimSpace(saveDirID) == "" {
		return nil, fmt.Errorf("创建保存目录失败: %v", err)
	}

	hashes, err := s.client.AddOfflineTasks(urls, saveDirID, executorID, account.Cookie)

	taskId := offlineTaskIDPrefix + uuid.New().String()
	results := make([]domain.OfflineDownloadUrlResult, 0, len(urls)+len(invalidUrls))
	records := make([]domain.OfflineDownloadTask, 0, len(urls)+len(invalidUrls))
	accepted := 0

	switch {
	case err == nil:
		accepted = collectBatchResults(urls, hashes, taskId, executorID, saveDirID, &results, &records)
	case isOfflineDuplicateErr(err), isOfflineInvalidLinkErr(err):
		// 批量接口在存在重复/无效链接时整体失败，降级为逐链接提交以识别每个链接的受理结果
		logger.Infof("OfflineDownload | taskId=%s | action=submit | batchRejected=%v | fallback=perUrl", taskId, err)
		accepted = s.submitUrlsOneByOne(urls, saveDirID, executorID, account.Cookie, taskId, &results, &records)
	default:
		return nil, normalizeOfflineErr(err)
	}

	for _, u := range invalidUrls {
		results = append(results, domain.OfflineDownloadUrlResult{
			Url:     u,
			Message: "链接格式无效，仅支持 ed2k/magnet/http/https/ftp",
		})
		records = append(records, domain.OfflineDownloadTask{
			TaskId:       taskId,
			Cloud115ID:   executorID,
			Url:          u,
			Status:       domain.OfflineStatusFailed,
			ErrorMessage: "链接格式无效",
		})
	}

	if accepted == 0 {
		if err := s.recordDAO.BatchInsert(ctx, records); err != nil {
			logger.Warnf("OfflineDownload | action=submit | recordInsertErr=%v", err)
		}
		reason := firstOfflineRejectReason(results)
		if reason != "" {
			return nil, fmt.Errorf("115未接受任何链接: %s", reason)
		}
		return nil, fmt.Errorf("115未接受任何链接，云下载提交失败")
	}

	if err := s.taskDAO.Create(taskId, string(domain.TaskTypeOfflineDownload), fmt.Sprintf("115云下载 - %d个任务", accepted)); err != nil {
		return nil, fmt.Errorf("创建任务失败: %v", err)
	}
	s.taskDAO.UpdateMetadata(taskId, map[string]interface{}{
		"cloud115_id":        executorID,
		"target_cloud115_id": targetID,
		"account_name":       account.Name,
		"directory":          directory,
		"cross_account":      targetID != executorID,
		"steps": []map[string]interface{}{
			{"name": "115云下载", "status": "running"},
			{"name": "跨账号秒传", "status": func() string {
				if targetID != executorID {
					return "pending"
				}
				return "skipped"
			}()},
		},
	})
	s.taskDAO.UpdateProgress(taskId, accepted, 0, 0, 0)
	s.taskDAO.UpdateStatus(taskId, domain.TaskStatusRunning)

	if err := s.recordDAO.BatchInsert(ctx, records); err != nil {
		// 记录写入失败不阻断任务提交，仅损失历史列表展示
		logger.Errorf("OfflineDownload | taskId=%s | action=submit | recordInsertErr=%v", taskId, err)
	}

	go s.trackBatch(logger.WithTaskID(context.WithoutCancel(ctx), taskId), taskId, executorID, account.Cookie, targetID)

	logger.Infof("OfflineDownload | taskId=%s | action=submit | result=OK | accepted=%d | rejected=%d | dir=%s",
		taskId, accepted, len(urls)+len(invalidUrls)-accepted, directory)

	return &domain.OfflineDownloadSubmitResponse{
		TaskId:   taskId,
		Total:    len(urls) + len(invalidUrls),
		Accepted: accepted,
		Rejected: len(urls) + len(invalidUrls) - accepted,
		Results:  results,
	}, nil
}

// enqueueLargeSubmission 为超过115单批上限的请求创建任务并放入后台队列。
// 入队响应只表示 easy-strm 已接收任务，不把尚未发送到115的链接误报为已受理。
func (s *OfflineDownloadService) enqueueLargeSubmission(ctx context.Context, cloud115ID, targetID int, account *domain.Cloud115, directory string, urls, invalidURLs []string) (*domain.OfflineDownloadSubmitResponse, error) {
	taskID := offlineTaskIDPrefix + uuid.New().String()
	total := len(urls) + len(invalidURLs)
	if err := s.taskDAO.Create(taskID, string(domain.TaskTypeOfflineDownload), fmt.Sprintf("115云下载 - %d个任务", total)); err != nil {
		return nil, fmt.Errorf("创建任务失败: %v", err)
	}
	s.taskDAO.UpdateMetadata(taskID, map[string]interface{}{
		"cloud115_id":        cloud115ID,
		"target_cloud115_id": targetID,
		"account_name":       account.Name,
		"directory":          directory,
		"queue_status":       "queued",
	})
	s.taskDAO.UpdateProgress(taskID, total, 0, 0, 0)
	s.taskDAO.UpdateStatus(taskID, domain.TaskStatusRunning)

	job := offlineDownloadJob{
		ctx:         logger.WithTaskID(context.WithoutCancel(ctx), taskID),
		taskID:      taskID,
		cloud115ID:  cloud115ID,
		accountName: account.Name,
		cookie:      account.Cookie,
		directory:   directory,
		urls:        append([]string(nil), urls...),
		invalidURLs: append([]string(nil), invalidURLs...),
		targetID:    targetID,
	}
	select {
	case s.queue <- job:
		logger.Infof("OfflineDownload | taskId=%s | action=enqueue | total=%d | queueDepth=%d", taskID, total, len(s.queue))
	default:
		s.taskDAO.SetError(taskID, "云下载后台队列已满，请稍后重试")
		return nil, fmt.Errorf("云下载后台队列已满，请稍后重试")
	}

	return &domain.OfflineDownloadSubmitResponse{
		TaskId:      taskID,
		Total:       total,
		Rejected:    len(invalidURLs),
		Queued:      true,
		QueuedCount: len(urls),
		Results:     []domain.OfflineDownloadUrlResult{},
	}, nil
}

// runSubmissionQueue 使用单工作协程顺序消费大批量任务，避免多个批次同时冲击115接口。
func (s *OfflineDownloadService) runSubmissionQueue() {
	for job := range s.queue {
		s.processQueuedSubmission(job)
	}
}

// processQueuedSubmission 将一个大批量任务按115单批上限拆分、顺序发送并持久化结果。
func (s *OfflineDownloadService) processQueuedSubmission(job offlineDownloadJob) {
	ctx := job.ctx
	if ctx == nil {
		ctx = logger.WithTaskID(context.Background(), job.taskID)
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			logger.Errorf("OfflineDownload | taskId=%s | action=queueWorker | panic=%v", job.taskID, recovered)
			s.taskDAO.SetError(job.taskID, fmt.Sprintf("云下载后台提交异常: %v", recovered))
		}
	}()

	if s.taskDAO.IsCancelled(job.taskID) {
		return
	}
	saveDirID, err := s.client.MkdirAll115(job.directory, job.cloud115ID, job.cookie)
	if err != nil || strings.TrimSpace(saveDirID) == "" {
		s.failQueuedSubmission(job, fmt.Sprintf("创建保存目录失败: %v", err))
		return
	}

	accepted := 0
	rejected := 0
	for start := 0; start < len(job.urls); start += offlineBatchSize {
		end := start + offlineBatchSize
		if end > len(job.urls) {
			end = len(job.urls)
		}
		batch := job.urls[start:end]
		results := make([]domain.OfflineDownloadUrlResult, 0, len(batch))
		records := make([]domain.OfflineDownloadTask, 0, len(batch))
		batchAccepted, batchErr := s.submitOfflineBatch(batch, saveDirID, job.cloud115ID, job.cookie, job.taskID, &results, &records)
		if batchErr != nil {
			message := normalizeOfflineErr(batchErr).Error()
			records = buildQueuedFailureRecords(job, batch, saveDirID, message)
		}
		accepted += batchAccepted
		rejected += len(batch) - batchAccepted
		if insertErr := s.recordDAO.BatchInsert(ctx, records); insertErr != nil {
			logger.Errorf("OfflineDownload | taskId=%s | action=queueInsert | batchStart=%d | err=%v", job.taskID, start, insertErr)
		}
		s.taskDAO.UpdateProgress(job.taskID, len(job.urls)+len(job.invalidURLs), end+len(job.invalidURLs), accepted, rejected+len(job.invalidURLs))
	}

	if len(job.invalidURLs) > 0 {
		invalidRecords := buildQueuedFailureRecords(job, job.invalidURLs, saveDirID, "链接格式无效，仅支持 ed2k/magnet/http/https/ftp")
		if insertErr := s.recordDAO.BatchInsert(ctx, invalidRecords); insertErr != nil {
			logger.Errorf("OfflineDownload | taskId=%s | action=queueInsertInvalid | err=%v", job.taskID, insertErr)
		}
	}

	s.taskDAO.UpdateMetadata(job.taskID, map[string]interface{}{
		"cloud115_id":  job.cloud115ID,
		"account_name": job.accountName,
		"directory":    job.directory,
		"queue_status": "submitted",
		"accepted":     accepted,
		"rejected":     rejected + len(job.invalidURLs),
	})
	if accepted == 0 {
		s.taskDAO.SetError(job.taskID, "115未接受任何链接，后台云下载提交失败")
		return
	}
	s.taskDAO.UpdateProgress(job.taskID, accepted, 0, 0, 0)
	go s.trackBatch(ctx, job.taskID, job.cloud115ID, job.cookie, job.targetID)
	logger.Infof("OfflineDownload | taskId=%s | action=queueSubmitted | accepted=%d | rejected=%d", job.taskID, accepted, rejected+len(job.invalidURLs))
}

// submitOfflineBatch 复用同步提交的批量与逐条降级规则，返回本批115实际受理数量。
func (s *OfflineDownloadService) submitOfflineBatch(urls []string, saveDirID string, cloud115ID int, cookie, taskID string, results *[]domain.OfflineDownloadUrlResult, records *[]domain.OfflineDownloadTask) (int, error) {
	hashes, err := s.client.AddOfflineTasks(urls, saveDirID, cloud115ID, cookie)
	switch {
	case err == nil:
		return collectBatchResults(urls, hashes, taskID, cloud115ID, saveDirID, results, records), nil
	case isOfflineDuplicateErr(err), isOfflineInvalidLinkErr(err):
		logger.Infof("OfflineDownload | taskId=%s | action=queueBatchRejected | err=%v | fallback=perUrl", taskID, err)
		return s.submitUrlsOneByOne(urls, saveDirID, cloud115ID, cookie, taskID, results, records), nil
	default:
		return 0, err
	}
}

// failQueuedSubmission 在目录创建等整批前置失败时，为全部链接落失败记录并结束任务。
func (s *OfflineDownloadService) failQueuedSubmission(job offlineDownloadJob, message string) {
	allURLs := append(append([]string(nil), job.urls...), job.invalidURLs...)
	records := buildQueuedFailureRecords(job, allURLs, "", message)
	if err := s.recordDAO.BatchInsert(context.Background(), records); err != nil {
		logger.Errorf("OfflineDownload | taskId=%s | action=queueFailInsert | err=%v", job.taskID, err)
	}
	s.taskDAO.UpdateProgress(job.taskID, len(allURLs), len(allURLs), 0, len(allURLs))
	s.taskDAO.SetError(job.taskID, message)
}

// buildQueuedFailureRecords 构建后台发送失败的逐链接记录。
func buildQueuedFailureRecords(job offlineDownloadJob, urls []string, saveDirID, message string) []domain.OfflineDownloadTask {
	records := make([]domain.OfflineDownloadTask, 0, len(urls))
	for _, url := range urls {
		records = append(records, domain.OfflineDownloadTask{
			TaskId:       job.taskID,
			Cloud115ID:   job.cloud115ID,
			Url:          url,
			Status:       domain.OfflineStatusFailed,
			ErrorMessage: message,
			SaveDirID:    saveDirID,
		})
	}
	return records
}

// collectBatchResults 汇总批量提交成功时的受理结果，生成逐链接结果与落库记录，返回受理数量
func collectBatchResults(urls []string, hashes []string, taskId string, cloud115ID int, saveDirID string, results *[]domain.OfflineDownloadUrlResult, records *[]domain.OfflineDownloadTask) int {
	accepted := 0
	for i, u := range urls {
		infoHash := ""
		if i < len(hashes) {
			infoHash = strings.TrimSpace(hashes[i])
		}
		record := domain.OfflineDownloadTask{
			TaskId:     taskId,
			Cloud115ID: cloud115ID,
			Url:        u,
			InfoHash:   infoHash,
			SaveDirID:  saveDirID,
		}
		result := domain.OfflineDownloadUrlResult{Url: u, InfoHash: infoHash}
		if infoHash != "" {
			accepted++
			result.Accepted = true
			record.Status = domain.OfflineStatusPending
		} else {
			result.Message = "115未接受该链接（链接无效或任务已存在）"
			record.Status = domain.OfflineStatusFailed
			record.ErrorMessage = result.Message
		}
		*results = append(*results, result)
		*records = append(*records, record)
	}
	return accepted
}

// submitUrlsOneByOne 逐链接提交离线下载，隔离单个链接的失败（重复/无效），返回受理数量。
// 对“任务已存在”的链接会尝试在115离线列表中定位现有任务并关联，使其可被继续跟踪。
func (s *OfflineDownloadService) submitUrlsOneByOne(urls []string, saveDirID string, cloud115ID int, cookie, taskId string, results *[]domain.OfflineDownloadUrlResult, records *[]domain.OfflineDownloadTask) int {
	accepted := 0
	var existingTasks []*driver.OfflineTask
	quotaExhausted := false

	for _, u := range urls {
		record := domain.OfflineDownloadTask{
			TaskId:     taskId,
			Cloud115ID: cloud115ID,
			Url:        u,
			SaveDirID:  saveDirID,
		}
		result := domain.OfflineDownloadUrlResult{Url: u}

		if quotaExhausted {
			result.Message = "115离线下载配额已用完"
			record.Status = domain.OfflineStatusFailed
			record.ErrorMessage = result.Message
			*results = append(*results, result)
			*records = append(*records, record)
			continue
		}

		hashes, addErr := s.client.AddOfflineTasks([]string{u}, saveDirID, cloud115ID, cookie)
		infoHash := ""
		if addErr == nil && len(hashes) > 0 {
			infoHash = strings.TrimSpace(hashes[0])
		}

		switch {
		case addErr == nil && infoHash != "":
			accepted++
			result.Accepted = true
			result.InfoHash = infoHash
			record.InfoHash = infoHash
			record.Status = domain.OfflineStatusPending

		case isOfflineDuplicateErr(addErr), addErr == nil:
			// 链接已存在（或115未返回hash）：尝试关联现有离线任务以便继续跟踪进度
			if existingTasks == nil {
				tasks, _, listErr := s.listAllOfflineTasks(cloud115ID, cookie)
				if listErr != nil {
					logger.Warnf("OfflineDownload | taskId=%s | action=submit | listExistingErr=%v", taskId, listErr)
				}
				existingTasks = tasks
				if existingTasks == nil {
					existingTasks = []*driver.OfflineTask{}
				}
			}
			if matched := findMatchedOfflineTask(existingTasks, u); matched != nil {
				accepted++
				result.Accepted = true
				result.InfoHash = matched.InfoHash
				result.Message = "链接已存在离线任务，已关联现有任务"
				record.InfoHash = matched.InfoHash
				record.Name = matched.Name
				record.Size = matched.Size
				record.Percent = clampPercent(matched.Percent)
				record.Status, record.ErrorMessage = mapOfflineTaskStatus(matched)
			} else {
				result.Message = "链接已存在离线任务，但未能定位对应任务，请在115客户端查看"
				record.Status = domain.OfflineStatusFailed
				record.ErrorMessage = result.Message
			}

		case isOfflineQuotaErr(addErr):
			quotaExhausted = true
			result.Message = "115离线下载配额已用完"
			record.Status = domain.OfflineStatusFailed
			record.ErrorMessage = result.Message

		case isOfflineInvalidLinkErr(addErr):
			result.Message = "115判定链接无效"
			record.Status = domain.OfflineStatusFailed
			record.ErrorMessage = result.Message

		default:
			msg := "提交离线下载失败"
			if norm := normalizeOfflineErr(addErr); norm != nil {
				msg = norm.Error()
			}
			result.Message = msg
			record.Status = domain.OfflineStatusFailed
			record.ErrorMessage = msg
		}

		*results = append(*results, result)
		*records = append(*records, record)
	}
	return accepted
}
