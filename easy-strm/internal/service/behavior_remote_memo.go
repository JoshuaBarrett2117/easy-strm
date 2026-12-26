package service

import (
	"context"
	"easy-strm/internal/domain"
	"sync"
)

// behaviorRemoteMemo 在一次 behavior_sync 调度内复用 115 的只读结果。
// 同一账号下的多个 STRM 配置会在几秒内依次拉取同一份事件分页、解析相同的网盘路径；
// 底层客户端每次请求至少间隔一秒，重复请求是每轮耗时的大头，也增加 115 风控压力。
// 只缓存成功结果，失败不缓存；目录枚举 List 依赖本轮事件现场判断，原样透传。
// 生命周期只有一次调度（每轮新建），因此不会把旧的事件页带到下一轮。
type behaviorRemoteMemo struct {
	remote   BehaviorRemote
	mu       sync.Mutex
	events   map[behaviorEventsKey]domain.BehaviorPage
	resolved map[behaviorResolveKey]string
}

type behaviorEventsKey struct {
	cookie string
	offset int
}

type behaviorResolveKey struct {
	cookie, path string
}

// NewBehaviorRemoteMemo 包装一次调度内共享的 115 只读客户端。
func NewBehaviorRemoteMemo(remote BehaviorRemote) BehaviorRemote {
	return &behaviorRemoteMemo{remote: remote, events: map[behaviorEventsKey]domain.BehaviorPage{}, resolved: map[behaviorResolveKey]string{}}
}

func (memo *behaviorRemoteMemo) Events(ctx context.Context, cookie string, offset int) (domain.BehaviorPage, error) {
	key := behaviorEventsKey{cookie: cookie, offset: offset}
	memo.mu.Lock()
	page, ok := memo.events[key]
	memo.mu.Unlock()
	if ok {
		return copyBehaviorPage(page), nil
	}
	page, err := memo.remote.Events(ctx, cookie, offset)
	if err != nil {
		return page, err
	}
	memo.mu.Lock()
	memo.events[key] = copyBehaviorPage(page)
	memo.mu.Unlock()
	return page, nil
}

func (memo *behaviorRemoteMemo) Resolve(ctx context.Context, cookie, cloudPath string) (string, error) {
	key := behaviorResolveKey{cookie: cookie, path: cloudPath}
	memo.mu.Lock()
	cid, ok := memo.resolved[key]
	memo.mu.Unlock()
	if ok {
		return cid, nil
	}
	cid, err := memo.remote.Resolve(ctx, cookie, cloudPath)
	if err != nil {
		return cid, err
	}
	memo.mu.Lock()
	memo.resolved[key] = cid
	memo.mu.Unlock()
	return cid, nil
}

func (memo *behaviorRemoteMemo) List(ctx context.Context, cookie, cid string, offset int) (BehaviorListing, error) {
	return memo.remote.List(ctx, cookie, cid, offset)
}

// copyBehaviorPage 复制事件切片，调用方修改返回值不会污染缓存。
func copyBehaviorPage(page domain.BehaviorPage) domain.BehaviorPage {
	if page.List != nil {
		page.List = append(make([]domain.BehaviorEvent, 0, len(page.List)), page.List...)
	}
	return page
}
