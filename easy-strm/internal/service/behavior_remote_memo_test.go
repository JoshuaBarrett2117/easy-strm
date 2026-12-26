package service

import (
	"context"
	"easy-strm/internal/domain"
	"errors"
	"testing"
)

// countingBehaviorRemote 记录每类 115 调用次数，用于确认限流请求被省掉。
type countingBehaviorRemote struct {
	fakeBehaviorRemote
	events, resolves, lists int
	resolveErr              error
}

func (c *countingBehaviorRemote) Events(ctx context.Context, cookie string, offset int) (domain.BehaviorPage, error) {
	c.events++
	return c.fakeBehaviorRemote.Events(ctx, cookie, offset)
}

func (c *countingBehaviorRemote) Resolve(ctx context.Context, cookie, cloudPath string) (string, error) {
	c.resolves++
	if c.resolveErr != nil {
		return "", c.resolveErr
	}
	return c.fakeBehaviorRemote.Resolve(ctx, cookie, cloudPath)
}

func (c *countingBehaviorRemote) List(ctx context.Context, cookie, cid string, offset int) (BehaviorListing, error) {
	c.lists++
	return c.fakeBehaviorRemote.List(ctx, cookie, cid, offset)
}

// 没有新事件时不解析配置目录，检查点保持不变。
func TestBehaviorSyncRunSkipsRootResolveWithoutNewEvents(t *testing.T) {
	session := &fakeBehaviorSession{
		cursor:  100,
		cookie:  "testcookie",
		cloudID: 1,
		roots:   []domain.BehaviorRoot{{ID: 1, CloudPath: "/media", LocalPath: t.TempDir()}, {ID: 2, CloudPath: "/anime", LocalPath: t.TempDir()}},
		index:   map[string]*domain.BehaviorIndex{},
	}
	remote := &countingBehaviorRemote{fakeBehaviorRemote: fakeBehaviorRemote{resolve: map[string]string{"/media": "100", "/anime": "200"}}}
	remote.fakeBehaviorRemote.events = func(int) (domain.BehaviorPage, error) {
		return domain.BehaviorPage{State: true, List: []domain.BehaviorEvent{{ID: 90, Type: 2, FileID: "1", ParentID: "100", Name: "Old.mkv"}}}, nil
	}
	svc := NewBehaviorSyncService(&fakeBehaviorRepository{session: session}, remote, &fakeBehaviorRefresher{}, func() string { return "http://localhost:8082" })
	stats, err := svc.Run(context.Background(), 1, 100)
	if err != nil {
		t.Fatalf("运行失败: %v", err)
	}
	if remote.resolves != 0 || remote.lists != 0 {
		t.Fatalf("无新事件时不应访问目录：resolve=%d list=%d", remote.resolves, remote.lists)
	}
	if stats.Before != 100 || stats.After != 100 || session.cursor != 100 {
		t.Fatalf("检查点不应变化: before=%d after=%d cursor=%d", stats.Before, stats.After, session.cursor)
	}
}

// 同一轮调度内事件分页与路径解析只请求一次；失败不缓存；返回值修改不污染缓存。
func TestBehaviorRemoteMemoSharesResultsWithinRun(t *testing.T) {
	remote := &countingBehaviorRemote{fakeBehaviorRemote: fakeBehaviorRemote{resolve: map[string]string{"/media": "100"}}}
	remote.fakeBehaviorRemote.events = func(offset int) (domain.BehaviorPage, error) {
		return domain.BehaviorPage{State: true, List: []domain.BehaviorEvent{{ID: domain.BehaviorID(1000 + offset), Name: "A.mkv"}}}, nil
	}
	memo := NewBehaviorRemoteMemo(remote)
	ctx := context.Background()
	first, err := memo.Events(ctx, "cookie", 0)
	if err != nil {
		t.Fatal(err)
	}
	first.List[0].Name = "changed"
	second, err := memo.Events(ctx, "cookie", 0)
	if err != nil {
		t.Fatal(err)
	}
	if second.List[0].Name != "A.mkv" {
		t.Fatalf("缓存被调用方修改污染: %q", second.List[0].Name)
	}
	if _, err = memo.Events(ctx, "cookie", 1000); err != nil {
		t.Fatal(err)
	}
	if _, err = memo.Events(ctx, "other", 0); err != nil {
		t.Fatal(err)
	}
	if remote.events != 3 {
		t.Fatalf("事件分页应按 cookie+offset 各请求一次，实际 %d 次", remote.events)
	}
	for range 3 {
		if cid, err := memo.Resolve(ctx, "cookie", "/media"); err != nil || cid != "100" {
			t.Fatalf("Resolve = %q, %v", cid, err)
		}
	}
	if remote.resolves != 1 {
		t.Fatalf("同一路径应只解析一次，实际 %d 次", remote.resolves)
	}
	remote.resolveErr = errors.New("115 失败")
	for range 2 {
		if _, err := memo.Resolve(ctx, "cookie", "/other"); err == nil {
			t.Fatal("失败应透传")
		}
	}
	if remote.resolves != 3 {
		t.Fatalf("失败结果不应缓存，实际调用 %d 次", remote.resolves)
	}
	for range 2 {
		_, _ = memo.List(ctx, "cookie", "100", 0)
	}
	if remote.lists != 2 {
		t.Fatalf("List 应原样透传，实际 %d 次", remote.lists)
	}
}
