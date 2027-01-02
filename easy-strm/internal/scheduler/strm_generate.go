package scheduler

import (
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"
	"time"

	"easy-strm/internal/cloud115"
	"easy-strm/internal/config"
	pkglogger "easy-strm/internal/pkg/logger"
	"easy-strm/internal/service"
	"easy-strm/internal/store"
)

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

// collectCloud115StrmFiles 导出并解析 115 目录树，返回配置网盘目录下符合扩展名的视频。
func (s *Scheduler) collectCloud115StrmFiles(strmConfig *store.StrmConfig, account *store.Cloud115, taskID, logPrefix string) ([]service.Cloud115StrmFile, error) {
	client := cloud115.NewClient(&config.Config{ServerURL: "http://localhost:8082"})
	cid, err := client.GetCIDByPath(strmConfig.NetDiskPath, account.ID, account.Cookie)
	if err != nil {
		return nil, fmt.Errorf("获取网盘目录CID失败: %v", err)
	}
	cidInt := 0
	fmt.Sscanf(cid, "%d", &cidInt)
	rootName := filepath.Base(strmConfig.NetDiskPath)
	if rootName == "" || rootName == "." || rootName == "/" {
		rootName = "根目录"
	}
	exportResp, err := client.ExportDirectoryTree115(fmt.Sprintf("%d", cidInt), fmt.Sprintf("U_1_%d", cidInt), account.Cookie)
	if err != nil {
		return nil, fmt.Errorf("导出目录树失败: %v", err)
	}
	if !exportResp.State {
		return nil, fmt.Errorf("导出目录树失败: %s", exportResp.Message)
	}
	exportId := exportResp.Data.ExportID.String()
	pkglogger.Info("%sDirectory tree export triggered, export_id: %s", logPrefix, exportId)

	var pickCode, treeFileID string
	// 本次导出的目录树文件下载解析后立即删除（成功或失败都删），不在网盘目录里留存。
	defer func() {
		if treeFileID == "" {
			return
		}
		if err := client.DeleteFiles115([]string{treeFileID}, account.ID, account.Cookie); err != nil {
			pkglogger.Warn("%s删除目录树文件失败: %v", logPrefix, err)
		}
	}()
	for i := 0; i < 60; i++ {
		// 等待目录树导出时也检查取消标记
		if s.tasks.IsCancelled(taskID) {
			return nil, fmt.Errorf("任务已取消")
		}
		statusResp, err := client.GetExportDirectoryTreeStatus(exportId, account.Cookie)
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
			pickCode, treeFileID = data.PickCode, data.FileID
			break
		} else if data.Status == 3 || data.Status == -1 {
			return nil, fmt.Errorf("目录树导出失败，状态: %d", data.Status)
		}
		time.Sleep(5 * time.Second)
	}
	if pickCode == "" {
		return nil, fmt.Errorf("等待目录树导出超时")
	}
	fileData, err := client.DownloadDirectoryTreeFile(pickCode, account.ID, account.Cookie)
	if err != nil {
		return nil, fmt.Errorf("下载目录树文件失败: %v", err)
	}
	entries, err := cloud115.Parse115DirTreeFile(fileData)
	if err != nil {
		return nil, fmt.Errorf("解析目录树文件失败: %v", err)
	}
	dirTree := cloud115.BuildTreeFromExport(entries, cid, rootName)

	targetExts := make([]string, 0)
	for _, ext := range strings.Split(strmConfig.Extension, ",") {
		ext = strings.TrimSpace(ext)
		if ext != "" {
			targetExts = append(targetExts, strings.ToLower(strings.TrimPrefix(ext, ".")))
		}
	}
	collection := &cloud115.VideoCollection{Videos: []cloud115.VideoFile{}}
	cloud115.ExtractVideoFiles(dirTree, "", strmConfig.NetDiskPath, cid, targetExts, collection, strmConfig.Cloud115Id, true)
	files := make([]service.Cloud115StrmFile, 0, len(collection.Videos))
	for _, video := range collection.Videos {
		files = append(files, service.Cloud115StrmFile{Key: video.RelativePath, Dir: video.Path, Filename: video.Filename, Name: video.Name,
			Sha1: video.Sha1, PickCode: video.PickCode, Size: int64(video.Size), Account: video.Cloud115ID})
	}
	return files, nil
}

// queueStrmSubtitles 新建 STRM 后排队同步同目录字幕（异步，不影响生成）。
func queueStrmSubtitles(strmConfig *store.StrmConfig, source string) func(service.Cloud115StrmFile, string) {
	return func(file service.Cloud115StrmFile, strmPath string) {
		account := file.Account
		if account <= 0 {
			account = strmConfig.Cloud115Id
		}
		service.EnqueueStrmSubtitles(service.SubtitleJob{ConfigID: strmConfig.ID, Account: account,
			CloudDir: path.Join(filepath.ToSlash(strmConfig.NetDiskPath), filepath.ToSlash(file.Dir)), Video: file.Filename, StrmPath: strmPath, Source: source})
	}
}

// recordStrmFiles 按批登记 t_strm_file（每批一次 PG 往返）。
func recordStrmFiles(configID int) func([]service.Cloud115StrmFile, []string) error {
	return func(files []service.Cloud115StrmFile, localPaths []string) error {
		rows := make([]store.StrmFileUpsert, len(files))
		for i, file := range files {
			rows[i] = store.StrmFileUpsert{FileName: file.Name, FilePath: file.Key, PickCode: file.PickCode, Sha1: file.Sha1, FileSize: file.Size, LocalStrmPath: localPaths[i]}
		}
		return store.UpsertStrmFiles(configID, rows)
	}
}

// throttledCancelled 把取消检查（每次一个 Redis GET）缓存 1 秒；取消最多晚 1 秒生效。
func throttledCancelled(check func() bool) func() bool {
	var last time.Time
	var value bool
	return func() bool {
		if value {
			return true
		}
		if now := time.Now(); now.Sub(last) >= time.Second {
			last, value = now, check()
		}
		return value
	}
}

// RunIncrementalSync 执行目录树增量同步（公共 STRM 模块的 incremental 模式）。
func (s *Scheduler) RunIncrementalSync(strmConfig *store.StrmConfig, account *store.Cloud115, taskID string) (*IncrementalSyncResult, error) {
	waitCtx, stopWaiting := context.WithTimeout(context.Background(), 30*time.Minute)
	defer stopWaiting()
	release, err := s.cron.WaitStrmExecution(waitCtx, strmConfig.ID, taskID)
	if err != nil {
		return nil, err
	}
	defer release()
	pkglogger.Info("Running incremental sync for config ID: %d", strmConfig.ID)
	output, err := service.WaitStrmOutput(waitCtx, store.DB(), strmConfig.LocalPath, fmt.Sprintf("cloud115:%d", strmConfig.ID), taskID, func() bool { return s.tasks.IsCancelled(taskID) })
	if err != nil {
		return nil, err
	}
	defer output.Store.Close()

	files, err := s.collectCloud115StrmFiles(strmConfig, account, taskID, "")
	if err != nil {
		return nil, err
	}
	existingFiles, err := store.GetStrmFilesByConfigID(strmConfig.ID)
	if err != nil {
		return nil, fmt.Errorf("获取已有STRM文件记录失败: %v", err)
	}
	existing := make([]service.StrmRecord, 0, len(existingFiles))
	for _, f := range existingFiles {
		existing = append(existing, service.StrmRecord{Key: f.FilePath, LocalPath: f.LocalStrmPath})
	}
	synced, err := service.SyncCloud115Strm(context.Background(), output, service.Cloud115StrmSyncRequest{
		Mode: service.StrmModeIncremental, Root: strmConfig.LocalPath, ServerURL: config.Get().ServerURL, CloudBase: strmConfig.NetDiskPath,
		Files: files, Existing: existing, RecordBatch: recordStrmFiles(strmConfig.ID), Created: queueStrmSubtitles(strmConfig, "incremental"),
		Forget:    func(record service.StrmRecord) error { return store.DeleteStrmFileByPath(strmConfig.ID, record.Key) },
		Cancelled: throttledCancelled(func() bool { return s.tasks.IsCancelled(taskID) }),
		Warn:      pkglogger.Warn,
	})
	result := &IncrementalSyncResult{Added: synced.Written, Deleted: synced.Removed}
	if synced.Cancelled {
		pkglogger.Info("增量同步任务已被取消: %s", taskID)
	}
	if err != nil {
		return result, err
	}
	pkglogger.Info("增量同步完成: 新增 %d, 删除 %d, 跳过 %d", result.Added, result.Deleted, result.Skipped)
	return result, nil
}

// RunFullStrmGenerate 执行全量生成STRM文件（公共 STRM 模块的 full / full_clear 模式；整理后生成也走这里）。
func (s *Scheduler) RunFullStrmGenerate(strmConfig *store.StrmConfig, account *store.Cloud115, taskID string) (*FullGenerateResult, error) {
	return s.runFullStrmGenerate(strmConfig, account, taskID, service.StrmModeFull)
}

// RunOrganizeStrmGenerate 整理完成后生成 STRM（organize 模式，执行语义同全量保留）。
func (s *Scheduler) RunOrganizeStrmGenerate(strmConfig *store.StrmConfig, account *store.Cloud115, taskID string) (*FullGenerateResult, error) {
	return s.runFullStrmGenerate(strmConfig, account, taskID, service.StrmModeOrganize)
}

func (s *Scheduler) runFullStrmGenerate(strmConfig *store.StrmConfig, account *store.Cloud115, taskID string, mode service.Cloud115StrmSyncMode) (*FullGenerateResult, error) {
	waitCtx, stopWaiting := context.WithTimeout(context.Background(), 30*time.Minute)
	defer stopWaiting()
	release, err := s.cron.WaitStrmExecution(waitCtx, strmConfig.ID, taskID)
	if err != nil {
		return nil, err
	}
	defer release()
	pkglogger.Info("[cron] Running full STRM generate for config ID: %d", strmConfig.ID)
	taskStore := s.tasks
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
	if strmConfig.MediaSourceID != nil {
		metadata["media_source_id"] = *strmConfig.MediaSourceID
	}
	if strmConfig.ClearBeforeGenerate {
		mode = service.StrmModeFullClear
	}
	metadata["strm_mode"] = string(mode)
	if e := taskStore.UpdateMetadata(taskID, metadata); e != nil {
		return nil, e
	}

	pkglogger.Info("[cron] STRM output directory: %s", strmConfig.LocalPath)
	output, err := service.WaitStrmOutput(waitCtx, store.DB(), strmConfig.LocalPath, fmt.Sprintf("cloud115:%d", strmConfig.ID), taskID, func() bool { return s.tasks.IsCancelled(taskID) })
	if err != nil {
		return nil, err
	}
	defer output.Store.Close()

	files, err := s.collectCloud115StrmFiles(strmConfig, account, taskID, "[cron] ")
	if err != nil {
		return nil, err
	}
	result := &FullGenerateResult{Total: len(files)}
	pkglogger.Info("[cron] Found %d files for full STRM generation", result.Total)
	synced, err := service.SyncCloud115Strm(context.Background(), output, service.Cloud115StrmSyncRequest{
		Mode: mode, Root: strmConfig.LocalPath, ServerURL: config.Get().ServerURL, CloudBase: strmConfig.NetDiskPath,
		Files: files, RecordBatch: recordStrmFiles(strmConfig.ID), Created: queueStrmSubtitles(strmConfig, string(mode)),
		Cancelled: throttledCancelled(func() bool { return s.tasks.IsCancelled(taskID) }),
		Progress: func(total, processed, success, failed int) {
			s.tasks.UpdateProgress(taskID, total, processed, success, failed)
		},
		Warn: func(format string, args ...interface{}) { pkglogger.Warn("[cron] "+format, args...) },
	})
	if errors.Is(err, service.ErrStrmSyncCancelled) {
		return nil, err
	}
	if synced.Cancelled {
		pkglogger.Info("[cron] 任务已被取消: %s, 已处理 %d/%d", taskID, synced.Written+synced.Failed, result.Total)
		return result, nil
	}
	if err != nil && synced.Failed == 0 {
		return result, err
	}
	if result.Total == 0 {
		return result, nil
	}
	pkglogger.Info("[cron] Full STRM generation completed: total=%d success=%d failed=%d output=%s", result.Total, synced.Written, synced.Failed, strmConfig.LocalPath)
	// 全量生成写的是 t_strm_file，增量同步认的是 t_strm_file_index：为启用增量同步的输出异步回填索引，
	// 否则这些文件之后的改名/移动/删除增量都会因“缺少索引”被跳过。
	s.startBehaviorBackfill(strmConfig, files)
	metadata["added"] = output.Added
	metadata["updated"] = output.Updated
	metadata["skipped"] = output.Skipped
	metadata["conflicts"] = output.Conflicts
	metadata["failed"] = synced.Failed
	if e := taskStore.UpdateMetadata(taskID, metadata); e != nil {
		return result, e
	}
	return result, err
}
