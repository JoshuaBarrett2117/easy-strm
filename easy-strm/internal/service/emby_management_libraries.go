package service

import (
	"context"
	"fmt"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"

	"github.com/google/uuid"
	_ "golang.org/x/image/webp"
)

// ListLibraries 获取指定实例媒体库。
func (s *EmbyManagementService) ListLibraries(serverID int) ([]EmbyVirtualFolderInfo, error) {
	server, err := s.requireServer(serverID)
	if err != nil {
		return nil, err
	}
	return s.listLibraries(server)
}

func (s *EmbyManagementService) listLibraries(server *domain.EmbyServer) ([]EmbyVirtualFolderInfo, error) {
	libraries := make([]EmbyVirtualFolderInfo, 0)
	if err := s.requestJSON(server, http.MethodGet, "/emby/Library/VirtualFolders", nil, nil, &libraries); err != nil {
		return nil, err
	}
	return libraries, nil
}

// ListLibrarySummaries 获取媒体库卡片所需摘要，并发补充各库媒体文件数量。
func (s *EmbyManagementService) ListLibrarySummaries(serverID int) ([]EmbyVirtualFolderInfo, error) {
	server, err := s.requireServer(serverID)
	if err != nil {
		return nil, err
	}
	libraries, err := s.listLibraries(server)
	if err != nil {
		return nil, err
	}

	var waitGroup sync.WaitGroup
	requestSlots := make(chan struct{}, 4)
	for index := range libraries {
		libraries[index].MediaFileCount = -1
		if strings.TrimSpace(libraries[index].ItemID) == "" {
			continue
		}
		waitGroup.Add(1)
		go func(libraryIndex int) {
			defer waitGroup.Done()
			requestSlots <- struct{}{}
			defer func() { <-requestSlots }()
			count, countErr := s.getLibraryMediaFileCount(server, libraries[libraryIndex].ItemID)
			if countErr == nil {
				libraries[libraryIndex].MediaFileCount = count
			}
		}(index)
	}
	waitGroup.Wait()
	return libraries, nil
}

func (s *EmbyManagementService) getLibraryMediaFileCount(server *domain.EmbyServer, libraryID string) (int, error) {
	query := url.Values{
		"ParentId":  {libraryID},
		"Recursive": {"true"},
		"IsFolder":  {"false"},
		"Limit":     {"1"},
	}
	var result struct {
		TotalRecordCount int `json:"TotalRecordCount"`
	}
	if err := s.requestJSON(server, http.MethodGet, "/emby/Items", query, nil, &result); err != nil {
		return 0, err
	}
	return result.TotalRecordCount, nil
}

// GetLibraryCover 读取媒体库主封面，避免前端直接访问 Emby 或接触 API Key。
func (s *EmbyManagementService) GetLibraryCover(serverID int, libraryID string) ([]byte, string, error) {
	server, err := s.requireServer(serverID)
	if err != nil {
		return nil, "", err
	}
	if strings.TrimSpace(libraryID) == "" {
		return nil, "", fmt.Errorf("媒体库 ID 不能为空")
	}
	resp, err := s.doServerRequest(server, http.MethodGet, "/emby/Items/"+url.PathEscape(libraryID)+"/Images/Primary", url.Values{"maxWidth": {"480"}}, nil, "")
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
	if err != nil {
		return nil, "", err
	}
	contentType := resp.Header.Get("Content-Type")
	if contentType == "" {
		contentType = http.DetectContentType(data)
	}
	return data, contentType, nil
}

// CreateLibrary 新增媒体库。
func (s *EmbyManagementService) CreateLibrary(serverID int, input domain.EmbyLibraryInput) (string, error) {
	server, err := s.requireServer(serverID)
	if err != nil {
		return "", err
	}
	if err = validateLibraryInput(input); err != nil {
		return "", err
	}
	query := url.Values{"name": {input.Name}, "collectionType": {input.CollectionType}, "refreshLibrary": {"false"}}
	return s.runShortTask(domain.TaskTypeEmbyLibrary, "新增 Emby 媒体库", taskMetadata(server, "create_library", input.Name), func() error {
		return s.requestJSON(server, http.MethodPost, "/emby/Library/VirtualFolders", query, input.Paths, nil)
	})
}

// UpdateLibrary 修改媒体库常用配置。
func (s *EmbyManagementService) UpdateLibrary(serverID int, libraryID string, input domain.EmbyLibraryInput) (string, error) {
	server, err := s.requireServer(serverID)
	if err != nil {
		return "", err
	}
	if err = validateLibraryInput(input); err != nil {
		return "", err
	}
	libraries, err := s.listLibrariesByServer(server)
	if err != nil {
		return "", err
	}
	var library *EmbyVirtualFolderInfo
	for i := range libraries {
		if libraryID != "" && (libraries[i].ItemID == libraryID || libraries[i].ID == libraryID) {
			library = &libraries[i]
			break
		}
	}
	if library == nil {
		return "", fmt.Errorf("媒体库不存在，请刷新列表后重试")
	}
	if library.ItemID == "" {
		library.ItemID = library.ID
	}
	if input.CollectionType != library.CollectionType && !(input.CollectionType == "mixed" && library.CollectionType == "") {
		return "", fmt.Errorf("已有媒体库不支持修改内容类型，请新建媒体库")
	}
	if library.LibraryOptions == nil {
		return "", fmt.Errorf("无法读取媒体库原有配置")
	}
	options := library.LibraryOptions
	options["PreferredMetadataLanguage"] = input.MetadataLanguage
	options["MetadataCountryCode"] = input.MetadataCountry
	options["EnableRealtimeMonitor"] = input.EnableRealtimeMonitor
	body := map[string]interface{}{"Id": libraryID, "LibraryOptions": options}
	return s.runShortTask(domain.TaskTypeEmbyLibrary, "修改 Emby 媒体库", taskMetadata(server, "update_library", input.Name), func() error {
		if err := s.requestJSON(server, http.MethodPost, "/emby/Library/VirtualFolders/LibraryOptions", nil, body, nil); err != nil {
			return err
		}
		// Emby 的名称和目录有独立接口。Paths 接口通过 pathInfo 查询参数接收目录，不能把 PathInfo 当 JSON 请求体传递，否则部分版本会将其误解析为 Guid。
		for _, path := range input.Paths {
			if containsString(library.Locations, path.Path) {
				continue
			}
			query := url.Values{"name": {library.Name}, "pathInfo": {path.Path}, "refreshLibrary": {"false"}}
			if err := s.requestJSON(server, http.MethodPost, "/emby/Library/VirtualFolders/Paths", query, nil, nil); err != nil {
				return fmt.Errorf("配置已保存，添加目录失败，请刷新后重试: %w", err)
			}
		}
		for _, old := range library.Locations {
			keep := false
			for _, path := range input.Paths {
				if path.Path == old {
					keep = true
					break
				}
			}
			if keep {
				continue
			}
			if err := s.requestJSON(server, http.MethodDelete, "/emby/Library/VirtualFolders/Paths", url.Values{"name": {library.Name}, "path": {old}, "refreshLibrary": {"false"}}, nil, nil); err != nil {
				return fmt.Errorf("配置已部分保存，移除目录失败，请刷新后重试: %w", err)
			}
		}
		if library.Name != input.Name {
			if err := s.requestJSON(server, http.MethodPost, "/emby/Library/VirtualFolders/Name", url.Values{"name": {library.Name}, "newName": {input.Name}, "refreshLibrary": {"false"}}, nil, nil); err != nil {
				return fmt.Errorf("配置已保存，重命名失败: %w", err)
			}
		}
		return nil
	})
}

// DeleteLibrary 从 Emby 删除媒体库配置，不接触原始文件。
func (s *EmbyManagementService) DeleteLibrary(serverID int, name string) (string, error) {
	server, err := s.requireServer(serverID)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(name) == "" {
		return "", fmt.Errorf("媒体库名称不能为空")
	}
	query := url.Values{"name": {name}, "refreshLibrary": {"false"}}
	return s.runShortTask(domain.TaskTypeEmbyLibrary, "删除 Emby 媒体库", taskMetadata(server, "delete_library", name), func() error {
		return s.requestJSON(server, http.MethodDelete, "/emby/Library/VirtualFolders", query, nil, nil)
	})
}

func validateLibraryInput(input domain.EmbyLibraryInput) error {
	if strings.TrimSpace(input.Name) == "" {
		return fmt.Errorf("媒体库名称不能为空")
	}
	if len(input.Paths) == 0 {
		return fmt.Errorf("至少需要一个媒体目录")
	}
	for _, item := range input.Paths {
		if strings.TrimSpace(item.Path) == "" {
			return fmt.Errorf("媒体目录不能为空")
		}
	}
	return nil
}

// StartRefresh 启动媒体库刷新并在后台跟踪可信进度。
func (s *EmbyManagementService) StartRefresh(serverID int, libraryID string) (string, error) {
	return s.StartRefreshContext(context.Background(), serverID, libraryID)
}

// StartRefreshContext 将手动刷新后台任务关联到入口请求。
func (s *EmbyManagementService) StartRefreshContext(parent context.Context, serverID int, libraryID string) (string, error) {
	server, err := s.requireServer(serverID)
	if err != nil {
		return "", err
	}
	target := libraryID
	if target == "" {
		target = "全部媒体库"
	}
	metadata := taskMetadata(server, "refresh", target)
	metadata["current_step"] = "等待执行"
	metadata["steps"] = buildEmbySteps("校验实例连接", "提交刷新请求", "跟踪 Emby 刷新进度", "确认刷新终态", "写入执行结论")
	taskID := "emby-" + uuid.NewString()
	if err = s.tasks.CreateContext(parent, taskID, string(domain.TaskTypeEmbyRefresh), "Emby 媒体库刷新"); err != nil {
		return "", err
	}
	ctx, cancel := context.WithCancel(logger.WithTaskID(context.WithoutCancel(parent), taskID))
	_ = s.tasks.UpdateMetadataContext(ctx, taskID, metadata)
	s.tasks.RegisterCancel(taskID, cancel)
	go s.runRefreshTask(ctx, taskID, server, libraryID, metadata)
	return taskID, nil
}

// StartRefreshBySourceID 根据媒体源的实例绑定提交自动刷新任务。
func (s *EmbyManagementService) StartRefreshBySourceID(sourceID int) (string, string, error) {
	server, libraryID, err := s.servers.GetMediaSourceBinding(sourceID)
	if err != nil || server == nil || libraryID == "" {
		return "", libraryID, err
	}
	taskID, err := s.StartRefresh(server.ID, libraryID)
	if err == nil {
		if task, getErr := s.tasks.Get(taskID); getErr == nil && task != nil {
			metadata, _ := task["metadata"].(map[string]interface{})
			if metadata == nil {
				metadata = map[string]interface{}{}
			}
			metadata["origin"] = "organize_linkage"
			metadata["source_id"] = sourceID
			_ = s.tasks.UpdateMetadata(taskID, metadata)
		}
	}
	return taskID, libraryID, err
}

// BindMediaSource 建立媒体源、Emby 实例和媒体库关联。
func (s *EmbyManagementService) BindMediaSource(serverID, sourceID int, libraryID string) (string, error) {
	server, err := s.requireServer(serverID)
	if err != nil {
		return "", err
	}
	metadata := taskMetadata(server, "bind_media_source", fmt.Sprintf("媒体源 %d → 媒体库 %s", sourceID, libraryID))
	return s.runShortTask(domain.TaskTypeEmbyLibrary, "绑定 Emby 媒体源", metadata, func() error { return s.servers.BindMediaSource(sourceID, serverID, strings.TrimSpace(libraryID)) })
}

func (s *EmbyManagementService) runRefreshTask(ctx context.Context, taskID string, server *domain.EmbyServer, libraryID string, metadata map[string]interface{}) {
	defer s.tasks.RemoveCancel(taskID)
	_ = s.tasks.UpdateStatusContext(ctx, taskID, domain.TaskStatusRunning)
	updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 0, "running", "正在校验 Emby 连接", 2)
	if _, err := s.CheckServerConnection(server.ID); err != nil {
		s.failEmbyTaskContext(ctx, taskID, metadata, 0, err)
		return
	}
	updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 1, "running", "正在提交刷新请求", 5)
	targetIDs := map[string]struct{}{}
	failedItems := make([]map[string]interface{}, 0)
	total := 1
	if libraryID != "" {
		targetIDs[libraryID] = struct{}{}
		if err := s.requestJSON(server, http.MethodPost, "/emby/Items/"+url.PathEscape(libraryID)+"/Refresh", nil, nil, nil); err != nil {
			s.failEmbyTaskContext(ctx, taskID, metadata, 1, err)
			return
		}
	} else {
		libraries, err := s.ListLibraries(server.ID)
		if err != nil {
			s.failEmbyTaskContext(ctx, taskID, metadata, 1, fmt.Errorf("读取待刷新媒体库失败: %w", err))
			return
		}
		total = len(libraries)
		if total == 0 {
			s.failEmbyTaskContext(ctx, taskID, metadata, 1, fmt.Errorf("当前实例没有可刷新的媒体库"))
			return
		}
		for _, library := range libraries {
			if err = s.requestJSON(server, http.MethodPost, "/emby/Items/"+url.PathEscape(library.ItemID)+"/Refresh", nil, nil, nil); err != nil {
				failedItems = append(failedItems, map[string]interface{}{
					"file_id": library.ItemID, "file_name": library.Name,
					"category": "emby_library_refresh_failed", "reason": err.Error(),
				})
				continue
			}
			targetIDs[library.ItemID] = struct{}{}
		}
		metadata["failed_items"] = failedItems
		metadata["submitted_count"] = len(targetIDs)
		metadata["failed_count"] = len(failedItems)
		_ = s.tasks.UpdateMetadataContext(ctx, taskID, metadata)
		if len(targetIDs) == 0 {
			metadata["success_count"] = 0
			_ = s.tasks.UpdateProgressContext(ctx, taskID, total, total, 0, len(failedItems))
			s.failEmbyTaskContext(ctx, taskID, metadata, 1, fmt.Errorf("全部媒体库刷新请求均提交失败"))
			metadata["conclusion"] = "全部媒体库刷新请求均提交失败"
			_ = s.tasks.UpdateMetadataContext(ctx, taskID, metadata)
			return
		}
	}
	submitMessage := "Emby 已接受刷新请求"
	if len(failedItems) > 0 {
		submitMessage = fmt.Sprintf("Emby 已接受 %d 个请求，%d 个提交失败", len(targetIDs), len(failedItems))
	}
	updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 1, "success", submitMessage, 10)
	deadline := time.NewTimer(s.pollTimeout)
	defer deadline.Stop()
	ticker := time.NewTicker(s.pollInterval)
	defer ticker.Stop()
	seenRunning := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-deadline.C:
			metadata["conclusion"] = "Emby 已接受请求，最终结果未能确认"
			updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 2, "unknown", "等待 Emby 终态超时", 10)
			_ = s.tasks.UpdateStatusContext(ctx, taskID, domain.TaskStatusUnknown)
			return
		case <-ticker.C:
			libs, err := s.ListLibraries(server.ID)
			if err != nil {
				metadata["last_poll_error"] = err.Error()
				_ = s.tasks.UpdateMetadataContext(ctx, taskID, metadata)
				continue
			}
			progress, running := refreshProgressForTargets(libs, targetIDs)
			if running {
				seenRunning = true
				updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 2, "running", "Emby 正在刷新媒体库", maxInt(10, int(progress)))
				continue
			}
			if seenRunning || allRefreshTargetsIdle(libs, targetIDs) {
				updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 2, "success", "Emby 刷新已结束", 95)
				updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 3, "success", "已确认刷新终态", 98)
				metadata["success_count"] = len(targetIDs)
				metadata["failed_count"] = len(failedItems)
				finalStatus := domain.TaskStatusSuccess
				conclusion := "Emby 媒体库刷新成功"
				if len(failedItems) > 0 {
					finalStatus = domain.TaskStatusPartialSuccess
					conclusion = fmt.Sprintf("媒体库刷新部分成功：%d 个成功，%d 个失败", len(targetIDs), len(failedItems))
				}
				metadata["conclusion"] = conclusion
				updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 4, "success", conclusion, 100)
				_ = s.tasks.UpdateProgressContext(ctx, taskID, total, total, len(targetIDs), len(failedItems))
				_ = s.tasks.UpdateStatusContext(ctx, taskID, finalStatus)
				return
			}
		}
	}
}

func refreshProgressForTargets(libs []EmbyVirtualFolderInfo, targetIDs map[string]struct{}) (float64, bool) {
	maxProgress := float64(0)
	running := false
	for _, lib := range libs {
		if _, ok := targetIDs[lib.ItemID]; !ok {
			continue
		}
		if lib.RefreshProgress > maxProgress {
			maxProgress = lib.RefreshProgress
		}
		status := strings.ToLower(lib.RefreshStatus)
		if lib.RefreshProgress > 0 && lib.RefreshProgress < 100 || (status != "" && status != "idle") {
			running = true
		}
	}
	return maxProgress, running
}

func allRefreshTargetsIdle(libs []EmbyVirtualFolderInfo, targetIDs map[string]struct{}) bool {
	matched := 0
	for _, lib := range libs {
		if _, ok := targetIDs[lib.ItemID]; !ok {
			continue
		}
		matched++
		if _, running := refreshProgressForTargets([]EmbyVirtualFolderInfo{lib}, targetIDs); running {
			return false
		}
	}
	return matched == len(targetIDs)
}
