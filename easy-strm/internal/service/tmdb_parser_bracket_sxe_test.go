package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"easy-strm/internal/domain"
)

type bracketRuleStore struct{ value string }

func (s bracketRuleStore) GetByKey(key string) (*domain.SystemConfig, error) {
	return &domain.SystemConfig{ConfigKey: key, ConfigVal: s.value}, nil
}
func (s bracketRuleStore) Upsert(string, string) error { return nil }

// 线上保存的旧版 tv_sxe（集号后只接受空白）与 movie_quality_no_year：方括号季集不能被画质规则抢成电影。
const legacyStoredSxeRules = `[
 {"id":"tv_sxe","name":"SxxExx 标准剧集","media_type":"tv","enabled":true,"priority":10,"pattern":"(?i)^(?P<title>.+?)\\s*S(?P<season>\\d{1,2})E(?P<episode>\\d{1,3})(?:\\s+.*)?$"},
 {"id":"movie_year","name":"电影标题与年份","media_type":"movie","enabled":true,"priority":70,"pattern":"^(?P<title>.+?)\\s+(?P<year>19\\d{2}|20\\d{2})(?:\\s+.*)?$"},
 {"id":"movie_quality_no_year","name":"无年份画质电影","media_type":"movie","enabled":true,"priority":75,"pattern":"(?i)^(?P<title>.+?)\\s+(?:2160p|1080p|720p|4k|web[- ]?dl|blu[- ]?ray|hdr|杜比|蓝光)(?:\\s+.*)?$"}
]`

// TestParseFilenameBracketSeasonEpisode 覆盖分享 5 动漫的真实命名：[字幕组][片名][S01E07][画质]。
func TestParseFilenameBracketSeasonEpisode(t *testing.T) {
	cases := []struct {
		name     string
		title    string
		season   int
		episodes []int
	}{
		{"[JYFanSub][Mix - Meisei Story][S01E07][GB][1080P][MP4].mp4", "Mix Meisei Story", 1, []int{7}},
		{"[Mmch.sub][SSSS.Gridman][S01E01][BDRIP][GB][1080P].mp4", "SSSS Gridman", 1, []int{1}},
		{"[SweetSub&LoliHouse] Mushikaburi Hime [S01E01][WebRip 1080p HEVC-10bit AAC ASSx2].mkv", "Mushikaburi Hime", 1, []int{1}},
		{"[Kamigami&VCB-Studio] Ajin [S01E01][Ma10p_1080p][x265_flac].mkv", "Ajin", 1, []int{1}},
		{"[XKsub][boku-ben_S2][S02E09][1080p_HEVC-10bit][WEBrip][MKV].mkv", "boku ben S2", 2, []int{9}},
		{"[Slime Taoshite 300-nen][S01E12][BIG5][1080P].mp4", "Slime Taoshite 300 nen", 1, []int{12}},
		{"[HYSUB]Jashin-chan Dropkick X[S01E04][GB_MP4][1920X1080].mp4", "Jashin chan Dropkick X", 1, []int{4}},
		{"[Title S01E07][1080p].mkv", "Title", 1, []int{7}},
		{"【字幕组】【片名】【S03E11】【1080P】.mp4", "片名", 3, []int{11}},
		// 点号、下划线、连字符紧跟集号：输入转换已统一为空格。
		{"Show.Name.S01E07.1080p.WEB-DL.mkv", "Show Name", 1, []int{7}},
		{"Show_Name_S01E07_1080p.mkv", "Show Name", 1, []int{7}},
		{"Show-Name-S01E07-GROUP.mkv", "Show Name", 1, []int{7}},
	}
	for _, store := range []FilenameRecognitionRuleStore{nil, bracketRuleStore{legacyStoredSxeRules}} {
		s := NewTmdbService("", nil)
		if store != nil {
			s.SetFilenameRecognitionRuleStore(store)
		}
		for _, tc := range cases {
			p := s.ParseFilename(tc.name)
			if p.MediaType != "tv" || p.Title != tc.title || p.Season != tc.season || p.Episode != tc.episodes[0] || !reflect.DeepEqual(p.Episodes, tc.episodes) {
				t.Errorf("store=%v %q => %+v", store != nil, tc.name, p)
			}
		}
	}
}

// TestParseFilenameBracketSeasonEpisodeKeepsOtherShapes 方括号拆分只针对 SxxEyy，不影响普通电影、季号目录与字幕组纯集号命名。
func TestParseFilenameBracketSeasonEpisodeKeepsOtherShapes(t *testing.T) {
	s := NewTmdbService("", nil)
	s.SetFilenameRecognitionRuleStore(bracketRuleStore{legacyStoredSxeRules})
	if p := s.ParseFilename("[电影][Inception][2010][1080P].mkv"); p.MediaType != "movie" || p.Episode != 0 {
		t.Fatalf("电影不应变成剧集: %+v", p)
	}
	if p := s.ParseFilename("Inception.2010.1080p.BluRay.mkv"); p.MediaType != "movie" || p.Title != "Inception" || p.Year != 2010 {
		t.Fatalf("普通电影解析回归: %+v", p)
	}
	if got, changed := unwrapBracketSeasonEpisode("[JYFanSub][Mix Meisei Story] S01 [GB][1080P][MP4]"); changed {
		t.Fatalf("只有季号不应改写: %q", got)
	}
	// 合并集只有内置规则支持（线上保存的旧 tv_sxe 不含 episodes 组，属原有限制）。
	builtin := NewTmdbService("", nil)
	if p := builtin.ParseFilename("[Group][Title][S01E01E02][1080P].mp4"); p.Title != "Title" || !reflect.DeepEqual(p.Episodes, []int{1, 2}) {
		t.Fatalf("方括号合并集: %+v", p)
	}
	if p := builtin.ParseFilename("你是谁 - S01E01E02 .mp4"); p.Title != "你是谁" || !reflect.DeepEqual(p.Episodes, []int{1, 2}) {
		t.Fatalf("普通 SxxEyy 回归: %+v", p)
	}
}

// TestShareDeadFilenameTmdbIDFallsBackToSearch 文件名 [tmdbid=] 在 TMDB 已 404 时回退片名检索，而不是整条报错。
func TestShareDeadFilenameTmdbIDFallsBackToSearch(t *testing.T) {
	var detailCalls, searchCalls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/tv/236119":
			detailCalls++
			http.Error(w, `{"status_code":34}`, http.StatusNotFound)
		case "/search/tv":
			searchCalls++
			json.NewEncoder(w).Encode(map[string]any{"results": []any{map[string]any{"id": 32231, "name": "大秦帝国之裂变", "original_name": "大秦帝国之裂变", "first_air_date": "2009-01-01"}}})
		case "/tv/32231/season/1":
			json.NewEncoder(w).Encode(map[string]any{"season_number": 1, "air_date": "2009-01-01"})
		default:
			json.NewEncoder(w).Encode(map[string]any{"results": []any{}})
		}
	}))
	defer server.Close()
	s := NewTmdbService("test", nil)
	s.baseURL = server.URL
	s.httpClient = server.Client()
	got, err := s.IdentifyShareFile(context.Background(), "国产剧集/2009/大秦帝国之裂变 (2009)/season1/大秦帝国之裂变 (2009) S01E01 [tmdbid=236119].mp4", "tmdb", "auto")
	if err != nil {
		t.Fatalf("404 不应直接报错: %v", err)
	}
	if detailCalls == 0 || searchCalls == 0 || got == nil || !got.Success || got.TmdbID != 32231 {
		t.Fatalf("应回退片名检索: detail=%d search=%d result=%+v", detailCalls, searchCalls, got)
	}
}

// TestShareExplicitTmdbIDOtherErrorsStillFail TMDB 非 404 错误（限流、5xx）仍按原样报错，不静默改用片名。
func TestShareExplicitTmdbIDOtherErrorsStillFail(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer server.Close()
	s := NewTmdbService("test", nil)
	s.baseURL = server.URL
	s.httpClient = server.Client()
	if _, err := s.IdentifyShareFile(context.Background(), "搜查班长1958 (2024) S01E03 [tmdbid=216292].mkv", "tmdb", "auto"); err == nil {
		t.Fatal("500 应保持报错")
	}
	if !isTmdbNotFound(TmdbStatusError{StatusCode: 404}) || isTmdbNotFound(TmdbStatusError{StatusCode: 429}) {
		t.Fatal("isTmdbNotFound 判定错误")
	}
}
