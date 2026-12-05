package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"easy-strm/internal/dao"
	"easy-strm/internal/domain"
	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
)

type latinShow struct {
	id                    int
	name, original, first string
	lang                  string
	aliases               []string
	typedAliases          map[string]string
	// seasons: 季号 → [季名, 播出日期, 集数]
	seasons map[int][3]string
	// queries: 能搜到该剧的查询词
	queries []string
	// episodes: 季号 → 集目录（可选，季详情接口返回）
	episodes map[int][]mockEpisode
}

type mockEpisode struct {
	n         int
	name, air string
}

func latinTitleService(t *testing.T, shows []latinShow) *TmdbService {
	t.Helper()
	client := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	dao.InitTaskRedisDAO(client)
	t.Cleanup(func() { dao.InitTaskRedisDAO(nil); client.Close() })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/search/tv" {
			query := r.URL.Query().Get("query")
			results := []any{}
			for _, show := range shows {
				for _, q := range show.queries {
					if strings.EqualFold(q, query) {
						results = append(results, map[string]any{"id": show.id, "name": show.name, "original_name": show.original, "first_air_date": show.first, "original_language": show.lang})
						break
					}
				}
			}
			json.NewEncoder(w).Encode(map[string]any{"results": results})
			return
		}
		if r.URL.Path == "/search/movie" {
			fmt.Fprint(w, `{"results":[]}`)
			return
		}
		for _, show := range shows {
			base := fmt.Sprintf("/tv/%d", show.id)
			switch {
			case r.URL.Path == base:
				seasons := []any{}
				last := show.first
				for n, s := range show.seasons {
					var count int
					fmt.Sscan(s[2], &count)
					seasons = append(seasons, map[string]any{"season_number": n, "name": s[0], "air_date": s[1], "episode_count": count})
					if s[1] > last {
						last = s[1]
					}
				}
				json.NewEncoder(w).Encode(map[string]any{"id": show.id, "name": show.name, "original_name": show.original, "first_air_date": show.first, "last_air_date": last, "seasons": seasons})
				return
			case r.URL.Path == base+"/alternative_titles":
				items := []any{}
				for _, a := range show.aliases {
					items = append(items, map[string]any{"title": a, "iso_3166_1": "US"})
				}
				for a, kind := range show.typedAliases {
					items = append(items, map[string]any{"title": a, "iso_3166_1": "CN", "type": kind})
				}
				json.NewEncoder(w).Encode(map[string]any{"results": items})
				return
			case r.URL.Path == base+"/translations":
				fmt.Fprint(w, `{"translations":[]}`)
				return
			case strings.HasPrefix(r.URL.Path, base+"/season/"):
				var n int
				fmt.Sscan(strings.TrimPrefix(r.URL.Path, base+"/season/"), &n)
				if s, ok := show.seasons[n]; ok {
					episodes := []any{}
					for _, ep := range show.episodes[n] {
						episodes = append(episodes, map[string]any{"episode_number": ep.n, "name": ep.name, "air_date": ep.air})
					}
					json.NewEncoder(w).Encode(map[string]any{"season_number": n, "name": s[0], "air_date": s[1], "episodes": episodes})
					return
				}
			}
		}
		if strings.Contains(r.URL.Path, "/season/") {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `{"results":[],"translations":[]}`)
	}))
	t.Cleanup(server.Close)
	service := NewTmdbService("mock-only", nil)
	service.baseURL, service.httpClient = server.URL, server.Client()
	return service
}

var yuruyuri = latinShow{id: 52891, name: "摇曳百合", original: "ゆるゆり", first: "2011-07-05", lang: "ja",
	aliases: []string{"YuruYuri"},
	seasons: map[int][3]string{0: {"特别篇", "2011-11-16", "14"}, 1: {"摇曳百合", "2011-07-05", "12"}, 2: {"摇曳百合♪♪", "2012-07-02", "12"}, 3: {"摇曳百合 3☆High！", "2015-10-05", "12"}},
	queries: []string{"摇曳百合", "Yuru Yuri", "Yuruyuri", "YuruYuri"}}

// TestShareSeasonNamedAsSeriesNotAmbiguous 第 1 季名称等于剧名（或只多标点）时，不能与文件明确的季号冲突。
func TestShareSeasonNamedAsSeriesNotAmbiguous(t *testing.T) {
	service := latinTitleService(t, []latinShow{yuruyuri})
	for _, tc := range []struct {
		file   string
		season int
	}{
		{"动漫/摇曳百合 (2011)/S01/[CASO][Yuruyuri][S01E01][BDRIP][1920x1080][X264xFLAC][2322573A].mkv", 1},
		{"动漫/摇曳百合 (2011)/S02/[CASO][Yuruyuri2][S02E01][BDRIP][1920x1080][x264_FLAC][C38B0799].mkv", 2},
		{"动漫/摇曳百合 (2011)/S03/[HKACG feat. PNT][Yuru Yuri San Hai!][S03E01][GB][Final][x264_AAC][720P].mp4", 3},
	} {
		result, err := service.IdentifyShareFile(WithRecognitionRound(context.Background()), tc.file, "tmdb", "")
		if err != nil || result == nil || !result.Success || result.TmdbID != 52891 || result.SeasonNumber != tc.season || result.EpisodeNumber != 1 {
			t.Fatalf("file=%s result=%+v err=%v", tc.file, result, err)
		}
	}
}

// TestShareSeasonNameDistinctive 只有逐字带出区别符号的标题才能作为具名季证据。
func TestShareSeasonNameDistinctive(t *testing.T) {
	c := domain.TmdbSearchResult{Title: "摇曳百合", OriginalTitle: "ゆるゆり"}
	cases := []struct {
		title, season string
		want          bool
	}{
		{"摇曳百合", "摇曳百合", false},
		{"摇曳百合", "摇曳百合♪♪", false},
		{"摇曳百合♪♪", "摇曳百合♪♪", true},
		{"摇曳百合 3☆High！", "摇曳百合 3☆High！", true},
		{"天降之物f", "天降之物f", true},
	}
	for _, tc := range cases {
		if got := shareSeasonNameDistinctive(tc.title, tc.season, c); got != tc.want {
			t.Fatalf("title=%q season=%q got=%v want=%v", tc.title, tc.season, got, tc.want)
		}
	}
}

func TestShareSeasonlessTitle(t *testing.T) {
	cases := []struct {
		title  string
		season int
		want   string
	}{
		{"Yuru Yuri San Hai!", 3, "Yuru Yuri"},
		{"Yuru Yuri San Hai!", 2, ""},
		{"Yuruyuri2", 2, "Yuruyuri"},
		{"Yuruyuri2", 3, ""},
		{"RWBY Volume 7", 7, "RWBY"},
		{"Ajin 2nd Season", 2, "Ajin"},
		{"Shingeki no Kyojin The Final Season", 4, "Shingeki no Kyojin"},
		{"Sora no Otoshimono II", 2, "Sora no Otoshimono"},
		{"Sora no Otoshimono II", 3, ""},
		{"Overlord S3", 3, "Overlord"},
		{"Season 2", 2, ""},
		{"Takagi San", 1, ""},
		{"摇曳百合 2", 2, ""},
		{"Mob Psycho 100", 1, ""},
	}
	for _, tc := range cases {
		if got := shareSeasonlessTitle(tc.title, tc.season); got != tc.want {
			t.Fatalf("title=%q season=%d got=%q want=%q", tc.title, tc.season, got, tc.want)
		}
	}
}

func TestShareTitleTypo(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"vindlandsaga", "vinlandsaga", true},
		{"gleipnir", "nier", false},
		{"ajin", "ajim", false},        // 太短不做容错
		{"overlord", "overlorf", true}, // 8 字符差 1
		{"overlord", "ovelrorf", false},
		{"yahariorenoseishun", "yahariorenoseisyun", true},
	}
	for _, tc := range cases {
		if got := shareTitleTypo(tc.a, tc.b); got != tc.want {
			t.Fatalf("%q vs %q got=%v want=%v", tc.a, tc.b, got, tc.want)
		}
	}
}

// TestShareFolderEvidenceFallback 文件名片名拼错时，用“中文名 (年份)”目录兜底，并要求季集存在、片名小拼写差异。
func TestShareFolderEvidenceFallback(t *testing.T) {
	vinland := latinShow{id: 88803, name: "冰海战记", original: "ヴィンランド・サガ", first: "2019-07-08", lang: "ja",
		aliases: []string{"Vinland Saga"}, seasons: map[int][3]string{1: {"第 1 季", "2019-07-08", "24"}, 2: {"第 2 季", "2023-01-10", "24"}},
		queries: []string{"冰海战记", "Vinland Saga"}}
	nier := latinShow{id: 203737, name: "尼尔：机械纪元", original: "NieR:Automata Ver1.1a", first: "2023-01-08", lang: "ja",
		seasons: map[int][3]string{1: {"第 1 季", "2023-01-08", "24"}}, queries: []string{"尼尔：机械纪元"}}
	gleipnir := latinShow{id: 96203, name: "格莱普尼尔", original: "グレイプニル", first: "2020-04-05", lang: "ja",
		aliases: []string{"Gleipnir"}, seasons: map[int][3]string{1: {"第 1 季", "2020-04-05", "13"}}, queries: []string{"Gleipnir"}}
	service := latinTitleService(t, []latinShow{vinland, nier, gleipnir})
	ok := []struct {
		file            string
		season, episode int
	}{
		{"动漫/冰海战记 (2019)/冰海战记.Vindland.Saga.S01.1080P-悠哈璃羽字幕社/[UHA-WINGS][Vindland Saga][S01E01][BDRIP x264 1080p].mkv", 1, 1},
	}
	for _, tc := range ok {
		result, err := service.IdentifyShareFile(WithRecognitionRound(context.Background()), tc.file, "tmdb", "")
		if err != nil || result == nil || !result.Success || result.TmdbID != 88803 || result.SeasonNumber != tc.season || result.EpisodeNumber != tc.episode {
			t.Fatalf("file=%s result=%+v err=%v", tc.file, result, err)
		}
	}
	for _, file := range []string{
		// 目录放错：目录说是尼尔，文件名是 Gleipnir，不能按目录认成尼尔。
		"动漫/尼尔：机械纪元 (2023)/[Nekomoe kissaten][Gleipnir] S01 [BDRip][1080p][CHS]/[Nekomoe kissaten][Gleipnir][S01E01][1080p][CHS].mp4",
		// 季集在目录作品里不存在。
		"动漫/冰海战记 (2019)/冰海战记.Vindland.Saga.S03/[UHA-WINGS][Vindland Saga][S03E01][BDRIP x264 1080p].mkv",
		// 年份对不上。
		"动漫/冰海战记 (2009)/Vindland.Saga.S01/[UHA-WINGS][Vindland Saga][S01E01][BDRIP x264 1080p].mkv",
	} {
		result, err := service.IdentifyShareFile(WithRecognitionRound(context.Background()), file, "tmdb", "")
		if err != nil || result == nil || result.Success {
			t.Fatalf("file=%s should stay unidentified, result=%+v err=%v", file, result, err)
		}
	}
}

// TestShareTVTieBreakBySeasonEpisode 同分候选只有一个包含文件季集时才采用。
func TestShareTVTieBreakBySeasonEpisode(t *testing.T) {
	a := latinShow{id: 1, name: "Same Show", original: "Same Show", first: "2010-01-01", lang: "en", seasons: map[int][3]string{1: {"Season 1", "2010-01-01", "10"}}, queries: []string{"Same Show"}}
	b := latinShow{id: 2, name: "Same Show", original: "Same Show", first: "2010-06-01", lang: "en", seasons: map[int][3]string{1: {"Season 1", "2010-06-01", "10"}, 2: {"Season 2", "2011-01-01", "8"}}, queries: []string{"Same Show"}}
	service := latinTitleService(t, []latinShow{a, b})
	ctx := WithRecognitionRound(context.Background())
	q := ShareMediaQuery{Titles: []string{"Same Show"}, MediaType: "tv", Season: 2, episode: 3, filename: "剧集/Same Show/Same Show S02E03.mkv"}
	q.Evidence = &shareRecognitionEvidence{}
	candidates := []domain.TmdbSearchResult{{TmdbID: 1, Title: "Same Show", OriginalTitle: "Same Show", MediaType: "tv", Year: 2010}, {TmdbID: 2, Title: "Same Show", OriginalTitle: "Same Show", MediaType: "tv", Year: 2010}}
	best, err := service.breakShareTVTie(ctx, q, q.filename, []*domain.TmdbSearchResult{&candidates[0], &candidates[1]})
	if err != nil || best == nil || best.TmdbID != 2 {
		t.Fatalf("best=%+v err=%v", best, err)
	}
	q.Season, q.episode = 1, 3
	best, err = service.breakShareTVTie(ctx, q, q.filename, []*domain.TmdbSearchResult{&candidates[0], &candidates[1]})
	if err != nil || best != nil {
		t.Fatalf("both fit season 1, must stay ambiguous: best=%+v err=%v", best, err)
	}
}

func TestRedactURLSecrets(t *testing.T) {
	in := `Get "https://api.themoviedb.org/3/search/tv?api_key=abcdef123456&language=zh-CN&query=x": context deadline exceeded`
	out := redactURLSecrets(in)
	if strings.Contains(out, "abcdef123456") || !strings.Contains(out, "api_key=***&language=zh-CN") {
		t.Fatalf("out=%s", out)
	}
}

func TestAIErrorDetail(t *testing.T) {
	body := `{"error":{"message":"unknown provider for model deepseek-v4.1-flash (key sk-secret)","type":"invalid_request_error","code":"model_not_found","param":"model"}}`
	got := aiErrorDetail(io.NopCloser(strings.NewReader(body)), "sk-secret")
	if got != "：unknown provider for model deepseek-v4.1-flash (key ***)（model_not_found）" {
		t.Fatalf("got=%q", got)
	}
	if aiErrorDetail(strings.NewReader("<html>bad gateway</html>"), "") != "" {
		t.Fatal("non-JSON body must not be echoed")
	}
}

// TestShareSeasonAliasConflict 片名是第三季专属别名、文件却标 S01 时不能识别成第 1 季。
func TestShareSeasonAliasConflict(t *testing.T) {
	jashin := latinShow{id: 80713, name: "邪神与厨二病少女", original: "邪神ちゃんドロップキック", first: "2018-07-10", lang: "ja",
		aliases:      []string{"Jashin-chan Dropkick"},
		typedAliases: map[string]string{"Jashin-chan Dropkick X": "第三季"},
		seasons:      map[int][3]string{1: {"邪神与厨二病少女", "2018-07-10", "11"}, 2: {"邪神与厨二病少女’", "2020-04-06", "11"}, 3: {"邪神与厨二病少女 X", "2022-07-06", "12"}},
		queries:      []string{"邪神与厨二病少女", "Jashin chan Dropkick X", "Jashin-chan Dropkick"}}
	service := latinTitleService(t, []latinShow{jashin})
	bad := "动漫/邪神与厨二病少女 (2018)/S01/[HYSUB]Jashin-chan Dropkick X[S01E01][GB_MP4][1920X1080].mp4"
	result, err := service.IdentifyShareFile(WithRecognitionRound(context.Background()), bad, "tmdb", "")
	if err != nil || result == nil || result.Success || !strings.Contains(result.FailureReason, "第 3 季") {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	good := "动漫/邪神与厨二病少女 (2018)/S03/[HYSUB]Jashin-chan Dropkick X[S03E01][GB_MP4][1920X1080].mp4"
	result, err = service.IdentifyShareFile(WithRecognitionRound(context.Background()), good, "tmdb", "")
	if err != nil || result == nil || !result.Success || result.TmdbID != 80713 || result.SeasonNumber != 3 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
}
