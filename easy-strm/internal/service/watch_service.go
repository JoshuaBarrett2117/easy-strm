package service

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	driver "github.com/SheltonZhu/115driver/pkg/driver"
	"github.com/fsnotify/fsnotify"

	"easy-strm/internal/dao"
	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
)

var videoExtensions = map[string]bool{
	".mp4":  true,
	".mkv":  true,
	".avi":  true,
	".mov":  true,
	".wmv":  true,
	".flv":  true,
	".webm": true,
	".m4v":  true,
	".ts":   true,
	".m2ts": true,
	".rmvb": true,
	".rm":   true,
	".mpg":  true,
	".mpeg": true,
}

const defaultDebounceInterval = 30 * time.Second
const defaultCloud115MinInterval = 60
const cloud115WatchPageSize = 1000
const watchAutoOrganizeTaskType = "watch_auto_organize"

type watchTaskManager interface {
	Create(taskID string, taskType, taskName string) error
	Get(taskID string) (map[string]interface{}, error)
	Resume(taskID string) error
	UpdateStatus(taskID, status string) error
	UpdateProgress(taskID string, totalFiles, processedFiles, successFiles, failedFiles int) error
	UpdateMetadata(taskID string, metadata map[string]interface{}) error
	SetError(taskID, errMsg string) error
}

type WatchService struct {
	mediaSourceService *MediaSourceService
	organizeService    *OrganizeService
	cloud115DAO        *dao.Cloud115DAO
	client             Cloud115Client
	taskManager        watchTaskManager

	watcher         *fsnotify.Watcher
	localWatches    map[int]*localWatchState
	cloud115Watches map[int]*cloud115WatchState
	mu              sync.RWMutex
	stopCh          chan struct{}
}

type localWatchState struct {
	source      *domain.MediaSource
	debounce    map[string]*time.Timer
	watchedDirs map[string]struct{}
	debounceMu  sync.Mutex
}

type cloud115WatchState struct {
	source     *domain.MediaSource
	ticker     *time.Ticker
	stopCh     chan struct{}
	knownFiles map[string]cloud115WatchFile
}

type cloud115WatchFile struct {
	FileID   string
	FileName string
}

type watchFailureItem struct {
	FileID            string `json:"file_id"`
	FileName          string `json:"file_name"`
	Category          string `json:"category,omitempty"`
	Reason            string `json:"reason"`
	RecognitionMethod string `json:"recognition_method,omitempty"`
	MetadataSource    string `json:"metadata_source,omitempty"`
	AIUsed            bool   `json:"ai_used,omitempty"`
	AIScene           string `json:"ai_scene,omitempty"`
	FailureReason     string `json:"failure_reason,omitempty"`
}

func resolveWatchPath(source *domain.MediaSource) string {
	if source == nil {
		return ""
	}
	if trimmed := strings.TrimSpace(source.WatchPath); trimmed != "" {
		return trimmed
	}
	return strings.TrimSpace(source.Path)
}

func collectLocalWatchTree(root string) ([]string, []string, error) {
	directories := make([]string, 0)
	videos := make([]string, 0)
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			directories = append(directories, path)
			return nil
		}
		if videoExtensions[strings.ToLower(filepath.Ext(entry.Name()))] {
			videos = append(videos, path)
		}
		return nil
	})
	return directories, videos, err
}

func collectCloud115VideoFileSet(rootCID int, listPage func(cid, offset, limit int) (*driver.FileListResp, error)) (map[string]cloud115WatchFile, error) {
	type pendingDirectory struct {
		cid          int
		relativePath string
	}

	fileSet := make(map[string]cloud115WatchFile)
	pending := []pendingDirectory{{cid: rootCID}}
	visited := make(map[int]bool)

	for len(pending) > 0 {
		current := pending[0]
		pending = pending[1:]
		cid := current.cid
		if visited[cid] {
			continue
		}
		visited[cid] = true

		for offset := 0; ; offset += cloud115WatchPageSize {
			page, err := listPage(cid, offset, cloud115WatchPageSize)
			if err != nil {
				return nil, err
			}
			if page == nil || len(page.Files) == 0 {
				break
			}

			for _, file := range page.Files {
				if file.FileID == "" || file.Type == "folder" {
					directoryID, parseErr := strconv.Atoi(string(file.CategoryID))
					if parseErr != nil {
						return nil, fmt.Errorf("115 子目录ID无效: name=%s, cid=%s", file.Name, file.CategoryID)
					}
					pending = append(pending, pendingDirectory{
						cid:          directoryID,
						relativePath: path.Join(current.relativePath, file.Name),
					})
					continue
				}
				if !videoExtensions[strings.ToLower(filepath.Ext(file.Name))] {
					continue
				}
				pickcode := file.PickCode
				if pickcode == "" {
					pickcode = file.FileID
				}
				if pickcode != "" {
					fileSet[pickcode] = cloud115WatchFile{
						FileID:   path.Join(current.relativePath, file.Name),
						FileName: file.Name,
					}
				}
			}

			if len(page.Files) < cloud115WatchPageSize {
				break
			}
		}
	}

	return fileSet, nil
}

func findNewCloud115FileIDs(knownFiles, currentFiles map[string]cloud115WatchFile) []string {
	newFiles := make([]string, 0)
	for identity, file := range currentFiles {
		if _, exists := knownFiles[identity]; exists {
			continue
		}
		if file.FileID != "" {
			newFiles = append(newFiles, file.FileID)
		}
	}
	sort.Strings(newFiles)
	return newFiles
}

func resolveCloud115WatchFileIDs(fileIDs []string, currentFiles map[string]cloud115WatchFile) []string {
	resolved := make([]string, 0, len(fileIDs))
	for _, fileID := range fileIDs {
		if file, exists := currentFiles[fileID]; exists && file.FileID != "" {
			resolved = append(resolved, file.FileID)
			continue
		}
		resolved = append(resolved, fileID)
	}
	return resolved
}

func NewWatchService(
	mediaSourceService *MediaSourceService,
	organizeService *OrganizeService,
	cloud115DAO *dao.Cloud115DAO,
	client Cloud115Client,
	taskManager watchTaskManager,
) *WatchService {
	return &WatchService{
		mediaSourceService: mediaSourceService,
		organizeService:    organizeService,
		cloud115DAO:        cloud115DAO,
		client:             client,
		taskManager:        taskManager,
		localWatches:       make(map[int]*localWatchState),
		cloud115Watches:    make(map[int]*cloud115WatchState),
		stopCh:             make(chan struct{}),
	}
}

func (ws *WatchService) createAutoOrganizeTask(source *domain.MediaSource, sourcePath string, fileIDs []string) string {
	if ws.taskManager == nil || source == nil {
		return ""
	}

	taskID := fmt.Sprintf("watch_auto_organize_%d_%d", source.ID, time.Now().UnixNano())
	taskName := fmt.Sprintf("115自动整理-%s", source.Name)
	if source.SourceType == domain.SourceTypeLocal {
		taskName = fmt.Sprintf("本地自动整理-%s", source.Name)
	}

	if err := ws.taskManager.Create(taskID, watchAutoOrganizeTaskType, taskName); err != nil {
		logger.Warnf("[WatchService] create auto organize task failed: source_id=%d, error=%v", source.ID, err)
		return ""
	}

	ws.updateTaskMetadata(taskID, source, sourcePath, fileIDs)
	ws.updateTaskProgress(taskID, len(fileIDs), 0, 0, 0)
	return taskID
}

func (ws *WatchService) updateTaskStatus(taskID, status string) {
	if ws.taskManager == nil || taskID == "" {
		return
	}
	if err := ws.taskManager.UpdateStatus(taskID, status); err != nil {
		logger.Warnf("[WatchService] update task status failed: task_id=%s, status=%s, error=%v", taskID, status, err)
	}
}

func (ws *WatchService) updateTaskProgress(taskID string, totalFiles, processedFiles, successFiles, failedFiles int) {
	if ws.taskManager == nil || taskID == "" {
		return
	}
	if err := ws.taskManager.UpdateProgress(taskID, totalFiles, processedFiles, successFiles, failedFiles); err != nil {
		logger.Warnf("[WatchService] update task progress failed: task_id=%s, error=%v", taskID, err)
	}
}

func (ws *WatchService) updateTaskMetadata(taskID string, source *domain.MediaSource, sourcePath string, fileIDs []string) {
	if ws.taskManager == nil || taskID == "" || source == nil {
		return
	}

	mediaType, conflictPolicy, operationMode := resolveWatchOrganizeDefaults(source)
	triggerMode := "fsnotify"
	if source.SourceType == domain.SourceTypeCloud115 {
		triggerMode = "polling"
	}

	metadata := map[string]interface{}{
		"source_id":            source.ID,
		"source_name":          source.Name,
		"source_type":          source.SourceType,
		"organize_target_path": source.OrganizeTargetPath,
		"watch_path":           sourcePath,
		"media_type":           mediaType,
		"conflict_policy":      conflictPolicy,
		"operation_mode":       operationMode,
		"watch_interval":       source.WatchInterval,
		"trigger_mode":         triggerMode,
		"source_path":          sourcePath,
		"file_ids":             fileIDs,
		"detected_files":       len(fileIDs),
	}

	if err := ws.taskManager.UpdateMetadata(taskID, metadata); err != nil {
		logger.Warnf("[WatchService] update task metadata failed: task_id=%s, error=%v", taskID, err)
	}
}

func (ws *WatchService) updateTaskResultMetadata(taskID string, source *domain.MediaSource, sourcePath string, fileIDs []string, total, success, failed int, category, reason string, failedItems []watchFailureItem) {
	if ws.taskManager == nil || taskID == "" || source == nil {
		return
	}

	mediaType, conflictPolicy, operationMode := resolveWatchOrganizeDefaults(source)
	triggerMode := "fsnotify"
	if source.SourceType == domain.SourceTypeCloud115 {
		triggerMode = "polling"
	}

	metadata := map[string]interface{}{
		"source_id":            source.ID,
		"source_name":          source.Name,
		"source_type":          source.SourceType,
		"organize_target_path": source.OrganizeTargetPath,
		"watch_path":           sourcePath,
		"media_type":           mediaType,
		"conflict_policy":      conflictPolicy,
		"operation_mode":       operationMode,
		"watch_interval":       source.WatchInterval,
		"trigger_mode":         triggerMode,
		"source_path":          sourcePath,
		"file_ids":             fileIDs,
		"detected_files":       total,
		"success_files":        success,
		"failed_files":         failed,
		"result_summary":       fmt.Sprintf("成功 %d，失败 %d", success, failed),
	}

	if category != "" {
		metadata["failure_category"] = category
	}
	if reason != "" {
		metadata["failure_reason"] = reason
	}
	if len(failedItems) > 0 {
		metadata["failed_items"] = failedItems
		metadata["failed_item_count"] = len(failedItems)
	}

	if err := ws.taskManager.UpdateMetadata(taskID, metadata); err != nil {
		logger.Warnf("[WatchService] update task result metadata failed: task_id=%s, error=%v", taskID, err)
	}
}

func (ws *WatchService) setTaskError(taskID, errMsg string) {
	if ws.taskManager == nil || taskID == "" {
		return
	}
	if err := ws.taskManager.SetError(taskID, errMsg); err != nil {
		logger.Warnf("[WatchService] set task error failed: task_id=%s, error=%v", taskID, err)
	}
}

func (ws *WatchService) StartAll() {
	sources, err := ws.mediaSourceService.GetWatchEnabled()
	if err != nil {
		logger.Errorf("[WatchService] load watch enabled sources failed: %v", err)
		return
	}

	for _, source := range sources {
		if err := ws.StartWatching(source.ID); err != nil {
			logger.Errorf("[WatchService] start watching failed: source_id=%d, name=%s, error=%v", source.ID, source.Name, err)
		}
	}
}

func (ws *WatchService) StopAll() {
	select {
	case <-ws.stopCh:
	default:
		close(ws.stopCh)
	}

	ws.mu.Lock()
	defer ws.mu.Unlock()

	for id, state := range ws.localWatches {
		state.debounceMu.Lock()
		for _, timer := range state.debounce {
			timer.Stop()
		}
		state.debounceMu.Unlock()
		delete(ws.localWatches, id)
	}

	for id, state := range ws.cloud115Watches {
		state.ticker.Stop()
		close(state.stopCh)
		delete(ws.cloud115Watches, id)
	}

	if ws.watcher != nil {
		_ = ws.watcher.Close()
		ws.watcher = nil
	}
}

func (ws *WatchService) StartWatching(sourceID int) error {
	source, err := ws.mediaSourceService.GetByID(sourceID)
	if err != nil || source == nil {
		return fmt.Errorf("获取媒体源失败或不存在: id=%d", sourceID)
	}
	if !source.Enabled {
		return fmt.Errorf("媒体源未启用: id=%d", sourceID)
	}
	if !source.WatchEnabled {
		return fmt.Errorf("媒体源未开启监控: id=%d", sourceID)
	}

	switch source.SourceType {
	case domain.SourceTypeLocal:
		return ws.startLocalWatching(source)
	case domain.SourceTypeCloud115:
		return ws.startCloud115Watching(source)
	default:
		return fmt.Errorf("不支持的媒体源类型: %s", source.SourceType)
	}
}

// IsWatching 返回指定媒体源是否已在当前进程中实际运行监控。
func (ws *WatchService) IsWatching(sourceID int) bool {
	ws.mu.RLock()
	defer ws.mu.RUnlock()
	if _, exists := ws.localWatches[sourceID]; exists {
		return true
	}
	_, exists := ws.cloud115Watches[sourceID]
	return exists
}

func (ws *WatchService) StopWatching(sourceID int) {
	ws.mu.Lock()
	defer ws.mu.Unlock()

	if state, ok := ws.localWatches[sourceID]; ok {
		state.debounceMu.Lock()
		for _, timer := range state.debounce {
			timer.Stop()
		}
		state.debounceMu.Unlock()
		if ws.watcher != nil {
			for directory := range state.watchedDirs {
				usedByAnotherSource := false
				for otherID, otherState := range ws.localWatches {
					if otherID == sourceID {
						continue
					}
					if _, exists := otherState.watchedDirs[directory]; exists {
						usedByAnotherSource = true
						break
					}
				}
				if !usedByAnotherSource {
					_ = ws.watcher.Remove(directory)
				}
			}
		}
		delete(ws.localWatches, sourceID)
	}

	if state, ok := ws.cloud115Watches[sourceID]; ok {
		state.ticker.Stop()
		close(state.stopCh)
		delete(ws.cloud115Watches, sourceID)
	}
}
