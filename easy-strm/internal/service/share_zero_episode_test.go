package service

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"easy-strm/internal/domain"
)

var zeroVariety = latinShow{id: 91914, name: "中餐厅", original: "中餐厅", first: "2017-07-21", lang: "zh",
	seasons: map[int][3]string{0: {"特别篇", "2017-07-21", "5"}, 1: {"第 1 季", "2017-07-21", "11"}, 3: {"第 3 季", "2019-07-26", "3"}, 4: {"第 4 季", "2020-10-01", "2"}},
	episodes: map[int][]mockEpisode{
		0: {
			{1, "第三季 先导片：王俊凯杨紫姐弟重逢", "2019-07-19"},
			{2, "第二季 番外：旧季特辑", "2019-07-20"},    // 标了别的季，不参与
			{3, "第三季 会员Plus版第1期", "2019-07-26"}, // 首播当天，不早于第 1 集
			{4, "第四季 先导片A", "2020-09-25"},
			{5, "第四季 先导片B", "2020-09-28"},
		},
		3: {{1, "不可能完成的任务", "2019-07-26"}, {2, "第2期", "2019-08-02"}, {3, "第3期", "2019-08-09"}},
		4: {{1, "第1期", "2020-10-01"}, {2, "第2期", "2020-10-08"}},
	},
	queries: []string{"中餐厅"}}

var zeroKeyword = latinShow{id: 278324, name: "一路繁花", original: "一路繁花", first: "2025-01-11", lang: "zh",
	seasons: map[int][3]string{0: {"特别篇", "2024-12-31", "3"}, 1: {"第 1 季", "2025-01-11", "2"}},
	episodes: map[int][]mockEpisode{
		0: {{1, "第1季 一路繁花花诞日主题发布会", "2024-12-31"}, {2, "第1季 先导片 繁花团初相遇", "2025-01-10"}, {3, "第2季 先导片 再出发", "2026-01-10"}},
		1: {{1, "第1期上", "2025-01-11"}, {2, "第1期下", "2025-01-12"}},
	},
	queries: []string{"一路繁花"}}

var zeroNoSpecials = latinShow{id: 67559, name: "爸爸去哪儿", original: "爸爸去哪儿", first: "2013-10-11", lang: "zh",
	seasons:  map[int][3]string{4: {"第 4 季", "2016-10-07", "2"}},
	episodes: map[int][]mockEpisode{4: {{1, "先导片", "2016-10-07"}, {2, "第2期", "2016-10-14"}}},
	queries:  []string{"爸爸去哪儿"}}

var zeroRealE00 = latinShow{id: 7001, name: "零号剧", original: "零号剧", first: "2020-01-01", lang: "zh",
	seasons:  map[int][3]string{0: {"特别篇", "2019-12-25", "1"}, 1: {"第 1 季", "2020-01-01", "2"}},
	episodes: map[int][]mockEpisode{0: {{1, "先导片", "2019-12-25"}}, 1: {{0, "序章", "2019-12-31"}, {1, "第1集", "2020-01-01"}, {2, "第2集", "2020-01-08"}}},
	queries:  []string{"零号剧"}}

var zeroAsteroid = latinShow{id: 95479, name: "恋爱小行星", original: "恋する小惑星", first: "2020-01-03", lang: "ja",
	aliases: []string{"Koisuru Asteroid"},
	seasons: map[int][3]string{0: {"特别篇", "2020-03-20", "2"}, 1: {"第 1 季", "2020-01-03", "12"}},
	episodes: map[int][]mockEpisode{0: {{1, "迷你动画 地学部的日常", "2020-03-20"}, {2, "迷你动画 星空观测会", "2020-04-17"}},
		1: {{1, "第1集", "2020-01-03"}}},
	queries: []string{"恋爱小行星"}}

func identifyZero(t *testing.T, service *TmdbService, file string) *domain.TmdbIdentifyResult {
	t.Helper()
	result, err := service.IdentifyShareFile(WithRecognitionRound(context.Background()), file, "tmdb", "")
	if err != nil || result == nil {
		t.Fatalf("file=%s result=%+v err=%v", file, result, err)
	}
	return result
}

// TestShareZeroEpisodeMapsToSpecial SxxE00 只在特别篇里唯一对应时才识别成 S00Eyy。
func TestShareZeroEpisodeMapsToSpecial(t *testing.T) {
	service := latinTitleService(t, []latinShow{zeroVariety, zeroKeyword})
	for _, tc := range []struct {
		file    string
		id, ep  int
		message string
	}{
		// 第 3 季首播前 14 天内只有“第三季 先导片”（第二季番外被季标记排除，Plus版是首播当天）。
		{"综艺/中餐厅 (2017)/Season 3/中餐厅 - S03E00 - 第0集.mp4", 91914, 1, "首播前 14 天内唯一"},
		// 首播前有“发布会”和“先导片”两个特别篇，文件名关键词“先导片”唯一命中第 1 季那一个。
		{"综艺/一路繁花 (2025)/一路繁花.先导片.The.Blooming.Journey.S01E00..2025.2160p.WEB-DL.H265.AAC-ADWeb.mp4", 278324, 2, "关键词"},
		// 文件名只有“第0集”的按季目录取季号。
		{"综艺/中餐厅 (2017)/Season 3/第0集.mp4", 91914, 1, "S00E01"},
	} {
		result := identifyZero(t, service, tc.file)
		if !result.Success || result.TmdbID != tc.id || result.SeasonNumber != 0 || result.EpisodeNumber != tc.ep || !strings.Contains(result.Message, tc.message) {
			t.Fatalf("file=%s result=%+v", tc.file, result)
		}
		episodes, err := shareIdentifiedEpisodes(result, service.ParseFilename(tc.file))
		if err != nil || len(episodes) != 1 || episodes[0] != (domain.ShareEpisode{SeasonNumber: 0, EpisodeNumber: tc.ep}) {
			t.Fatalf("file=%s episodes=%v err=%v", tc.file, episodes, err)
		}
	}
}

// TestShareZeroEpisodeStaysPending 对应不唯一时保持待核对，并写明原因，而不是静默跳过。
func TestShareZeroEpisodeStaysPending(t *testing.T) {
	service := latinTitleService(t, []latinShow{zeroVariety, zeroNoSpecials})
	for _, tc := range []struct{ file, reason string }{
		{"综艺/中餐厅 (2017)/Season 4/中餐厅 - S04E00 - 第0集.mp4", "第 1 集播出前 14 天内有 2 个特别篇"},
		{"综艺/爸爸去哪儿 (2013)/Season 4/爸爸去哪儿 - S04E00 - 第0集.mp4", "没有特别篇"},
	} {
		result := identifyZero(t, service, tc.file)
		if result.Success || !strings.Contains(result.Message, "第0集待核对") || !strings.Contains(result.Message, tc.reason) || result.FailureReason != result.Message {
			t.Fatalf("file=%s result=%+v", tc.file, result)
		}
		if result.SeasonNumber != 4 || result.EpisodeNumber != 0 {
			t.Fatalf("file=%s pending E00 must keep S04E00: %+v", tc.file, result)
		}
	}
}

// TestShareZeroEpisodeKeepsTMDBEpisodeZero TMDB 该季真的收录了第 0 集时，SxxE00 / 第0集 直接保存为本季第 0 集，
// 不再对应到特别篇，也不进入待核对。
func TestShareZeroEpisodeKeepsTMDBEpisodeZero(t *testing.T) {
	for _, file := range []string{
		"国产剧/零号剧 (2020)/Season 1/零号剧 - S01E00 - 序章.mp4",
		"国产剧/零号剧 (2020)/Season 1/第0集.mp4",
		"国产剧/零号剧 (2020)/Season 1/零号剧.EP00.mp4",
	} {
		service := latinTitleService(t, []latinShow{zeroRealE00})
		result := identifyZero(t, service, file)
		if !result.Success || result.TmdbID != 7001 || result.SeasonNumber != 1 || result.EpisodeNumber != 0 || !strings.Contains(result.Message, "第 1 季第 0 集") {
			t.Fatalf("file=%s result=%+v", file, result)
		}
		episodes, err := shareIdentifiedEpisodes(result, service.ParseFilename(shareEpisodeInput(context.Background(), file, "")))
		if err != nil || len(episodes) != 1 || episodes[0] != (domain.ShareEpisode{SeasonNumber: 1, EpisodeNumber: 0}) {
			t.Fatalf("file=%s episodes=%v err=%v", file, episodes, err)
		}
	}
	// 生产基线规则（review_chinese_episode 已放宽到 0）下的“片名 第0集”。
	service := latinTitleService(t, []latinShow{zeroRealE00})
	payload, err := json.Marshal(baselineFilenameRules(t))
	if err != nil {
		t.Fatal(err)
	}
	service.SetFilenameRecognitionRuleStore(&memoryFilenameRuleStore{value: string(payload)})
	file := "国产剧/零号剧 (2020)/Season 1/零号剧 第0集.mp4"
	result := identifyZero(t, service, file)
	if !result.Success || result.SeasonNumber != 1 || result.EpisodeNumber != 0 {
		t.Fatalf("file=%s result=%+v", file, result)
	}
	if episodes, err := shareIdentifiedEpisodes(result, service.ParseFilename(file)); err != nil || len(episodes) != 1 || episodes[0] != (domain.ShareEpisode{SeasonNumber: 1, EpisodeNumber: 0}) {
		t.Fatalf("file=%s episodes=%v err=%v", file, episodes, err)
	}
	// 普通集与没有集号的文件不受影响：缺省的 0 不会变成第 0 集。
	service = latinTitleService(t, []latinShow{zeroRealE00})
	if result := identifyZero(t, service, "国产剧/零号剧 (2020)/Season 1/零号剧 - S01E02.mp4"); !result.Success || result.EpisodeNumber != 2 {
		t.Fatalf("regular episode result=%+v", result)
	}
	if _, err := shareIdentifiedEpisodes(&domain.TmdbIdentifyResult{Success: true, MediaType: "tv", SeasonNumber: 1}, service.ParseFilename("零号剧.mp4")); err == nil {
		t.Fatal("文件名没有集号时不能保存为第 0 集")
	}
}

// TestShareSpecialFolderKeyword S00Exx：目录作品唯一、文件名关键词在第 0 季唯一命中且编号一致才识别。
func TestShareSpecialFolderKeyword(t *testing.T) {
	service := latinTitleService(t, []latinShow{zeroAsteroid})
	result := identifyZero(t, service, "动漫/恋爱小行星 (2020)/SP/[Nekomoe kissaten][Mini][S00E01][地学部的日常][1080p][CHS].mp4")
	if !result.Success || result.TmdbID != 95479 || result.SeasonNumber != 0 || result.EpisodeNumber != 1 {
		t.Fatalf("result=%+v", result)
	}
	for _, file := range []string{
		// 没有可匹配的关键词：保持原行为（不识别）。
		"动漫/恋爱小行星 (2020)/SP/[Nekomoe kissaten][Mini][S00E01][1080p][CHS].mp4",
		// 关键词命中的特别篇编号与文件不一致：编号不可信，不识别。
		"动漫/恋爱小行星 (2020)/SP/[Nekomoe kissaten][Mini][S00E01][星空观测会][1080p][CHS].mp4",
	} {
		// 每个文件用独立服务：同目录兄弟文件一旦识别成功会按现有机制复用作品身份。
		if result := identifyZero(t, latinTitleService(t, []latinShow{zeroAsteroid}), file); result.Success {
			t.Fatalf("file=%s should stay unidentified, result=%+v", file, result)
		}
	}
}

func TestShareZeroEpisodeHelpers(t *testing.T) {
	for text, want := range map[string]int{"三": 3, "十": 10, "十一": 11, "二十": 20, "二十三": 23, "5": 5, "两": 2} {
		if got := chineseSeasonNumber(text); got != want {
			t.Fatalf("%s=%d want %d", text, got, want)
		}
	}
	for name, want := range map[string]int{"第三季 先导片": 3, "第 2 季面试篇": 2, "Season 4 Special": 4, "先导片": 0} {
		if got := shareSpecialSeasonLabel(name); got != want {
			t.Fatalf("%s=%d want %d", name, got, want)
		}
	}
	for file, want := range map[string]int{
		"综艺/中餐厅 (2017)/Season 3/中餐厅 第0集.mp4":            3, // 文件名没写季号 → 季目录
		"综艺/中餐厅 (2017)/第五季/中餐厅 第0集.mp4":                 5,
		"综艺/中餐厅 (2017)/Season 3/中餐厅 - S04E00 - 第0集.mp4": 1, // 文件名明确写了季号 → 用解析结果
		"综艺/中餐厅 (2017)/中餐厅 第0集.mp4":                     1, // 没有季目录 → 用解析结果
	} {
		if got := shareZeroEpisodeSeason(file, &ParsedFilename{Season: 1}); got != want {
			t.Fatalf("%s season=%d want %d", file, got, want)
		}
	}
	got := shareZeroEpisodeKeywords("综艺/一路繁花/一路繁花.先导片.The.Blooming.Journey.S01E00.2160p.WEB-DL.Remux.mp4", []string{"一路繁花", "The Blooming Journey"})
	if strings.Join(got, ",") != "先导片" {
		t.Fatalf("keywords=%v", got)
	}
}

// TestShareZeroEpisodeExportPath 对应到特别篇的第 0 集导出到 Season 00，与同季第 1 集不冲突；
// 持久化映射里明确存在的 SxxE00 导出为 SxxE00，结果里缺省的集号 0 仍拒绝导出。
func TestShareZeroEpisodeExportPath(t *testing.T) {
	service := NewShareStrmService(nil, nil, nil, nil, &OrganizeService{}, nil, nil, nil, nil)
	special := filesystemSource(1, 7, 100, filesystemEpisode(0, 1))
	special.Result.SeasonNumber, special.Result.EpisodeNumber = 0, 1
	regular := filesystemSource(2, 7, 100, filesystemEpisode(3, 1))
	regular.Result.SeasonNumber, regular.Result.EpisodeNumber = 3, 1
	a, err := service.strmRelativePath(special, domain.ShareFileInfo{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := service.strmRelativePath(regular, domain.ShareFileInfo{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if a == b || filepath.Base(filepath.Dir(a)) != "Season 00" || !strings.HasSuffix(a, "S00E01.strm") || !strings.HasSuffix(b, "S03E01.strm") {
		t.Fatalf("special=%s regular=%s", a, b)
	}
	if shareStrmIdentity(special, special.Episodes[0]) == shareStrmIdentity(regular, regular.Episodes[0]) {
		t.Fatal("item keys collide")
	}
	zero := filesystemSource(3, 7, 100, filesystemEpisode(3, 1))
	zero.Result.SeasonNumber, zero.Result.EpisodeNumber = 3, 0
	if _, err := service.strmRelativePath(zero, domain.ShareFileInfo{}, nil); err == nil {
		t.Fatal("unmapped episode 0 must not be exported")
	}
	explicit := filesystemSource(4, 7, 100, filesystemEpisode(3, 0))
	explicit.Result.SeasonNumber, explicit.Result.EpisodeNumber = 3, 0
	c, err := service.strmRelativePath(explicit, domain.ShareFileInfo{}, nil)
	if err != nil || filepath.Base(filepath.Dir(c)) != "Season 03" || !strings.HasSuffix(c, "S03E00.strm") {
		t.Fatalf("explicit S03E00 path=%s err=%v", c, err)
	}
	if shareStrmIdentity(explicit, explicit.Episodes[0]) == shareStrmIdentity(regular, regular.Episodes[0]) {
		t.Fatal("S03E00 and S03E01 item keys collide")
	}
}

// TestShareSpecialKeywordMatch S00Exx 特别篇唯一匹配：关键词只命中一个特别篇且编号一致（片名/别名不算关键词）。
func TestShareSpecialKeywordMatch(t *testing.T) {
	higurashi := latinShow{id: 25760, name: "寒蝉鸣泣之时", original: "ひぐらしのなく頃に", first: "2006-04-05", lang: "ja",
		seasons:  map[int][3]string{0: {"特别篇", "2007-08-02", "3"}, 1: {"第 1 季", "2006-04-05", "26"}},
		episodes: map[int][]mockEpisode{0: {{1, "特别篇「猫杀篇」", "2007-08-02"}, {2, "OVA『寒蝉鸣泣之时·礼』#01「羞晒篇」", "2009-02-25"}, {11, "OVA『寒蝉鸣泣之时·扩 ～Outbreak～』", "2013-08-15"}}},
		queries:  []string{"寒蝉鸣泣之时"}}
	service := latinTitleService(t, []latinShow{higurashi})
	exclude := []string{"寒蝉鸣泣之时", "ひぐらしのなく頃に", "Higurashi no Naku Koro ni"}
	for file, want := range map[string]bool{
		"SP/[DBD][寒蝉鸣泣之时][S00E01][猫杀篇][1080P].mkv":                                       true,
		"SP/[DBD][寒蝉鸣泣之时][S00E02][猫杀篇][1080P].mkv":                                       false, // 编号不一致
		"SP/[DBD][寒蝉鸣泣之时][S00E01][1080P].mkv":                                            false, // 没有关键词
		"SP/[路基艾尔][寒蝉鸣泣之时 扩 Higurashi no Naku Koro ni kaku outbreak][S00E11][1080P].mkv": true,
		"SP/[DBD][寒蝉鸣泣之时][S00E01][寒蝉鸣泣之时][1080P].mkv":                                    false, // 片名不算关键词
	} {
		episode := 1
		if strings.Contains(file, "E02") {
			episode = 2
		} else if strings.Contains(file, "E11") {
			episode = 11
		}
		got, err := service.shareSpecialKeywordMatch(WithRecognitionRound(context.Background()), 25760, file, episode, exclude)
		if err != nil || got != want {
			t.Fatalf("%s got=%v want=%v err=%v", file, got, want, err)
		}
	}
}
