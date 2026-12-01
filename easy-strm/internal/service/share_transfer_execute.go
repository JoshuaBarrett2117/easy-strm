package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"

	"github.com/google/uuid"
)

// SubmitTransfer 提交异步转存任务
// 校验目标账号和目录后，创建Redis任务、批量写入PG日志，启动goroutine执行。
// 当 req.AutoOrganize/req.AutoScrape 为真时，仅在任务元数据追加若干字段，
// 不改变默认转存行为；终态后的整理/刮削由 executeTransfer 钩子按开关触发（向后兼容）。
//
// 参数:
//   - ctx: 上下文
//   - req: 转存请求（含 auto_organize/auto_scrape/organize_source_id/organize_target_path）
//
// 返回:
//   - *domain.TransferResponse: 任务提交结果
//   - error: 提交失败时返回错误
func (s *ShareTransferService) SubmitTransfer(ctx context.Context, req domain.TransferRequest) (*domain.TransferResponse, error) {
	// 1. 校验目标账号存在且Cookie有效
	targetAccount, err := s.cloud115DAO.GetByID(req.TargetCloud115Id)
	if err != nil || targetAccount == nil {
		return nil, fmt.Errorf("目标115账号不存在")
	}
	if targetAccount.Cookie == "" {
		return nil, fmt.Errorf("目标115账号未登录或Cookie已失效")
	}

	// 只在本次执行中解析默认值，任务元数据仍保留未设置状态供恢复时重新读取。
	directory, err := ResolveShareTransferDirectory(s.settings, req.TargetDirectory, targetAccount.TransferDirectory)
	if err != nil {
		return nil, err
	}
	// 2. 确保目标目录存在
	if directory != "" {
		_, err := s.client.MkdirAll115(directory, req.TargetCloud115Id, targetAccount.Cookie)
		if err != nil {
			logger.Warnf("ShareTransfer | shareCode=%s*** | action=submit | mkdirErr=%v",
				truncateShareCode(req.ShareCode), err)
			return nil, fmt.Errorf("创建目标目录失败: %v", err)
		}
	}

	// 3. 生成任务ID
	taskId := "share-transfer-" + uuid.New().String()
	logger.Infof("ShareTransfer | shareCode=%s*** | action=submit | taskId=%s | files=%d",
		truncateShareCode(req.ShareCode), taskId, len(req.Files))

	// 4. 获取分享缓存数据（用于获取分享目录名）
	var shareFolderName string
	cacheKey := shareCacheKeyPrefix + req.ShareCode
	if s.redisClient != nil {
		data, err := s.redisClient.Get(ctx, cacheKey).Result()
		if err == nil {
			var cached domain.ParseShareResponse
			if json.Unmarshal([]byte(data), &cached) == nil {
				shareFolderName = cached.FolderName
			}
		}
	}

	// 5. 创建Redis任务
	err = s.taskDAO.Create(taskId, "share_transfer", fmt.Sprintf("分享转存 - %s", shareFolderName))
	if err != nil {
		return nil, fmt.Errorf("创建任务失败: %v", err)
	}

	// 写入任务元数据
	metadata := map[string]interface{}{
		"share_code":        req.ShareCode,
		"share_folder_name": shareFolderName,
		"target_directory":  req.TargetDirectory,
		"target_account_id": req.TargetCloud115Id,
		"conflict_strategy": req.ConflictStrategy,
		"failed_items":      []interface{}{},
		"skipped_files":     0,
		"current_file":      "",
		// —— 转存后自动整理/刮削开关与溯源字段（向后兼容：仅多写字段，不改既有行为）——
		"auto_organize":        req.AutoOrganize,
		"auto_scrape":          req.AutoScrape,
		"organize_source_id":   req.OrganizeSourceID,
		"organize_target_path": resolveOrganizeTargetPath(req),
		"organize_task_id":     "", // 终态后回填
		"scrape_task_id":       "", // 整理成功后回填
		"parent_task_id":       "", // organize/scrape 任务反向指向转存任务
	}
	// 原任务未保存密码，导致重试丢失分享访问凭据；沿用内部任务元数据保存原值，公开响应另行过滤。
	metadata[shareTransferPasswordMetadataKey] = req.Password
	if err := s.taskDAO.UpdateMetadata(taskId, metadata); err != nil {
		if stateErr := s.taskDAO.SetError(taskId, "保存转存重试参数失败"); stateErr != nil {
			logger.Warnf("ShareTransfer | taskId=%s | action=submit | setTaskError=%v", taskId, stateErr)
		}
		return nil, fmt.Errorf("保存转存重试参数失败: %w", err)
	}

	// 6. 批量写入PG日志（status=pending）
	logs := make([]domain.ShareTransferLog, 0, len(req.Files))
	var estimatedSize int64
	for _, f := range req.Files {
		logs = append(logs, domain.ShareTransferLog{
			TaskId:          taskId,
			ShareCode:       req.ShareCode,
			ShareFolderName: shareFolderName,
			FileName:        f.Name,
			FilePickCode:    f.Fid,
			FileSize:        f.Size,
			FileSha1:        "", // ShareTransferFileItem 没有 SHA1 来源，不能凭空填充或挪用 PickCode。
			// 原先遗漏目标账号与目录，日志恒为 0/空串；直接保留本次请求的真实目标。
			Cloud115Id:      req.TargetCloud115Id,
			TargetDirectory: req.TargetDirectory,
			Status:          logStatusPending,
		})
		estimatedSize += f.Size
	}
	if err := s.logDAO.BatchInsert(ctx, logs); err != nil {
		logger.Errorf("ShareTransfer | taskId=%s | action=submit | logInsertErr=%v", taskId, err)
		// 日志写入失败不阻止任务提交
	}

	// 7. 更新任务文件数
	s.taskDAO.UpdateProgress(taskId, len(req.Files), 0, 0, 0)
	s.taskDAO.UpdateStatus(taskId, transferStatusQueued)

	// 8. 启动goroutine执行转存
	go s.executeTransfer(logger.WithTaskID(context.WithoutCancel(ctx), taskId), taskId, req, targetAccount)

	return &domain.TransferResponse{
		TaskId:        taskId,
		TotalFiles:    len(req.Files),
		EstimatedSize: estimatedSize,
	}, nil
}

// ==================== 异步转存执行 ====================

// executeTransfer 在goroutine中执行转存任务
// 遍历文件列表，逐个调用RapidTransferFile执行秒传
// 支持取消检测、自动重试和进度上报
//
// 参数:
//   - ctx: 上下文
//   - taskId: 任务ID
//   - req: 转存请求
//   - targetAccount: 目标115账号信息
func (s *ShareTransferService) executeTransfer(ctx context.Context, taskId string, req domain.TransferRequest, targetAccount *domain.Cloud115) {
	defer func() {
		if r := recover(); r != nil {
			logger.Errorf("ShareTransfer | taskId=%s | action=execute | panic=%v", taskId, r)
			s.taskDAO.SetError(taskId, fmt.Sprintf("转存任务异常中断: %v", r))
		}
	}()

	startTime := time.Now()
	logger.Infof("ShareTransfer | taskId=%s | action=execute | start | files=%d", taskId, len(req.Files))

	// 更新状态为 transferring
	s.taskDAO.UpdateStatus(taskId, transferStatusTransferring)

	directory, directoryErr := ResolveShareTransferDirectory(s.settings, req.TargetDirectory, targetAccount.TransferDirectory)
	if directoryErr != nil {
		s.taskDAO.SetError(taskId, directoryErr.Error())
		return
	}
	if strings.TrimSpace(req.TargetDirectory) == "" {
		if _, err := s.client.MkdirAll115(directory, req.TargetCloud115Id, targetAccount.Cookie); err != nil {
			s.taskDAO.SetError(taskId, fmt.Sprintf("创建默认转存目录失败: %v", err))
			return
		}
	}
	req.TargetDirectory = directory

	// 获取目标目录CID
	targetDirCID := "0"
	if req.TargetDirectory != "" {
		cid, err := s.client.GetCIDByPath(req.TargetDirectory, req.TargetCloud115Id, targetAccount.Cookie)
		if err != nil {
			errMsg := fmt.Sprintf("解析目标目录失败，已停止转存以避免文件错放: %v", err)
			logger.Errorf("ShareTransfer | taskId=%s | action=execute | getCIDErr=%v | transfer=aborted", taskId, err)
			s.taskDAO.SetError(taskId, errMsg)
			return
		}
		if cid == "" || (cid == "0" && strings.Trim(req.TargetDirectory, "/\\ ") != "") {
			errMsg := fmt.Sprintf("目标目录不存在或CID无效，已停止转存: %s", req.TargetDirectory)
			logger.Errorf("ShareTransfer | taskId=%s | action=execute | targetDirectory=%s | cid=%s | transfer=aborted",
				taskId, req.TargetDirectory, cid)
			s.taskDAO.SetError(taskId, errMsg)
			return
		}
		targetDirCID = cid
	}

	// 注意：share/receive 接口由 115 后台处理转存，仅需目标账号登录态（targetAccount.Cookie），
	// 无需源分享账号 Cookie，因此不再获取 sourceCookie。

	var (
		processedFiles int
		successFiles   int
		failedFiles    int
		skippedFiles   int
		failedItems    []domain.FailedItem
		successFids    []string // 成功转存的文件 fid 集合，供后续整理/刮削编排使用
	)

	totalFiles := len(req.Files)

	// 更新metadata中的failed_items
	updateFailedItems := func() {
		itemsJSON, _ := json.Marshal(failedItems)
		var items []interface{}
		json.Unmarshal(itemsJSON, &items)

		task, _ := s.taskDAO.Get(taskId)
		if task != nil {
			metadata, _ := task["metadata"].(map[string]interface{})
			if metadata == nil {
				metadata = map[string]interface{}{}
			}
			metadata["failed_items"] = items
			metadata["skipped_files"] = skippedFiles
			s.taskDAO.UpdateMetadata(taskId, metadata)
		}
	}

	for _, file := range req.Files {
		// 检查取消标记
		if s.taskDAO.IsCancelled(taskId) {
			logger.Infof("ShareTransfer | taskId=%s | action=execute | cancelled | processed=%d/%d",
				taskId, processedFiles, totalFiles)
			s.taskDAO.UpdateStatus(taskId, transferStatusCancelled)
			return
		}

		// 更新当前处理文件名
		task, _ := s.taskDAO.Get(taskId)
		if task != nil {
			metadata, _ := task["metadata"].(map[string]interface{})
			if metadata == nil {
				metadata = map[string]interface{}{}
			}
			metadata["current_file"] = file.Name
			s.taskDAO.UpdateMetadata(taskId, metadata)
		}

		// 速率控制
		if s.transferLimiter != nil {
			s.transferLimiter.Wait(req.TargetCloud115Id)
		}

		// 执行转存：调用 115 官方 share/receive 接口（基于分享文件 fid）
		fileStart := time.Now()
		err := s.client.ReceiveShare(
			req.ShareCode, req.Password, file.Fid,
			targetDirCID, req.TargetCloud115Id, targetAccount.Cookie,
		)

		// 自动重试1次（1s间隔），应对限频等临时错误
		if err != nil {
			logger.Warnf("ShareTransfer | taskId=%s | file=%s | action=execute | retry | err=%v",
				taskId, file.Name, err)
			time.Sleep(1 * time.Second)
			err = s.client.ReceiveShare(
				req.ShareCode, req.Password, file.Fid,
				targetDirCID, req.TargetCloud115Id, targetAccount.Cookie,
			)
		}

		processedFiles++

		if err != nil {
			// 转存失败
			failedFiles++
			errMsg := err.Error()

			failedItems = append(failedItems, domain.FailedItem{
				Name:      file.Name,
				Error:     errMsg,
				Retryable: true, // share/receive 失败多为限频/网络，默认可重试
			})

			// 更新PG日志（以 fid 作为匹配键）
			s.logDAO.UpdateStatus(ctx, taskId, file.Fid, logStatusFailed, errMsg)

			logger.Errorf("ShareTransfer | taskId=%s | file=%s | action=execute | result=FAILED | err=%v | duration=%s",
				taskId, file.Name, err, time.Since(fileStart).String())
		} else {
			// 转存成功
			successFiles++
			successFids = append(successFids, file.Fid)
			s.taskDAO.AddProcessedFileID(taskId, file.Fid)

			// 更新PG日志（以 fid 作为匹配键）
			s.logDAO.UpdateStatus(ctx, taskId, file.Fid, logStatusSuccess, "")

			logger.Debugf("ShareTransfer | taskId=%s | file=%s | action=execute | result=OK | duration=%s",
				taskId, file.Name, time.Since(fileStart).String())
		}

		// 更新Redis进度
		s.taskDAO.UpdateProgress(taskId, totalFiles, processedFiles, successFiles, failedFiles)
		updateFailedItems()
	}

	// 设置终态
	finalStatus := transferStatusCompleted
	if failedFiles > 0 && successFiles > 0 {
		finalStatus = transferStatusPartialFail
	} else if failedFiles == totalFiles {
		finalStatus = transferStatusFailed
	}

	s.taskDAO.UpdateStatus(taskId, finalStatus)
	s.taskDAO.UpdateProgress(taskId, totalFiles, processedFiles, successFiles, failedFiles)

	// 终态后触发转存后自动整理/刮削（向后兼容：仅当 auto_organize 为真且非 failed/cancelled 时）
	// failed：不触发；partial_failed：仍触发（只整理实际落盘文件）；cancelled：不触发。
	if (finalStatus == transferStatusCompleted || finalStatus == transferStatusPartialFail) && req.AutoOrganize {
		go s.runPostTransferOrganize(context.WithoutCancel(ctx), taskId, req, targetAccount, targetDirCID, successFids)
	}

	logger.Infof("ShareTransfer | taskId=%s | action=execute | done | status=%s | success=%d | failed=%d | duration=%s",
		taskId, finalStatus, successFiles, failedFiles, time.Since(startTime).String())
}

// ==================== 任务进度查询 ====================
