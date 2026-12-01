package service

import (
	"testing"

	"easy-strm/internal/domain"
)

// TestMatchMediaSourceForOutput 与迁移 00008 的 SQL 匹配规则一致（dbmigrate 中有同组数据的 PG 用例）。
func TestMatchMediaSourceForOutput(t *testing.T) {
	sources := []*domain.MediaSource{
		{ID: 1, SourceType: "cloud115", Path: "/待整理/电影", Cloud115ID: intPtr(1), Priority: 10, OrganizeTargetPath: "/已整理/电影"},
		{ID: 2, SourceType: "cloud115", Path: "/待整理/剧集", Cloud115ID: intPtr(1), Priority: 5, OrganizeTargetPath: "/已整理/剧集/"},
		{ID: 3, SourceType: "local", Path: "/data/media", OrganizeTargetPath: "/data/out"},
		{ID: 4, SourceType: "cloud115", Path: "/副账号", Cloud115ID: intPtr(2), Priority: 10},
		{ID: 5, SourceType: "cloud115", Path: "/", Cloud115ID: intPtr(1), Priority: 1},
	}
	cases := []struct {
		account int
		path    string
		want    int
	}{
		{1, "/已整理/电影", 1},
		{1, "已整理/剧集/国产", 2},
		{1, "/待整理/电影/", 1},
		{1, "/其他", 0},
		{2, "/副账号/动画", 4},
		{2, "/已整理/电影", 0},
		{1, "/", 5},
		{1, "", 0},
	}
	for _, c := range cases {
		got := 0
		if source := MatchMediaSourceForOutput(sources, c.account, c.path); source != nil {
			got = source.ID
		}
		if got != c.want {
			t.Errorf("账号 %d 路径 %q → %d，期望 %d", c.account, c.path, got, c.want)
		}
	}
	// 精确匹配优先于前缀；整理目标优先于媒体源目录。
	overlap := []*domain.MediaSource{
		{ID: 7, SourceType: "cloud115", Path: "/a/b", Cloud115ID: intPtr(1)},
		{ID: 8, SourceType: "cloud115", Path: "/x", Cloud115ID: intPtr(1), OrganizeTargetPath: "/a"},
		{ID: 9, SourceType: "cloud115", Path: "/y", Cloud115ID: intPtr(1), OrganizeTargetPath: "/a/b"},
	}
	if source := MatchMediaSourceForOutput(overlap, 1, "/a/b"); source == nil || source.ID != 9 {
		t.Fatalf("整理目标精确应优先: %+v", source)
	}
	if source := MatchMediaSourceForOutput(overlap, 1, "/a/b/c"); source == nil || source.ID != 9 {
		t.Fatalf("前缀应取整理目标中最长的: %+v", source)
	}
}

func TestSaveOutputValidatesMediaSource(t *testing.T) {
	sources := map[int]*domain.MediaSource{
		1: {ID: 1, Name: "电影", SourceType: "cloud115", Cloud115ID: intPtr(1), Path: "/待整理", OrganizeTargetPath: "/已整理/电影"},
		2: {ID: 2, Name: "本地", SourceType: "local", Path: "/data"},
	}
	s := &StrmService{}
	s.SetMediaSourceReaders(func(id int) (*domain.MediaSource, error) { return sources[id], nil }, nil)
	if err := s.validateOutputSource(intPtr(1), 2); err == nil {
		t.Fatal("账号不一致应拒绝")
	}
	if err := s.validateOutputSource(intPtr(2), 1); err == nil {
		t.Fatal("本地媒体源不能挂 STRM 输出")
	}
	if err := s.validateOutputSource(intPtr(3), 1); err == nil {
		t.Fatal("不存在的媒体源应拒绝")
	}
	if err := s.validateOutputSource(intPtr(1), 1); err != nil {
		t.Fatal(err)
	}
	if err := s.validateOutputSource(nil, 1); err != nil {
		t.Fatal("未关联输出允许保存")
	}
}
