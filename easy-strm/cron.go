package main

import (
	"context"
	"easy-strm/internal/dao"
	"easy-strm/internal/domain"
	"easy-strm/internal/service"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// CronScheduler 复用业务层统一调度实例。
type CronScheduler = service.CronService

var scheduler *CronScheduler

func registerShareStrmCronHandlers(exporter *service.ShareStrmService) {
	service.RegisterShareStrmCronHandlers(scheduler, exporter)
}

// InitCronScheduler 注册现有业务与维护方法，路由依赖就绪后启动。
func InitCronScheduler() error {
	scheduler = service.NewCronService(dao.NewCronTaskDAO())
	scheduler.SetTaskService(sharedTaskService())
	cloud115Service := service.NewCloud115Service(dao.NewCloud115DAO())
	cleanup := service.NewDirectoryCleanupService(cleanup115Client{}, dao.NewCloud115DAO().GetByID)
	scheduler.Register(service.CronHandler{Key: "cleanup_directories", Name: "定时清空目录", DefaultCron: "0 0 3 * * *", Parameters: []service.CronParameter{}, Execute: cleanup.Execute})
	scheduler.Register(service.CronHandler{Key: "cooling_recovery", Name: "账号冷却恢复", Parameters: []service.CronParameter{}, Execute: func(ctx context.Context, t *domain.CronTask, id string) (string, error) {
		return "账号冷却检查完成", cloud115Service.CheckAndRecoverCoolingAccounts()
	}})
	params := []service.CronParameter{{Key: "cloud115_id", Label: "115账号ID"}, {Key: "strm_config_id", Label: "STRM配置ID"}}
	for _, kind := range []string{"full_generate", "incremental_sync"} {
		handlerParams := append([]service.CronParameter(nil), params...)
		if kind == "full_generate" {
			handlerParams = append(handlerParams, service.CronParameter{Key: "clear_before_generate", Label: "生成前清空目标目录全部内容", Type: "boolean"})
		}
		name := "STRM全量生成"
		if kind == "incremental_sync" {
			name = "STRM增量同步"
		}
		scheduler.Register(service.CronHandler{Key: kind, Name: name, Parameters: handlerParams, Execute: func(ctx context.Context, t *domain.CronTask, id string) (string, error) {
			cfg, e := GetStrmConfigByID(t.StrmConfigID)
			if e != nil {
				return "", e
			}
			if cfg == nil {
				return "", fmt.Errorf("STRM配置不存在")
			}
			cloud, e := GetCloud115ByID(t.Cloud115ID)
			if e != nil {
				return "", e
			}
			if cloud == nil {
				return "", fmt.Errorf("115账号不存在")
			}
			if t.Handler == "full_generate" {
				cfg.ClearBeforeGenerate, _ = t.Params["clear_before_generate"].(bool)
				r, e := RunFullStrmGenerate(cfg, cloud, id)
				if e != nil {
					return "", e
				}
				return fmt.Sprintf("生成%d个STRM文件", r.Total), nil
			}
			r, e := RunIncrementalSync(cfg, cloud, id)
			if e != nil {
				return "", e
			}
			return fmt.Sprintf("新增%d，删除%d，跳过%d", r.Added, r.Deleted, r.Skipped), nil
		}})
	}
	scheduler.Register(service.CronHandler{Key: "log_cleanup", Name: "日志清理", Parameters: []service.CronParameter{}, Execute: func(ctx context.Context, t *domain.CronTask, id string) (string, error) {
		if logger == nil {
			return "", fmt.Errorf("日志服务未初始化")
		}
		days := int(logger.keepDays.Load())
		cfg, e := GetSystemConfigByKey("log_save_day_limit")
		if e != nil {
			return "", e
		}
		if cfg != nil {
			var value int
			if _, e = fmt.Sscanf(cfg.ConfigVal, "%d", &value); e == nil && value > 0 {
				days = value
			}
		}
		return "日志清理完成", cleanOldLogs(logger.logDir, days)
	}})
	scheduler.Register(service.CronHandler{Key: "identify_cache_cleanup", Name: "识别缓存清理", Parameters: []service.CronParameter{{Key: "keep_days", Label: "保留天数", Default: 30}}, Execute: func(ctx context.Context, t *domain.CronTask, id string) (string, error) {
		n, e := dao.NewIdentifyCacheDAO().DeleteOlderThan(service.CronInt(t.Params, "keep_days"))
		return fmt.Sprintf("已清理%d条缓存", n), e
	}})
	scheduler.Register(service.CronHandler{
		Key:         "behavior_sync",
		Name:        "115操作事件增量同步",
		DefaultCron: "0 */10 * * * *",
		Parameters: []service.CronParameter{
			{Key: "max_events", Label: "单配置单次最多处理事件数", Default: 500},
		},
		Execute: func(ctx context.Context, t *domain.CronTask, id string) (string, error) {
			limit := service.CronInt(t.Params, "max_events")
			if limit <= 0 {
				limit = 500
			}
			schedules, err := dao.NewStrmConfigDAO().ListBehaviorSyncSchedules()
			if err != nil {
				return "", err
			}
			if len(schedules) == 0 {
				return "无启用的增量同步配置", nil
			}
			store := dao.NewBehaviorDAO(getDBInstance())
			remote := service.NewBehaviorHTTPClient(NewProxyAwareHTTPClient(30 * time.Second))
			emby := service.NewEmbyService(dao.NewSystemConfigDAO(), NewProxyAwareHTTPClient(15*time.Second))
			refresher := service.NewEmbyBehaviorRefresher(emby)
			syncService := service.NewBehaviorSyncService(store, remote, refresher, func() string { return GetConfig().ServerURL })
			parts := make([]string, 0, len(schedules))
			failed := make([]string, 0)
			ran := 0
			for _, schedule := range schedules {
				if err = ctx.Err(); err != nil {
					break
				}
				// 按配置各自周期节流：未到周期跳过，避免一个全局任务把每个配置都打满。
				if schedule.Interval > 0 && schedule.LastRunAt != nil && time.Since(*schedule.LastRunAt) < time.Duration(schedule.Interval)*time.Second {
					parts = append(parts, fmt.Sprintf("配置%d未到周期", schedule.ID))
					continue
				}
				stats, runErr := syncService.Run(ctx, schedule.ID, limit)
				if runErr != nil {
					failed = append(failed, fmt.Sprintf("配置%d: %v", schedule.ID, runErr))
					continue
				}
				ran++
				parts = append(parts, fmt.Sprintf("配置%d: 拉取%d 命中%d 生成%d 跳过%d", schedule.ID, stats.Fetched, stats.Matched, stats.Generated, stats.Skipped))
			}
			summary := fmt.Sprintf("处理%d个配置；%s", ran, strings.Join(parts, "；"))
			if len(failed) > 0 {
				// 失败原因必须进入执行摘要，否则 last_run_message 只剩空壳，无法定位。
				summary = fmt.Sprintf("%s；失败：%s", summary, strings.Join(failed, "；"))
				return summary, fmt.Errorf("%s", summary)
			}
			return summary, nil
		},
	})
	return nil
}

// LoadCronTasksFromDB 统一装载任务。
func LoadCronTasksFromDB() error { return scheduler.LoadTasksFromDB() }

// StopScheduler 停止调度。
func StopScheduler() {
	if scheduler != nil {
		scheduler.Stop()
	}
}

// ExecuteCronTask 将旧入口转发给统一执行器。
func ExecuteCronTask(task *CronTask) {
	if _, err := scheduler.Run(task.ID, "manual"); err != nil {
		Error("任务启动失败: %v", err)
	}
}

// IncrementalSyncResult 增量同步结果
type IncrementalSyncResult struct {
	Added   int
	Deleted int
	Skipped int
}

// FullGenerateResult 全量生成结果
type FullGenerateResult struct {
	Total int
}

// RunIncrementalSync 执行增量同步
func RunIncrementalSync(strmConfig *StrmConfig, cloud115 *Cloud115, taskID string) (*IncrementalSyncResult, error) {
	waitCtx, stopWaiting := context.WithTimeout(context.Background(), 30*time.Minute)
	defer stopWaiting()
	release, err := scheduler.WaitStrmExecution(waitCtx, strmConfig.ID, taskID)
	if err != nil {
		return nil, err
	}
	defer release()
	Info("Running incremental sync for config ID: %d", strmConfig.ID)
	output, err := service.WaitStrmOutput(waitCtx, db, strmConfig.LocalPath, fmt.Sprintf("cloud115:%d", strmConfig.ID), taskID, func() bool { return sharedTaskService().IsCancelled(taskID) })
	if err != nil {
		return nil, err
	}
	defer output.Store.Close()

	result := &IncrementalSyncResult{}

	client := NewClient(&Config{ServerURL: "http://localhost:8082"})

	cid, err := client.GetCIDByPath(strmConfig.NetDiskPath, cloud115.ID, cloud115.Cookie)
	if err != nil {
		return nil, fmt.Errorf("获取网盘目录CID失败: %v", err)
	}

	cidInt := 0
	fmt.Sscanf(cid, "%d", &cidInt)

	rootName := filepath.Base(strmConfig.NetDiskPath)
	if rootName == "" || rootName == "." || rootName == "/" {
		rootName = "根目录"
	}

	exportResp, err := client.ExportDirectoryTree115(fmt.Sprintf("%d", cidInt), fmt.Sprintf("U_1_%d", cidInt), cloud115.Cookie)
	if err != nil {
		return nil, fmt.Errorf("导出目录树失败: %v", err)
	}

	if !exportResp.State {
		return nil, fmt.Errorf("导出目录树失败: %s", exportResp.Message)
	}

	exportId := exportResp.Data.ExportID.String()
	Info("Directory tree export triggered, export_id: %s", exportId)

	var pickCode string
	maxRetries := 60
	for i := 0; i < maxRetries; i++ {
		if sharedTaskService().IsCancelled(taskID) {
			return nil, fmt.Errorf("任务已取消")
		}
		// 等待目录树导出时也检查取消标记
		if sharedTaskService().IsCancelled(taskID) {
			Info("[cron] 任务在等待目录树导出时被取消: %s", taskID)
			return nil, fmt.Errorf("任务已取消")
		}

		statusResp, err := client.GetExportDirectoryTreeStatus(exportId, cloud115.Cookie)
		if err != nil {
			time.Sleep(5 * time.Second)
			continue
		}

		data := statusResp.GetFirstData()
		if data == nil {
			time.Sleep(5 * time.Second)
			continue
		}

		if data.Status == 2 && data.PickCode != "" {
			pickCode = data.PickCode
			break
		} else if data.Status == 3 || data.Status == -1 {
			return nil, fmt.Errorf("目录树导出失败，状态: %d", data.Status)
		}

		time.Sleep(5 * time.Second)
	}

	if pickCode == "" {
		return nil, fmt.Errorf("等待目录树导出超时")
	}

	fileData, err := client.DownloadDirectoryTreeFile(pickCode, cloud115.ID, cloud115.Cookie)
	if err != nil {
		return nil, fmt.Errorf("下载目录树文件失败: %v", err)
	}

	entries, err := Parse115DirTreeFile(fileData)
	if err != nil {
		return nil, fmt.Errorf("解析目录树文件失败: %v", err)
	}

	dirTree := BuildTreeFromExport(entries, cid, rootName)

	extensions := strings.Split(strmConfig.Extension, ",")
	targetExts := make([]string, 0)
	for _, ext := range extensions {
		ext = strings.TrimSpace(ext)
		if ext != "" {
			targetExts = append(targetExts, strings.ToLower(strings.TrimPrefix(ext, ".")))
		}
	}

	collection := &VideoCollection{
		Videos: []VideoFile{},
	}
	extractVideoFiles(dirTree, "", strmConfig.NetDiskPath, cid, targetExts, collection, strmConfig.Cloud115Id, true)

	existingFiles, err := GetStrmFilesByConfigID(strmConfig.ID)
	if err != nil {
		return nil, fmt.Errorf("获取已有STRM文件记录失败: %v", err)
	}

	existingMap := make(map[string]*StrmFile)
	for _, f := range existingFiles {
		existingMap[f.FilePath] = f
	}

	cloudFilesMap := make(map[string]VideoFile)
	for _, video := range collection.Videos {
		cloudFilesMap[video.RelativePath] = video
	}

	for path, existingFile := range existingMap {
		// 协作式取消检查
		if sharedTaskService().IsCancelled(taskID) {
			Info("增量同步任务已被取消(删除阶段): %s", taskID)
			return result, nil
		}

		if _, exists := cloudFilesMap[path]; !exists {
			normalized, e := service.NormalizeStrmOutputPath(existingFile.LocalStrmPath)
			if e != nil {
				return nil, e
			}
			// 路径占用覆盖归属检查、磁盘删除和旧清单更新。
			e = func() error {
				unlock, err := output.Store.LockPath(context.Background(), normalized)
				if err != nil {
					return err
				}
				defer unlock()
				own, err := output.Store.CheckPath(context.Background(), normalized, output.Owner, path)
				if err != nil || !own {
					return err
				}
				if err = os.Remove(existingFile.LocalStrmPath); err != nil && !os.IsNotExist(err) {
					return err
				}
				if err = DeleteStrmFileByPath(strmConfig.ID, path); err != nil {
					return err
				}
				result.Deleted++
				Debug("删除STRM文件: %s", existingFile.LocalStrmPath)
				return nil
			}()
			if e != nil {
				return result, e
			}

		}
	}

	generator := NewStrmGeneratorWithServer(strmConfig.LocalPath, GetConfig().ServerURL, ".strm")
	generator.Output = output
	generator.ProgressCallback = func(totalFiles, processedFiles, successFiles, failedFiles int) {
		sharedTaskService().UpdateProgress(taskID, totalFiles, processedFiles, successFiles, failedFiles)
	}

	for _, video := range collection.Videos {
		// 协作式取消检查
		if sharedTaskService().IsCancelled(taskID) {
			Info("增量同步任务已被取消: %s", taskID)
			return result, nil
		}

		localStrmPath, err := generator.GenerateSingleStrmFile(video, strmConfig.NetDiskPath)
		if err != nil {
			Warn("生成STRM文件失败 %s: %v", video.Name, err)
			continue
		}

		if _, e := UpsertStrmFile(strmConfig.ID, video.Name, video.RelativePath, video.PickCode, video.Sha1, int64(video.Size), localStrmPath); e != nil {
			return result, e
		}
		result.Added++
		Debug("生成STRM文件: %s", localStrmPath)
	}

	Info("增量同步完成: 新增 %d, 删除 %d, 跳过 %d", result.Added, result.Deleted, result.Skipped)
	return result, nil
}

// RunFullStrmGenerate 执行全量生成STRM文件
func RunFullStrmGenerate(strmConfig *StrmConfig, cloud115 *Cloud115, taskID string) (*FullGenerateResult, error) {
	waitCtx, stopWaiting := context.WithTimeout(context.Background(), 30*time.Minute)
	defer stopWaiting()
	release, err := scheduler.WaitStrmExecution(waitCtx, strmConfig.ID, taskID)
	if err != nil {
		return nil, err
	}
	defer release()
	Info("[cron] Running full STRM generate for config ID: %d", strmConfig.ID)
	taskStore := sharedTaskService()
	metadata := map[string]interface{}{}
	if task, e := taskStore.Get(taskID); e == nil && task != nil {
		if m, ok := task["metadata"].(map[string]interface{}); ok {
			metadata = m
		}
	}
	if prior, ok := metadata["clear_before_generate"].(bool); ok {
		strmConfig.ClearBeforeGenerate = prior
	}
	metadata["clear_before_generate"] = strmConfig.ClearBeforeGenerate
	metadata["output_path"] = strmConfig.LocalPath
	metadata["strm_config_id"] = strmConfig.ID
	if e := taskStore.UpdateMetadata(taskID, metadata); e != nil {
		return nil, e
	}

	result := &FullGenerateResult{}

	client := NewClient(&Config{ServerURL: "http://localhost:8082"})
	Info("[cron] STRM output directory: %s", strmConfig.LocalPath)
	output, err := service.WaitStrmOutput(waitCtx, db, strmConfig.LocalPath, fmt.Sprintf("cloud115:%d", strmConfig.ID), taskID, func() bool { return sharedTaskService().IsCancelled(taskID) })
	if err != nil {
		return nil, err
	}
	defer output.Store.Close()

	cid, err := client.GetCIDByPath(strmConfig.NetDiskPath, cloud115.ID, cloud115.Cookie)
	if err != nil {
		return nil, fmt.Errorf("获取网盘目录CID失败: %v", err)
	}

	cidInt := 0
	fmt.Sscanf(cid, "%d", &cidInt)

	rootName := filepath.Base(strmConfig.NetDiskPath)
	if rootName == "" || rootName == "." || rootName == "/" {
		rootName = "根目录"
	}

	exportResp, err := client.ExportDirectoryTree115(fmt.Sprintf("%d", cidInt), fmt.Sprintf("U_1_%d", cidInt), cloud115.Cookie)
	if err != nil {
		return nil, fmt.Errorf("导出目录树失败: %v", err)
	}

	if !exportResp.State {
		return nil, fmt.Errorf("导出目录树失败: %s", exportResp.Message)
	}

	exportId := exportResp.Data.ExportID.String()
	Info("[cron] Directory tree export triggered, export_id: %s", exportId)

	var pickCode string
	maxRetries := 60
	for i := 0; i < maxRetries; i++ {
		if sharedTaskService().IsCancelled(taskID) {
			return nil, fmt.Errorf("任务已取消")
		}
		statusResp, err := client.GetExportDirectoryTreeStatus(exportId, cloud115.Cookie)
		if err != nil {
			time.Sleep(5 * time.Second)
			continue
		}

		data := statusResp.GetFirstData()
		if data == nil {
			time.Sleep(5 * time.Second)
			continue
		}

		if data.Status == 2 && data.PickCode != "" {
			pickCode = data.PickCode
			break
		} else if data.Status == 3 || data.Status == -1 {
			return nil, fmt.Errorf("目录树导出失败，状态: %d", data.Status)
		}

		time.Sleep(5 * time.Second)
	}

	if pickCode == "" {
		return nil, fmt.Errorf("等待目录树导出超时")
	}

	fileData, err := client.DownloadDirectoryTreeFile(pickCode, cloud115.ID, cloud115.Cookie)
	if err != nil {
		return nil, fmt.Errorf("下载目录树文件失败: %v", err)
	}

	entries, err := Parse115DirTreeFile(fileData)
	if err != nil {
		return nil, fmt.Errorf("解析目录树文件失败: %v", err)
	}

	dirTree := BuildTreeFromExport(entries, cid, rootName)

	extensions := strings.Split(strmConfig.Extension, ",")
	targetExts := make([]string, 0)
	for _, ext := range extensions {
		ext = strings.TrimSpace(ext)
		if ext != "" {
			targetExts = append(targetExts, strings.ToLower(strings.TrimPrefix(ext, ".")))
		}
	}

	collection := &VideoCollection{
		Videos: []VideoFile{},
	}
	extractVideoFiles(dirTree, "", strmConfig.NetDiskPath, cid, targetExts, collection, strmConfig.Cloud115Id, true)

	result.Total = len(collection.Videos)
	Info("[cron] Found %d files for full STRM generation", result.Total)
	sharedTaskService().UpdateProgress(taskID, result.Total, 0, 0, 0)

	// 全量生成必须先清空目标目录，避免已从网盘移除的旧文件继续残留。
	generator := NewStrmGeneratorWithServer(strmConfig.LocalPath, GetConfig().ServerURL, ".strm")
	generator.Output = output
	if sharedTaskService().IsCancelled(taskID) {
		return nil, fmt.Errorf("任务已取消")
	}
	if strmConfig.ClearBeforeGenerate {
		if err := output.Clear(context.Background()); err != nil {
			return nil, fmt.Errorf("清空STRM目标目录失败: %w", err)
		}
	}

	if result.Total == 0 {
		return result, nil
	}

	processedFiles := 0
	successFiles := 0
	failedFiles := 0

	for i, video := range collection.Videos {
		// 协作式取消检查：每次迭代前检查取消标记
		if sharedTaskService().IsCancelled(taskID) {
			Info("[cron] 任务已被取消: %s, 已处理 %d/%d", taskID, i, result.Total)
			return result, nil
		}

		// 恢复时跳过已处理的文件
		fileID := video.PickCode
		if fileID == "" {
			fileID = video.Sha1
		}
		// 恢复时由文件内容核对决定是否跳过，不能只信任旧进度集合。

		localStrmPath, err := generator.GenerateSingleStrmFile(video, strmConfig.NetDiskPath)
		processedFiles++
		if err != nil {
			failedFiles++
			sharedTaskService().UpdateProgress(taskID, result.Total, processedFiles, successFiles, failedFiles)
			Warn("[cron] 生成STRM文件失败 %s: %v", video.Name, err)
			continue
		}

		if _, e := UpsertStrmFile(strmConfig.ID, video.Name, video.RelativePath, video.PickCode, video.Sha1, int64(video.Size), localStrmPath); e != nil {
			return result, e
		}
		successFiles++
		sharedTaskService().UpdateProgress(taskID, result.Total, processedFiles, successFiles, failedFiles)
		Debug("[cron] 生成STRM文件: %s", localStrmPath)

		// 记录已处理的文件ID，用于恢复时跳过
		if fileID != "" {
			sharedTaskService().AddProcessedFileID(taskID, fileID)
		}

		if (i+1)%10 == 0 {
			Info("[cron] Full STRM generation progress: %d/%d", i+1, result.Total)
		}
	}

	Info("[cron] Full STRM generation completed: total=%d success=%d failed=%d output=%s", result.Total, successFiles, failedFiles, strmConfig.LocalPath)
	metadata["added"] = output.Added
	metadata["updated"] = output.Updated
	metadata["skipped"] = output.Skipped
	metadata["conflicts"] = output.Conflicts
	metadata["failed"] = failedFiles
	if e := taskStore.UpdateMetadata(taskID, metadata); e != nil {
		return result, e
	}
	if failedFiles > 0 {
		return result, fmt.Errorf("生成结束：成功%d，失败%d", successFiles, failedFiles)
	}
	return result, nil
}
