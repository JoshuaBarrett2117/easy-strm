package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path"
	"strings"

	"easy-strm/internal/dao"
	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
)

type shareWorkScopeKey struct{}

func (s *TmdbService) invalidateShareWork(ctx context.Context, media domain.ShareMedia) {
	ctx = context.WithValue(ctx, shareWorkScopeKey{}, media.ShareID)
	keys := make([]string, 0, 9)
	for _, source := range []string{"auto", "tmdb", "metatube"} {
		for _, kind := range []string{"auto", "tv", "movie"} {
			input := shareEpisodeInput(ctx, media.FileName, kind)
			keys = append(keys, s.shareWorkKey(ctx, input, source, kind))
		}
	}
	if err := (dao.ShareWorkCacheDAO{}).Delete(ctx, keys...); err != nil {
		logger.Warnf("手动修正后的作品缓存失效失败 | file=%q | error=%v", media.FileName, err)
	}
}

func bypassShareRecognitionCache(ctx context.Context) bool {
	round, ok := ctx.Value(recognitionRoundKey{}).(*recognitionRound)
	return ok && round.bypassWorkCache
}

func withShareWorkRound(ctx context.Context, forceRefresh bool) context.Context {
	if _, ok := ctx.Value(recognitionRoundKey{}).(*recognitionRound); ok {
		return ctx
	}
	ctx = WithRecognitionRound(ctx)
	ctx.Value(recognitionRoundKey{}).(*recognitionRound).bypassWorkCache = forceRefresh
	return ctx
}

type shareWorkAttempt struct {
	done  chan struct{}
	value *dao.ShareWorkIdentity
	err   error
}

// analyzeShareQuery 使用生效的通用季集规则；原盘和无集号目录继续使用分享标题清洗。
func (s *TmdbService) analyzeShareQuery(filename, forcedType string) ShareMediaQuery {
	q := AnalyzeShareFilename(filename)
	q.filename = filename
	if forcedType == "movie" {
		name := path.Base(strings.ReplaceAll(filename, "\\", "/"))
		q.Titles, q.Year = cleanShareTitles(strings.TrimSuffix(name, path.Ext(name)))
	}
	parsed := s.parseFilenameForMediaType(filename, forcedType)
	if parsed.MediaType == "tv" && (parsed.Episode > 0 || len(parsed.Episodes) > 0) && parsed.Title != "" {
		q.MediaType = "tv"
		evidenceYear := q.Year
		q.Titles, q.Year = cleanShareTitles(parsed.Title)
		q.ownTitles = append([]string(nil), q.Titles...)
		if q.rangeStart != 0 {
			q.Year = evidenceYear
		}
		if q.Year == 0 && q.rangeStart == 0 {
			q.Year = parsed.Year
		}
		if q.Year == 0 && q.rangeStart != 0 {
			q.Year = q.fileYear
		}
	}
	if forcedType == "tv" || forcedType == "movie" {
		q.MediaType = forcedType
	}
	addShareMovieContext(&q, filename)
	applyShareTVContext(&q, filename, parsed)
	appendSeasonlessTitles(&q)
	applyShareYearEvidence(&q, filename)
	base := path.Base(strings.ReplaceAll(filename, "\\", "/"))
	if q.MediaType == "tv" && shareOnlyEpisode.MatchString(strings.TrimSuffix(base, path.Ext(base))) {
		filtered := make([]string, 0, len(q.Titles))
		for _, title := range q.Titles {
			if !shareNumericTitle.MatchString(title) {
				filtered = append(filtered, title)
			}
		}
		q.Titles = filtered
	}
	return q
}

func (s *TmdbService) shareWorkKey(ctx context.Context, filename, source, forcedType string) string {
	q := s.analyzeShareQuery(filename, forcedType)
	// 年份证据不同必须重新选取候选，单个缓存ID复核无法发现新增歧义。
	keySeason := 0
	if q.MediaType == "tv" && (q.Year != 0 || q.fileYear != 0 || q.SeasonYear != 0 || q.rangeStart != 0) {
		// 缺少播出区间时核验依赖指定季年份；无年份证据仍允许跨季复用。
		keySeason = q.Season
	}
	parent := path.Dir(strings.ReplaceAll(filename, "\\", "/"))
	// 季目录不构成作品边界，其他目录上下文仍保留，避免合集内同名作品串号。
	if shareSeasonRE.ReplaceAllString(path.Base(parent), "") == "" {
		parent = path.Dir(parent)
	}
	rules, _ := json.Marshal(s.GetFilenameRecognitionRules().Rules)
	payload, _ := json.Marshal([]interface{}{"share-work-v6-complete-year-evidence", ctx.Value(shareWorkScopeKey{}), parent, q.Titles, q.Year, q.fileYear, q.SeasonYear, q.rangeStart, q.rangeEnd, keySeason, q.MediaType, q.TmdbID, normalizeMetadataSourcePolicy(source), s.baseURL, s.language, fmt.Sprintf("%x", sha256.Sum256(rules)), s.adultContentEnabled, s.metatubeDefaultEnabled, s.metatubeURL})
	return string(payload)
}

// identifyShareWithAssist 同一识别轮次内同一作品只解析一次，其余文件复用作品身份后再按各自季集核验。
func (s *TmdbService) identifyShareWithAssist(ctx context.Context, filename, source, forcedType string) (*domain.TmdbIdentifyResult, error) {
	round := ctx.Value(recognitionRoundKey{}).(*recognitionRound)
	key := s.shareWorkKey(ctx, filename, source, forcedType)
	attempt, reused, err := s.awaitShareWork(ctx, round, key, func() (*dao.ShareWorkIdentity, error) {
		return s.resolveShareWork(ctx, filename, source, forcedType, key, round.bypassWorkCache)
	})
	if err != nil {
		return nil, err
	}
	if attempt.value == nil || attempt.value.Result == nil {
		return nil, fmt.Errorf("作品识别未返回结果")
	}
	result := cloneShareWorkResult(attempt.value.Result)
	result.Filename = filename
	parsed := s.parseFilenameForMediaType(filename, forcedType)
	result.SeasonNumber, result.EpisodeNumber = parsed.Season, parsed.Episode
	seasonKnown := containsSeason(attempt.value.Seasons, parsed.Season)
	if result.Success && result.MediaType == "tv" && (parsed.Episode > 0 || len(parsed.Episodes) > 0) {
		if err := s.verifyEpisodeSeason(ctx, result, filename, forcedType, parsed.Season, seasonKnown); err != nil {
			return nil, err
		}
	}
	result.Quality, result.Source, result.Codec = parsed.Quality, parsed.Source, parsed.Codec
	if result.MediaType == "tv" && parsed.Episode > 0 && !seasonKnown && result.Success {
		result.Message += fmt.Sprintf("；作品已识别，季信息待核对（S%02d）", parsed.Season)
	}
	if result.MediaType == "tv" && hasShareZeroEpisode(parsed) {
		if !result.Success {
			markSpecialEpisodeSkipped(result, parsed)
		} else if err := s.resolveShareZeroEpisode(ctx, result, filename, parsed); err != nil {
			return nil, err
		}
	}
	if reused {
		logger.Debugf("[ShareIdentify] 作品身份复用 | file=%q | title=%q | media_type=%s | tmdb_id=%d | season=%d | episode=%d | success=%v", filename, result.Title, result.MediaType, result.TmdbID, result.SeasonNumber, result.EpisodeNumber, result.Success)
	}
	return result, nil
}

// awaitShareWork 首个请求者执行 resolve，其余请求者等待其结果；失败或未识别成功的结果不在本轮缓存。
func (s *TmdbService) awaitShareWork(ctx context.Context, round *recognitionRound, key string, resolve func() (*dao.ShareWorkIdentity, error)) (*shareWorkAttempt, bool, error) {
	round.mu.Lock()
	attempt := round.works[key]
	reused := attempt != nil
	if !reused {
		attempt = &shareWorkAttempt{done: make(chan struct{})}
		round.works[key] = attempt
	}
	round.mu.Unlock()
	if !reused {
		// 无论取消或上层恢复异常，等待相同作品的协程均可退出。
		func() {
			defer close(attempt.done)
			attempt.value, attempt.err = resolve()
			if attempt.err != nil || attempt.value != nil && attempt.value.Result != nil && !attempt.value.Result.Success {
				round.mu.Lock()
				delete(round.works, key)
				round.mu.Unlock()
			}
		}()
		return attempt, false, attempt.err
	}
	observeShareMetric(ctx, "work_round_hit", 0)
	select {
	case <-ctx.Done():
		return nil, true, ctx.Err()
	case <-attempt.done:
		return attempt, true, attempt.err
	}
}

func containsSeason(seasons []int, season int) bool {
	for _, known := range seasons {
		if known == season {
			return true
		}
	}
	return false
}

// verifyEpisodeSeason 复用作品身份时核验本文件的季号：能映射具名季则采用映射，
// 否则年份不符、季已知或标题对不上时判为需人工核对。
func (s *TmdbService) verifyEpisodeSeason(ctx context.Context, result *domain.TmdbIdentifyResult, filename, forcedType string, season int, seasonKnown bool) error {
	q := s.analyzeShareQuery(filename, forcedType)
	for _, title := range result.QueryAfterAI {
		q.Titles = appendImportCandidate(q.Titles, title)
	}
	if q.TmdbID == result.TmdbID {
		q.Titles = appendImportCandidate(q.Titles, result.Title)
	}
	// “中文名 (年份)”剧集目录与已识别作品的标题一致时，目录名同样是该文件的标题证据。
	if folder, _, ok := shareShowFolder(filename); ok && (canonicalShareTitle(folder) == canonicalShareTitle(result.Title) || canonicalShareTitle(folder) == canonicalShareTitle(result.OriginalTitle)) {
		q.Titles = appendImportCandidate(q.Titles, folder)
	}
	candidate := domain.TmdbSearchResult{TmdbID: result.TmdbID, MediaType: "tv", MetadataSource: result.MetadataSource, Title: result.Title, OriginalTitle: result.OriginalTitle, Year: result.Year}
	if result.MetadataProvider == "" && q.TmdbID != result.TmdbID {
		conflict, err := s.shareSeasonAliasConflict(ctx, q, candidate)
		if err != nil {
			return err
		}
		if conflict > 0 {
			result.Success = false
			result.Message = fmt.Sprintf("片名与作品第 %d 季的别名一致，但文件季号为 S%02d，季集对应不可信，请手动核对", conflict, q.Season)
			result.FailureReason = result.Message
			return nil
		}
	}
	if !needsSeasonVerification(q, candidate) {
		return nil
	}
	detail, err := s.shareTVDetail(ctx, result.TmdbID)
	if err != nil {
		return err
	}
	if q, err = s.enrichShareYearEvidence(ctx, q, []domain.TmdbSearchResult{candidate}); err != nil {
		return err
	}
	var aliases []string
	if shareCandidateTitleScore(q, candidate, nil) == 0 {
		if aliases, err = s.shareAliases(ctx, "tv", result.TmdbID); err != nil {
			return err
		}
	}
	if mapped, ok := shareSeasonEvidence(q, candidate, detail, aliases); ok {
		result.SeasonNumber = mapped
		return nil
	}
	if !shareCandidateYearMatches(q, candidate) || seasonKnown || shareCandidateTitleScore(q, candidate, aliases) == 0 {
		if season == 0 && q.episode > 0 && result.MetadataProvider == "" {
			// S00Exx 特别篇的播出年份常与作品目录年份不同：文件名关键词在第 0 季只命中一个特别篇且编号一致时采用。
			exclude := aliases
			if exclude == nil {
				if exclude, err = s.shareAliases(ctx, "tv", result.TmdbID); err != nil {
					return err
				}
			}
			matched, err := s.shareSpecialKeywordMatch(ctx, result.TmdbID, filename, q.episode, append([]string{result.Title, result.OriginalTitle}, exclude...))
			if err != nil {
				return err
			}
			if matched {
				result.Message += fmt.Sprintf("；特别篇 S00E%02d 由文件名关键词唯一匹配", q.episode)
				logger.Debugf("[ShareIdentify] 特别篇关键词唯一匹配，跳过季年份核验 | file=%q | tmdb_id=%d | episode=%d", filename, result.TmdbID, q.episode)
				return nil
			}
		}
		result.Success = false
		result.Message = "作品已找到，但季号和该季播出年份未通过核验，请手动核对"
		result.FailureReason = result.Message
	}
	return nil
}

// needsSeasonVerification 文件带年份证据或标题不能直接对上作品时才需要读取剧集详情核验季号。
func needsSeasonVerification(q ShareMediaQuery, candidate domain.TmdbSearchResult) bool {
	return q.Year != 0 || q.fileYear != 0 || q.SeasonYear != 0 || q.rangeStart != 0 || shareCandidateTitleScore(q, candidate, nil) == 0
}

// markSpecialEpisodeSkipped 特别篇（第 0 集）不自动识别，保留原失败原因供参考。
func markSpecialEpisodeSkipped(result *domain.TmdbIdentifyResult, parsed *ParsedFilename) {
	message := shareSpecialEpisodeSkipReason
	if !result.Success && result.Message != "" {
		message += "；" + result.Message
	}
	result.Success = false
	result.SeasonNumber, result.EpisodeNumber = parsed.Season, parsed.Episode
	result.Message, result.FailureReason = message, message
}

func (s *TmdbService) resolveShareWork(ctx context.Context, filename, source, forcedType, key string, bypass bool) (*dao.ShareWorkIdentity, error) {
	cache := dao.ShareWorkCacheDAO{}
	if !bypass {
		round := ctx.Value(recognitionRoundKey{}).(*recognitionRound)
		round.mu.Lock()
		seed := round.seeds[key]
		conflict := round.workConflicts[key]
		round.mu.Unlock()
		if conflict {
			return &dao.ShareWorkIdentity{Result: &domain.TmdbIdentifyResult{Filename: filename, MediaType: s.analyzeShareQuery(filename, forcedType).MediaType, Message: "同作品存在不同的已确认身份，请手动核对", FailureReason: "历史作品身份冲突"}}, nil
		}
		if seed != nil {
			observeShareMetric(ctx, "work_seed_hit", 0)
			value := &dao.ShareWorkIdentity{Result: cloneShareWorkResult(seed)}
			s.enrichShareWork(ctx, value)
			if err := cache.Save(ctx, key, value); err != nil {
				logger.Warnf("作品缓存保存失败: %v", err)
			}
			logger.Debugf("[ShareIdentify] 复用已保存作品身份 | file=%q | tmdb_id=%d", filename, value.Result.TmdbID)
			return value, nil
		}
		value, err := cache.Get(ctx, key)
		if err != nil {
			logger.Warnf("[ShareIdentify] 作品缓存读取失败 | file=%q | error=%v", filename, err)
		}
		if value != nil {
			observeShareMetric(ctx, "work_cache_hit", 0)
			logger.Debugf("[ShareIdentify] 作品身份缓存命中 | file=%q | tmdb_id=%d", filename, value.Result.TmdbID)
			if !isIdentifyMetadataComplete(value.Result) || value.Result.MediaType == "tv" && !value.SeasonsKnown {
				s.enrichShareWork(ctx, value)
			}
			if err := cache.Save(ctx, key, value); err != nil {
				logger.Warnf("作品缓存保存失败: %v", err)
			}
			return value, nil
		}
	}
	q := s.analyzeShareQuery(filename, forcedType)
	logger.Debugf("[ShareIdentify] 开始作品识别 | file=%q | titles=%q | media_type=%s | year=%d | year_source=%s", filename, q.Titles, q.MediaType, q.Year, q.YearSource)
	result, err := s.identifyShareWithAssistUncached(ctx, filename, source, forcedType)
	if err != nil {
		return nil, err
	}
	logger.Debugf("[ShareIdentify] 作品识别完成 | file=%q | success=%v | title=%q | tmdb_id=%d | year=%d | year_source=%s | ai_used=%v | query_before_ai=%q | query_after_ai=%q | failure=%q", filename, result.Success, result.Title, result.TmdbID, result.Year, q.YearSource, result.AIUsed, result.QueryBeforeAI, result.QueryAfterAI, result.FailureReason)
	value := &dao.ShareWorkIdentity{Result: result}
	if result.Success {
		s.enrichShareWork(ctx, value)
		if err := cache.Save(ctx, key, value); err != nil {
			logger.Warnf("[ShareIdentify] 作品缓存保存失败 | file=%q | error=%v", filename, err)
		}
	}
	return value, nil
}

// seedShareWorks 只复用与当前解析标题、年份、类型一致的已确认身份；冲突组重新核验。
func (s *TmdbService) seedShareWorks(ctx context.Context, records []domain.ShareRecord) {
	round := ctx.Value(recognitionRoundKey{}).(*recognitionRound)
	if round.bypassWorkCache {
		return
	}
	round.mu.Lock()
	defer round.mu.Unlock()
	conflicts := map[string]bool{}
	for _, record := range records {
		for _, media := range record.Media {
			r := media.Result
			if !media.Available || media.Status != "identified" || r == nil || !r.Success || r.TmdbID <= 0 || r.MediaType != "tv" {
				continue
			}
			scoped := context.WithValue(ctx, shareWorkScopeKey{}, record.ID)
			input := shareEpisodeInput(scoped, media.FileName, record.MediaType)
			q := s.analyzeShareQuery(input, record.MediaType)
			candidate := domain.TmdbSearchResult{TmdbID: r.TmdbID, MediaType: r.MediaType, Title: r.Title, OriginalTitle: r.OriginalTitle, Year: r.Year}
			if q.MediaType != "tv" || selectVerifiedShareCandidate(q, []domain.TmdbSearchResult{candidate}) == nil {
				continue
			}
			key := s.shareWorkKey(scoped, input, media.MetadataSource, record.MediaType)
			if conflicts[key] {
				continue
			}
			if old := round.seeds[key]; old != nil && old.TmdbID != r.TmdbID {
				delete(round.seeds, key)
				conflicts[key] = true
				round.workConflicts[key] = true
				continue
			}
			seed := cloneShareWorkResult(r)
			seed.SeasonNumber, seed.EpisodeNumber = 0, 0
			seed.Message = strings.Split(seed.Message, "；作品已识别，季信息待核对")[0]
			round.seeds[key] = seed
		}
	}
}

func (s *TmdbService) enrichShareWork(ctx context.Context, value *dao.ShareWorkIdentity) {
	r := value.Result
	if r.MediaType != "tv" {
		if r.MetadataSource == domain.MetadataSourceMetaTube || r.MetadataProvider != "" {
			s.EnsureIdentifyMetadata(r)
			return
		}
		if !isIdentifyMetadataComplete(r) {
			detail, err := s.getMovieDetailContext(ctx, r.TmdbID)
			if err == nil {
				applyDetailMetadata(r, detail, "movie")
			}
		}
		return
	}
	logger.Debugf("[ShareIdentify] 作品详情补全 | media_type=tv | tmdb_id=%d | reason=补全元数据与季目录", r.TmdbID)
	detail, err := s.shareTVDetail(ctx, r.TmdbID)
	if err != nil {
		logger.Warnf("作品详情补全失败 | tmdb_id=%d | error=%v", r.TmdbID, err)
		return
	}
	applyDetailMetadata(r, detail, "tv")
	if seasons, ok := detail["seasons"].([]interface{}); ok {
		value.SeasonsKnown = true
		value.Seasons = nil
		for _, raw := range seasons {
			if item, ok := raw.(map[string]interface{}); ok {
				if number, ok := item["season_number"].(float64); ok {
					value.Seasons = append(value.Seasons, int(number))
				}
			}
		}
	}
}

func cloneShareWorkResult(result *domain.TmdbIdentifyResult) *domain.TmdbIdentifyResult {
	copied := *result
	// 保留「空但非 nil」：append(nil, 空...) 会得到 nil，序列化成 null 并让 NOT NULL 数组列写入失败。
	if result.GenreIDs != nil {
		copied.GenreIDs = append(make([]int, 0, len(result.GenreIDs)), result.GenreIDs...)
	}
	if result.Countries != nil {
		copied.Countries = append(make([]string, 0, len(result.Countries)), result.Countries...)
	}
	copied.QueryBeforeAI = append([]string(nil), result.QueryBeforeAI...)
	copied.QueryAfterAI = append([]string(nil), result.QueryAfterAI...)
	copied.AIHint = cloneRecognitionHint(result.AIHint)
	if result.VoteAverage != nil {
		rating := *result.VoteAverage
		copied.VoteAverage = &rating
	}
	copied.Candidates = append([]domain.TmdbSearchResult(nil), result.Candidates...)
	for i := range copied.Candidates {
		copied.Candidates[i].GenreIDs = append([]int(nil), result.Candidates[i].GenreIDs...)
		copied.Candidates[i].Countries = append([]string(nil), result.Candidates[i].Countries...)
	}
	return &copied
}

type shareDetailAttempt struct {
	done   chan struct{}
	detail map[string]interface{}
	err    error
}

// shareTVDetail 在一轮任务内共享只读详情，包括文件显式ID核验使用的同一份响应。
func (s *TmdbService) shareTVDetail(ctx context.Context, id int) (map[string]interface{}, error) {
	round := ctx.Value(recognitionRoundKey{}).(*recognitionRound)
	key := fmt.Sprintf("%s:%s:tv:%d", s.baseURL, s.language, id)
	round.mu.Lock()
	attempt := round.details[key]
	reused := attempt != nil
	if attempt == nil {
		attempt = &shareDetailAttempt{done: make(chan struct{})}
		round.details[key] = attempt
	}
	round.mu.Unlock()
	if reused {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-attempt.done:
		}
	} else {
		func() { defer close(attempt.done); attempt.detail, attempt.err = s.getTVDetailContext(ctx, id) }()
	}
	return attempt.detail, attempt.err
}
