package service

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	driver "github.com/SheltonZhu/115driver/pkg/driver"

	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
)

func (ws *WatchService) startCloud115Watching(source *domain.MediaSource) error {
	ws.mu.Lock()
	defer ws.mu.Unlock()

	if _, ok := ws.cloud115Watches[source.ID]; ok {
		return nil
	}
	if source.Cloud115ID == nil {
		return fmt.Errorf("115 媒体源未关联账号: source_id=%d", source.ID)
	}

	interval := source.WatchInterval
	if interval < defaultCloud115MinInterval {
		interval = defaultCloud115MinInterval
	}

	knownFiles, err := ws.fetchCloud115FileSet(source)
	if err != nil {
		return fmt.Errorf("初始化115监控目录失败: %w", err)
	}

	state := &cloud115WatchState{
		source:     source,
		ticker:     time.NewTicker(time.Duration(interval) * time.Second),
		stopCh:     make(chan struct{}),
		knownFiles: knownFiles,
	}
	ws.cloud115Watches[source.ID] = state
	go ws.cloud115PollLoop(state)
	logger.Infof("[WatchService] cloud115 watch started: source_id=%d, known_files=%d, interval=%d", source.ID, len(knownFiles), interval)
	return nil
}

func (ws *WatchService) cloud115PollLoop(state *cloud115WatchState) {
	for {
		select {
		case <-state.stopCh:
			return
		case <-ws.stopCh:
			return
		case <-state.ticker.C:
			ws.pollCloud115Directory(state)
		}
	}
}

func (ws *WatchService) pollCloud115Directory(state *cloud115WatchState) {
	source := state.source
	latestSource, err := ws.mediaSourceService.GetByID(source.ID)
	if err != nil || latestSource == nil {
		return
	}
	if !latestSource.Enabled || !latestSource.WatchEnabled {
		ws.StopWatching(source.ID)
		return
	}

	currentFiles, err := ws.fetchCloud115FileSet(latestSource)
	if err != nil {
		logger.Warnf("[WatchService] poll cloud115 files failed: source_id=%d, error=%v", source.ID, err)
		return
	}

	newFiles := findNewCloud115FileIDs(state.knownFiles, currentFiles)
	state.knownFiles = currentFiles

	if len(newFiles) == 0 || !latestSource.AutoOrganize {
		return
	}
	ws.triggerAutoOrganize(latestSource, resolveWatchPath(latestSource), newFiles)
}

func (ws *WatchService) fetchCloud115FileSet(source *domain.MediaSource) (map[string]cloud115WatchFile, error) {
	if ws.cloud115DAO == nil || ws.client == nil {
		return nil, fmt.Errorf("115 监控依赖未初始化")
	}
	if source.Cloud115ID == nil {
		return nil, fmt.Errorf("未关联 115 账号")
	}

	cloud115, err := ws.cloud115DAO.GetByID(*source.Cloud115ID)
	if err != nil || cloud115 == nil {
		return nil, fmt.Errorf("115 账号不存在: cloud115_id=%d", *source.Cloud115ID)
	}

	cidStr := resolveWatchPath(source)
	if cidStr == "" || cidStr == "/" {
		cidStr = "0"
	} else if strings.HasPrefix(cidStr, "/") {
		cidStr, err = ws.client.GetCIDByPath(cidStr, cloud115.ID, cloud115.Cookie)
		if err != nil {
			return nil, fmt.Errorf("解析 115 监控目录失败: %v", err)
		}
	}
	cid, err := strconv.Atoi(cidStr)
	if err != nil {
		return nil, fmt.Errorf("115 监控目录解析结果无效")
	}

	fileSet, err := collectCloud115VideoFileSet(cid, func(currentCID, offset, limit int) (*driver.FileListResp, error) {
		return ws.client.GetFileList(currentCID, 1, offset, limit, cloud115.ID, cloud115.Cookie)
	})
	if err != nil {
		return nil, fmt.Errorf("获取 115 文件列表失败: %v", err)
	}
	return fileSet, nil
}
