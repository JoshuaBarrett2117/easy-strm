package service

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"easy-strm/internal/pkg/logger"

	"golang.org/x/time/rate"
)

// TMDB 全局限速：进程内所有 TMDB 请求（识别、详情、播放海报）共用一个令牌桶，429 按 Retry-After 退避重试。
const (
	defaultTmdbRateLimit = 30 // 每秒请求数；TMDB 约 40–50 req/s 开始返回 429
	tmdbRateBurst        = 10
	tmdbMaxRetries       = 3
	tmdbMaxRetryAfter    = 10 * time.Second
)

var (
	tmdbLimiterMu sync.Mutex
	tmdbLimiter   = rate.NewLimiter(rate.Limit(defaultTmdbRateLimit), tmdbRateBurst)
)

// SetTmdbRateLimit 设置全局 TMDB 每秒请求数（<=0 恢复默认）。
func SetTmdbRateLimit(perSecond int) {
	if perSecond <= 0 {
		perSecond = defaultTmdbRateLimit
	}
	tmdbLimiterMu.Lock()
	defer tmdbLimiterMu.Unlock()
	tmdbLimiter.SetLimit(rate.Limit(perSecond))
}

func currentTmdbLimiter() *rate.Limiter {
	tmdbLimiterMu.Lock()
	defer tmdbLimiterMu.Unlock()
	return tmdbLimiter
}

// tmdbLimitedTransport 只对 TMDB API 主机限速与重试，图片等其他主机直接透传。
type tmdbLimitedTransport struct {
	base    http.RoundTripper
	limiter func() *rate.Limiter
	sleep   func(context.Context, time.Duration) error
}

// withTmdbLimiter 返回挂上全局限速的客户端副本（已挂过则原样返回）。
func withTmdbLimiter(client *http.Client) *http.Client {
	if client == nil {
		return nil
	}
	if _, ok := client.Transport.(*tmdbLimitedTransport); ok {
		return client
	}
	base := client.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	wrapped := *client
	wrapped.Transport = &tmdbLimitedTransport{base: base, limiter: currentTmdbLimiter, sleep: sleepContext}
	return &wrapped
}

func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func isTmdbAPIHost(host string) bool {
	host = strings.ToLower(host)
	return host == "api.themoviedb.org" || strings.HasSuffix(host, ".tmdb.org") && strings.HasPrefix(host, "api")
}

func (t *tmdbLimitedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if !isTmdbAPIHost(req.URL.Hostname()) || (req.Method != http.MethodGet && req.Method != http.MethodHead) || req.Body != nil && req.Body != http.NoBody {
		return t.base.RoundTrip(req)
	}
	return t.roundTrip(req)
}

// roundTrip 限速后发送；429 按 Retry-After（或指数退避）最多重试 3 次，5xx/超时重试 1 次。
func (t *tmdbLimitedTransport) roundTrip(req *http.Request) (*http.Response, error) {
	ctx := req.Context()
	transientRetried := false
	for attempt := 0; ; attempt++ {
		if err := t.limiter().Wait(ctx); err != nil {
			return nil, err
		}
		resp, err := t.base.RoundTrip(req.Clone(ctx))
		switch {
		case err != nil:
			if transientRetried || !isTransientNetError(err) || ctx.Err() != nil {
				return nil, err
			}
			transientRetried = true
			if sleepErr := t.sleep(ctx, 500*time.Millisecond); sleepErr != nil {
				return nil, err
			}
			continue
		case resp.StatusCode == http.StatusTooManyRequests && attempt < tmdbMaxRetries:
			wait := retryAfter(resp.Header.Get("Retry-After"), attempt)
			drainClose(resp)
			logger.WithContext(ctx, "tmdb").Log(logger.DEBUG, "TMDB 返回 429，退避后重试", logger.Fields{"wait_ms": wait.Milliseconds(), "attempt": attempt + 1}, nil)
			if err := t.sleep(ctx, wait); err != nil {
				return nil, err
			}
			continue
		case resp.StatusCode >= 500 && !transientRetried:
			transientRetried = true
			drainClose(resp)
			if err := t.sleep(ctx, 500*time.Millisecond); err != nil {
				return nil, err
			}
			continue
		}
		return resp, nil
	}
}

func drainClose(resp *http.Response) {
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
}

// retryAfter 解析 Retry-After（秒或 HTTP 日期），缺省按 1s、2s、4s 退避，上限 10s。
func retryAfter(header string, attempt int) time.Duration {
	wait := time.Second << attempt
	if header = strings.TrimSpace(header); header != "" {
		if seconds, err := strconv.Atoi(header); err == nil && seconds >= 0 {
			wait = time.Duration(seconds) * time.Second
		} else if at, err := http.ParseTime(header); err == nil {
			wait = time.Until(at)
		}
	}
	if wait < 100*time.Millisecond {
		wait = 100 * time.Millisecond
	}
	if wait > tmdbMaxRetryAfter {
		wait = tmdbMaxRetryAfter
	}
	return wait
}

func isTransientNetError(err error) bool {
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	return strings.Contains(strings.ToLower(err.Error()), "connection reset")
}
