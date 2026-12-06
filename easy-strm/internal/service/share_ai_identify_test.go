package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"easy-strm/internal/domain"
)

// TestAIYearExactCandidatePreferred AI 给出年份时，与之完全一致的同名候选优先于 ±1 年候选（我爱HK 2012 vs 2011）。
func TestAIYearExactCandidatePreferred(t *testing.T) {
	q := ShareMediaQuery{Titles: []string{"我爱HK喜上加囍"}, Year: 2012, MediaType: "movie"}
	wrong := domain.TmdbSearchResult{TmdbID: 57880, Title: "我爱HK喜上加囍", Year: 2011, MediaType: "movie"}
	right := domain.TmdbSearchResult{TmdbID: 101024, Title: "我爱HK喜上加囍", Year: 2012, MediaType: "movie"}
	// 没有 AI 年份：两部都在 ±1 年内且同分，保持歧义不自动识别。
	if got := selectVerifiedShareCandidate(q, []domain.TmdbSearchResult{wrong, right}); got != nil {
		t.Fatalf("无 AI 年份时应保持歧义, got=%+v", got)
	}
	q.aiYear = 2012
	if got := selectVerifiedShareCandidate(q, []domain.TmdbSearchResult{wrong, right}); got == nil || got.TmdbID != 101024 {
		t.Fatalf("AI 年份 2012 应选 101024, got=%+v", got)
	}
	// 精确年份候选标题分更低时同样优先（AI 年份是更强的身份证据）。
	weakRight := right
	weakRight.Title, weakRight.OriginalTitle = "2012我爱HK喜上加囍", "我爱HK喜上加囍"
	if got := selectVerifiedShareCandidate(q, []domain.TmdbSearchResult{wrong, weakRight}); got == nil || got.TmdbID != 101024 {
		t.Fatalf("精确年份候选应优先, got=%+v", got)
	}
	// 没有精确年份候选时不改变原逻辑。
	q.aiYear = 2013
	if got := selectVerifiedShareCandidate(q, []domain.TmdbSearchResult{right}); got == nil || got.TmdbID != 101024 {
		t.Fatalf("无精确命中时应保持原选择, got=%+v", got)
	}
	// 两部都精确命中 AI 年份时仍是歧义。
	q.aiYear = 2012
	twin := right
	twin.TmdbID = 7
	if got := selectVerifiedShareCandidate(q, []domain.TmdbSearchResult{wrong, right, twin}); got != nil {
		t.Fatalf("同年同名两部应保持歧义, got=%+v", got)
	}
}

// TestAIYearConflictGuard AI 年份与选中电影相差超过 1 年时不自动识别（Jumper 3D 2013 → 2014 的保护）。
func TestAIYearConflictGuard(t *testing.T) {
	best := &domain.TmdbSearchResult{TmdbID: 457450, Title: "Jumper", Year: 2014, MediaType: "movie"}
	if aiYearConflict(ShareMediaQuery{aiYear: 2008}, best) == "" {
		t.Fatal("AI 2008 vs 候选 2014 应判定冲突")
	}
	if aiYearConflict(ShareMediaQuery{aiYear: 2013}, best) != "" {
		t.Fatal("±1 年内不应冲突")
	}
	if aiYearConflict(ShareMediaQuery{}, best) != "" {
		t.Fatal("没有 AI 年份不判断")
	}
	tv := *best
	tv.MediaType = "tv"
	if aiYearConflict(ShareMediaQuery{aiYear: 2008}, &tv) != "" {
		t.Fatal("剧集不按 AI 年份判断")
	}
}

func forcedAIServer(t *testing.T, aiCalls *atomic.Int32, hint string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/chat/completions") {
			aiCalls.Add(1)
			json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": hint}}}})
			return
		}
		if r.URL.Path == "/search/movie" && r.URL.Query().Get("query") == "心灵传输者" {
			json.NewEncoder(w).Encode(map[string]any{"results": []any{
				map[string]any{"id": 8247, "title": "心灵传输者", "original_title": "Jumper", "release_date": "2008-02-13"},
			}})
			return
		}
		w.Write([]byte(`{"results":[]}`))
	}))
	t.Cleanup(server.Close)
	return server
}

func forcedAITmdb(t *testing.T, server *httptest.Server, scenes []string) *TmdbService {
	t.Helper()
	ai := NewAIRecognitionService(&aiMemoryStore{}, server.Client())
	cfg := defaultAIConfig()
	cfg.Enabled, cfg.BaseURL, cfg.APIKey, cfg.Model = true, server.URL, "test", "test"
	cfg.Scenes = scenes
	if err := ai.Save(cfg); err != nil {
		t.Fatal(err)
	}
	svc := NewTmdbService("test", nil)
	svc.baseURL = server.URL
	svc.SetAIRecognitionService(ai)
	return svc
}

// TestForcedAIAssistIgnoresScenes AI 核对任务无视场景开关强制调用 AI；普通识别仍受场景开关约束。
func TestForcedAIAssistIgnoresScenes(t *testing.T) {
	var calls atomic.Int32
	server := forcedAIServer(t, &calls, `{"title":"心灵传输者","original_title":"Jumper","year":2008,"media_type":"movie"}`)
	svc := forcedAITmdb(t, server, []string{})
	file := "电影/某合集/Jumper.2008.1080p.BluRay.mkv"
	got, err := svc.IdentifyShareFile(context.Background(), file, "tmdb", "auto")
	if err != nil || got.Success || calls.Load() != 0 {
		t.Fatalf("未选场景时不应调用 AI: got=%+v err=%v calls=%d", got, err, calls.Load())
	}
	got, err = svc.IdentifyShareFile(WithForcedAIAssist(context.Background()), file, "tmdb", "auto")
	if err != nil || !got.Success || got.TmdbID != 8247 || calls.Load() != 1 || got.RecognitionMethod != "ai" {
		t.Fatalf("强制 AI 应识别为 8247: got=%+v err=%v calls=%d", got, err, calls.Load())
	}
}

// TestForcedAIFailureKeepsHint AI 建议未通过核验时保持失败，并把 AI 建议写入原因。
func TestForcedAIFailureKeepsHint(t *testing.T) {
	var calls atomic.Int32
	server := forcedAIServer(t, &calls, `{"title":"不存在的片名","year":1999,"media_type":"movie"}`)
	svc := forcedAITmdb(t, server, []string{})
	got, err := svc.IdentifyShareFile(WithForcedAIAssist(context.Background()), "电影/Unknown.Thing.1999.mkv", "tmdb", "auto")
	if err != nil || got.Success || !strings.Contains(got.Message, "AI 建议：不存在的片名（1999）") {
		t.Fatalf("got=%+v err=%v", got, err)
	}
}

// TestAIThrottleAndFailureFolding 429 后任务级冷却生效；同类失败按原因折叠计数。
func TestAIThrottleAndFailureFolding(t *testing.T) {
	ctx := WithForcedAIAssist(context.Background())
	if !aiAssistForced(ctx) || aiAssistForced(context.Background()) {
		t.Fatal("forced flag")
	}
	if !isAIRateLimited(&aiTransientError{message: "AI端点返回HTTP 429"}) || isAIRateLimited(errors.New("HTTP 429")) {
		t.Fatal("429 detection")
	}
	noteAIRateLimited(ctx)
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if err := waitAIThrottle(short); err == nil {
		t.Fatal("冷却期内应等待直到上下文结束")
	}
	if err := waitAIThrottle(context.Background()); err != nil {
		t.Fatal("非 AI 核对上下文不等待")
	}
	for i := 0; i < 3; i++ {
		recordAIFailure(ctx, "a.mkv", errors.New("AI端点返回HTTP 401"))
	}
	recordAIFailure(ctx, "b.mkv", errors.New("AI无法确定片名"))
	got := aiFailureSummary(ctx)
	if len(got) != 2 || got[0] != "AI端点返回HTTP 401 ×3" || got[1] != "AI无法确定片名 ×1" {
		t.Fatalf("summary=%v", got)
	}
}

func TestReviewStatusesAndReady(t *testing.T) {
	if got, err := reviewStatuses(""); err != nil || len(got) != 2 {
		t.Fatal(got, err)
	}
	if got, err := reviewStatuses("failed,failed"); err != nil || len(got) != 1 || got[0] != "failed" {
		t.Fatal(got, err)
	}
	if _, err := reviewStatuses("identified"); err == nil {
		t.Fatal("identified 不是待核对状态")
	}
	s := &ShareRecordService{}
	if ok, reason := s.AIIdentifyReady(); ok || reason == "" {
		t.Fatal("无 AI 服务时应不可用")
	}
	ai := NewAIRecognitionService(&aiMemoryStore{}, nil)
	s.tmdb = NewTmdbService("test", nil)
	s.tmdb.SetAIRecognitionService(ai)
	if ok, reason := s.AIIdentifyReady(); ok || !strings.Contains(reason, "未启用") {
		t.Fatal(ok, reason)
	}
	if _, err := s.StartAIIdentify(context.Background(), ShareAIIdentifyRequest{IDs: []int{1}}); err == nil {
		t.Fatal("AI 未启用时不能创建任务")
	}
}
