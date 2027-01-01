package service

import (
	"context"
	"strings"
	"sync"
	"time"

	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
)

// shareNextPrepareTTL 同一映射触发过下一集预热后，这段时间内不再重复触发。
const shareNextPrepareTTL = 30 * time.Minute

// shareNextVideoExts 下一集预热只考虑视频文件。
var shareNextVideoExts = map[string]bool{".mp4": true, ".mkv": true, ".ts": true, ".m2ts": true, ".iso": true, ".avi": true, ".rmvb": true, ".wmv": true, ".mov": true, ".flv": true, ".webm": true, ".mpg": true, ".mpeg": true, ".m4v": true}

type shareNextPrewarm struct {
	find   func(ctx context.Context, shareCode, dir, current string, limit int) ([]domain.ShareStrmEntry, error)
	claims sync.Map
	hook   func(nextID string, err error)
}

// SetNextPlaybackEntries 注入「同分享同目录的后续映射」查询，开启分享 STRM 下一集预热。
func (s *ShareStrmService) SetNextPlaybackEntries(find func(ctx context.Context, shareCode, dir, current string, limit int) ([]domain.ShareStrmEntry, error)) {
	s.nextPrewarm = &shareNextPrewarm{find: find}
}

func shareNextCandidate(entries []domain.ShareStrmEntry, dir string) *domain.ShareStrmEntry {
	for index := range entries {
		entry := &entries[index]
		rest := strings.TrimPrefix(entry.FilePath, dir)
		if rest == entry.FilePath || strings.Contains(rest, "/") {
			continue
		}
		name := strings.ToLower(rest)
		if dot := strings.LastIndex(name, "."); dot >= 0 && shareNextVideoExts[name[dot:]] {
			return entry
		}
	}
	return nil
}

// PrewarmNext 分享 STRM 某集开播后，后台把同目录下一集的直链（含其转存）准备好放进共用直链缓存，
// 与主号的下一集预取链、小号的下一集预秒传对应。缓存键带映射版本，文件或映射变化即不命中。
func (s *ShareStrmService) PrewarmNext(id, ua string) {
	prewarm := s.nextPrewarm
	if prewarm == nil || prewarm.find == nil {
		return
	}
	key := id + "\x00" + ua
	if value, ok := prewarm.claims.Load(key); ok && time.Now().Before(value.(time.Time)) {
		return
	}
	prewarm.claims.Store(key, time.Now().Add(shareNextPrepareTTL))
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), playbackLinkLifetime)
		defer cancel()
		snapshot, err := s.playbackSnapshot(ctx, id)
		if err != nil || snapshot.entry.FilePath == "" || snapshot.entry.ShareCode == "" {
			return
		}
		current := snapshot.entry.FilePath
		dir := current[:strings.LastIndex(current, "/")+1]
		entries, err := prewarm.find(ctx, snapshot.entry.ShareCode, dir, current, 20)
		if err != nil {
			logger.Warnf("分享STRM下一集预热查询失败: %v", err)
			return
		}
		next := shareNextCandidate(entries, dir)
		if next == nil {
			return
		}
		started := time.Now()
		_, err = s.Playback(ctx, next.ID, ua)
		if err != nil {
			logger.Warnf("分享STRM下一集预热失败: %v", err)
		} else {
			logger.WithContext(context.Background(), "share_strm").Log(logger.INFO, "下一集直链预热完成", logger.Fields{"event": "prewarm", "source": "share_next", "duration_ms": time.Since(started).Milliseconds()}, nil)
		}
		if prewarm.hook != nil {
			prewarm.hook(next.ID, err)
		}
	}()
}
