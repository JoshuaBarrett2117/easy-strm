package service

import (
	"context"
	"easy-strm/internal/domain"
	"errors"
	"strings"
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

// 线上 2026-12-02 复现（已脱敏为同结构）：合集目录下三个版本目录，目标文件是拼音发布名，
// 旧逻辑要求解析片名等于作品标题「宫锁珠帘」，同目录 E01…E35（解析片名 HNTV Gong Suo Zhu Lian）全部被跳过 → propagated=0。
func TestManualSeriesBatchPinyinReleaseAndCollectionVersions(t *testing.T) {
	s := &ShareRecordService{tmdb: NewTmdbService("fixture", nil)}
	base := "TVB合集/已整理  电视剧/G  开头/宫锁珠帘  合集/"
	hdtv := base + "宫锁珠帘、宫2  36集-208.23GB  2012  1080I  舒畅.国语中字  已整理/"
	target := domain.ShareMedia{ID: 36, ShareID: 37, Version: 2, FileName: hdtv + "HNTV.Gong.Suo.Zhu.Lian.E36.HDTV.1080i.MPEG2-NGB.ts", Result: &domain.TmdbIdentifyResult{Success: true, TmdbID: 215026, Title: "宫锁珠帘", Year: 2012, MediaType: "tv"}}
	records := []domain.ShareRecord{{ID: 37, Media: []domain.ShareMedia{
		{ID: 36, Version: 2, FileName: target.FileName, Status: "failed"},
		{ID: 1, Version: 2, FileName: hdtv + "HNTV.Gong.Suo.Zhu.Lian.E01.HDTV.1080i.MPEG2-NGB.ts", Status: "failed"},
		{ID: 3, Version: 2, FileName: hdtv + "HNTV.Gong.Suo.Zhu.Lian.E03.HDTV.1080i.MPEG2-NGB.mpeg", Status: "pending"},
		{ID: 101, Version: 2, FileName: base + "宫锁珠帘  36集  11.5g  已整理/宫锁珠帘-01.mp4", Status: "failed"},
		{ID: 202, Version: 2, FileName: base + "宫锁珠帘  79.52g  2012.1080P.37集全/宫锁珠帘 (10).mkv", Status: "failed"},
		// 翻拍版（目录年份明显不同）、其他剧、上一级不含片名的目录都不能被带上
		{ID: 301, Version: 2, FileName: base + "宫锁珠帘 1998版/宫锁珠帘-02.mp4", Status: "failed"},
		{ID: 401, Version: 2, FileName: base + "宫锁珠帘、宫2  36集-208.23GB  2012  1080I  舒畅.国语中字  已整理/Other.Show.E01.ts", Status: "failed"},
		{ID: 501, Version: 2, FileName: "TVB合集/已整理  电视剧/G  开头/宫锁心玉/宫锁心玉-01.mp4", Status: "failed"},
		{ID: 601, Version: 2, FileName: "TVB合集/已整理  电视剧/G  开头/宫锁珠帘-05.mp4", Status: "failed"},
	}}}
	items, err := s.buildManualSeriesBatch(target, []domain.ShareEpisode{{SeasonNumber: 1, EpisodeNumber: 36}}, records)
	if err != nil {
		t.Fatal(err)
	}
	got := map[int][2]int{}
	for _, item := range items[1:] {
		got[item.ID] = [2]int{item.Episodes[0].SeasonNumber, item.Episodes[0].EpisodeNumber}
		if item.Result.TmdbID != 215026 {
			t.Fatalf("result not copied: %+v", item.Result)
		}
	}
	want := map[int][2]int{1: {1, 1}, 3: {1, 3}, 101: {1, 1}, 202: {1, 10}}
	if len(got) != len(want) {
		t.Fatalf("propagated=%v want %v", got, want)
	}
	for id, v := range want {
		if got[id] != v {
			t.Fatalf("propagated=%v want %v", got, want)
		}
	}
}

func TestShareTrailingEpisode(t *testing.T) {
	for in, want := range map[string]int{"a/宫锁珠帘 (10).mkv": 10, "a/宫锁珠帘-01.mp4": 1, "a/宫锁珠帘 第12集.mp4": 12, "a/宫锁珠帘（3）.mkv": 3, "a/宫锁珠帘 2012.mkv": 0} {
		title, n := shareTrailingEpisode(in)
		if n != want || (want > 0 && title != "宫锁珠帘") {
			t.Errorf("%s: got %q %d want %d", in, title, n, want)
		}
	}
	if shareDirYearConflicts("/宫锁珠帘  79.52g  2012.1080P.37集全", 2012) || !shareDirYearConflicts("/宫锁珠帘 1998版", 2012) || shareDirYearConflicts("/宫锁珠帘  36集  11.5g", 2012) {
		t.Fatal("year conflict")
	}
}

// 作品没有类型（genre_ids=[]）时，同剧同步出的每个文件结果仍是空数组而不是 nil（nil 写库会触发 NOT NULL 失败，整批 409）。
func TestManualSeriesBatchKeepsEmptyGenreArrays(t *testing.T) {
	s := &ShareRecordService{tmdb: NewTmdbService("fixture", nil)}
	dir := "电视剧/宫锁珠帘  合集/宫锁珠帘  36集/"
	target := domain.ShareMedia{ID: 1, ShareID: 37, Version: 2, FileName: dir + "HNTV.Gong.Suo.Zhu.Lian.E35.ts", Result: &domain.TmdbIdentifyResult{Success: true, TmdbID: 215026, Title: "宫锁珠帘", Year: 2012, MediaType: "tv", GenreIDs: []int{}, Countries: []string{"CN"}}}
	records := []domain.ShareRecord{{ID: 37, Media: []domain.ShareMedia{
		{ID: 1, Version: 2, FileName: target.FileName, Status: "failed"},
		{ID: 2, Version: 2, FileName: dir + "HNTV.Gong.Suo.Zhu.Lian.E01.ts", Status: "failed"},
	}}}
	items, err := s.buildManualSeriesBatch(target, []domain.ShareEpisode{{SeasonNumber: 1, EpisodeNumber: 35}}, records)
	if err != nil || len(items) != 2 {
		t.Fatalf("items=%+v err=%v", items, err)
	}
	if items[1].Result.GenreIDs == nil || items[1].Result.Countries == nil || len(items[1].Result.Countries) != 1 {
		t.Fatalf("clone lost arrays: %+v", items[1].Result)
	}
	if c := cloneShareWorkResult(&domain.TmdbIdentifyResult{}); c.GenreIDs != nil || c.Countries != nil {
		t.Fatalf("nil should stay nil: %+v", c)
	}
}

func TestManualSeriesQueryPrefix(t *testing.T) {
	r := &domain.TmdbIdentifyResult{Title: "宫锁珠帘", MediaType: "tv"}
	m := domain.ShareMedia{FileName: "合集/G  开头/宫锁珠帘  合集/宫锁珠帘、宫2  36集/HNTV.Gong.Suo.Zhu.Lian.E35.ts", Result: r}
	if got := manualSeriesQueryPrefix(m); got != "合集/G  开头/宫锁珠帘  合集/" {
		t.Fatalf("prefix=%q", got)
	}
	m.FileName = "E01.mkv"
	if got := manualSeriesQueryPrefix(m); got != "" {
		t.Fatalf("root prefix=%q", got)
	}
	m.FileName = "剧集/Show/Season 1/Show.S01E01.mkv"
	if got := manualSeriesQueryPrefix(m); got != "剧集/Show/" {
		t.Fatalf("season prefix=%q", got)
	}
}

func TestManualIdentifySaveErrorIsReadable(t *testing.T) {
	if got := manualIdentifySaveError(errors.New("媒体已更新或删除，请刷新后重试"), 106).Error(); !strings.Contains(got, "106") || !strings.Contains(got, "未保存任何文件") {
		t.Fatal(got)
	}
	if got := manualIdentifySaveError(errors.New(`pq: null value in column "genre_ids"`), 106).Error(); !strings.Contains(got, "本次未保存任何文件") {
		t.Fatal(got)
	}
}
