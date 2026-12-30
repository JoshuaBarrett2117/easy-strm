package service

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"easy-strm/internal/pkg/logger"
)

const (
	// embyProxyPrewarmHeader 标记代理发起的预热请求：路由照常取链、写缓存，但不记播放记录。
	embyProxyPrewarmHeader = "X-Easy-Strm-Prewarm"
	// embyProxyPrewarmWindow 同一播放入口与 UA 在窗口内只预热一次（客户端起播前常重复请求 PlaybackInfo）。
	embyProxyPrewarmWindow = 2 * time.Minute
	// embyProxyPrewarmSlots 预热并发上限，避免一次打开详情页把 115 请求打满；满了排队等待而不是丢弃。
	embyProxyPrewarmSlots = 2
	// embyProxyPrewarmSources 单个 PlaybackInfo 最多预热的媒体源数量。
	embyProxyPrewarmSources = 2
)

// embyProxyPrewarm 记录近期预热过的入口并限制并发。
type embyProxyPrewarm struct {
	mu    sync.Mutex
	seen  map[string]time.Time
	slots chan struct{}
}

func newEmbyProxyPrewarm() *embyProxyPrewarm {
	return &embyProxyPrewarm{seen: map[string]time.Time{}, slots: make(chan struct{}, embyProxyPrewarmSlots)}
}

// release 撤销一次未执行的预热登记，让下一次 PlaybackInfo 还能再预热。
func (prewarm *embyProxyPrewarm) release(key string) {
	prewarm.mu.Lock()
	delete(prewarm.seen, key)
	prewarm.mu.Unlock()
}

// claim 在窗口内首次出现时返回 true，并顺带清理过期记录。
func (prewarm *embyProxyPrewarm) claim(key string, now time.Time) bool {
	prewarm.mu.Lock()
	defer prewarm.mu.Unlock()
	for candidate, at := range prewarm.seen {
		if now.Sub(at) >= embyProxyPrewarmWindow {
			delete(prewarm.seen, candidate)
		}
	}
	if _, ok := prewarm.seen[key]; ok {
		return false
	}
	prewarm.seen[key] = now
	return true
}

// embyPlaybackInfoRequest 识别 GET/POST /Items/{id}/PlaybackInfo。
func embyPlaybackInfoRequest(request *http.Request) bool {
	if request == nil || request.URL == nil || (request.Method != http.MethodGet && request.Method != http.MethodPost) {
		return false
	}
	parts := strings.Split(strings.TrimRight(request.URL.Path, "/"), "/")
	if len(parts) < 4 {
		return false
	}
	tail := parts[len(parts)-3:]
	return strings.EqualFold(tail[0], "Items") && tail[1] != "" && strings.EqualFold(tail[2], "PlaybackInfo")
}

// prewarmPlaybackInfo 读取 PlaybackInfo 响应里的分享 STRM 播放入口，后台在本机预先取链。
// 首次播放的大头是转存和定位文件，与 UA 无关，预热后客户端真正起播时只剩一次取链；
// 响应体原样还给客户端，任何解析失败都静默跳过，不影响播放信息本身。
func (s *EmbyProxyService) prewarmPlaybackInfo(response *http.Response) {
	if s.localLink == nil || s.prewarm == nil || response.StatusCode != http.StatusOK || !embyPlaybackInfoRequest(response.Request) {
		return
	}
	if response.Body == nil || response.Body == http.NoBody || response.ContentLength > embyDirectPlayBodyLimit {
		return
	}
	original := response.Body
	body, err := io.ReadAll(io.LimitReader(original, embyDirectPlayBodyLimit+1))
	if err != nil || len(body) > embyDirectPlayBodyLimit {
		response.Body = &embyDirectPlayReplayBody{Reader: io.MultiReader(bytes.NewReader(body), original), Closer: original}
		return
	}
	_ = original.Close()
	response.Body = io.NopCloser(bytes.NewReader(body))
	decoded := body
	switch encoding := strings.ToLower(strings.TrimSpace(response.Header.Get("Content-Encoding"))); encoding {
	case "", "identity":
	case "gzip":
		reader, gzErr := gzip.NewReader(bytes.NewReader(body))
		if gzErr != nil {
			return
		}
		decoded, err = io.ReadAll(io.LimitReader(reader, embyDirectPlayBodyLimit+1))
		if err != nil || len(decoded) > embyDirectPlayBodyLimit {
			return
		}
	default:
		return
	}
	var info struct {
		MediaSources []struct {
			Path     string `json:"Path"`
			Protocol string `json:"Protocol"`
		} `json:"MediaSources"`
	}
	if json.Unmarshal(decoded, &info) != nil {
		return
	}
	ua := response.Request.Header.Values("User-Agent")
	started := 0
	for _, source := range info.MediaSources {
		if started >= embyProxyPrewarmSources {
			break
		}
		local, ok := s.localLink.localPlaybackPath(source.Path)
		if !ok || !(strings.HasPrefix(local.Path, "/share-strm/") || local.Path == "/direct-link") {
			continue
		}
		key := local.String() + "\x00" + strings.Join(ua, "\x00")
		if !s.prewarm.claim(key, time.Now()) {
			continue
		}
		started++
		go s.prewarmLocalLink(response.Request.Context(), key, local.String(), ua)
	}
}

// prewarmLocalLink 在独立上下文中请求本机播放入口：客户端断开不打断预热，服务关闭时取消。
// 槽位满时排队等待（同一详情页的多集、多版本都要预热到，否则起播时才冷转存），超时或服务关闭则撤销登记。
func (s *EmbyProxyService) prewarmLocalLink(parent context.Context, key, target string, ua []string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), embyProxyPrewarmTimeout)
	defer cancel()
	stop := context.AfterFunc(s.relayContext, cancel)
	defer stop()
	select {
	case s.prewarm.slots <- struct{}{}:
	case <-ctx.Done():
		s.prewarm.release(key)
		return
	}
	defer func() { <-s.prewarm.slots }()
	started := time.Now()
	request, err := http.NewRequestWithContext(ctx, http.MethodHead, target, nil)
	if err != nil {
		return
	}
	request.Header["User-Agent"] = append([]string(nil), ua...)
	if len(ua) == 0 {
		request.Header["User-Agent"] = []string{""}
	}
	request.Header.Set(embyProxyPrewarmHeader, "1")
	log := logger.WithContext(parent, "emby_proxy")
	response, err := s.localLink.client.Do(request)
	if err != nil {
		log.Log(logger.WARN, "分享播放预热失败", logger.Fields{"event": "prewarm", "duration_ms": time.Since(started).Milliseconds()}, err)
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64*1024))
	_ = response.Body.Close()
	log.Log(logger.INFO, "分享播放预热完成", logger.Fields{"event": "prewarm", "upstream_status": response.StatusCode, "duration_ms": time.Since(started).Milliseconds()}, nil)
}
