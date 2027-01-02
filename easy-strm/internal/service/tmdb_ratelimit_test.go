package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/time/rate"
)

// hostRewrite 把 api.themoviedb.org 的请求转到本地测试服务器。
type hostRewrite struct {
	target *url.URL
	base   http.RoundTripper
}

func (h hostRewrite) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.URL.Scheme, clone.URL.Host = h.target.Scheme, h.target.Host
	return h.base.RoundTrip(clone)
}

// limitedServer 模拟 TMDB：每秒超过 perSecond 个请求返回 429（Retry-After: 1）。
func limitedServer(perSecond int) (*httptest.Server, *atomic.Int64, *atomic.Int64) {
	var mu sync.Mutex
	window, count := time.Now(), 0
	var ok, limited atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if time.Since(window) >= time.Second {
			window, count = time.Now(), 0
		}
		count++
		over := count > perSecond
		mu.Unlock()
		if over {
			limited.Add(1)
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		ok.Add(1)
		_, _ = w.Write([]byte(`{}`))
	}))
	return server, &ok, &limited
}

func fireTmdb(client *http.Client, total, workers int) (failed int64) {
	var failures atomic.Int64
	jobs := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				resp, err := client.Get(fmt.Sprintf("https://api.themoviedb.org/3/movie/%d", i))
				if err != nil {
					failures.Add(1)
					continue
				}
				if resp.StatusCode != http.StatusOK {
					failures.Add(1)
				}
				resp.Body.Close()
			}
		}()
	}
	for i := 0; i < total; i++ {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	return failures.Load()
}

// TestTmdbLimitedTransportRetries429 429 后按 Retry-After 重试成功；非 TMDB 主机不限速不重试。
func TestTmdbLimitedTransportRetries429(t *testing.T) {
	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()
	target, _ := url.Parse(server.URL)
	var slept []time.Duration
	transport := &tmdbLimitedTransport{base: hostRewrite{target: target, base: http.DefaultTransport},
		limiter: func() *rate.Limiter { return rate.NewLimiter(rate.Inf, 1) },
		sleep:   func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil }}
	client := &http.Client{Transport: transport}
	resp, err := client.Get("https://api.themoviedb.org/3/movie/1")
	if err != nil || resp.StatusCode != http.StatusOK || calls.Load() != 2 || len(slept) != 1 {
		t.Fatalf("resp=%v err=%v calls=%d slept=%v", resp, err, calls.Load(), slept)
	}
	resp.Body.Close()
	// 一直 429：最多重试 3 次后把 429 交给调用方。
	calls.Store(-100)
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusTooManyRequests)
	})
	calls.Store(0)
	resp, err = client.Get("https://api.themoviedb.org/3/movie/2")
	if err != nil || resp.StatusCode != http.StatusTooManyRequests || calls.Load() != 4 {
		t.Fatalf("持续 429: resp=%v err=%v calls=%d", resp, err, calls.Load())
	}
	resp.Body.Close()
	if isTmdbAPIHost("image.tmdb.org") || !isTmdbAPIHost("api.themoviedb.org") {
		t.Fatal("只对 TMDB API 主机限速")
	}
	if got := retryAfter("", 2); got != 4*time.Second {
		t.Fatalf("默认退避: %v", got)
	}
	if got := retryAfter("120", 0); got != tmdbMaxRetryAfter {
		t.Fatalf("Retry-After 上限: %v", got)
	}
}

// TestTmdbRateLimitPerf 对比无限速与全局限速下，32 并发请求一个 40 req/s 就 429 的服务器的失败数。
// ESTRM_PERF=1 go test ./internal/service -run TmdbRateLimitPerf -v
func TestTmdbRateLimitPerf(t *testing.T) {
	if os.Getenv("ESTRM_PERF") == "" {
		t.Skip("设置 ESTRM_PERF=1 运行性能度量")
	}
	const total, workers = 300, 32
	for _, limited := range []bool{false, true} {
		server, ok, rejected := limitedServer(40)
		target, _ := url.Parse(server.URL)
		base := hostRewrite{target: target, base: http.DefaultTransport}
		client := &http.Client{Transport: base, Timeout: 10 * time.Second}
		label := "改造前（无限速、无退避）"
		if limited {
			client = &http.Client{Timeout: 30 * time.Second, Transport: &tmdbLimitedTransport{base: base,
				limiter: func() *rate.Limiter { return tmdbLimiterForTest }, sleep: sleepContext}}
			label = "改造后（30 req/s 令牌桶 + 429 退避）"
		}
		start := time.Now()
		failed := fireTmdb(client, total, workers)
		t.Logf("PERF %s requests=%d failed=%d server_429=%d server_ok=%d elapsed=%s", label, total, failed, rejected.Load(), ok.Load(), time.Since(start).Round(time.Millisecond))
		server.Close()
	}
}

var tmdbLimiterForTest = rate.NewLimiter(rate.Limit(defaultTmdbRateLimit), tmdbRateBurst)
