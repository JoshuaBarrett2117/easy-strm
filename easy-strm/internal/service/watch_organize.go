package service

import (
	"fmt"
	"path/filepath"
	"strings"

	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
)

func buildLocalWatchOrganizeTarget(source *domain.MediaSource, filePath string) (string, string, error) {
	if source == nil {
		return "", "", fmt.Errorf("媒体源不能为空")
	}

	basePath := filepath.Clean(source.Path)
	absFilePath := filepath.Clean(filePath)
	watchPath := filepath.Clean(resolveWatchPath(source))

	relativeFileID, err := filepath.Rel(basePath, absFilePath)
	if err != nil {
		return "", "", fmt.Errorf("计算文件相对路径失败: %w", err)
	}
	if relativeFileID == "." || strings.HasPrefix(relativeFileID, "..") {
		return "", "", fmt.Errorf("文件不在媒体源目录内: %s", filePath)
	}

	relativeSourcePath, err := filepath.Rel(basePath, watchPath)
	if err != nil {
		return "", "", fmt.Errorf("计算监控目录相对路径失败: %w", err)
	}
	if relativeSourcePath == "." {
		relativeSourcePath = ""
	}
	if strings.HasPrefix(relativeSourcePath, "..") {
		return "", "", fmt.Errorf("监控目录不在媒体源目录内: %s", watchPath)
	}

	return relativeSourcePath, relativeFileID, nil
}

func (ws *WatchService) triggerAutoOrganize(source *domain.MediaSource, sourcePath string, fileIDs []string) {
	if len(fileIDs) == 0 {
		return
	}
	targetPath := source.OrganizeTargetPath
	if targetPath == "" {
		logger.Warnf("[WatchService] auto organize skipped because target path is empty: source_id=%d", source.ID)
		return
	}

	go func() {
		taskID := ws.createAutoOrganizeTask(source, sourcePath, fileIDs)
		if taskID != "" {
			ws.updateTaskStatus(taskID, "running")
		}

		defer func() {
			if r := recover(); r != nil {
				reason := fmt.Sprintf("自动整理异常: %v", r)
				if taskID != "" {
					ws.updateTaskResultMetadata(taskID, source, sourcePath, fileIDs, len(fileIDs), 0, len(fileIDs), "panic", reason, buildWatchFailureItemsFromIDs(fileIDs, reason, "panic"))
					ws.setTaskError(taskID, reason)
				}
				logger.Errorf("[WatchService] auto organize panic: source_id=%d, error=%v", source.ID, r)
			}
		}()

		mediaType, conflictPolicy, operationMode := resolveWatchOrganizeDefaults(source)
		results, err := ws.organizeService.OrganizeDirectory(
			source.ID,
			sourcePath,
			targetPath,
			mediaType,
			"",
			conflictPolicy,
			operationMode,
			fileIDs,
			true,
			nil,
			nil,
		)
		if err != nil {
			if taskID != "" {
				category, reason := summarizeAutoOrganizeFailure(err)
				ws.updateTaskResultMetadata(taskID, source, sourcePath, fileIDs, len(fileIDs), 0, len(fileIDs), category, reason, buildWatchFailureItemsFromIDs(fileIDs, reason, category))
				ws.setTaskError(taskID, reason)
			}
			return
		}

		successCount := 0
		failedCount := 0
		for _, result := range results {
			if result.Success {
				successCount++
			} else {
				failedCount++
			}
		}

		if taskID != "" {
			category, reason := summarizeAutoOrganizeResults(results)
			ws.updateTaskResultMetadata(taskID, source, sourcePath, fileIDs, len(results), successCount, failedCount, category, reason, buildWatchFailureItems(results))
			ws.updateTaskProgress(taskID, len(results), len(results), successCount, failedCount)
			if failedCount > 0 && successCount == 0 {
				ws.setTaskError(taskID, reason)
				return
			}
			ws.updateTaskStatus(taskID, "completed")
		}
	}()
}

func (ws *WatchService) RetryAutoOrganizeTask(taskID string) error {
	if ws.taskManager == nil {
		return fmt.Errorf("task manager is not initialized")
	}

	task, err := ws.taskManager.Get(taskID)
	if err != nil {
		return fmt.Errorf("获取任务失败: %v", err)
	}
	if task == nil {
		return fmt.Errorf("任务不存在")
	}

	taskType, _ := task["task_type"].(string)
	if taskType != watchAutoOrganizeTaskType {
		return fmt.Errorf("当前仅支持重试自动整理任务")
	}

	metadata, _ := task["metadata"].(map[string]interface{})
	if metadata == nil {
		return fmt.Errorf("任务缺少重试元数据")
	}

	sourceID := parseRetrySourceID(metadata["source_id"])
	if sourceID <= 0 {
		return fmt.Errorf("任务缺少来源媒体源信息")
	}

	fileIDs := parseIdentifyFailureFileIDs(metadata["failed_items"])
	if len(fileIDs) == 0 {
		return fmt.Errorf("任务中没有可执行AI辅助重试的识别失败项")
	}

	source, err := ws.mediaSourceService.GetByID(sourceID)
	if err != nil {
		return fmt.Errorf("获取媒体源失败: %v", err)
	}
	if source == nil {
		return fmt.Errorf("媒体源不存在")
	}
	sourcePath := resolveRetrySourcePath(metadata, source, fileIDs)
	if source.OrganizeTargetPath == "" {
		return fmt.Errorf("媒体源未配置整理目标路径")
	}

	if err := ws.taskManager.Resume(taskID); err != nil {
		return fmt.Errorf("重置任务状态失败: %v", err)
	}

	ws.updateTaskMetadata(taskID, source, sourcePath, fileIDs)
	go func() {
		ws.updateTaskStatus(taskID, "running")
		ws.updateTaskProgress(taskID, len(fileIDs), 0, 0, 0)

		defer func() {
			if r := recover(); r != nil {
				reason := fmt.Sprintf("自动整理重试异常: %v", r)
				ws.updateTaskResultMetadata(taskID, source, sourcePath, fileIDs, len(fileIDs), 0, len(fileIDs), "panic", reason, buildWatchFailureItemsFromIDs(fileIDs, reason, "panic"))
				ws.setTaskError(taskID, reason)
			}
		}()

		mediaType, conflictPolicy, operationMode := resolveWatchOrganizeDefaults(source)
		results, runErr := ws.organizeService.OrganizeDirectory(
			source.ID,
			sourcePath,
			source.OrganizeTargetPath,
			mediaType,
			"",
			conflictPolicy,
			operationMode,
			fileIDs,
			true,
			nil,
			nil,
		)
		if runErr != nil {
			category, reason := summarizeAutoOrganizeFailure(runErr)
			ws.updateTaskResultMetadata(taskID, source, sourcePath, fileIDs, len(fileIDs), 0, len(fileIDs), category, reason, buildWatchFailureItemsFromIDs(fileIDs, reason, category))
			ws.setTaskError(taskID, reason)
			return
		}

		successCount := 0
		failedCount := 0
		for _, result := range results {
			if result.Success {
				successCount++
			} else {
				failedCount++
			}
		}

		category, reason := summarizeAutoOrganizeResults(results)
		ws.updateTaskResultMetadata(taskID, source, sourcePath, fileIDs, len(results), successCount, failedCount, category, reason, buildWatchFailureItems(results))
		ws.updateTaskProgress(taskID, len(results), len(results), successCount, failedCount)
		if failedCount > 0 && successCount == 0 {
			ws.setTaskError(taskID, reason)
			return
		}
		ws.updateTaskStatus(taskID, "completed")
	}()

	return nil
}

func resolveRetrySourcePath(metadata map[string]interface{}, source *domain.MediaSource, fileIDs []string) string {
	if metadata != nil {
		if raw, exists := metadata["watch_path"]; exists {
			if value, ok := raw.(string); ok {
				return value
			}
		}
		if raw, exists := metadata["source_path"]; exists {
			if value, ok := raw.(string); ok {
				return value
			}
		}
	}

	if source != nil && source.SourceType == domain.SourceTypeLocal && len(fileIDs) > 0 {
		dir := filepath.Dir(fileIDs[0])
		if dir == "." {
			return ""
		}
		return dir
	}

	return resolveWatchPath(source)
}
