package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	neturl "net/url"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"

	driver "github.com/SheltonZhu/115driver/pkg/driver"
)

// shareCodeRe 用于从115分享链接中提取shareCode
// 匹配模式：115.com/s/{shareCode} 或 115cdn.com/s/{shareCode}
var shareCodeRe = regexp.MustCompile(`(?:115cdn\.com|115\.com)/s/(\w+)`)

// isMaskedSharePath 识别被连续星号替换的分享名称，兼容已保存的多层路径。
func isMaskedSharePath(name string) bool {
	return strings.Contains(name, "**") || strings.Contains(name, "＊＊")
}

// ParseShareLink 解析115分享链接，获取分享文件列表
// 采用两步策略：
//  1. 正则提取URL中的shareCode（密码可从URL query参数或password参数获取）
//  2. 通过 Cloud115Client.GetShareSnap 调用 115 官方接口
//     GET https://115cdn.com/webapi/share/snap（query传参 + Referer头，由115driver封装）
//
// 成功后将结果缓存到Redis（TTL 5分钟）
//
// 参数:
//   - ctx: 上下文
//   - url: 115分享链接
//   - password: 分享密码（可选）
//
// 返回:
//   - *domain.ParseShareResponse: 解析结果
//   - error: 解析失败时返回用户可读错误
func (s *ShareTransferService) ParseShareLink(ctx context.Context, url string, password string) (*domain.ParseShareResponse, error) {
	startTime := time.Now()

	// 1. 正则提取shareCode
	matches := shareCodeRe.FindStringSubmatch(url)
	if len(matches) < 2 {
		logger.WithContext(ctx, "share_transfer").Log(logger.WARN, "分享地址格式无效，内容已省略", logger.Fields{"event": "parse", "duration_ms": time.Since(startTime).Milliseconds()}, nil)
		return nil, fmt.Errorf("无效的115分享链接，请确认链接格式正确")
	}
	shareCode := matches[1]

	// 脱敏日志：shareCode仅记录前4位
	maskedCode := shareCode
	if len(maskedCode) > 4 {
		maskedCode = maskedCode[:4] + "***"
	}
	logger.Infof("ShareTransfer | shareCode=%s | action=parse | start", maskedCode)

	// 2. 如果URL中包含 password query参数且未单独提供密码，则从URL提取
	if password == "" {
		password = extractSharePassword(url)
	}

	// 3. 循环分页拉取分享根目录文件。
	masked := make([]domain.ShareFileInfo, 0)
	allFiles, shareTitle, snapErr := s.fetchShareTree(ctx, shareCode, password, "0", "", 0, map[string]bool{}, &masked)
	if snapErr != nil {
		logger.Errorf("ShareTransfer | shareCode=%s | action=parse | result=API_ERROR | err=%v | duration=%s",
			maskedCode, snapErr, time.Since(startTime).String())
		return nil, snapErr
	}

	// 4. 转换为领域模型
	result := &domain.ParseShareResponse{
		MaskedDirectories: masked,
		ShareCode:         shareCode,
		FolderName:        shareTitle,
		TotalFiles:        len(allFiles),
	}

	var totalSize int64
	for _, fileInfo := range allFiles {
		result.Files = append(result.Files, fileInfo)
		totalSize += fileInfo.Size
	}
	result.TotalSize = totalSize

	// 5. 缓存到Redis
	cacheKey := shareCacheKeyPrefix + shareCode
	cacheData, _ := json.Marshal(result)
	if s.redisClient != nil {
		s.redisClient.Set(ctx, cacheKey, cacheData, shareCacheTTL)
	}

	logger.Infof("ShareTransfer | shareCode=%s | action=parse | result=OK | files=%d | size=%d | duration=%s",
		maskedCode, result.TotalFiles, result.TotalSize, time.Since(startTime).String())

	return result, nil
}

// fetchAllShareFiles 受控遍历分享目录，最多下探两层，避免一次性读取季目录内容。
func (s *ShareTransferService) fetchAllShareFiles(ctx context.Context, shareCode, password string) ([]domain.ShareFileInfo, string, error) {
	visited := map[string]bool{}
	masked := make([]domain.ShareFileInfo, 0)
	return s.fetchShareTree(ctx, shareCode, password, "0", "", 0, visited, &masked)
}

func (s *ShareTransferService) fetchShareTree(ctx context.Context, shareCode, password, dirID, parentPath string, depth int, visited map[string]bool, masked *[]domain.ShareFileInfo) ([]domain.ShareFileInfo, string, error) {
	if visited[dirID] {
		return nil, "", nil
	}
	visited[dirID] = true
	logger.Debugf("ShareTransferService[fetchShareTree] share=%s dir=%s path=%q start", truncateShareCode(shareCode), dirID, parentPath)
	files, title, err := s.fetchShareDirectory(ctx, shareCode, password, dirID)
	if err != nil {
		logger.Errorf("ShareTransferService[fetchShareTree] share=%s dir=%s path=%q error=%v", truncateShareCode(shareCode), dirID, parentPath, err)
		return nil, title, err
	}
	logger.Debugf("ShareTransferService[fetchShareTree] share=%s dir=%s path=%q items=%d", truncateShareCode(shareCode), dirID, parentPath, len(files))
	result := make([]domain.ShareFileInfo, 0, len(files))
	for _, file := range files {
		info := convertToShareFileInfo(file)
		info.Path = strings.TrimPrefix(filepath.Join(parentPath, info.Name), string(filepath.Separator))
		if info.IsDir && isMaskedSharePath(info.Name) {
			*masked = append(*masked, info)
			logger.Debugf("[ShareIdentify] 跳过脱敏目录 | directory=%q | reason=目录名包含连续星号", filepath.Join(parentPath, info.Name))
			continue
		}
		// 根目录为第0层，仅下探两层；第二层目录（通常为剧集/电影目录）
		// 只读取其直接子项（如 Season 1），不再进入季目录内容。
		if info.IsDir && info.DirID != "" && depth < 32 {
			children, _, childErr := s.fetchShareTree(ctx, shareCode, password, info.DirID, info.Path, depth+1, visited, masked)
			if childErr != nil {
				return nil, title, childErr
			}
			// 目录下直接包含视频，或第二层目录下包含季目录时，
			// 将该目录视为一部电影/剧集候选；不再继续向季目录内部读取。
			hasVideo := false
			hasChildDir := false
			for _, child := range children {
				if filepath.Dir(child.Path) != info.Path {
					continue
				}
				hasVideo = hasVideo || (!child.IsDir && child.Type == "video")
				hasChildDir = hasChildDir || child.IsDir
			}
			if hasVideo || (depth == 1 && hasChildDir) {
				info.Type = "media"
				reason := "包含视频文件"
				if !hasVideo && hasChildDir {
					reason = "包含季目录"
				}
				logger.Debugf("[ShareIdentify] 发现媒体目录 | directory=%q | reason=%s", info.Path, reason)
			}
			// 必须在完成候选类型判断后再追加当前目录，否则结果中会保留旧的 folder 类型。
			result = append(result, info)
			result = append(result, children...)
			continue
		}
		result = append(result, info)
	}
	return result, title, nil
}

// fetchShareDirectory 分页获取指定分享目录的全部直接子项，每页最多100条。
// 该方法只获取指定目录的一层，完整解析由 fetchAllShareFiles 按最大深度调用。
func (s *ShareTransferService) fetchShareDirectory(ctx context.Context, shareCode, password, dirID string) ([]driver.ShareFile, string, error) {
	const shareSnapPageSize = 100
	const shareSnapMaxAttempts = 4
	var allFiles []driver.ShareFile
	shareTitle := ""
	offset := 0
	for {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		var snapResp *driver.ShareSnapResp
		var err error
		for attempt := 1; attempt <= shareSnapMaxAttempts; attempt++ {
			snapResp, err = s.client.GetShareSnap(shareCode, password, dirID,
				driver.QueryLimit(shareSnapPageSize), driver.QueryOffset(offset))
			if err == nil {
				break
			}
			if !isRetryableShareSnapError(err) || attempt == shareSnapMaxAttempts {
				break
			}
			backoff := time.Duration(attempt) * time.Second
			logger.Warnf("ShareTransferService[fetchShareDirectory] share=%s dir=%s offset=%d attempt=%d/%d network_error=%v retry_in=%s", truncateShareCode(shareCode), dirID, offset, attempt, shareSnapMaxAttempts, err, backoff)
			select {
			case <-ctx.Done():
				return nil, "", ctx.Err()
			case <-time.After(backoff):
			}
		}
		if err != nil {
			return nil, "", mapShareSnapError(err)
		}
		if shareTitle == "" {
			shareTitle = snapResp.Data.Shareinfo.ShareTitle
		}
		allFiles = append(allFiles, snapResp.Data.List...)
		if len(allFiles) >= snapResp.Data.Count || len(snapResp.Data.List) == 0 {
			return allFiles, shareTitle, nil
		}
		offset += shareSnapPageSize
	}
}

func isRetryableShareSnapError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, driver.ErrPasswordIncorrect) {
		return false
	}
	var direct *domain.DirectLinkError
	if errors.As(err, &direct) {
		if direct.Errno == 990010 || direct.Errno == 990011 {
			return false
		}
		return isRetryableShareSnapError(direct.Cause)
	}
	var network net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &network) {
		return true
	}
	message := strings.ToLower(err.Error())
	for _, marker := range []string{
		"connection was forcibly closed", "connection reset", "connection refused",
		"unexpected eof", " eof", "timeout", "timed out", "temporary failure",
		"tls handshake timeout", "server misbehaving", "no such host",
	} {
		if strings.Contains(message, marker) {
			return true
		}
	}
	return false
}

func extractSharePassword(rawURL string) string {
	parsed, err := neturl.Parse(rawURL)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(parsed.Query().Get("password"))
}

// mapShareSnapError 将115driver返回的share/snap API错误映射为用户可读错误
// driver封装的错误信息中包含原始响应体，可通过errno或关键字匹配具体场景：
//   - 4100026 / 4100009 / 990009: 分享不存在、链接无效或已过期
//   - 990010: 分享需要访问密码
//   - 990011 / 含"提取码": 访问密码错误
func mapShareSnapError(err error) error {
	var direct *domain.DirectLinkError
	if errors.As(err, &direct) {
		switch {
		case errors.Is(err, driver.ErrSharedInvalid), errors.Is(err, driver.ErrSharedNotFound), direct.Errno == 990009:
			return fmt.Errorf("%w: %w", ErrShareUnavailable, err)
		case direct.Errno == 990010:
			return fmt.Errorf("分享需要访问密码: %w", err)
		case direct.Errno == 990011, errors.Is(err, driver.ErrPasswordIncorrect), DescribeSharePlaybackError(err).Category == "分享密码问题":
			return fmt.Errorf("访问密码错误: %w", err)
		}
	}
	if isShareCancelledError(err) {
		return fmt.Errorf("%w: %v", ErrShareCancelled, err)
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "4100026"), strings.Contains(msg, "shared link not found"),
		strings.Contains(msg, "4100009"), strings.Contains(msg, "shared link invalid"),
		strings.Contains(msg, "990009"), strings.Contains(msg, "分享已过期"),
		strings.Contains(msg, "分享已失效"), strings.Contains(msg, "分享不存在或已过期"):
		return ErrShareUnavailable
	case strings.Contains(msg, "990010"):
		return fmt.Errorf("分享需要访问密码")
	case strings.Contains(msg, "990011"), strings.Contains(msg, "提取码"):
		return fmt.Errorf("访问密码错误")
	default:
		return fmt.Errorf("解析分享链接失败: %w", err)
	}
}

// ==================== 分享文件浏览 ====================

// GetShareFiles 获取分享文件列表（支持分页、类型筛选、关键词搜索）
// 优先从Redis缓存读取，缓存未命中时返回错误
//
// 参数:
//   - ctx: 上下文
//   - shareCode: 分享码
//   - password: 分享密码
//   - dirID: 待展开目录ID；0表示解析时缓存的根目录
//   - page: 页码（从1开始）
//   - pageSize: 每页数量
//   - typeFilter: 类型筛选（video/audio/image/folder/other，为空则不过滤）
//   - keyword: 搜索关键词（为空则不过滤）
//
// 返回:
//   - *domain.ParseShareResponse: 分页后的文件列表
//   - error: 查询失败时返回错误
func (s *ShareTransferService) GetShareFiles(ctx context.Context, shareCode, password, dirID string, page, pageSize int, typeFilter, keyword string) (*domain.ParseShareResponse, error) {
	if dirID != "" && dirID != "0" {
		files, shareTitle, err := s.fetchShareDirectory(ctx, shareCode, password, dirID)
		if err != nil {
			return nil, err
		}
		result := &domain.ParseShareResponse{
			ShareCode:  shareCode,
			FolderName: shareTitle,
			TotalFiles: len(files),
		}
		for _, file := range files {
			fileInfo := convertToShareFileInfo(file)
			result.Files = append(result.Files, fileInfo)
			result.TotalSize += fileInfo.Size
		}
		return result, nil
	}

	// 1. 从Redis缓存读取
	cacheKey := shareCacheKeyPrefix + shareCode
	var cacheData *domain.ParseShareResponse

	if s.redisClient != nil {
		data, err := s.redisClient.Get(ctx, cacheKey).Result()
		if err == nil {
			var parsed domain.ParseShareResponse
			if json.Unmarshal([]byte(data), &parsed) == nil {
				cacheData = &parsed
			}
		}
	}

	// 2. 缓存未命中，重新解析
	if cacheData == nil {
		logger.Debugf("ShareTransfer | shareCode=%s*** | action=getFiles | cache=miss", shareCode[:min(4, len(shareCode))])
		return nil, fmt.Errorf("分享信息已过期，请重新解析分享链接")
	}

	// 3. 过滤
	filteredFiles := cacheData.Files
	if typeFilter != "" {
		var tmp []domain.ShareFileInfo
		for _, f := range filteredFiles {
			if f.Type == typeFilter || (typeFilter == "folder" && f.IsDir) {
				tmp = append(tmp, f)
			}
		}
		filteredFiles = tmp
	}
	if keyword != "" {
		keyword = strings.ToLower(keyword)
		var tmp []domain.ShareFileInfo
		for _, f := range filteredFiles {
			if strings.Contains(strings.ToLower(f.Name), keyword) {
				tmp = append(tmp, f)
			}
		}
		filteredFiles = tmp
	}

	// 4. 分页
	totalFiltered := len(filteredFiles)
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 50
	}
	start := (page - 1) * pageSize
	end := start + pageSize
	if start >= totalFiltered {
		filteredFiles = []domain.ShareFileInfo{}
	} else if end > totalFiltered {
		filteredFiles = filteredFiles[start:]
	} else {
		filteredFiles = filteredFiles[start:end]
	}

	// 5. 计算分页后的总大小
	var pageSizeBytes int64
	for _, f := range filteredFiles {
		pageSizeBytes += f.Size
	}

	return &domain.ParseShareResponse{
		ShareCode:  cacheData.ShareCode,
		FolderName: cacheData.FolderName,
		Files:      filteredFiles,
		TotalFiles: totalFiltered,
		TotalSize:  pageSizeBytes,
	}, nil
}

// ==================== 提交转存任务 ====================
