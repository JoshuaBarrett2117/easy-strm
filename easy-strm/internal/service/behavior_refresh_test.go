package service

import (
	"context"
	"easy-strm/internal/domain"
	"testing"
)

type fakeEmbyGateway struct {
	libraries []EmbyVirtualFolderInfo
	refreshed []string
	result    *EmbyLibraryRefreshResult
}

func (f *fakeEmbyGateway) IsEnabled() bool { return true }
func (f *fakeEmbyGateway) ListLibraries() ([]EmbyVirtualFolderInfo, error) {
	return f.libraries, nil
}
func (f *fakeEmbyGateway) RefreshLibrary(id string) (*EmbyLibraryRefreshResult, error) {
	f.refreshed = append(f.refreshed, id)
	if f.result != nil {
		return f.result, nil
	}
	return &EmbyLibraryRefreshResult{Success: true}, nil
}

// 变更文件只刷新所在的库；变更的是上级目录时覆盖其下全部库；无关库不刷新。
func TestEmbyBehaviorRefresherMapsChangedPathsBothWays(t *testing.T) {
	gateway := &fakeEmbyGateway{libraries: []EmbyVirtualFolderInfo{
		{ItemID: "tv", Locations: []string{"/strm/115/影视资源/国产剧"}},
		{ItemID: "movie", Locations: []string{"/strm/115/影视资源/华语电影"}},
		{ItemID: "other", Locations: []string{"/strm/115/其他"}},
	}}
	refresher := &EmbyBehaviorRefresher{gateway: gateway}
	_ = refresher.RefreshBehaviorPaths(context.Background(), []string{"/strm/115/影视资源/国产剧/某剧/S01E01.strm"})
	if len(gateway.refreshed) != 1 || gateway.refreshed[0] != "tv" {
		t.Fatalf("文件变更应只刷新所在库，实际 %v", gateway.refreshed)
	}
	gateway.refreshed = nil
	_ = refresher.RefreshBehaviorPaths(context.Background(), []string{"/strm/115/影视资源"})
	if len(gateway.refreshed) != 2 {
		t.Fatalf("上级目录变更应刷新其下两个库，实际 %v", gateway.refreshed)
	}
}

// EmbyService 对非 2xx 返回 Success=false（err=nil），刷新器必须当作失败而不是静默成功（只记日志，不返回错误）。
func TestEmbyBehaviorRefresherTreatsUnsuccessfulResultAsFailure(t *testing.T) {
	gateway := &fakeEmbyGateway{libraries: []EmbyVirtualFolderInfo{{ItemID: "tv", Locations: []string{"/strm/tv"}}}, result: &EmbyLibraryRefreshResult{Success: false, Message: "Emby返回非200状态码: 404"}}
	refresher := &EmbyBehaviorRefresher{gateway: gateway}
	if err := refresher.RefreshBehaviorPaths(context.Background(), []string{"/strm/tv/a.strm"}); err != nil {
		t.Fatalf("刷新失败只记日志不应返回错误: %v", err)
	}
	if len(gateway.refreshed) != 1 {
		t.Fatalf("应尝试刷新一次，实际 %v", gateway.refreshed)
	}
}

// 本批次没有 STRM 改动时不联动 Emby（以前每轮都带上配置根目录去映射）。
func TestBehaviorRunWithoutChangesDoesNotRefreshEmby(t *testing.T) {
	service, _, remote, _ := arriveFixture(t)
	refresher := &fakeBehaviorRefresher{}
	service.refresh = refresher
	runEvents(t, service, remote, domain.BehaviorEvent{ID: 10, Type: 6, FileID: "900", ParentID: "50", Name: "Ep1.mkv"})
	if len(refresher.batches) != 0 {
		t.Fatalf("无改动不应刷新 Emby，实际 %v", refresher.batches)
	}
}
