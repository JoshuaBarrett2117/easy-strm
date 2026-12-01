package service

import (
	"context"
	"encoding/json"
	"fmt"
	_ "image/png"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"

	"github.com/google/uuid"
	_ "golang.org/x/image/webp"
)

// GetStrmAssistantStatus 检测神医助手以及可触发的计划任务。
func (s *EmbyManagementService) GetStrmAssistantStatus(serverID int) (map[string]interface{}, error) {
	server, err := s.requireServer(serverID)
	if err != nil {
		return nil, err
	}
	var plugins []map[string]interface{}
	if err = s.requestJSON(server, http.MethodGet, "/emby/Plugins", nil, nil, &plugins); err != nil {
		return nil, err
	}
	var scheduled []map[string]interface{}
	if err = s.requestJSON(server, http.MethodGet, "/emby/ScheduledTasks", nil, nil, &scheduled); err != nil {
		return nil, err
	}
	installed := false
	version := ""
	for _, plugin := range plugins {
		name := strings.ToLower(fmt.Sprint(plugin["Name"]))
		if strings.Contains(name, "strm assistant") || strings.Contains(name, "strmassistant") || strings.Contains(name, "神医") {
			installed = true
			version = fmt.Sprint(plugin["Version"])
			break
		}
	}
	capabilities := map[string]interface{}{}
	for _, action := range []string{"media_info", "subtitle_scan", "metadata_refresh"} {
		id, name := findStrmTask(scheduled, action)
		capabilities[action] = map[string]interface{}{"available": id != "", "task_id": id, "task_name": name}
	}
	mediaInfo, _ := capabilities["media_info"].(map[string]interface{})
	mediaInfoTaskID := fmt.Sprint(mediaInfo["task_id"])
	capabilities[strmScanCaptureAction] = map[string]interface{}{
		"available": mediaInfoTaskID != "", "task_id": mediaInfoTaskID,
		"task_name": "扫描 STRM 并提取视频封面", "requires_library": true,
		"requirement": "需在 Emby 媒体库中启用 Image Capture，并确保神医助手 Library Scope 包含所选媒体库；计划任务可能同时处理插件配置范围内的其他媒体库。",
	}
	return map[string]interface{}{"installed": installed, "version": version, "available": installed, "capabilities": capabilities, "install_url": "https://github.com/sjtuross/StrmAssistant/wiki", "message": map[bool]string{true: "神医助手已安装", false: "当前 Emby 未检测到神医助手（StrmAssistant）。以下功能依赖该插件，未安装时不会生效。"}[installed]}, nil
}

// StartStrmAssistantTask 触发并跟踪神医助手计划任务。
func (s *EmbyManagementService) StartStrmAssistantTask(serverID int, action, libraryID string) (string, error) {
	return s.StartStrmAssistantTaskWithOptions(serverID, action, libraryID, false)
}

// StartStrmAssistantTaskWithOptions 触发神医助手任务，并可在 STRM 截图前自动配置依赖项。
func (s *EmbyManagementService) StartStrmAssistantTaskWithOptions(serverID int, action, libraryID string, autoConfigure bool) (string, error) {
	return s.StartStrmAssistantTaskContext(context.Background(), serverID, action, libraryID, autoConfigure)
}

// StartStrmAssistantTaskContext 保留扫描及截图后台任务的 HTTP 关联标识。
func (s *EmbyManagementService) StartStrmAssistantTaskContext(parent context.Context, serverID int, action, libraryID string, autoConfigure bool) (string, error) {
	server, err := s.requireServer(serverID)
	if err != nil {
		return "", err
	}
	status, err := s.GetStrmAssistantStatus(serverID)
	if err != nil {
		return "", err
	}
	if installed, _ := status["installed"].(bool); !installed {
		return "", fmt.Errorf("当前 Emby 未安装神医助手")
	}
	if action == strmScanCaptureAction && strings.TrimSpace(libraryID) == "" {
		return "", fmt.Errorf("扫描 STRM 并提取视频封面必须选择媒体库")
	}
	capabilities, _ := status["capabilities"].(map[string]interface{})
	capability, ok := capabilities[action].(map[string]interface{})
	if !ok {
		return "", fmt.Errorf("不支持的神医助手操作：%s", action)
	}
	remoteID := fmt.Sprint(capability["task_id"])
	if remoteID == "" {
		return "", fmt.Errorf("神医助手未提供所选计划任务")
	}
	metadata := taskMetadata(server, action, libraryID)
	if action == strmScanCaptureAction {
		var libraries []EmbyVirtualFolderInfo
		if err = s.requestJSON(server, http.MethodGet, "/emby/Library/VirtualFolders", nil, nil, &libraries); err != nil {
			return "", fmt.Errorf("读取 Emby 媒体库失败: %w", err)
		}
		libraryName := ""
		for _, library := range libraries {
			if library.ItemID == libraryID {
				libraryName = library.Name
				break
			}
		}
		if libraryName == "" {
			return "", fmt.Errorf("所选 Emby 媒体库不存在")
		}
		metadata["library_id"] = libraryID
		metadata["library_name"] = libraryName
		metadata["target"] = libraryName
	}
	metadata["remote_task_id"] = remoteID
	metadata["current_step"] = "等待执行"
	metadata["steps"] = buildEmbySteps("检测插件与计划任务", "提交神医助手任务", "跟踪计划任务进度", "收集结束状态", "写入执行结论")
	taskName := "神医助手任务"
	if action == strmScanCaptureAction {
		taskName = "扫描 STRM 并提取视频封面"
		metadata["auto_configure"] = autoConfigure
		metadata["steps"] = buildEmbySteps("检测神医助手与媒体库", "读取 Image Capture 与 Library Scope", "启用媒体库 Image Capture", "合并神医助手 Library Scope", "回读并核验配置", "提交 Emby 媒体库扫描", "等待 STRM 扫描完成", "统计 STRM 与现有封面", "提交视频截图任务", "跟踪截图任务进度", "回读封面覆盖结果", "写入执行结论")
	}
	taskID := "emby-plugin-" + uuid.NewString()
	if err = s.tasks.CreateContext(parent, taskID, string(domain.TaskTypeEmbyPlugin), taskName); err != nil {
		return "", err
	}
	ctx, cancel := context.WithCancel(logger.WithTaskID(context.WithoutCancel(parent), taskID))
	_ = s.tasks.UpdateMetadataContext(ctx, taskID, metadata)
	s.tasks.RegisterCancel(taskID, cancel)
	if action == strmScanCaptureAction {
		go s.runStrmScanCaptureTask(ctx, taskID, server, remoteID, libraryID, autoConfigure, metadata)
	} else {
		go s.runPluginTask(ctx, taskID, server, remoteID, libraryID, metadata)
	}
	return taskID, nil
}

func (s *EmbyManagementService) runStrmScanCaptureTask(ctx context.Context, taskID string, server *domain.EmbyServer, remoteID, libraryID string, autoConfigure bool, metadata map[string]interface{}) {
	defer s.tasks.RemoveCancel(taskID)
	_ = s.tasks.UpdateStatusContext(ctx, taskID, domain.TaskStatusRunning)
	updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 0, "success", "已检测到神医助手媒体信息提取任务", 3)
	if autoConfigure {
		if err := s.configureStrmCaptureDependencies(ctx, server, libraryID, taskID, metadata); err != nil {
			s.failEmbyTaskContext(ctx, taskID, metadata, 4, err)
			return
		}
	} else {
		for index := 1; index <= 4; index++ {
			updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, index, "skipped", "未请求自动配置，沿用现有 Emby 与神医助手设置", 8)
		}
	}
	updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 5, "running", "正在提交媒体库扫描", 10)
	if err := s.requestJSON(server, http.MethodPost, "/emby/Items/"+url.PathEscape(libraryID)+"/Refresh", nil, nil, nil); err != nil {
		s.failEmbyTaskContext(ctx, taskID, metadata, 5, err)
		return
	}
	updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 5, "success", "Emby 已接受媒体库扫描请求", 15)
	if unknown, err := s.waitForLibraryIdle(ctx, server, libraryID, func(progress int) {
		updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 6, "running", "Emby 正在扫描 STRM 文件", maxInt(15, minInt(45, 15+progress*30/100)))
	}); err != nil {
		if ctx.Err() != nil {
			return
		}
		s.failEmbyTaskContext(ctx, taskID, metadata, 6, err)
		return
	} else if unknown {
		s.finishUnknownTask(ctx, taskID, metadata, 6, "Emby 已接受媒体库扫描，但未能确认扫描终态")
		return
	}
	updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 6, "success", "媒体库扫描已结束", 45)
	strmTotal, coveredBefore, err := s.getStrmCoverStats(server, libraryID)
	if err != nil {
		s.failEmbyTaskContext(ctx, taskID, metadata, 7, err)
		return
	}
	metadata["strm_count"] = strmTotal
	metadata["covered_before"] = coveredBefore
	_ = s.tasks.UpdateMetadataContext(ctx, taskID, metadata)
	updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 7, "success", fmt.Sprintf("发现 %d 个 STRM 视频，其中 %d 个已有主图", strmTotal, coveredBefore), 50)
	if strmTotal == 0 {
		metadata["covered_after"] = 0
		metadata["generated_cover_count"] = 0
		metadata["conclusion"] = "媒体库扫描完成，未发现 STRM 视频"
		updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 11, "success", metadata["conclusion"].(string), 100)
		_ = s.tasks.UpdateStatusContext(ctx, taskID, domain.TaskStatusSuccess)
		return
	}
	updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 8, "running", "正在提交神医助手媒体信息与视频截图任务", 52)
	query := url.Values{"LibraryId": {libraryID}}
	if err = s.requestJSON(server, http.MethodPost, "/emby/ScheduledTasks/Running/"+url.PathEscape(remoteID), query, nil, nil); err != nil {
		s.failEmbyTaskContext(ctx, taskID, metadata, 8, err)
		return
	}
	updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 8, "success", "神医助手已接受视频截图任务", 55)
	if unknown, err := s.waitForScheduledTask(ctx, server, remoteID, func(progress int) {
		updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 9, "running", "神医助手正在提取媒体信息并生成缺失封面", maxInt(55, minInt(90, 55+progress*35/100)))
	}); err != nil {
		if ctx.Err() != nil {
			return
		}
		s.failEmbyTaskContext(ctx, taskID, metadata, 9, err)
		return
	} else if unknown {
		s.finishUnknownTask(ctx, taskID, metadata, 9, "神医助手已接受视频截图任务，但未能确认最终结果")
		return
	}
	updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 9, "success", "神医助手视频截图任务已结束", 92)
	strmAfter, coveredAfter, err := s.getStrmCoverStats(server, libraryID)
	if err != nil {
		s.failEmbyTaskContext(ctx, taskID, metadata, 10, err)
		return
	}
	generated := maxInt(0, coveredAfter-coveredBefore)
	metadata["strm_count"] = strmAfter
	metadata["covered_after"] = coveredAfter
	metadata["generated_cover_count"] = generated
	missing := maxInt(0, strmAfter-coveredAfter)
	metadata["missing_cover_count"] = missing
	updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 10, "success", fmt.Sprintf("回读确认 %d/%d 个 STRM 视频已有主图", coveredAfter, strmAfter), 98)
	metadata["conclusion"] = fmt.Sprintf("STRM 扫描与截图任务已完成：共 %d 个 STRM 视频，新增 %d 个主图，仍有 %d 个缺少主图", strmAfter, generated, missing)
	updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 11, "success", metadata["conclusion"].(string), 100)
	_ = s.tasks.UpdateProgressContext(ctx, taskID, strmAfter, strmAfter, coveredAfter, missing)
	if missing == 0 {
		_ = s.tasks.UpdateStatusContext(ctx, taskID, domain.TaskStatusSuccess)
	} else if coveredAfter > 0 {
		_ = s.tasks.UpdateStatusContext(ctx, taskID, domain.TaskStatusPartialSuccess)
	} else {
		_ = s.tasks.SetErrorContext(ctx, taskID, "神医助手任务已结束，但所选媒体库仍没有 STRM 视频主图；请检查 Image Capture、Library Scope 与 ffmpeg 配置")
	}
}

func (s *EmbyManagementService) configureStrmCaptureDependencies(ctx context.Context, server *domain.EmbyServer, libraryID, taskID string, metadata map[string]interface{}) error {
	updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 1, "running", "正在读取媒体库与神医助手截图配置", 4)
	libraries, err := s.listLibrariesByServer(server)
	if err != nil {
		return fmt.Errorf("读取媒体库 Image Capture 配置失败: %w", err)
	}
	var library *EmbyVirtualFolderInfo
	for index := range libraries {
		if libraries[index].ItemID == libraryID {
			library = &libraries[index]
			break
		}
	}
	if library == nil {
		return fmt.Errorf("所选 Emby 媒体库不存在")
	}
	pluginObject, pageID, err := s.readStrmAssistantMediaInfoOptions(server)
	if err != nil {
		return err
	}
	updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 1, "success", "已读取 Image Capture 与 Library Scope", 6)

	updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 2, "running", "正在启用媒体库 Image Capture", 7)
	libraryChanged, err := enableLibraryImageCapture(library.CollectionType, library.LibraryOptions)
	if err != nil {
		return err
	}
	if libraryChanged {
		paths := make([]map[string]string, 0, len(library.Locations))
		for _, location := range library.Locations {
			paths = append(paths, map[string]string{"Path": location})
		}
		body := map[string]interface{}{
			"Id": library.ItemID, "Name": library.Name, "CollectionType": library.CollectionType,
			"Paths": paths, "LibraryOptions": library.LibraryOptions,
		}
		query := url.Values{"name": {library.Name}, "refreshLibrary": {"false"}}
		if err = s.requestJSON(server, http.MethodPost, "/emby/Library/VirtualFolders/LibraryOptions", query, body, nil); err != nil {
			return fmt.Errorf("启用媒体库 Image Capture 失败: %w", err)
		}
	}
	imageMessage := "媒体库 Image Capture 已启用"
	if !libraryChanged {
		imageMessage = "媒体库 Image Capture 已处于启用状态"
	}
	metadata["image_capture_changed"] = libraryChanged
	updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 2, "success", imageMessage, 8)

	updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 3, "running", "正在合并神医助手 Library Scope", 9)
	scopeChanged := mergeStrmAssistantLibraryScope(pluginObject, libraryID)
	if scopeChanged {
		if err = s.saveStrmAssistantMediaInfoOptions(server, pageID, pluginObject); err != nil {
			return err
		}
	}
	scopeMessage := "神医助手 Library Scope 已包含所选媒体库"
	if strings.TrimSpace(fmt.Sprint(pluginObject["LibraryScope"])) == "" {
		scopeMessage = "神医助手 Library Scope 为空，已覆盖全部媒体库"
	} else if !scopeChanged {
		scopeMessage = "神医助手 Library Scope 已包含所选媒体库，无需修改"
	}
	metadata["library_scope_changed"] = scopeChanged
	updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 3, "success", scopeMessage, 10)

	updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 4, "running", "正在回读并核验配置", 11)
	verifiedLibraries, err := s.listLibrariesByServer(server)
	if err != nil {
		return fmt.Errorf("回读媒体库配置失败: %w", err)
	}
	verifiedImageCapture := false
	for index := range verifiedLibraries {
		if verifiedLibraries[index].ItemID == libraryID {
			verifiedImageCapture = libraryImageCaptureEnabled(verifiedLibraries[index].CollectionType, verifiedLibraries[index].LibraryOptions)
			break
		}
	}
	if !verifiedImageCapture {
		return fmt.Errorf("回读核验失败：媒体库 Image Capture 未生效")
	}
	verifiedPlugin, _, err := s.readStrmAssistantMediaInfoOptions(server)
	if err != nil {
		return fmt.Errorf("回读神医助手 Library Scope 失败: %w", err)
	}
	if !scopeIncludesLibrary(fmt.Sprint(verifiedPlugin["LibraryScope"]), libraryID) {
		return fmt.Errorf("回读核验失败：神医助手 Library Scope 未包含所选媒体库")
	}
	metadata["configuration_verified"] = true
	updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 4, "success", "Image Capture 与 Library Scope 已回读确认生效", 12)
	return nil
}

func (s *EmbyManagementService) listLibrariesByServer(server *domain.EmbyServer) ([]EmbyVirtualFolderInfo, error) {
	libraries := make([]EmbyVirtualFolderInfo, 0)
	err := s.requestJSON(server, http.MethodGet, "/emby/Library/VirtualFolders", nil, nil, &libraries)
	return libraries, err
}

func enableLibraryImageCapture(collectionType string, options map[string]interface{}) (bool, error) {
	typeOptions, ok := options["TypeOptions"].([]interface{})
	if !ok {
		return false, fmt.Errorf("媒体库未返回可修改的 TypeOptions")
	}
	targets := imageCaptureTypes(collectionType)
	matched := false
	changed := false
	for _, raw := range typeOptions {
		item, itemOK := raw.(map[string]interface{})
		if !itemOK || !targets[fmt.Sprint(item["Type"])] {
			continue
		}
		matched = true
		fetchers := interfaceStringSlice(item["ImageFetchers"])
		if !containsString(fetchers, "Image Capture") {
			item["ImageFetchers"] = append(fetchers, "Image Capture")
			changed = true
		}
		order := interfaceStringSlice(item["ImageFetcherOrder"])
		if !containsString(order, "Image Capture") {
			item["ImageFetcherOrder"] = append(order, "Image Capture")
			changed = true
		}
	}
	if !matched {
		return false, fmt.Errorf("媒体库没有适用的视频类型，无法启用 Image Capture")
	}
	return changed, nil
}

func libraryImageCaptureEnabled(collectionType string, options map[string]interface{}) bool {
	typeOptions, _ := options["TypeOptions"].([]interface{})
	targets := imageCaptureTypes(collectionType)
	matched := false
	for _, raw := range typeOptions {
		item, ok := raw.(map[string]interface{})
		if !ok || !targets[fmt.Sprint(item["Type"])] {
			continue
		}
		matched = true
		if !containsString(interfaceStringSlice(item["ImageFetchers"]), "Image Capture") {
			return false
		}
	}
	return matched
}

func imageCaptureTypes(collectionType string) map[string]bool {
	switch strings.ToLower(collectionType) {
	case "tvshows":
		return map[string]bool{"Episode": true}
	case "movies":
		return map[string]bool{"Movie": true}
	case "homevideos":
		return map[string]bool{"Video": true}
	case "music", "musicvideos":
		return map[string]bool{"MusicVideo": true}
	default:
		return map[string]bool{"Episode": true, "Movie": true}
	}
}

func (s *EmbyManagementService) readStrmAssistantMediaInfoOptions(server *domain.EmbyServer) (map[string]interface{}, string, error) {
	query := url.Values{"PageId": {"63c322:MediaInfoExtractPageView"}, "ClientLocale": {"zh-CN"}}
	var view map[string]interface{}
	if err := s.requestJSON(server, http.MethodGet, "/emby/UI/View", query, nil, &view); err != nil {
		return nil, "", fmt.Errorf("读取神医助手 Library Scope 失败：当前 Emby 凭据无法访问插件配置接口: %w", err)
	}
	container, _ := view["EditObjectContainer"].(map[string]interface{})
	object, _ := container["Object"].(map[string]interface{})
	if object == nil {
		return nil, "", fmt.Errorf("神医助手配置接口未返回 MediaInfoExtractOptions")
	}
	pageID := strings.TrimSpace(fmt.Sprint(view["PageId"]))
	if pageID == "" {
		pageID = "63c322:MediaInfoExtractPageView"
	}
	return object, pageID, nil
}

func (s *EmbyManagementService) saveStrmAssistantMediaInfoOptions(server *domain.EmbyServer, pageID string, object map[string]interface{}) error {
	data, err := json.Marshal(object)
	if err != nil {
		return err
	}
	body := map[string]interface{}{
		"PageId": pageID, "CommandId": "PageSave", "Data": string(data),
		"ItemId": nil, "ClientLocale": "zh-CN",
	}
	var result map[string]interface{}
	if err = s.requestJSON(server, http.MethodPost, "/emby/UI/Command", nil, body, &result); err != nil {
		return fmt.Errorf("保存神医助手 Library Scope 失败: %w", err)
	}
	return nil
}

func mergeStrmAssistantLibraryScope(object map[string]interface{}, libraryID string) bool {
	scope := strings.TrimSpace(fmt.Sprint(object["LibraryScope"]))
	changed := false
	if scope != "" && !scopeIncludesLibrary(scope, libraryID) {
		parts := splitScope(scope)
		object["LibraryScope"] = strings.Join(append(parts, libraryID), ",")
		changed = true
	}
	if enabled, exists := object["EnableImageCapture"].(bool); exists && !enabled {
		object["EnableImageCapture"] = true
		changed = true
	}
	return changed
}

func scopeIncludesLibrary(scope, libraryID string) bool {
	if strings.TrimSpace(scope) == "" {
		return true
	}
	return containsString(splitScope(scope), libraryID)
}

func splitScope(scope string) []string {
	parts := make([]string, 0)
	for _, value := range strings.Split(scope, ",") {
		if trimmed := strings.TrimSpace(value); trimmed != "" && !containsString(parts, trimmed) {
			parts = append(parts, trimmed)
		}
	}
	return parts
}

func interfaceStringSlice(value interface{}) []string {
	result := make([]string, 0)
	switch items := value.(type) {
	case []interface{}:
		for _, item := range items {
			result = append(result, fmt.Sprint(item))
		}
	case []string:
		result = append(result, items...)
	}
	return result
}

func containsString(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}

func (s *EmbyManagementService) runPluginTask(ctx context.Context, taskID string, server *domain.EmbyServer, remoteID, libraryID string, metadata map[string]interface{}) {
	defer s.tasks.RemoveCancel(taskID)
	_ = s.tasks.UpdateStatusContext(ctx, taskID, domain.TaskStatusRunning)
	updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 0, "success", "已检测到神医助手计划任务", 5)
	query := url.Values{}
	if libraryID != "" {
		query.Set("LibraryId", libraryID)
	}
	if err := s.requestJSON(server, http.MethodPost, "/emby/ScheduledTasks/Running/"+url.PathEscape(remoteID), query, nil, nil); err != nil {
		s.failEmbyTaskContext(ctx, taskID, metadata, 1, err)
		return
	}
	updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 1, "success", "任务已提交", 10)
	deadline := time.NewTimer(s.pollTimeout)
	defer deadline.Stop()
	ticker := time.NewTicker(s.pollInterval)
	defer ticker.Stop()
	seenRunning := false
	idlePolls := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-deadline.C:
			metadata["conclusion"] = "Emby 已接受请求，最终结果未能确认"
			_ = s.tasks.UpdateMetadataContext(ctx, taskID, metadata)
			_ = s.tasks.UpdateStatusContext(ctx, taskID, domain.TaskStatusUnknown)
			return
		case <-ticker.C:
			var scheduled []map[string]interface{}
			if err := s.requestJSON(server, http.MethodGet, "/emby/ScheduledTasks", nil, nil, &scheduled); err != nil {
				continue
			}
			remote := findScheduledTaskByID(scheduled, remoteID)
			if remote == nil {
				continue
			}
			state := strings.ToLower(fmt.Sprint(remote["State"]))
			progress := numberToInt(remote["CurrentProgressPercentage"])
			if state == "running" {
				seenRunning = true
				idlePolls = 0
				updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 2, "running", "神医助手正在执行", maxInt(10, progress))
				continue
			}
			idlePolls++
			if seenRunning || idlePolls >= 2 {
				lastResult, _ := remote["LastExecutionResult"].(map[string]interface{})
				resultStatus := strings.ToLower(fmt.Sprint(lastResult["Status"]))
				errorMessage := nullableString(lastResult["ErrorMessage"])
				if resultStatus == "failed" || errorMessage != "" {
					if errorMessage == "" {
						errorMessage = "神医助手任务执行失败"
					}
					s.failEmbyTaskContext(ctx, taskID, metadata, 3, fmt.Errorf("%s", errorMessage))
					return
				}
				updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 2, "success", "计划任务执行结束", 95)
				updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 3, "success", "已取得 Emby 执行结论", 98)
				metadata["conclusion"] = "神医助手任务执行成功"
				updateEmbyTaskStepContext(ctx, s.tasks, taskID, metadata, 4, "success", "执行成功", 100)
				_ = s.tasks.UpdateStatusContext(ctx, taskID, domain.TaskStatusSuccess)
				return
			}
		}
	}
}

func (s *EmbyManagementService) waitForLibraryIdle(ctx context.Context, server *domain.EmbyServer, libraryID string, onProgress func(int)) (bool, error) {
	deadline := time.NewTimer(s.pollTimeout)
	defer deadline.Stop()
	ticker := time.NewTicker(s.pollInterval)
	defer ticker.Stop()
	seenRunning := false
	idlePolls := 0
	for {
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-deadline.C:
			return true, nil
		case <-ticker.C:
			var libraries []EmbyVirtualFolderInfo
			if err := s.requestJSON(server, http.MethodGet, "/emby/Library/VirtualFolders", nil, nil, &libraries); err != nil {
				continue
			}
			found := false
			running := false
			progress := 0
			for _, library := range libraries {
				if library.ItemID != libraryID {
					continue
				}
				found = true
				progress = numberToInt(library.RefreshProgress)
				status := strings.ToLower(library.RefreshStatus)
				running = library.RefreshProgress > 0 && library.RefreshProgress < 100 || status != "" && status != "idle"
				break
			}
			if !found {
				return false, fmt.Errorf("Emby 扫描期间未找到目标媒体库")
			}
			if running {
				seenRunning = true
				idlePolls = 0
				onProgress(progress)
				continue
			}
			idlePolls++
			if seenRunning || idlePolls >= 2 {
				return false, nil
			}
		}
	}
}

func (s *EmbyManagementService) waitForScheduledTask(ctx context.Context, server *domain.EmbyServer, remoteID string, onProgress func(int)) (bool, error) {
	deadline := time.NewTimer(s.pollTimeout)
	defer deadline.Stop()
	ticker := time.NewTicker(s.pollInterval)
	defer ticker.Stop()
	seenRunning := false
	idlePolls := 0
	for {
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-deadline.C:
			return true, nil
		case <-ticker.C:
			var scheduled []map[string]interface{}
			if err := s.requestJSON(server, http.MethodGet, "/emby/ScheduledTasks", nil, nil, &scheduled); err != nil {
				continue
			}
			remote := findScheduledTaskByID(scheduled, remoteID)
			if remote == nil {
				continue
			}
			state := strings.ToLower(fmt.Sprint(remote["State"]))
			if state == "running" {
				seenRunning = true
				idlePolls = 0
				onProgress(numberToInt(remote["CurrentProgressPercentage"]))
				continue
			}
			idlePolls++
			if !seenRunning && idlePolls < 2 {
				continue
			}
			lastResult, _ := remote["LastExecutionResult"].(map[string]interface{})
			resultStatus := strings.ToLower(fmt.Sprint(lastResult["Status"]))
			errorMessage := nullableString(lastResult["ErrorMessage"])
			if resultStatus == "failed" || resultStatus == "cancelled" || errorMessage != "" {
				if errorMessage == "" {
					errorMessage = "神医助手任务执行失败，状态：" + resultStatus
				}
				return false, fmt.Errorf("%s", errorMessage)
			}
			return false, nil
		}
	}
}

func (s *EmbyManagementService) getStrmCoverStats(server *domain.EmbyServer, libraryID string) (int, int, error) {
	totalSTRM := 0
	covered := 0
	startIndex := 0
	const pageSize = 1000
	for {
		query := url.Values{
			"ParentId": {libraryID}, "Recursive": {"true"}, "IncludeItemTypes": {"Movie,Episode,Video"},
			"Fields": {"Path,ImageTags"}, "StartIndex": {strconv.Itoa(startIndex)}, "Limit": {strconv.Itoa(pageSize)},
		}
		var response struct {
			Items []struct {
				Path            string            `json:"Path"`
				PrimaryImageTag string            `json:"PrimaryImageTag"`
				ImageTags       map[string]string `json:"ImageTags"`
			} `json:"Items"`
			TotalRecordCount int `json:"TotalRecordCount"`
		}
		if err := s.requestJSON(server, http.MethodGet, "/emby/Items", query, nil, &response); err != nil {
			return 0, 0, fmt.Errorf("回读 STRM 封面状态失败: %w", err)
		}
		for _, item := range response.Items {
			if !strings.HasSuffix(strings.ToLower(strings.TrimSpace(item.Path)), ".strm") {
				continue
			}
			totalSTRM++
			if item.PrimaryImageTag != "" || item.ImageTags["Primary"] != "" {
				covered++
			}
		}
		startIndex += len(response.Items)
		if len(response.Items) == 0 || startIndex >= response.TotalRecordCount {
			break
		}
	}
	return totalSTRM, covered, nil
}

func (s *EmbyManagementService) finishUnknownTask(ctx context.Context, taskID string, metadata map[string]interface{}, step int, conclusion string) {
	metadata["conclusion"] = conclusion
	steps, _ := metadata["steps"].([]map[string]interface{})
	if step >= 0 && step < len(steps) {
		steps[step]["status"] = "unknown"
		steps[step]["message"] = conclusion
	}
	metadata["current_step"] = conclusion
	_ = s.tasks.UpdateMetadataContext(ctx, taskID, metadata)
	_ = s.tasks.UpdateStatusContext(ctx, taskID, domain.TaskStatusUnknown)
}

func findStrmTask(tasks []map[string]interface{}, action string) (string, string) {
	keywords := map[string][]string{"media_info": {"media info", "mediainfo", "媒体信息"}, "subtitle_scan": {"subtitle", "字幕"}, "metadata_refresh": {"metadata", "元数据"}}[action]
	for _, task := range tasks {
		name := strings.ToLower(fmt.Sprint(task["Name"]))
		category := strings.ToLower(fmt.Sprint(task["Category"]))
		combined := name + " " + category
		if !strings.Contains(combined, "strm") && !strings.Contains(combined, "神医") {
			continue
		}
		for _, keyword := range keywords {
			if strings.Contains(combined, strings.ToLower(keyword)) {
				return fmt.Sprint(task["Id"]), fmt.Sprint(task["Name"])
			}
		}
	}
	return "", ""
}

func findScheduledTaskByID(tasks []map[string]interface{}, id string) map[string]interface{} {
	for _, task := range tasks {
		if fmt.Sprint(task["Id"]) == id {
			return task
		}
	}
	return nil
}
