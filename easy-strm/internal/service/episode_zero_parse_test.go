package service

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
)

// baselineRuleService 用数据库基线里的默认规则（含 review_ 系列）构造解析服务，模拟生产配置的加载路径。
func baselineRuleService(t *testing.T) *TmdbService {
	t.Helper()
	payload, err := json.Marshal(baselineFilenameRules(t))
	if err != nil {
		t.Fatal(err)
	}
	s := NewTmdbService("", nil)
	s.SetFilenameRecognitionRuleStore(&memoryFilenameRuleStore{value: string(payload)})
	return s
}

// TestParseExplicitEpisodeZero 明确的第 0 集写法（S01E00、E00、EP00、第0集、第00集、S01 EP00）解析为集号 0，
// 并通过 HasEpisode 与“没有集号”区分；电影和无集号文件不会变成第 0 集。
func TestParseExplicitEpisodeZero(t *testing.T) {
	s := baselineRuleService(t)
	for _, tt := range []struct {
		file          string
		title         string
		season        int
		episodes      []int
		hasEpisode    bool
		wantMediaType string
	}{
		{"Show.Name.S01E00.mkv", "Show Name", 1, []int{0}, true, "tv"},
		{"Show.Name.S02E00E01.mkv", "Show Name", 2, []int{0, 1}, true, "tv"},
		{"Show.Name.S00E00.mkv", "Show Name", 0, []int{0}, true, "tv"},
		{"葬送的芙莉莲 E00.mp4", "葬送的芙莉莲", 1, []int{0}, true, "tv"},
		{"葬送的芙莉莲 EP00.mp4", "葬送的芙莉莲", 1, []int{0}, true, "tv"},
		{"勇士之城EP00.mp4", "勇士之城", 1, []int{0}, true, "tv"},
		{"中餐厅 第0集.mp4", "中餐厅", 1, []int{0}, true, "tv"},
		{"中餐厅第00集.mp4", "中餐厅", 1, []int{0}, true, "tv"},
		{"庆余年 第2季 第00集.mp4", "庆余年", 2, []int{0}, true, "tv"},
		{"Douluo.Dalu.S01.EP000.2019.mkv", "Douluo Dalu", 1, []int{0}, true, "tv"},
		// 普通集号与无集号文件保持原状。
		{"中餐厅 第5集.mp4", "中餐厅", 1, []int{5}, true, "tv"},
		{"Show.Name.mkv", "Show Name", 0, nil, false, "movie"},
		{"Inception.2010.1080p.BluRay.mkv", "Inception", 0, nil, false, "movie"},
	} {
		t.Run(tt.file, func(t *testing.T) {
			p := s.ParseFilename(tt.file)
			sameEpisodes := reflect.DeepEqual(p.Episodes, tt.episodes) || len(p.Episodes) == 0 && len(tt.episodes) == 0
			if p.Title != tt.title || p.Season != tt.season || !sameEpisodes || p.HasEpisode() != tt.hasEpisode || p.MediaType != tt.wantMediaType {
				t.Fatalf("parsed=%+v has=%v", p, p.HasEpisode())
			}
			if tt.hasEpisode && p.Episode != tt.episodes[0] {
				t.Fatalf("首集应为 %d: %+v", tt.episodes[0], p)
			}
		})
	}
	if (*ParsedFilename)(nil).HasEpisode() {
		t.Fatal("nil 解析结果不能有集号")
	}
}

// TestReviewEpisodeZeroUpgradeOnlyTouchesBaselinePatterns 只有与基线完全一致的 review_ 表达式被升级，
// 用户改过的表达式保持不变；升级后的规则仍能匹配各自示例。
func TestReviewEpisodeZeroUpgradeOnlyTouchesBaselinePatterns(t *testing.T) {
	baseline := map[string]string{}
	for _, rule := range baselineFilenameRules(t) {
		baseline[rule.ID] = rule.Pattern
	}
	for id, upgrade := range reviewEpisodeZeroUpgrades {
		if baseline[id] != upgrade[0] {
			t.Fatalf("%s 升级前表达式与基线不一致:\n%s\n%s", id, baseline[id], upgrade[0])
		}
		if got := upgradeReviewEpisodeZeroPattern(id, upgrade[0]); got != upgrade[1] {
			t.Fatalf("%s 未升级: %s", id, got)
		}
		custom := upgrade[0] + "x"
		if got := upgradeReviewEpisodeZeroPattern(id, custom); got != custom {
			t.Fatalf("%s 自定义表达式被改写: %s", id, got)
		}
	}
	if got := upgradeReviewEpisodeZeroPattern("review_fansub_episode", baseline["review_fansub_episode"]); got != baseline["review_fansub_episode"] {
		t.Fatalf("字幕组方括号集号不应放宽: %s", got)
	}
	rules := baselineRuleService(t).GetFilenameRecognitionRules().Rules
	if _, _, err := validateAndCompileFilenameRecognitionRules(rules); err != nil {
		t.Fatalf("升级后的规则无效: %v", err)
	}
	for _, rule := range rules {
		if upgrade, ok := reviewEpisodeZeroUpgrades[rule.ID]; ok && rule.Pattern != upgrade[1] {
			t.Fatalf("%s 加载后未升级: %s", rule.ID, rule.Pattern)
		}
	}
}

// TestShareContextEpisodeZero 分享上下文：季目录下只有“第0集”的文件改写为 SxxE00，剧集目录里的“片名 - 00”推断为第 0 集；
// 电影不推断集号。（“片名 第0集”的季号由识别阶段按季目录确定，见 shareZeroEpisodeSeason。）
func TestShareContextEpisodeZero(t *testing.T) {
	s := baselineRuleService(t)
	for _, tt := range []struct {
		file     string
		season   int
		episodes []int
	}{
		{"综艺/中餐厅 (2017)/Season 3/第0集.mp4", 3, []int{0}},
		{"剧集/某剧/某剧 - 00.mkv", 1, []int{0}},
	} {
		p := s.ParseFilename(shareEpisodeInput(context.Background(), tt.file, "tv"))
		if p.Season != tt.season || !reflect.DeepEqual(p.Episodes, tt.episodes) {
			t.Fatalf("%s: %+v", tt.file, p)
		}
	}
	if p := s.ParseFilename(shareEpisodeInput(context.Background(), "电影/某电影 (2020)/某电影.mkv", "movie")); p.HasEpisode() {
		t.Fatalf("电影不能有集号: %+v", p)
	}
}

// TestRenameParserEpisodeZero 重命名解析器区分 S00E00 与无季集标记，S01E00 推断为剧集。
func TestRenameParserEpisodeZero(t *testing.T) {
	s := &RenameService{}
	for _, tt := range []struct {
		name      string
		season    int
		episode   int
		has       bool
		mediaType string
	}{
		{"Show.S00E00.mkv", 0, 0, true, "tv"},
		{"Show.S01E00.mkv", 1, 0, true, "tv"},
		{"Show.E00.mkv", 1, 0, true, "tv"},
		{"Movie.2020.mkv", 0, 0, false, "movie"},
	} {
		p := s.parseSeasonEpisode(tt.name)
		if p.Season != tt.season || p.Episode != tt.episode || p.HasEpisode != tt.has || normalizeRenameMediaType("", p) != tt.mediaType {
			t.Fatalf("%s: %+v", tt.name, p)
		}
	}
}
