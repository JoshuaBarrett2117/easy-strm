package service

import (
	"context"
	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

var (
	shareIDRE         = regexp.MustCompile(`(?i)[\[{]tmdb(?:id)?[ =:-]+([0-9]+)[\]}]`)
	shareParentYearRE = regexp.MustCompile(`[（(](19[0-9]{2}|20[0-9]{2})[）)]`)
	shareSeasonRE     = regexp.MustCompile(`(?i)\bS[0-9]{1,2}\b|\bSeason[ ._-]*[0-9]+\b|第[一二三四五六七八九十百0-9]+季`)
	shareSeriesRE     = regexp.MustCompile(`(?i)s[0-9]{1,2}e[0-9]{1,3}|\bS[0-9]{1,2}\b|\bSeason[ ._-]*[0-9]+\b|第[一二三四五六七八九十百0-9]+季|全[一二三四五六七八九十0-9]+季|全[一二三四五六七八九十百0-9]+集|[0-9]+集全|\bEP?[ ._-]*[0-9]{1,3}[ ]*[-~～][ ]*[0-9]{1,3}\b|complete[ ._-]*series|tv[ ._-]*series`)
	shareDiscRE       = regexp.MustCompile(`(?i)(?:^|[ ._-])(?:d|disc|disk|cd)[ ._-]*[0-9]{1,3}(?:[ ._-]|$)`)
	shareBracketRE    = regexp.MustCompile(`\[([^\]]+)\]|【([^】]+)】`)
	shareReleaseRE    = regexp.MustCompile(`(?i)\b(?:ULTRAHD|UHD|Blu[ .-]?ray|WEB[ .-]?(?:DL|MP4)|BDRip|DVD|REMUX|2160p|1080p|720p|HEVC|AVC|H26[45]|DTS|AAC|HDTV)\b|原盘DIY|蓝光原盘|DIY|简繁|国粤|国语|特效字幕|次世代|菜单修改`)
	shareIndexRE      = regexp.MustCompile(`^[0-9]{1,4}[.、][ ]*`)
	shareContainerRE  = regexp.MustCompile(`(?i)^(?:电影[ ]*)?iso[- _]?[0-9]*$|^(?:原盘电影合集|电影合集|原盘合集|整理好的圆盘|4k原盘|蓝光ISO原盘|IMDB[ ]*Top[ ]*250|CC版|BD[- ]ISO)(?:[ （(0-9]|$)`)
	shareEditionRE    = regexp.MustCompile(`[ ]*(?:法版|西班牙版|美国豪华版|蓝光|全集|全套|三碟|双碟).*$`)
)

// ShareMediaQuery 是原始路径派生的临时查询，绝不修改文件名或网盘数据。
type ShareMediaQuery struct {
	fileYear   int
	rangeStart int
	rangeEnd   int
	tvYears    map[string]shareTVYears
	// ownTitles 仅来自文件名本身（不含目录）的片名，episode 为文件明确的集号；供目录证据兜底核验使用。
	ownTitles []string
	episode   int
	filename  string
	// aiYear 为 AI 建议给出的年份（仅 AI 辅助后非 0）；用于同名候选的精确年份优先与年份冲突保护。
	aiYear            int
	Season            int                       `json:"season,omitempty"`
	YearFromDirectory bool                      `json:"year_from_directory"`
	YearSource        string                    `json:"year_source,omitempty"`
	SeasonYear        int                       `json:"season_year,omitempty"`
	TmdbID            int                       `json:"tmdb_id"`
	Titles            []string                  `json:"titles"`
	Year              int                       `json:"year"`
	MediaType         string                    `json:"media_type"`
	Complex           bool                      `json:"complex"`
	Container         bool                      `json:"container"`
	Evidence          *shareRecognitionEvidence `json:"-"`
}

func shareContainerName(name string) bool {
	name = strings.TrimSpace(strings.Trim(name, "【】[]"))
	name = strings.NewReplacer("】【", " ", "][", " ").Replace(name)
	return shareContainerRE.MatchString(name) || strings.Contains(name, "整理好的圆盘") || name == "综艺" || name == "电影" || name == "电视剧"
}

func cleanShareTitles(name string) ([]string, int) {
	name = shareIDRE.ReplaceAllString(name, "")
	name = shareYearRangeRE.ReplaceAllString(name, " ")
	name = shareSeasonRangeRE.ReplaceAllString(name, " ")
	name = strings.ReplaceAll(name, "_", " ")
	if !regexp.MustCompile(`^(?:19|20)[0-9]{2}[.]`).MatchString(name) {
		name = shareIndexRE.ReplaceAllString(name, "")
	}
	year, _ := shareTitleYear(name)
	titles := []string{}
	add := func(value string) {
		value = shareSeasonRE.ReplaceAllString(value, " ")
		value = shareDiscRE.ReplaceAllString(value, " ")
		value = strings.NewReplacer(".", " ", "_", " ").Replace(value)
		if _, index := shareTitleYear(value); index >= 0 {
			value = value[:index]
		}
		value = strings.Trim(value, " .-[]【】()（）:：")
		value = shareEditionRE.ReplaceAllString(value, "")
		value = strings.Join(strings.Fields(value), " ")
		if value != "" && !shareContainerName(value) {
			titles = appendImportCandidate(titles, value)
		}
	}
	// 首个有片名意义的方括号通常是真正中文名，其他发行信息不参与查询。
	for _, m := range shareBracketRE.FindAllStringSubmatch(name, -1) {
		value := m[1]
		if value == "" {
			value = m[2]
		}
		if shareSeriesRE.MatchString(value) && shareSeriesRE.ReplaceAllString(value, "") == "" {
			continue
		}
		if shareReleaseRE.MatchString(value) || shareNoiseTitle(value) || strings.Contains(value, "GB") || strings.Contains(value, "TB") || strings.HasPrefix(value, "@") || !strings.ContainsFunc(value, unicode.IsLetter) {
			continue
		}
		if _, index := shareTitleYear(value); index >= 0 {
			value = value[:index]
		}
		add(value)
		for i, r := range value {
			if i > 0 && r < 128 && unicode.IsLetter(r) && strings.ContainsFunc(value[:i], func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
				add(value[:i])
				add(value[i:])
				break
			}
		}
		break
	}
	// 原始主体保留到年份或发行参数之前，支持残缺的方括号与下划线文件名。
	body := name
	if idx := strings.Index(body, "["); idx >= 0 && idx > 0 {
		body = body[:idx]
	}
	if strings.HasPrefix(body, "[") || strings.HasPrefix(body, "【") {
		body = shareBracketRE.ReplaceAllString(body, " ")
	}
	if _, index := shareTitleYear(body); index >= 0 {
		body = body[:index]
	}
	if idx := shareSeriesRE.FindStringIndex(body); idx != nil {
		body = body[:idx[0]]
	}
	if idx := shareReleaseRE.FindStringIndex(body); idx != nil {
		body = body[:idx[0]]
	}
	body = shareDiscRE.ReplaceAllString(body, " ")
	body = strings.NewReplacer(".", " ", "[", " ", "]", " ").Replace(body)
	body = strings.TrimSpace(body)
	// 完整混合标题必须优先保留，再补充分语言查询。
	add(body)
	asciiStart := -1
	for i, r := range body {
		if unicode.IsLetter(r) && r < 128 {
			asciiStart = i
			break
		}
	}
	if asciiStart > 0 && strings.ContainsFunc(body[:asciiStart], func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
		add(body[:asciiStart])
		add(body[asciiStart:])
	} else {
		add(body)
	}
	return titles, year
}

// AnalyzeShareFilename 提取单个媒体的查询和类型；祖先仅用于剧集上下文或无名光盘。
func AnalyzeShareFilename(filename string) ShareMediaQuery {
	filename = contextualShareTVInput(filename, "")
	segments := strings.Split(strings.ReplaceAll(filename, "\\", "/"), "/")
	name := trimShareMediaExt(segments[len(segments)-1])
	q := ShareMediaQuery{Titles: []string{}, MediaType: "unknown", Complex: strings.ContainsAny(name, "[]【】") || len([]rune(name)) > 80, Container: shareContainerName(name)}
	if q.Container {
		return q
	}
	if m := shareIDRE.FindStringSubmatch(name); m != nil {
		q.TmdbID, _ = strconv.Atoi(m[1])
	}
	q.Titles, q.Year = cleanShareTitles(name)
	fileYear := q.Year
	if title, _, _, ok := parseRomanSeasonEpisode(name); ok {
		q.Titles, q.Year = cleanShareTitles(title)
		q.MediaType = "tv"
	}
	if hasShareSeriesAncestor(segments) {
		q.MediaType = "tv"
	}
	// 剧集分碟以及Season目录优先使用最近的剧集目录名称和首播年份。
	if q.MediaType == "tv" && (shareDiscRE.MatchString(name) || shareSeriesRE.MatchString(name)) && len(segments) > 1 {
		applyNearestSeriesDirectory(&q, segments, fileYear)
	}
	// 季目录年份可能只是该季首播年份；向上查找带年份的作品目录作为整剧年份。
	if q.MediaType == "tv" && q.YearSource == "season_directory" {
		applyWorkDirectoryYear(&q, segments)
	}
	if q.Year > 0 && q.YearSource == "" {
		q.YearSource = "filename"
	}
	applyShareYearEvidence(&q, filename)
	return q
}

// shareMediaExts 是识别前需去掉的媒体扩展名。
var shareMediaExts = map[string]bool{".iso": true, ".mkv": true, ".mp4": true, ".m2ts": true, ".ts": true, ".avi": true}

func trimShareMediaExt(name string) string {
	if shareMediaExts[strings.ToLower(path.Ext(name))] {
		return strings.TrimSuffix(name, path.Ext(name))
	}
	return name
}

// hasShareSeriesAncestor 判断文件本身或最近两级目录是否为剧集/季目录。
func hasShareSeriesAncestor(segments []string) bool {
	for i := len(segments) - 1; i >= 0 && i >= len(segments)-3; i-- {
		if shareSeriesRE.MatchString(segments[i]) {
			return true
		}
	}
	return false
}

// applyNearestSeriesDirectory 采用最近一个非合集目录的标题；目录带年份时记录年份来源，
// 文件名年份不同则视为该季年份。
func applyNearestSeriesDirectory(q *ShareMediaQuery, segments []string, fileYear int) {
	for i := len(segments) - 2; i >= 0 && i >= len(segments)-3; i-- {
		if shareContainerName(segments[i]) {
			continue
		}
		titles, year := cleanShareTitles(segments[i])
		if len(titles) == 0 {
			continue
		}
		q.Titles = titles
		if year > 0 {
			q.Year = year
			q.YearFromDirectory = true
			q.YearSource = directoryYearSource(segments[i])
			if fileYear > 0 && fileYear != year {
				q.SeasonYear = fileYear
			}
		}
		return
	}
}

// directoryYearSource 季目录或分碟目录的年份视为季年份，其余视为作品年份。
func directoryYearSource(segment string) string {
	if _, isSeason := shareContextSeason(segment); isSeason || shareDiscRE.MatchString(segment) {
		return "season_directory"
	}
	return "work_directory"
}

// applyWorkDirectoryYear 向上查找与查询标题相同且带年份的作品目录，用其年份作为整剧年份。
func applyWorkDirectoryYear(q *ShareMediaQuery, segments []string) {
	for i := len(segments) - 3; i >= 0; i-- {
		titles, year := cleanShareTitles(segments[i])
		if year <= 0 || !sameCanonicalTitle(titles, q.Titles) {
			continue
		}
		if year != q.Year {
			q.SeasonYear = q.Year
			q.Year = year
		}
		q.YearFromDirectory = true
		q.YearSource = "work_directory"
		return
	}
}

// sameCanonicalTitle 判断两组标题中是否存在规范化后相同的一对。
func sameCanonicalTitle(titles, others []string) bool {
	for _, title := range titles {
		for _, other := range others {
			if canonicalShareTitle(title) == canonicalShareTitle(other) {
				return true
			}
		}
	}
	return false
}

// SetAIRecognitionService 在装配阶段注入AI辅助服务。
func (s *TmdbService) SetAIRecognitionService(ai *AIRecognitionService) { s.aiRecognition = ai }

func canonicalShareTitle(title string) string {
	return strings.ToLower(compactSearchTitle(title))
}

func selectVerifiedShareCandidate(q ShareMediaQuery, candidates []domain.TmdbSearchResult) *domain.TmdbSearchResult {
	return selectShareEvidenceCandidate(q, candidates, nil)
}

// searchShareQuery 按元数据来源检索候选并核验身份。auto 先查 TMDB，未命中时在允许的情况下回退 MetaTube 电影。
func (s *TmdbService) searchShareQuery(ctx context.Context, q ShareMediaQuery, source string) (*domain.TmdbSearchResult, error) {
	source = normalizeMetadataSourcePolicy(source)
	if source == domain.MetadataSourceAuto {
		return s.searchShareQueryAuto(ctx, q)
	}
	candidates, err := s.collectShareSearchCandidates(ctx, q, source)
	if err != nil {
		return nil, err
	}
	if q.MediaType == "tv" {
		return s.selectShareTVCandidate(ctx, q, candidates)
	}
	best, err := s.selectShareMovieCandidate(ctx, q, candidates)
	if err != nil || best != nil {
		return best, err
	}
	// 电影年份过滤可能漏掉跨地区上映条目；无年份重查仍保留原年份核验约束。
	if q.Year > 0 && !shareYearSearchExpanded(ctx) {
		return s.searchShareQuery(context.WithValue(ctx, shareExpandedYearKey{}, true), q, source)
	}
	return nil, nil
}

func (s *TmdbService) searchShareQueryAuto(ctx context.Context, q ShareMediaQuery) (*domain.TmdbSearchResult, error) {
	best, err := s.searchShareQuery(ctx, q, domain.MetadataSourceTMDB)
	if err != nil || best != nil {
		return best, err
	}
	if q.MediaType == "tv" || !s.metaTubeFallbackAllowed() {
		return nil, nil
	}
	movieQuery := q
	movieQuery.MediaType = "movie"
	return s.searchShareQuery(ctx, movieQuery, domain.MetadataSourceMetaTube)
}

func (s *TmdbService) metaTubeFallbackAllowed() bool {
	return s.adultContentEnabled && s.metatubeDefaultEnabled && s.MetaTubeEnabled()
}

// shareSearchKinds 返回需要检索的媒体类型；类型未知时电影与剧集都查。
func shareSearchKinds(mediaType string) []string {
	if mediaType == "unknown" {
		return []string{"movie", "tv"}
	}
	return []string{mediaType}
}

// collectShareSearchCandidates 对每个不重复标题、每种媒体类型检索一次，并按完整身份去重。
func (s *TmdbService) collectShareSearchCandidates(ctx context.Context, q ShareMediaQuery, source string) ([]domain.TmdbSearchResult, error) {
	candidates := []domain.TmdbSearchResult{}
	seenCandidates := map[string]bool{}
	seenQueries := map[string]bool{}
	for _, title := range q.Titles {
		queryKey := strings.ToLower(strings.TrimSpace(title))
		if seenQueries[queryKey] {
			continue
		}
		seenQueries[queryKey] = true
		for _, kind := range shareSearchKinds(q.MediaType) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			found, err := s.searchShareTitle(ctx, title, kind, source, q.Year)
			if err != nil {
				return nil, err
			}
			for _, candidate := range found {
				candidate.MediaType = kind
				if key := shareSearchCandidateKey(candidate); !seenCandidates[key] {
					seenCandidates[key] = true
					candidates = append(candidates, candidate)
				}
			}
		}
	}
	return candidates, nil
}

// searchShareTitle 按媒体类型与来源检索单个标题；扩展年份重查时不带年份过滤。
func (s *TmdbService) searchShareTitle(ctx context.Context, title, kind, source string, year int) ([]domain.TmdbSearchResult, error) {
	if shareYearSearchExpanded(ctx) {
		year = 0
	}
	switch {
	case kind == "tv":
		return s.searchTVContext(ctx, title, 0)
	case source == domain.MetadataSourceTMDB:
		return s.searchMovieTMDBContext(ctx, title, year)
	case !s.adultContentEnabled || !s.MetaTubeEnabled():
		return nil, fmt.Errorf("成人内容识别或MetaTube未启用")
	default:
		return s.searchMetaTubeContext(ctx, title, year)
	}
}

func shareSearchCandidateKey(c domain.TmdbSearchResult) string {
	return fmt.Sprintf("%s:%s:%s:%s:%d:%d:%s:%s", c.MetadataSource, c.MetadataProvider, c.MetadataID, c.MediaType, c.TmdbID, c.Year, c.Title, c.OriginalTitle)
}

// selectShareMovieCandidate 依次尝试：已核验候选 → 具名季 → 官方别名核验 → 别名具名季；仍无结果时记录歧义证据。
func (s *TmdbService) selectShareMovieCandidate(ctx context.Context, q ShareMediaQuery, candidates []domain.TmdbSearchResult) (*domain.TmdbSearchResult, error) {
	q, err := s.enrichShareYearEvidence(ctx, q, candidates)
	if err != nil {
		return nil, err
	}
	q.Evidence.recordIfCollecting(q, candidates)
	// 不因宽泛英文名引入的同名条目而丢弃同时匹配中文名和原名的候选。
	if best := selectVerifiedShareCandidate(q, candidates); best != nil && q.SeasonYear == 0 {
		return best, nil
	}
	// 已有多个完整同名匹配时保留歧义，不靠额外别名请求猜测身份。
	if countDirectShareMatches(q, candidates) > 1 {
		q.Evidence.recordMatchesIfCollecting(q, candidates, nil)
		return nil, nil
	}
	if best, err := s.selectShareSeasonCandidate(ctx, q, candidates, nil); err != nil || best != nil {
		return best, err
	}
	aliases, err := s.shareCandidateAliases(ctx, q, candidates)
	if err != nil {
		return nil, err
	}
	if best := selectShareEvidenceCandidate(q, candidates, aliases); best != nil && q.SeasonYear == 0 {
		return best, nil
	}
	if best, err := s.selectShareSeasonCandidate(ctx, q, candidates, aliases); err != nil || best != nil {
		return best, err
	}
	q.Evidence.recordMatchesIfCollecting(q, candidates, aliases)
	return nil, nil
}

// countDirectShareMatches 统计主标题与年份同时吻合的不同作品数。
func countDirectShareMatches(q ShareMediaQuery, candidates []domain.TmdbSearchResult) int {
	identities := map[string]bool{}
	for _, candidate := range candidates {
		if shareCandidateYearMatches(q, candidate) && shareCandidateTitleScore(q, candidate, nil) > 0 {
			identities[shareCandidateIdentity(candidate)] = true
		}
	}
	return len(identities)
}

// shareCandidateAliases 为可核验的 TMDB 候选拉取官方别名（MetaTube、第三方条目与年份不符的电影除外）。
func (s *TmdbService) shareCandidateAliases(ctx context.Context, q ShareMediaQuery, candidates []domain.TmdbSearchResult) (map[string][]string, error) {
	aliases := map[string][]string{}
	for _, candidate := range candidates {
		if !aliasLookupEligible(q, candidate) {
			continue
		}
		key := shareCandidateIdentity(candidate)
		if _, exists := aliases[key]; exists {
			continue
		}
		names, err := s.shareAliases(ctx, candidate.MediaType, candidate.TmdbID)
		if err != nil {
			return nil, err
		}
		aliases[key] = names
	}
	return aliases, nil
}

func aliasLookupEligible(q ShareMediaQuery, c domain.TmdbSearchResult) bool {
	if c.MetadataSource == domain.MetadataSourceMetaTube || c.MetadataProvider != "" || c.TmdbID <= 0 {
		return false
	}
	return c.MediaType == "tv" || shareCandidateYearMatches(q, c)
}

// IdentifyShareFile 使用单条媒体的清洗查询，绕过旧文件匹配缓存，不回退到合集目录。
// AI最多调用一次，AI建议仍必须经过实际元数据检索和标题/年份核验。
func (s *TmdbService) IdentifyShareFile(ctx context.Context, filename, source, forcedType string) (*domain.TmdbIdentifyResult, error) {
	input := shareEpisodeInput(ctx, filename, forcedType)
	result, err := s.IdentifyWithAssist(ctx, input, IdentifyAssistOptions{
		MediaType: forcedType, MetadataSource: source, AllowAI: true, UseCache: false, ShareMode: true,
	})
	if result != nil {
		result.Filename = filename
	}
	return result, err
}

func (s *TmdbService) identifyShareWithAssistUncached(ctx context.Context, filename, source, forcedType string) (*domain.TmdbIdentifyResult, error) {
	q := s.analyzeShareQuery(filename, forcedType)
	q.Evidence = &shareRecognitionEvidence{}
	result := &domain.TmdbIdentifyResult{Filename: filename, MediaType: q.MediaType, RecognitionMethod: "rule"}
	if q.Container {
		result.Message = "集合目录不是单部媒体，已跳过"
		return result, nil
	}
	if isExplicitMediaType(forcedType) {
		q.MediaType = forcedType
	}
	if q.TmdbID > 0 && isExplicitMediaType(q.MediaType) {
		detail, err := s.markedTmdbDetail(ctx, q)
		switch {
		case isTmdbNotFound(err):
			// 文件名里的 [tmdbid=] 已失效（条目被 TMDB 删除/合并或类型不符），回退为正常片名检索与核验。
			logger.WithContext(ctx, "share_identify").Log(logger.DEBUG, "文件名 TMDB ID 不存在，回退片名检索", logger.Fields{"file": filename, "tmdb_id": q.TmdbID, "media_type": q.MediaType}, nil)
			q.TmdbID = 0
		case err != nil:
			return nil, err
		default:
			return s.identifyByMarkedTmdbID(q, detail, result)
		}
	}
	// 先完成规则、双类型检索和官方别名核验，成功时不触发AI。
	best, err := s.searchShareQuery(ctx, q, source)
	if err != nil {
		return nil, err
	}
	if best == nil && shareFolderFallbackSource(source) {
		if best, err = s.selectShareFolderCandidate(ctx, q, filename); err != nil {
			return nil, err
		}
	}
	ai := &shareAIAssist{service: s, filename: filename, forcedType: forcedType}
	if best == nil {
		if best, err = s.retryWithAIAssist(ctx, &q, result, ai, source); err != nil {
			return nil, err
		}
	}
	result.AIUsed, result.AIScene = ai.used, ai.scene
	if conflict := aiYearConflict(q, best); conflict != "" {
		logger.Debugf("[ShareIdentify] AI 年份与候选年份冲突，不自动识别 | file=%q | ai_year=%d | tmdb_id=%d | year=%d", filename, q.aiYear, best.TmdbID, best.Year)
		result.MediaType = q.MediaType
		result.Candidates = []domain.TmdbSearchResult{*best}
		result.Message = conflict
		result.FailureReason = conflict
		return result, nil
	}
	if best != nil && best.MediaType == "tv" && best.MetadataProvider == "" {
		conflict, err := s.shareSeasonAliasConflict(ctx, q, *best)
		if err != nil {
			return nil, err
		}
		if conflict > 0 {
			logger.Debugf("[ShareIdentify] 片名是作品第 %d 季的专属别名，与文件季号 S%02d 不符，不自动识别 | file=%q | tmdb_id=%d", conflict, q.Season, filename, best.TmdbID)
			result.MediaType = q.MediaType
			result.Candidates = []domain.TmdbSearchResult{*best}
			result.Message = fmt.Sprintf("片名与作品第 %d 季的别名一致，但文件季号为 S%02d，季集对应不可信，请手动核对", conflict, q.Season)
			result.FailureReason = result.Message
			return result, nil
		}
	}
	if best == nil {
		result.MediaType = q.MediaType
		result.Candidates = q.Evidence.candidates
		result.Message = q.Evidence.reason() + ai.failure + forcedAIHintNote(ctx, result.AIHint)
		result.FailureReason = result.Message
		return result, nil
	}
	applyMatchedShareResult(result, best, ai.used)
	return result, nil
}

// aiYearConflict AI 给出年份、而选出的电影候选年份与之相差超过 1 年时，证据互相矛盾（如 3D 重发年份
// 命中了另一部同名片），返回待核对原因；剧集按播出区间核验，不在此判断。
func aiYearConflict(q ShareMediaQuery, best *domain.TmdbSearchResult) string {
	if best == nil || q.aiYear <= 0 || best.MediaType != "movie" || best.Year <= 0 {
		return ""
	}
	if diff := best.Year - q.aiYear; diff >= -1 && diff <= 1 {
		return ""
	}
	return fmt.Sprintf("AI 判断年份为 %d，与候选《%s》(%d) 相差超过 1 年，请手动核对", q.aiYear, best.Title, best.Year)
}

func isExplicitMediaType(mediaType string) bool {
	return mediaType == "movie" || mediaType == "tv"
}

// markedTmdbDetail 读取文件名中标记的 TMDB ID 对应的电影或剧集详情。
func (s *TmdbService) markedTmdbDetail(ctx context.Context, q ShareMediaQuery) (map[string]interface{}, error) {
	if q.MediaType == "tv" {
		return s.shareTVDetail(ctx, q.TmdbID)
	}
	return s.getMovieDetailContext(ctx, q.TmdbID)
}

// identifyByMarkedTmdbID 用文件名标记的 TMDB ID 详情生成识别结果，并核对详情 ID 与标记一致。
func (s *TmdbService) identifyByMarkedTmdbID(q ShareMediaQuery, detail map[string]interface{}, result *domain.TmdbIdentifyResult) (*domain.TmdbIdentifyResult, error) {
	if id, _ := detail["id"].(float64); int(id) != q.TmdbID {
		return nil, fmt.Errorf("TMDB详情ID与文件名标记不一致")
	}
	fields := titleFieldsFor(q.MediaType)
	result.Title = stringField(detail, fields.title)
	if result.Title == "" {
		return nil, fmt.Errorf("TMDB详情缺少标题")
	}
	result.OriginalTitle = stringField(detail, fields.originalTitle)
	result.Year = shareDateYear(stringField(detail, releaseDateField(q.MediaType)))
	result.PosterPath = s.getImageURL(stringField(detail, "poster_path"))
	result.TmdbID = q.TmdbID
	result.MediaType = q.MediaType
	result.MetadataSource = "tmdb"
	result.Success = true
	result.RecognitionMethod = "source"
	result.Message = "通过文件名中的TMDB ID获取详情"
	return result, nil
}

func releaseDateField(mediaType string) string {
	if mediaType == tmdbMediaTypeTV {
		return "first_air_date"
	}
	return "release_date"
}

// retryWithAIAssist 常规识别失败后按场景请求 AI（场景配置仍然生效，单次最多请求一次），获得提示后重新检索。
func (s *TmdbService) retryWithAIAssist(ctx context.Context, q *ShareMediaQuery, result *domain.TmdbIdentifyResult, ai *shareAIAssist, source string) (*domain.TmdbSearchResult, error) {
	if q.Complex {
		ai.assist(ctx, "complex_title", q, result)
	}
	if q.MediaType == "unknown" {
		ai.assist(ctx, "uncertain_type", q, result)
	}
	ai.assist(ctx, "no_match", q, result)
	if !ai.used || ai.failure != "" {
		return nil, nil
	}
	return s.searchShareQuery(ctx, *q, source)
}

// shareAIAssist 记录一次识别中 AI 辅助的调用情况：最多真正调用一次。
type shareAIAssist struct {
	service    *TmdbService
	filename   string
	forcedType string
	used       bool
	scene      string
	failure    string
}

func (a *shareAIAssist) assist(ctx context.Context, scene string, q *ShareMediaQuery, result *domain.TmdbIdentifyResult) {
	if a.service.aiRecognition == nil || a.used {
		return
	}
	hint, called, err := a.service.aiRecognition.Assist(ctx, a.filename, scene)
	if called {
		a.used, a.scene = true, scene
	}
	if err != nil {
		a.failure = "；ai_request_failed：" + err.Error()
		recordAIFailure(ctx, a.filename, err)
		return
	}
	if hint == nil {
		return
	}
	result.QueryBeforeAI = append([]string(nil), q.Titles...)
	result.AIHint = cloneRecognitionHint(hint)
	q.Titles = appendImportCandidate(q.Titles, hint.Title)
	q.Titles = appendImportCandidate(q.Titles, hint.OriginalTitle)
	result.QueryAfterAI = append([]string(nil), q.Titles...)
	q.aiYear = hint.Year
	if hint.Year > 0 && aiYearReplaceable(*q) {
		q.Year, q.YearSource, q.YearFromDirectory = hint.Year, "ai", false
	}
	if q.MediaType == "unknown" && !isExplicitMediaType(a.forcedType) {
		q.MediaType = hint.MediaType
	}
}

// aiYearReplaceable 只有在没有可信年份时才采用 AI 年份：无年份、来自非作品目录或来自季目录，且没有季年份。
func aiYearReplaceable(q ShareMediaQuery) bool {
	if q.SeasonYear != 0 {
		return false
	}
	return q.Year == 0 || q.YearFromDirectory && q.YearSource != "work_directory" || q.YearSource == "season_directory"
}

func applyMatchedShareResult(result *domain.TmdbIdentifyResult, best *domain.TmdbSearchResult, usedAI bool) {
	result.Success = true
	result.MediaType = best.MediaType
	result.TmdbID = best.TmdbID
	result.Title = best.Title
	result.OriginalTitle = best.OriginalTitle
	result.Year = best.Year
	result.PosterPath = best.PosterPath
	result.MetadataSource = best.MetadataSource
	result.MetadataID = best.MetadataID
	result.MetadataProvider = best.MetadataProvider
	result.Message = "标题和年份核验通过"
	result.RecognitionMethod = "source"
	if usedAI {
		result.Message += "（AI辅助）"
		result.RecognitionMethod = "ai"
	}
}

// shareFolderFallbackSource 目录证据兜底只检索 TMDB，仅在 TMDB 或自动来源下启用。
func shareFolderFallbackSource(source string) bool {
	source = normalizeMetadataSourcePolicy(source)
	return source == domain.MetadataSourceTMDB || source == domain.MetadataSourceAuto
}
