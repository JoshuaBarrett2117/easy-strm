package service

import (
	"context"
	"easy-strm/internal/domain"
	"testing"
)

// TestManualIdentifyRejectsInvalidSelection 验证空结果及不合法媒体类型不会写入数据库。
func TestManualIdentifyRejectsInvalidSelection(t *testing.T) {
	s := &ShareRecordService{}
	for _, m := range []domain.ShareMedia{{}, {ID: 1, Version: 1}, {ID: 1, Version: 1, Result: &domain.TmdbIdentifyResult{Title: "测试", TmdbID: 1, MediaType: "unknown"}}} {
		if s.ManualIdentify(context.Background(), m) == nil {
			t.Fatal("应拒绝无效选择")
		}
	}
}

func TestManualSeriesBatchKeepsOnlySameWorkEpisodes(t *testing.T) {
	s := &ShareRecordService{tmdb: NewTmdbService("fixture", nil)}
	base := "剧集/折腰（2025）/折腰.S01E"
	target := domain.ShareMedia{ID: 1, ShareID: 7, Version: 2, FileName: base + "36.mp4", Result: &domain.TmdbIdentifyResult{Success: true, TmdbID: 220269, Title: "折腰", Year: 2025, MediaType: "tv"}}
	records := []domain.ShareRecord{{ID: 7, Media: []domain.ShareMedia{
		{ID: 1, Version: 2, FileName: target.FileName, Status: "failed"},
		{ID: 2, Version: 3, FileName: base + "35.mp4", Status: "failed"},
		{ID: 3, Version: 1, FileName: "剧集/其他剧（2025）/折腰.S01E34.mp4", Status: "failed"},
		{ID: 4, Version: 1, FileName: "剧集/折腰（2025）/别的剧.S01E33.mp4", Status: "failed"},
		{ID: 5, Version: 1, FileName: "剧集/折腰（2025）/折腰.S02E01.mp4", Status: "failed"},
	}}}
	items, err := s.buildManualSeriesBatch(target, []domain.ShareEpisode{{SeasonNumber: 1, EpisodeNumber: 36}}, records)
	if err != nil || len(items) != 3 || items[1].ID != 2 || items[1].Episodes[0].EpisodeNumber != 35 || items[1].Result.TmdbID != 220269 {
		t.Fatalf("batch=%+v err=%v", items, err)
	}
	// 同目录的其他季也一并核对；其他剧目录、片名不一致的文件不动。
	if items[2].ID != 5 || items[2].Episodes[0].SeasonNumber != 2 || items[2].Episodes[0].EpisodeNumber != 1 || items[2].Result.SeasonNumber != 2 {
		t.Fatalf("other season not propagated: %+v", items[2])
	}
	wrong := target
	wrong.Version = 1
	if _, err := s.buildManualSeriesBatch(wrong, []domain.ShareEpisode{{SeasonNumber: 1, EpisodeNumber: 36}}, records); err == nil {
		t.Fatal("旧版本不得批量保存")
	}
}

// 同一分享链接下按季目录组织的剧集：核对其中一集后，其他季目录里的待核对集一并同步；
// 已识别（自动或手动）的、其他分享的、特别篇（第 0 季）不处理。
func TestManualSeriesBatchPropagatesAcrossSeasonDirectories(t *testing.T) {
	s := &ShareRecordService{tmdb: NewTmdbService("fixture", nil)}
	root := "剧集/黑镜 Black Mirror/"
	target := domain.ShareMedia{ID: 10, ShareID: 3, Version: 1, FileName: root + "Season 1/Black.Mirror.S01E01.mkv", Result: &domain.TmdbIdentifyResult{Success: true, TmdbID: 42009, Title: "黑镜", OriginalTitle: "Black Mirror", Year: 2011, MediaType: "tv"}}
	records := []domain.ShareRecord{
		{ID: 3, Media: []domain.ShareMedia{
			{ID: 10, Version: 1, FileName: target.FileName, Status: "failed"},
			{ID: 11, Version: 1, FileName: root + "Season 1/Black.Mirror.S01E02.mkv", Status: "pending"},
			{ID: 12, Version: 1, FileName: root + "Season 2/Black.Mirror.S02E01.mkv", Status: "failed"},
			{ID: 13, Version: 1, FileName: root + "Season 2/Black.Mirror.S02E02.mkv", Status: "identified"},
			{ID: 14, Version: 1, FileName: root + "Specials/Black.Mirror.S00E01.mkv", Status: "failed"},
			{ID: 15, Version: 1, FileName: "剧集/Other Show/Season 1/Other.Show.S01E01.mkv", Status: "failed"},
		}},
		{ID: 4, Media: []domain.ShareMedia{{ID: 20, Version: 1, FileName: root + "Season 3/Black.Mirror.S03E01.mkv", Status: "failed"}}},
	}
	items, err := s.buildManualSeriesBatch(target, []domain.ShareEpisode{{SeasonNumber: 1, EpisodeNumber: 1}}, records)
	if err != nil {
		t.Fatal(err)
	}
	got := map[int][2]int{}
	for _, item := range items[1:] {
		got[item.ID] = [2]int{item.Episodes[0].SeasonNumber, item.Episodes[0].EpisodeNumber}
		if item.Result.TmdbID != 42009 || item.Result.Message != "同剧手动批量核对" {
			t.Fatalf("result not copied: %+v", item.Result)
		}
	}
	if len(got) != 2 || got[11] != [2]int{1, 2} || got[12] != [2]int{2, 1} {
		t.Fatalf("propagated=%v", got)
	}
}

func TestManualSeriesRoot(t *testing.T) {
	for file, want := range map[string]string{
		"剧集/A/Season 2/A.S02E01.mkv": "剧集/A",
		"剧集/A/S02/A.S02E01.mkv":      "剧集/A",
		"剧集/A/第二季/A.S02E01.mkv":      "剧集/A",
		"剧集/A/A.S02E01.mkv":          "剧集/A",
		"A.S01E01.mkv":               ".",
	} {
		if got := manualSeriesRoot(file); got != want {
			t.Errorf("%s: got %s want %s", file, got, want)
		}
	}
	if withinManualSeriesRoot("剧集/A", "剧集/AB/x.mkv") || !withinManualSeriesRoot("剧集/A", "剧集/A/Season 1/x.mkv") {
		t.Fatal("prefix match must respect path boundaries")
	}
}
