package cloud115

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	driver "github.com/SheltonZhu/115driver/pkg/driver"
)

// DownloadSmallFile115 下载网盘里的小文件（字幕等伴生文件）到 targetPath：
// 限时（整体 2 分钟）、限大小（超过 maxBytes 直接放弃），先写同目录隐藏临时文件再原子替换。
// 使用后台共享驱动取链（与播放取链的独立驱动互不占用）。返回写入的字节数。
func (c *Client) DownloadSmallFile115(ctx context.Context, pickCode, targetPath string, maxBytes int64, cloud115ID int, cookie string) (int64, error) {
	if strings.TrimSpace(pickCode) == "" {
		return 0, fmt.Errorf("缺少 pickcode")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	d, err := getOrCreateDriver(cloud115ID, cookie)
	if err != nil {
		return 0, err
	}
	info, err := d.DownloadWithUAByAndroidAPI(pickCode, "")
	if err != nil {
		return 0, fmt.Errorf("获取115下载地址失败: %w", err)
	}
	if info == nil || info.Url.Url == "" {
		return 0, fmt.Errorf("获取115下载地址失败: 地址为空")
	}
	if size := int64(info.FileSize); maxBytes > 0 && size > maxBytes {
		return 0, fmt.Errorf("文件过大（%d 字节，上限 %d）", size, maxBytes)
	}
	header := info.Header.Clone()
	normalize115DownloadCookies(header)
	return c.saveSmallFile(ctx, info.Url.Url, header, int64(info.FileSize), targetPath, maxBytes)
}

// DownloadShareSmallFile115 按分享码下载分享内的小文件（无需转存），限时限大小，原子落盘。
func (c *Client) DownloadShareSmallFile115(ctx context.Context, shareCode, receiveCode, fileID, targetPath string, maxBytes int64, cloud115ID int, cookie string) (int64, error) {
	if strings.TrimSpace(fileID) == "" || strings.TrimSpace(shareCode) == "" {
		return 0, fmt.Errorf("缺少分享码或文件ID")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	d, err := getOrCreateDriver(cloud115ID, cookie)
	if err != nil {
		return 0, err
	}
	info, err := d.DownloadByShareCode(shareCode, receiveCode, fileID)
	if err != nil {
		return 0, fmt.Errorf("获取分享下载地址失败: %w", err)
	}
	if info == nil || info.URL.URL == "" {
		return 0, fmt.Errorf("获取分享下载地址失败: 地址为空")
	}
	if size := int64(info.FileSize); maxBytes > 0 && size > maxBytes {
		return 0, fmt.Errorf("文件过大（%d 字节，上限 %d）", size, maxBytes)
	}
	header := http.Header{}
	header.Set("User-Agent", driver.UA115Browser)
	return c.saveSmallFile(ctx, info.URL.URL, header, int64(info.FileSize), targetPath, maxBytes)
}

func (c *Client) saveSmallFile(ctx context.Context, link string, header http.Header, expected int64, targetPath string, maxBytes int64) (int64, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return 0, err
	}
	request.Header = header
	downloader := *c.httpClient
	downloader.Timeout = 0 // 由 ctx 控制整体时限
	downloader.CheckRedirect = func(redirected *http.Request, _ []*http.Request) error {
		redirected.Header = request.Header.Clone()
		return nil
	}
	response, err := downloader.Do(request)
	if err != nil {
		return 0, fmt.Errorf("下载请求失败: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return 0, fmt.Errorf("下载失败: HTTP %d", response.StatusCode)
	}
	if err = os.MkdirAll(filepath.Dir(targetPath), 0755); err != nil {
		return 0, err
	}
	temp, err := os.CreateTemp(filepath.Dir(targetPath), ".easy-strm-sub-*")
	if err != nil {
		return 0, err
	}
	tempPath := temp.Name()
	done := false
	defer func() {
		_ = temp.Close()
		if !done {
			_ = os.Remove(tempPath)
		}
	}()
	reader := io.Reader(response.Body)
	if maxBytes > 0 {
		reader = io.LimitReader(response.Body, maxBytes+1)
	}
	written, err := io.Copy(temp, reader)
	if err != nil {
		return 0, fmt.Errorf("写入临时文件失败: %w", err)
	}
	if maxBytes > 0 && written > maxBytes {
		return 0, fmt.Errorf("文件过大（超过 %d 字节）", maxBytes)
	}
	if expected > 0 && written != expected {
		return 0, fmt.Errorf("下载不完整（%d/%d 字节）", written, expected)
	}
	if err = temp.Chmod(0644); err != nil {
		return 0, err
	}
	if err = temp.Close(); err != nil {
		return 0, err
	}
	if err = os.Rename(tempPath, targetPath); err != nil {
		return 0, err
	}
	done = true
	return written, nil
}
