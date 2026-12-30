package cloud115

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	pkglogger "easy-strm/internal/pkg/logger"

	"github.com/deadblue/elevengo"
)

// 秒传签名要从源文件下载地址读取一小段字节。115 CDN 节点偶发 TCP 建连卡死，
// elevengo 默认客户端没有建连超时，一次卡住就是数秒。这里自己取：短建连超时、每次新连接、有限次重试。
const (
	signRangeDialTimeout   = 1500 * time.Millisecond
	signRangeHeaderTimeout = 4 * time.Second
	signRangeAttemptLimit  = 6
	signRangeTotalBudget   = 20 * time.Second
	signRangeMaxBytes      = 4 << 20
)

// signRangeFetcher 便于测试替换。
var signRangeFetcher = fetchSignRange

// calculateSignValue 计算 115 秒传签名校验值：取 [start,end] 字节的 SHA1（大写十六进制）。
// 快速路径失败时回退到 elevengo 原实现，保证行为不比原来差。
func calculateSignValue(agent *elevengo.Agent, pickcode, signRange string) (string, error) {
	var start, end int64
	if _, err := fmt.Sscanf(signRange, "%d-%d", &start, &end); err != nil || start < 0 || end < start || end-start+1 > signRangeMaxBytes {
		return agent.ImportCalculateSignValue(pickcode, signRange)
	}
	ticket := &elevengo.DownloadTicket{}
	if err := agent.DownloadCreateTicket(pickcode, ticket); err != nil || ticket.Url == "" {
		return agent.ImportCalculateSignValue(pickcode, signRange)
	}
	started := time.Now()
	value, attempts, err := signRangeFetcher(ticket.Url, ticket.Headers, start, end)
	if err == nil {
		pkglogger.Info("秒传签名取段完成 attempts=%d duration_ms=%d", attempts, time.Since(started).Milliseconds())
		return value, nil
	}
	pkglogger.Warn("秒传签名快速取段失败，回退默认方式 attempts=%d duration_ms=%d err=%v", attempts, time.Since(started).Milliseconds(), err)
	return agent.ImportCalculateSignValue(pickcode, signRange)
}

func fetchSignRange(rawURL string, headers map[string]string, start, end int64) (string, int, error) {
	deadline := time.Now().Add(signRangeTotalBudget)
	var lastErr error
	attempt := 0
	for attempt < signRangeAttemptLimit && time.Now().Before(deadline) {
		attempt++
		value, err := fetchSignRangeOnce(rawURL, headers, start, end, deadline)
		if err == nil {
			return value, attempt, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("取段超出时间预算")
	}
	return "", attempt, lastErr
}

func fetchSignRangeOnce(rawURL string, headers map[string]string, start, end int64, deadline time.Time) (string, error) {
	// 每次新建 Transport：卡死的连接不会被复用到下一次尝试。
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: signRangeDialTimeout, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   signRangeHeaderTimeout,
		ResponseHeaderTimeout: signRangeHeaderTimeout,
		DisableKeepAlives:     true,
	}
	defer transport.CloseIdleConnections()
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	request.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))
	response, err := (&http.Client{Transport: transport}).Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusPartialContent {
		return "", fmt.Errorf("取段响应状态 %d", response.StatusCode)
	}
	if contentRange := response.Header.Get("Content-Range"); contentRange != "" && !strings.HasPrefix(contentRange, fmt.Sprintf("bytes %d-%d/", start, end)) {
		return "", fmt.Errorf("取段范围不符: %s", contentRange)
	}
	want := end - start + 1
	hash := sha1.New()
	copied, err := io.Copy(hash, io.LimitReader(response.Body, want+1))
	if err != nil {
		return "", err
	}
	if copied != want {
		return "", fmt.Errorf("取段长度 %d，期望 %d", copied, want)
	}
	return strings.ToUpper(hex.EncodeToString(hash.Sum(nil))), nil
}
