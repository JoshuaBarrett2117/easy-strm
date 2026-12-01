package service

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"easy-strm/internal/dao"
	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"

	driver "github.com/SheltonZhu/115driver/pkg/driver"
)

// GetProgress 查询转存任务进度
// 从Redis读取任务状态并组装完整的进度响应
//
// 参数:
//   - ctx: 上下文
//   - taskId: 任务ID
//
// 返回:
//   - *domain.TransferProgressResponse: 进度信息
//   - error: 查询失败时返回错误
func (s *ShareTransferService) GetProgress(ctx context.Context, taskId string) (*domain.TransferProgressResponse, error) {
	task, err := s.taskDAO.Get(taskId)
	if err != nil {
		return nil, fmt.Errorf("获取任务状态失败: %v", err)
	}
	if task == nil {
		return nil, fmt.Errorf("任务不存在: %s", taskId)
	}

	// 提取字段
	status, _ := task["status"].(string)
	progress, _ := task["progress"].(float64)
	totalFiles, _ := task["total_files"].(float64)
	processedFiles, _ := task["processed_files"].(float64)
	successFiles, _ := task["success_files"].(float64)
	failedFiles, _ := task["failed_files"].(float64)
	createTime, _ := task["create_time"].(string)
	updateTime, _ := task["update_time"].(string)

	// 提取metadata
	var currentFile string
	var estimatedRemaining string
	var failedItems []domain.FailedItem
	var skipped int

	if metadata, ok := task["metadata"].(map[string]interface{}); ok && metadata != nil {
		if cf, ok := metadata["current_file"].(string); ok {
			currentFile = cf
		}
		if sk, ok := metadata["skipped_files"].(float64); ok {
			skipped = int(sk)
		}
		if fiRaw, ok := metadata["failed_items"]; ok {
			fiJSON, _ := json.Marshal(fiRaw)
			json.Unmarshal(fiJSON, &failedItems)
		}
	}

	// 计算预计剩余时间
	if processedFiles > 0 && totalFiles > 0 && status == transferStatusTransferring {
		remainingFiles := int(totalFiles) - int(processedFiles)
		if remainingFiles > 0 {
			estimatedRemaining = fmt.Sprintf("约%d个文件", remainingFiles)
		}
	}

	return &domain.TransferProgressResponse{
		TaskId:             taskId,
		Status:             status,
		Progress:           int(progress),
		TotalFiles:         int(totalFiles),
		ProcessedFiles:     int(processedFiles),
		SuccessFiles:       int(successFiles),
		FailedFiles:        int(failedFiles),
		SkippedFiles:       skipped,
		FailedItems:        failedItems,
		CurrentFile:        currentFile,
		EstimatedRemaining: estimatedRemaining,
		CreateTime:         createTime,
		UpdateTime:         updateTime,
	}, nil
}

// ==================== 取消转存 ====================

// CancelTransfer 取消正在执行的转存任务
// 设置取消标记，正在运行的goroutine会在下次迭代检测并停止
//
// 参数:
//   - ctx: 上下文
//   - taskId: 任务ID
//
// 返回:
//   - *domain.CancelResponse: 取消结果
//   - error: 取消失败时返回错误
func (s *ShareTransferService) CancelTransfer(ctx context.Context, taskId string) (*domain.CancelResponse, error) {
	task, err := s.taskDAO.Get(taskId)
	if err != nil {
		return nil, fmt.Errorf("获取任务状态失败: %v", err)
	}
	if task == nil {
		return nil, fmt.Errorf("任务不存在: %s", taskId)
	}

	status, _ := task["status"].(string)
	if status != transferStatusQueued && status != transferStatusTransferring {
		return nil, fmt.Errorf("任务状态不允许取消: %s", status)
	}

	// 设置取消标记
	s.taskDAO.SetCancelFlag(taskId)

	// 更新状态
	s.taskDAO.UpdateStatus(taskId, transferStatusCancelled)

	processedFiles, _ := task["processed_files"].(float64)
	totalFiles, _ := task["total_files"].(float64)

	logger.Infof("ShareTransfer | taskId=%s | action=cancel | completed=%d/%d", taskId, int(processedFiles), int(totalFiles))

	return &domain.CancelResponse{
		TaskId:         taskId,
		Status:         transferStatusCancelled,
		CompletedFiles: int(processedFiles),
		CancelledFiles: int(totalFiles) - int(processedFiles),
		Message:        "转存任务已取消",
	}, nil
}

// ==================== 重试失败文件 ====================

// RetryTransfer 重试失败的转存文件
// 读取任务metadata中的failed_items，重新提交转存
//
// 参数:
//   - ctx: 上下文
//   - taskId: 原任务ID
//
// 返回:
//   - *domain.RetryResponse: 重试结果
//   - error: 重试失败时返回错误
func (s *ShareTransferService) RetryTransfer(ctx context.Context, taskId string) (*domain.RetryResponse, error) {
	task, err := s.taskDAO.Get(taskId)
	if err != nil {
		return nil, fmt.Errorf("获取任务状态失败: %v", err)
	}
	if task == nil {
		return nil, fmt.Errorf("任务不存在: %s", taskId)
	}

	metadata, _ := task["metadata"].(map[string]interface{})
	if metadata == nil {
		return nil, fmt.Errorf("任务元数据不存在")
	}

	// 提取失败文件
	failedItemsRaw, ok := metadata["failed_items"]
	if !ok {
		return nil, fmt.Errorf("没有可重试的失败文件")
	}

	var failedItems []domain.FailedItem
	fiJSON, _ := json.Marshal(failedItemsRaw)
	if err := json.Unmarshal(fiJSON, &failedItems); err != nil {
		return nil, fmt.Errorf("解析失败文件列表失败: %v", err)
	}

	if len(failedItems) == 0 {
		return &domain.RetryResponse{
			TaskId:       taskId,
			RetriedFiles: 0,
			Message:      "没有可重试的失败文件",
		}, nil
	}

	// 获取原任务参数
	shareCode, _ := metadata["share_code"].(string)
	targetDir, _ := metadata["target_directory"].(string)
	targetAccountID, _ := metadata["target_account_id"].(float64)
	conflictStrategy, _ := metadata["conflict_strategy"].(string)
	// 恢复原请求密码；历史任务未保存此字段，只能保持空值，无法自动恢复遗失密码。
	password, _ := metadata[shareTransferPasswordMetadataKey].(string)
	if password == "" && metadata[dao.TaskCredentialsRedactedKey] == true {
		// 任务已从 Redis 过期，历史记录按约定不保存提取码
		return nil, fmt.Errorf("原任务的提取码已不再保存（超过 24 小时），请重新提交分享转存")
	}

	// 获取原任务的PG日志以匹配文件信息
	logs, err := s.logDAO.GetByTaskId(ctx, taskId)
	if err != nil {
		logger.Warnf("ShareTransfer | taskId=%s | action=retry | getLogsErr=%v", taskId, err)
	}

	// 构建重试文件列表
	var retryFiles []domain.ShareTransferFileItem
	for _, item := range failedItems {
		if !item.Retryable {
			continue
		}
		// 历史列 file_pick_code 实际由提交时写入 Fid；原先回填 PickCode 会使 executeTransfer 收到空 Fid。
		// 重试和 UpdateStatus 均继续使用同一 Fid，不伪造真实 PickCode。
		var fid string
		var fileSize int64
		for _, log := range logs {
			if log.FileName == item.Name {
				fid = log.FilePickCode
				fileSize = log.FileSize
				break
			}
		}
		if fid != "" {
			retryFiles = append(retryFiles, domain.ShareTransferFileItem{
				Fid:  fid,
				Name: item.Name,
				Size: fileSize,
			})
		}
	}

	if len(retryFiles) == 0 {
		return &domain.RetryResponse{
			TaskId:       taskId,
			RetriedFiles: 0,
			Message:      "所有失败文件均不可重试",
		}, nil
	}

	// 清除取消标记
	s.taskDAO.ClearCancelFlag(taskId)

	// 重新提交转存
	retryReq := domain.TransferRequest{
		ShareCode:        shareCode,
		Password:         password,
		TargetCloud115Id: int(targetAccountID),
		TargetDirectory:  targetDir,
		Files:            retryFiles,
		ConflictStrategy: conflictStrategy,
	}

	// 获取目标账号
	targetAccount, err := s.cloud115DAO.GetByID(retryReq.TargetCloud115Id)
	if err != nil || targetAccount == nil {
		return nil, fmt.Errorf("目标115账号不存在")
	}

	// 更新任务状态并重新执行
	s.taskDAO.UpdateStatus(taskId, transferStatusTransferring)
	go s.executeTransfer(logger.WithTaskID(context.WithoutCancel(ctx), taskId), taskId, retryReq, targetAccount)

	logger.Infof("ShareTransfer | taskId=%s | action=retry | retriedFiles=%d", taskId, len(retryFiles))

	return &domain.RetryResponse{
		TaskId:       taskId,
		RetriedFiles: len(retryFiles),
		Message:      fmt.Sprintf("已重新提交%d个失败文件进行转存", len(retryFiles)),
	}, nil
}

// ==================== 内部类型与辅助函数 ====================

// convertToShareFileInfo 将115driver的ShareFile（share/snap接口文件项）转换为领域模型
// 字段映射（115真实API）：n→Name, s→Size, ico→扩展名, fid→文件ID, sha→Sha1, cid→父目录ID, fc→文件标志
// 注意：share/snap接口的 fid 可能返回为整数（Go string 无法直接反序列化），
// 因此需要通过 json.RawMessage 二次提取，确保 Fid 始终为字符串。
func convertToShareFileInfo(f driver.ShareFile) domain.ShareFileInfo {
	// share/snap 的 cid 表示父目录 ID，不能据此判断当前项类型；fc=1 表示文件，fc=0 表示目录。
	cid := string(f.CategoryID)
	isDir := f.IsFile == 0

	// 类型判断：根据文件名后缀识别媒体类型，无法识别时归为other
	fileType := "other"
	if isDir {
		fileType = "folder"
	} else {
		switch strings.ToLower(filepath.Ext(f.FileName)) {
		case ".mkv", ".mp4", ".avi", ".mov", ".wmv", ".flv", ".webm", ".m4v", ".ts", ".m2ts", ".rmvb", ".iso":
			fileType = "video"
		case ".mp3", ".flac":
			fileType = "audio"
		case ".jpg", ".png":
			fileType = "image"
		}
	}

	// 提取 fid：优先使用已解析的 FileID（字符串）；
	// 若为空则通过 json.Marshal 回退到原始 JSON 提取（兼容 115 API 返回整数的场景）
	fidStr := f.FileID
	if fidStr == "" {
		raw, err := json.Marshal(f)
		if err == nil {
			var tmp struct {
				FID interface{} `json:"fid"`
			}
			if json.Unmarshal(raw, &tmp) == nil && tmp.FID != nil {
				fidStr = fmt.Sprintf("%v", tmp.FID)
			}
		}
	}
	// 目录项部分响应不带 fid，使用 cid（目录 ID）作为转存接口的 file_id。
	if isDir && fidStr == "" {
		fidStr = cid
	}
	dirID := ""
	if isDir {
		dirID = cid
	}

	return domain.ShareFileInfo{
		Name:     f.FileName,
		Size:     int64(f.Size),
		Type:     fileType,
		Path:     "",
		PickCode: "",
		Fid:      fidStr,
		DirID:    dirID,
		Sha1:     f.Sha1,
		IsDir:    isDir,
	}
}

// truncateShareCode 脱敏分享码（前4位+***）
func truncateShareCode(code string) string {
	if len(code) > 4 {
		return code[:4] + "***"
	}
	return code + "***"
}

// min 返回两个整数中的最小值
func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
