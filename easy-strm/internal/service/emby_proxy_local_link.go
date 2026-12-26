package service

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"easy-strm/internal/pkg/logger"
)

// embyProxyLocalLinkTimeout 本机取链上限：首次播放可能要转存，与分享播放自身的取链预算保持同一量级。
const embyProxyLocalLinkTimeout = 60 * time.Second

// embyProxyLocalLink 把指向本服务公网地址的 STRM 播放入口改为在本机回环上取链。
// STRM 内容写的是 SERVER_URL（公网域名，经 CDN/ESA 回源）。客户端拿到 302 后要再绕一趟公网才到本服务，
// 生产实测同一请求源站 0.6 秒、经 ESA 3.8 秒。代理与本服务同进程，直接请求 127.0.0.1 上的同一路由，
// 拿到 115 直链后一次 302 给客户端：鉴权、播放记录、直链缓存与日志全部沿用原路由，不复制业务逻辑。
// 失败时保留原地址，客户端仍按原链路播放。
type embyProxyLocalLink struct {
	public func() string
	local  *url.URL
	client *http.Client
}

// SetLocalPlaybackOrigin 声明本服务的公网地址与本机回环地址；须在 Start 之前调用。
func (s *EmbyProxyService) SetLocalPlaybackOrigin(public func() string, local string) error {
	parsed, err := url.Parse(local)
	if err != nil || parsed.Hostname() == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return errEmbyProxyRelayUnsafe
	}
	s.localLink = &embyProxyLocalLink{
		public: public,
		local:  parsed,
		client: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
	s.prewarm = newEmbyProxyPrewarm()
	return nil
}

// localPlaybackPath 判断地址是否为本服务的播放入口，返回本机回环上的同一路由。
func (link *embyProxyLocalLink) localPlaybackPath(location string) (*url.URL, bool) {
	if link == nil || link.public == nil {
		return nil, false
	}
	target, err := url.Parse(strings.TrimSpace(location))
	if err != nil || target.User != nil || target.Opaque != "" {
		return nil, false
	}
	public, err := url.Parse(strings.TrimSpace(link.public()))
	if err != nil || public.Hostname() == "" {
		return nil, false
	}
	if !strings.EqualFold(target.Scheme, public.Scheme) || !strings.EqualFold(target.Hostname(), public.Hostname()) || embyProxyPort(target) != embyProxyPort(public) {
		return nil, false
	}
	prefix := strings.TrimRight(public.EscapedPath(), "/")
	rest := target.EscapedPath()
	if prefix != "" {
		if !strings.HasPrefix(rest, prefix+"/") {
			return nil, false
		}
		rest = rest[len(prefix):]
	}
	if !(rest == "/direct-link" || (strings.HasPrefix(rest, "/share-strm/") && len(rest) > len("/share-strm/") && !strings.Contains(rest[len("/share-strm/"):], "/"))) {
		return nil, false
	}
	local := *link.local
	local.RawPath = ""
	local.Path = ""
	parsedRest, err := url.Parse(rest)
	if err != nil {
		return nil, false
	}
	local.Path, local.RawPath = parsedRest.Path, parsedRest.RawPath
	local.RawQuery = target.RawQuery
	local.Fragment = ""
	return &local, true
}

func embyProxyPort(target *url.URL) string {
	if port := target.Port(); port != "" {
		return port
	}
	if strings.EqualFold(target.Scheme, "https") {
		return "443"
	}
	return "80"
}

// localizePlaybackLocation 对本服务播放入口在本机取链，成功返回 115 直链，否则原样返回。
func (s *EmbyProxyService) localizePlaybackLocation(incoming *http.Request, location string) string {
	local, ok := s.localLink.localPlaybackPath(location)
	if !ok {
		return location
	}
	started := time.Now()
	ctx, cancel := context.WithTimeout(incoming.Context(), embyProxyLocalLinkTimeout)
	defer cancel()
	stop := context.AfterFunc(s.relayContext, cancel)
	defer stop()
	method := http.MethodGet
	if incoming.Method == http.MethodHead {
		method = http.MethodHead
	}
	request, err := http.NewRequestWithContext(ctx, method, local.String(), nil)
	if err != nil {
		return location
	}
	// 取链结果与 UA 绑定，必须透传客户端 UA；客户端地址经 X-Forwarded-For 交给播放记录。
	request.Header["User-Agent"] = append([]string(nil), incoming.Header.Values("User-Agent")...)
	if len(request.Header["User-Agent"]) == 0 {
		request.Header["User-Agent"] = []string{""}
	}
	forwarded := incoming.Header.Values("X-Forwarded-For")
	if host, _, splitErr := net.SplitHostPort(incoming.RemoteAddr); splitErr == nil && host != "" {
		forwarded = append(forwarded, host)
	}
	if len(forwarded) > 0 {
		request.Header.Set("X-Forwarded-For", strings.Join(forwarded, ", "))
	}
	if id := logger.RequestID(incoming.Context()); id != "" {
		request.Header.Set("X-Request-ID", id)
	}
	log := logger.WithContext(incoming.Context(), "emby_proxy")
	response, err := s.localLink.client.Do(request)
	if err != nil {
		log.Log(logger.WARN, "本机取链失败，保留原播放地址", logger.Fields{"reason": "local_request_failed", "duration_ms": time.Since(started).Milliseconds()}, err)
		return location
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64*1024))
	_ = response.Body.Close()
	final := response.Header.Get("Location")
	if response.StatusCode < 300 || response.StatusCode > 399 || final == "" || validateEmbyProxyMediaLocation(final) != nil {
		log.Log(logger.WARN, "本机取链未返回有效直链，保留原播放地址", logger.Fields{"reason": "local_no_redirect", "upstream_status": response.StatusCode, "duration_ms": time.Since(started).Milliseconds()}, nil)
		return location
	}
	if _, again := s.localLink.localPlaybackPath(final); again {
		return location
	}
	log.Log(logger.INFO, "本机取链完成，直接重定向到直链", logger.Fields{"event": "local_link", "upstream_status": response.StatusCode, "duration_ms": time.Since(started).Milliseconds()}, nil)
	return strings.TrimSpace(final)
}
