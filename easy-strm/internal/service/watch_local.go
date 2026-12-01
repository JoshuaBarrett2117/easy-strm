package service

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"

	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
)

func (ws *WatchService) startLocalWatching(source *domain.MediaSource) error {
	ws.mu.Lock()
	defer ws.mu.Unlock()

	if _, ok := ws.localWatches[source.ID]; ok {
		return nil
	}

	if ws.watcher == nil {
		watcher, err := fsnotify.NewWatcher()
		if err != nil {
			return fmt.Errorf("创建 fsnotify watcher 失败: %v", err)
		}
		ws.watcher = watcher
		go ws.handleLocalEvents()
	}

	watchPath := resolveWatchPath(source)
	info, err := os.Stat(watchPath)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("目录不存在或不可访问: %s", watchPath)
	}

	directories, _, err := collectLocalWatchTree(watchPath)
	if err != nil {
		return fmt.Errorf("扫描监控目录失败: %s, error: %v", watchPath, err)
	}
	addedDirectories := make([]string, 0, len(directories))
	for _, directory := range directories {
		if err := ws.watcher.Add(directory); err != nil {
			for _, addedDirectory := range addedDirectories {
				_ = ws.watcher.Remove(addedDirectory)
			}
			return fmt.Errorf("添加监控目录失败: %s, error: %v", directory, err)
		}
		addedDirectories = append(addedDirectories, directory)
	}

	watchedDirs := make(map[string]struct{}, len(directories))
	for _, directory := range directories {
		watchedDirs[directory] = struct{}{}
	}
	ws.localWatches[source.ID] = &localWatchState{
		source:      source,
		debounce:    make(map[string]*time.Timer),
		watchedDirs: watchedDirs,
	}
	logger.Infof("[WatchService] local watch started: source_id=%d, directories=%d", source.ID, len(directories))
	return nil
}

func (ws *WatchService) handleLocalEvents() {
	for {
		select {
		case <-ws.stopCh:
			return
		case event, ok := <-ws.watcher.Events:
			if !ok {
				return
			}
			ws.processLocalEvent(event)
		case err, ok := <-ws.watcher.Errors:
			if !ok {
				return
			}
			logger.Errorf("[WatchService] fsnotify error: %v", err)
		}
	}
}

func (ws *WatchService) processLocalEvent(event fsnotify.Event) {
	if event.Op&fsnotify.Create == 0 && event.Op&fsnotify.Write == 0 {
		return
	}

	filePath := event.Name
	ws.mu.RLock()
	var matchedState *localWatchState
	for _, state := range ws.localWatches {
		if isPathWithin(resolveWatchPath(state.source), filePath) {
			matchedState = state
			break
		}
	}
	ws.mu.RUnlock()

	if matchedState == nil {
		return
	}
	if info, err := os.Stat(filePath); err == nil && info.IsDir() {
		ws.registerLocalDirectoryTree(matchedState.source.ID, filePath)
		return
	}
	if !videoExtensions[strings.ToLower(filepath.Ext(filePath))] {
		return
	}

	ws.scheduleLocalFile(matchedState, filePath)
}

func isPathWithin(root, target string) bool {
	relative, err := filepath.Rel(filepath.Clean(root), filepath.Clean(target))
	if err != nil {
		return false
	}
	return relative == "." || (relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)))
}

func (ws *WatchService) registerLocalDirectoryTree(sourceID int, root string) {
	directories, videos, err := collectLocalWatchTree(root)
	if err != nil {
		logger.Warnf("[WatchService] scan new local directory failed: source_id=%d, path=%s, error=%v", sourceID, root, err)
		return
	}

	ws.mu.Lock()
	state, exists := ws.localWatches[sourceID]
	if !exists || ws.watcher == nil {
		ws.mu.Unlock()
		return
	}
	for _, directory := range directories {
		if _, exists := state.watchedDirs[directory]; exists {
			continue
		}
		if err := ws.watcher.Add(directory); err != nil {
			logger.Warnf("[WatchService] add new local directory failed: source_id=%d, path=%s, error=%v", sourceID, directory, err)
			continue
		}
		state.watchedDirs[directory] = struct{}{}
	}
	ws.mu.Unlock()

	for _, video := range videos {
		ws.scheduleLocalFile(state, video)
	}
}

func (ws *WatchService) scheduleLocalFile(state *localWatchState, filePath string) {
	if state == nil {
		return
	}
	source := state.source
	state.debounceMu.Lock()
	if timer, exists := state.debounce[filePath]; exists {
		timer.Stop()
	}
	state.debounce[filePath] = time.AfterFunc(defaultDebounceInterval, func() {
		state.debounceMu.Lock()
		delete(state.debounce, filePath)
		state.debounceMu.Unlock()
		ws.processNewLocalFile(source, filePath)
	})
	state.debounceMu.Unlock()
}

func (ws *WatchService) processNewLocalFile(source *domain.MediaSource, filePath string) {
	info, err := os.Stat(filePath)
	if err != nil || info.IsDir() {
		return
	}
	if !source.AutoOrganize {
		return
	}

	organizeSourcePath, organizeFileID, err := buildLocalWatchOrganizeTarget(source, filePath)
	if err != nil {
		logger.Warnf("[WatchService] build local watch organize target failed: source_id=%d, file=%s, error=%v", source.ID, filePath, err)
		return
	}

	ws.triggerAutoOrganize(source, organizeSourcePath, []string{organizeFileID})
}
