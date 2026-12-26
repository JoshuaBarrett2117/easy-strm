package service

import "testing"

// 迭代 A 回归样本：分享 5「缺少季集信息」各类型的脱敏代表样本（2026-12-22 线上分类）。
func TestIterAShareEpisodeParsing(t *testing.T) {
	s := &TmdbService{}
	cases := []struct {
		name, file, title string
		season            int
		episodes          []int
		year              int
	}{
		{"quote_title", "学戦都市アスタリスク/[DMG] 学戦都市アスタリスク S01E01「華焔の魔女」[BDRip].mp4", "学戦都市アスタリスク", 1, []int{1}, 0},
		{"quote_title_double", "某番/[GRP] 某番 S02E11『最終話』[1080P].mkv", "某番", 2, []int{11}, 0},
		{"quote_title_paren", "某剧/某剧 S01E03（国语）.mp4", "某剧", 1, []int{3}, 0},
		{"bare_sxe_parent", "超速摇摇 (1998)/S01.480p.国语/S01E01.480p.国语.mp4", "超速摇摇", 1, []int{1}, 1998},
		{"bare_sxe_season_dir", "Some Show (2020)/Season 2/S02E05.1080p.mkv", "Some Show", 2, []int{5}, 2020},
		{"bare_sxe_cn_season_dir", "某剧 2019/第1季/S01E10.mp4", "某剧", 1, []int{10}, 2019},
		{"roman_bracket_tail", "[KxIX]Shuumatsu Nani Shitemasuka S01E01[GB][1080P].mp4", "Shuumatsu Nani Shitemasuka", 1, []int{1}, 0},
		{"special_s00", "头文字D (1998)/S00/S00E07 [DBD-Raws][新剧场版1].mkv", "头文字D", 0, []int{7}, 1998},
		{"multi_episode", "Transformers.EarthSpark.S01E01E02.1080p.mkv", "Transformers EarthSpark", 1, []int{1, 2}, 0},
		{"filename_title_wins", "错误目录名 (2001)/正确片名 S01E02.mkv", "正确片名", 1, []int{2}, 2001},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := s.ParseFilename(tc.file)
			if p.MediaType != "tv" || p.Title != tc.title || p.Season != tc.season || p.Year != tc.year || !equalInts(p.Episodes, tc.episodes) {
				t.Fatalf("parse %q = title %q type %s S%d eps %v year %d", tc.file, p.Title, p.MediaType, p.Season, p.Episodes, p.Year)
			}
		})
	}
}

func TestIterABareSxeWithoutParentTitleStaysUnparsed(t *testing.T) {
	p := (&TmdbService{}).ParseFilename("S01/S01E01.mkv")
	if p.HasEpisode() && p.Title == "" {
		t.Fatalf("无片名时不应凭空生成标题: %+v", p)
	}
}

func TestIterAShareSpecialRouteReason(t *testing.T) {
	cases := map[string]string{
		"美少女战士/Movie/美少女战士R剧场版：花朵的约定 1993.mp4": "缺少季集信息：剧场版文件，请人工确认为电影或特别篇（S00）",
		"北斗神拳(1984)/Specials/健次郎传.mkv":         "缺少季集信息：特别篇目录下无季集号，请人工确认对应的特别篇（S00）集号",
		"某剧/某剧 第一集.mkv":                        "",
	}
	for file, want := range cases {
		if got := shareSpecialRouteReason(file); got != want {
			t.Fatalf("%q => %q, want %q", file, got, want)
		}
	}
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
