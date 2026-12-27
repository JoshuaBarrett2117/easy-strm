package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// playbackLinkCache 是三类 STRM 播放入口（自有网盘 /direct-link、小号秒传转存、分享 /share-strm）
// 共用的 115 直链缓存：按键合并并发取链（singleflight）、按链接自身有效期缓存结果，
// 并用全局槽位限制同时向 115 取直链的请求数。修复与调优只需改这一处。
const (
	playbackLinkCapacity     = 256
	playbackLinkFlights      = 64
	playbackLinkWaiters      = 256
	playbackLinkLifetime     = 2 * time.Minute
	playbackLinkQueueTimeout = 10 * time.Second
	playbackLinkCallTimeout  = 20 * time.Second
	// playbackLinkCacheMax 直链缓存上限；115 直链有效期通常以小时计，仍以链接自身 t 减一分钟为准。
	playbackLinkCacheMax = 20 * time.Minute
	// playbackLinkSlots 同时向 115 取直链的请求数。
	playbackLinkSlots = 4
)

var errPlaybackLinkBusy = errors.New("播放解析繁忙，请稍后重试")
var errPlaybackLinkURL = errors.New("115直链无效、有效期未知或距过期不足一分钟")

type playbackLinkEntry struct {
	result playbackLinkResult
	until  time.Time
	timer  *time.Timer
}

type playbackLinkFlight struct {
	done      chan struct{}
	cancel    context.CancelFunc
	waiters   int
	result    playbackLinkResult
	err       error
	abandoned bool
	// grace 非空时表示等待者已全部离开、正在宽限期内；新等待者加入即取消宽限。
	grace *time.Timer
}

type playbackLinkResult struct {
	link     string
	identity [32]byte
}

type playbackLinkCache struct {
	mu      sync.Mutex
	entries map[[32]byte]*playbackLinkEntry
	flights map[[32]byte]*playbackLinkFlight
	slots   chan struct{}
	logSlot chan struct{}
	now     func() time.Time
	// abandonGrace 等待者全部离开后取链继续的时长；0 表示立即取消（原分享行为）。
	// ffprobe 等客户端会以短超时断开重连，宽限期让重连加入同一次取链而不是重新开始。
	abandonGrace time.Duration
}

func newPlaybackLinkCache() *playbackLinkCache {
	return &playbackLinkCache{entries: make(map[[32]byte]*playbackLinkEntry), flights: make(map[[32]byte]*playbackLinkFlight), slots: make(chan struct{}, playbackLinkSlots), logSlot: make(chan struct{}, 1), now: time.Now}
}

// 115 Android 下载响应仅提供 URL；t 是 CDN 的 Unix 秒过期时间，不猜测其他字段或单位。
func playbackLinkDeadline(link string, now time.Time) (time.Time, error) {
	parsed, err := url.Parse(link)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil || parsed.Opaque != "" || parsed.Fragment != "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || strings.ContainsAny(link, "\r\n\x00") {
		return time.Time{}, errPlaybackLinkURL
	}
	query, err := url.ParseQuery(parsed.RawQuery)
	values := query["t"]
	if err != nil || len(values) != 1 || len(values[0]) != 10 {
		return time.Time{}, errPlaybackLinkURL
	}
	for _, digit := range values[0] {
		if digit < '0' || digit > '9' {
			return time.Time{}, errPlaybackLinkURL
		}
	}
	seconds, err := strconv.ParseInt(values[0], 10, 64)
	until := time.Unix(seconds, 0).Add(-time.Minute)
	if err != nil || !now.Before(until) {
		return time.Time{}, errPlaybackLinkURL
	}
	if maximum := now.Add(playbackLinkCacheMax); maximum.Before(until) {
		until = maximum
	}
	return until, nil
}

func (cache *playbackLinkCache) remove(key [32]byte) {
	if entry := cache.entries[key]; entry != nil {
		entry.timer.Stop()
		delete(cache.entries, key)
	}
}

func (cache *playbackLinkCache) save(key [32]byte, result playbackLinkResult, until time.Time) {
	if len(cache.entries) >= playbackLinkCapacity {
		var oldest [32]byte
		var earliest time.Time
		for candidate, entry := range cache.entries {
			if earliest.IsZero() || entry.until.Before(earliest) {
				oldest, earliest = candidate, entry.until
			}
		}
		cache.remove(oldest)
	}
	cache.remove(key)
	entry := &playbackLinkEntry{result: result, until: until}
	entry.timer = time.AfterFunc(until.Sub(cache.now()), func() {
		cache.mu.Lock()
		defer cache.mu.Unlock()
		if cache.entries[key] == entry {
			delete(cache.entries, key)
		}
	})
	cache.entries[key] = entry
}

func (cache *playbackLinkCache) resolve(ctx context.Context, key, identity [32]byte, resolve func(context.Context) (playbackLinkResult, error)) (playbackLinkResult, error) {
	ctx, cancelWait := context.WithTimeout(ctx, playbackLinkLifetime)
	defer cancelWait()
	if err := ctx.Err(); err != nil {
		return playbackLinkResult{}, err
	}
	cache.mu.Lock()
	for candidate, entry := range cache.entries {
		if !cache.now().Before(entry.until) {
			cache.remove(candidate)
		}
	}
	if entry := cache.entries[key]; entry != nil {
		if entry.result.identity == identity {
			result := entry.result
			cache.mu.Unlock()
			_, err := playbackLinkDeadline(result.link, cache.now())
			if err != nil {
				return playbackLinkResult{}, err
			}
			return result, nil
		}
		cache.remove(key)
	}
	flight := cache.flights[key]
	if flight == nil {
		if len(cache.flights) >= playbackLinkFlights {
			cache.mu.Unlock()
			return playbackLinkResult{}, errPlaybackLinkBusy
		}
		work, cancel := context.WithTimeout(context.WithoutCancel(ctx), playbackLinkLifetime)
		flight = &playbackLinkFlight{done: make(chan struct{}), cancel: cancel}
		cache.flights[key] = flight
		go cache.run(work, key, flight, resolve)
	}
	if flight.waiters >= playbackLinkWaiters || flight.abandoned {
		cache.mu.Unlock()
		return playbackLinkResult{}, errPlaybackLinkBusy
	}
	if flight.grace != nil {
		flight.grace.Stop()
		flight.grace = nil
	}
	flight.waiters++
	cache.mu.Unlock()
	select {
	case <-ctx.Done():
		cache.mu.Lock()
		flight.waiters--
		if flight.waiters == 0 {
			if cache.abandonGrace > 0 {
				flight.grace = time.AfterFunc(cache.abandonGrace, func() {
					cache.mu.Lock()
					defer cache.mu.Unlock()
					if flight.waiters == 0 && flight.grace != nil {
						flight.grace = nil
						flight.abandoned = true
						flight.cancel()
					}
				})
			} else {
				flight.abandoned = true
				flight.cancel()
			}
		}
		cache.mu.Unlock()
		return playbackLinkResult{}, ctx.Err()
	case <-flight.done:
		if err := ctx.Err(); err != nil {
			return playbackLinkResult{}, err
		}
		if flight.err != nil {
			return playbackLinkResult{}, flight.err
		}
		if _, err := playbackLinkDeadline(flight.result.link, cache.now()); err != nil {
			return playbackLinkResult{}, err
		}
		return flight.result, nil
	}
}

func (cache *playbackLinkCache) run(ctx context.Context, key [32]byte, flight *playbackLinkFlight, resolve func(context.Context) (playbackLinkResult, error)) {
	var result playbackLinkResult
	var err error
	defer func() {
		if recover() != nil {
			result, err = playbackLinkResult{}, errors.New("播放解析异常，请稍后重试")
		}
		func() {
			cache.mu.Lock()
			defer cache.mu.Unlock()
			defer flight.cancel()
			if err == nil {
				err = ctx.Err()
			}
			if err == nil {
				var until time.Time
				until, err = playbackLinkDeadline(result.link, cache.now())
				if err == nil {
					cache.save(key, result, until)
				}
			}
			if err != nil {
				result = playbackLinkResult{}
			}
			flight.result, flight.err = result, err
			delete(cache.flights, key)
			close(flight.done)
		}()
		if err != nil {
			// 先交付再记录；慢日志最多占用一个工作协程，其余诊断丢弃。
			select {
			case cache.logSlot <- struct{}{}:
				defer func() { <-cache.logSlot }()
				logShareDirectLinkFailure(ctx, err)
			default:
			}
		}
	}()
	result, err = resolve(ctx)
}

func (cache *playbackLinkCache) apply(ctx context.Context, apply func(context.Context) (string, error)) (string, error) {
	queue, cancelQueue := context.WithTimeout(ctx, playbackLinkQueueTimeout)
	defer cancelQueue()
	select {
	case cache.slots <- struct{}{}:
	case <-queue.Done():
		return "", queue.Err()
	}
	defer func() { <-cache.slots }()
	if err := queue.Err(); err != nil {
		return "", err
	}
	call, cancelCall := context.WithTimeout(ctx, playbackLinkCallTimeout)
	defer cancelCall()
	// 同步等待 SDK 真正退出后才释放槽位，不以等待者的超时冒充请求完成。
	link, err := apply(call)
	if callErr := call.Err(); callErr != nil {
		if err == nil {
			err = callErr
		}
		return "", err
	}
	return link, err
}

// PlaybackLinks 是 playbackLinkCache 的对外入口，进程内一份，供 /direct-link 与分享播放共用，
// 使缓存、并发合并和 115 取链槽位在三类 STRM 之间一致。
type PlaybackLinks struct {
	cache *playbackLinkCache
}

// playbackLinksAbandonGrace 客户端全部断开后取链继续的宽限期。
const playbackLinksAbandonGrace = 30 * time.Second

// NewPlaybackLinks 创建共用直链缓存；等待者断开后取链在宽限期内继续。
func NewPlaybackLinks() *PlaybackLinks {
	cache := newPlaybackLinkCache()
	cache.abandonGrace = playbackLinksAbandonGrace
	return &PlaybackLinks{cache: cache}
}

// PlaybackLinkUAClass 与分享播放一致的 UA 分类，115 直链签名与 UA 绑定，缓存必须按 UA 区分。
func PlaybackLinkUAClass(ua string) string {
	switch {
	case strings.HasPrefix(ua, "Lavf/"):
		return "lavf"
	case strings.HasPrefix(ua, "Mozilla/"):
		return "browser"
	default:
		return "other"
	}
}

// DirectLink 按「账号 + 凭据 + pickcode + UA」合并并缓存 115 取链；fetch 在全局取链槽位内执行。
func (links *PlaybackLinks) DirectLink(ctx context.Context, accountID int, cookie, pickcode, ua string, fetch func(context.Context) (string, error)) (string, error) {
	cookieSum := sha256.Sum256([]byte(cookie))
	uaSum := sha256.Sum256([]byte(ua))
	raw, _ := json.Marshal([]any{"direct-link", accountID, cookieSum, pickcode, PlaybackLinkUAClass(ua), uaSum})
	key := sha256.Sum256(raw)
	result, err := links.cache.resolve(ctx, key, key, func(work context.Context) (playbackLinkResult, error) {
		link, fetchErr := links.cache.apply(work, fetch)
		return playbackLinkResult{link: link, identity: key}, fetchErr
	})
	if err != nil {
		return "", err
	}
	return result.link, nil
}
