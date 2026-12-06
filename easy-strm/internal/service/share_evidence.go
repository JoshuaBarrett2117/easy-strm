package service

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"easy-strm/internal/domain"
)

var shareStandaloneYear = regexp.MustCompile(`(?:19|20)[0-9]{2}`)

var shareYearRangeRE = regexp.MustCompile(`(?:^|[^\pL\pN])((?:19|20)[0-9]{2})\s*[-~～–—]\s*((?:19|20)[0-9]{2})(?:$|[^\pL\pN])`)
var shareSeasonRangeRE = regexp.MustCompile(`(?i)(?:^|[^\pL\pN])S[0-9]{1,2}\s*[-~～–—]\s*S[0-9]{1,2}(?:$|[^\pL\pN])`)

type shareTVYears struct {
	first, last int
	seasons     map[int]int
}

func shareDateYear(value interface{}) int {
	date, _ := value.(string)
	parsed, err := time.Parse("2006-01-02", date)
	if err != nil {
		return 0
	}
	return parsed.Year()
}

func shareDetailYears(detail map[string]interface{}, candidate domain.TmdbSearchResult) shareTVYears {
	years := shareTVYears{first: shareDateYear(detail["first_air_date"]), last: shareDateYear(detail["last_air_date"]), seasons: map[int]int{}}
	if years.first == 0 {
		years.first = shareDateYear(candidate.FirstAirDate)
	}
	if years.first == 0 && candidate.FirstAirDate == "" {
		years.first = candidate.Year
	}
	if seasons, ok := detail["seasons"].([]interface{}); ok {
		for _, raw := range seasons {
			if item, ok := raw.(map[string]interface{}); ok {
				if number, ok := item["season_number"].(float64); ok {
					years.seasons[int(number)] = shareDateYear(item["air_date"])
				}
			}
		}
	}
	return years
}

func applyShareYearEvidence(q *ShareMediaQuery, filename string) {
	if q.MediaType != "tv" {
		return
	}
	segments := strings.Split(strings.ReplaceAll(filename, "\\", "/"), "/")
	base := segments[len(segments)-1]
	base = strings.TrimSuffix(base, path.Ext(base))
	q.fileYear, _ = shareTitleYear(base)
	// 合集区间独立于单年证据；端点不充当文件或作品年份。
	for index := len(segments) - 1; index >= 0; index-- {
		match := shareYearRangeRE.FindStringSubmatch(segments[index])
		if match == nil {
			continue
		}
		q.rangeStart, _ = strconv.Atoi(match[1])
		q.rangeEnd, _ = strconv.Atoi(match[2])
		break
	}
	if q.fileYear > 0 && q.Year == 0 && q.SeasonYear == 0 {
		q.Year = q.fileYear
		q.YearSource = "filename"
	}
}

func (s *TmdbService) enrichShareYearEvidence(ctx context.Context, q ShareMediaQuery, candidates []domain.TmdbSearchResult) (ShareMediaQuery, error) {
	if q.tvYears == nil {
		q.tvYears = map[string]shareTVYears{}
	}
	if q.Year == 0 && q.fileYear == 0 && q.SeasonYear == 0 && q.rangeStart == 0 {
		return q, nil
	}
	for _, candidate := range candidates {
		if candidate.MediaType != "tv" || candidate.TmdbID <= 0 {
			continue
		}
		key := shareCandidateIdentity(candidate)
		if _, exists := q.tvYears[key]; exists {
			continue
		}
		detail, err := s.shareTVDetail(ctx, candidate.TmdbID)
		if err != nil {
			return q, err
		}
		years := shareDetailYears(detail, candidate)
		if !(years.first > 0 && years.last >= years.first) && q.Season > 0 && years.seasons[q.Season] == 0 {
			season, err := s.getTVSeasonDetailContext(ctx, candidate.TmdbID, q.Season)
			if err != nil && !errors.Is(err, errTVSeasonNotFound) {
				return q, err
			}
			if number, ok := season["season_number"].(float64); !ok || int(number) == q.Season {
				years.seasons[q.Season] = shareDateYear(season["air_date"])
			}
		}
		q.tvYears[key] = years
	}
	return q, nil
}

// shareTitleYear 优先括号年份，否则取技术参数前最后一个独立年份，保留片名中的1900、1917等数字。
func shareTitleYear(name string) (int, int) {
	// 等长遮盖保留标题截断位置，避免把区间端点识别成独立年份。
	name = shareYearRangeRE.ReplaceAllStringFunc(name, func(value string) string { return strings.Repeat(" ", len(value)) })
	if m := shareParentYearRE.FindStringSubmatchIndex(name); m != nil {
		year, _ := strconv.Atoi(name[m[2]:m[3]])
		return year, m[2]
	}
	// 发行标记可能出现在年份之前（例如 [UHD原盘]...2018），不能提前截断。
	positions := shareStandaloneYear.FindAllStringIndex(name, -1)
	for i := len(positions) - 1; i >= 0; i-- {
		p := positions[i]
		if p[0] > 0 && !strings.ContainsRune(" ._([（", rune(name[p[0]-1])) {
			continue
		}
		if p[1] < len(name) && !strings.ContainsRune(" ._)]）", rune(name[p[1]])) {
			continue
		}
		if p[0] == 0 {
			continue
		}
		year, _ := strconv.Atoi(name[p[0]:p[1]])
		return year, p[0]
	}
	return 0, -1
}

func shareNoiseTitle(value string) bool {
	lower := strings.ToLower(value)
	for _, token := range []string{"hdr10", "dolby", "atmos", "truehd", "内封", "內封", "中字", "字幕", "原盘", "无字"} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}

// addShareMovieContext 只使用最近的带作品年份目录，不把上级合集名称当作片名；明确剧集不走电影上下文。
func addShareMovieContext(q *ShareMediaQuery, filename string) {
	if q.MediaType == "tv" || q.Container {
		return
	}
	parent := path.Base(path.Dir(strings.ReplaceAll(filename, "\\", "/")))
	if shareContainerName(parent) || strings.Contains(parent, "合集") || strings.Contains(parent, "系列") {
		return
	}
	index := shareParentYearRE.FindStringIndex(parent)
	if index == nil {
		return
	}
	title := strings.TrimSpace(parent[:index[0]])
	if title == "" {
		return
	}
	titles, year := cleanShareTitles(parent)
	for _, name := range titles {
		q.Titles = appendImportCandidate(q.Titles, name)
	}
	// “流媒体版”明确表明文件年份描述发行版本，此时目录括号年份才是作品年份。
	if strings.Contains(parent, "流媒体") && year > 0 {
		q.Year = year
		q.YearSource = "work_directory"
		q.YearFromDirectory = true
	}
	if year > 0 && (q.Year == 0 || q.Year == 1900 || q.Year == 1917) {
		q.Year = year
		q.YearSource = "work_directory"
		q.YearFromDirectory = true
	}
	// 有明确电影目录且无季集标记时限定电影，防止同名电视剧抢占身份。
	for _, segment := range strings.Split(strings.ReplaceAll(filename, "\\", "/"), "/") {
		if regexp.MustCompile(`^(?:[0-9]{4}年)?电影$`).MatchString(segment) {
			q.MediaType = "movie"
			break
		}
	}
}

type shareExpandedYearKey struct{}

func shareYearSearchExpanded(ctx context.Context) bool {
	v, _ := ctx.Value(shareExpandedYearKey{}).(bool)
	return v
}

func shareCandidateIdentity(c domain.TmdbSearchResult) string {
	return fmt.Sprintf("%s:%s:%s:%s:%d", c.MetadataSource, c.MetadataProvider, c.MetadataID, c.MediaType, c.TmdbID)
}
func shareCandidateYearMatches(q ShareMediaQuery, c domain.TmdbSearchResult) bool {
	if c.MediaType != "tv" {
		return q.Year == 0 || c.Year > 0 && c.Year >= q.Year-1 && c.Year <= q.Year+1
	}
	years, ok := q.tvYears[shareCandidateIdentity(c)]
	if !ok {
		years = shareTVYears{first: c.Year}
	}
	start, end := years.first, years.last
	// 完整播出区间按闭区间核验；缺失时依次降级到指定季、首播年±1。
	interval := start > 0 && end >= start
	if !interval {
		year := years.seasons[q.Season]
		if year == 0 {
			year = years.first
		}
		start, end = year-1, year+1
		if year == 0 {
			start, end = 0, 0
		}
	}
	if q.rangeStart > 0 && (q.rangeEnd < q.rangeStart || start == 0 || q.rangeEnd < start || q.rangeStart > end) {
		return false
	}
	year := q.fileYear
	if year == 0 {
		year = q.SeasonYear
	}
	if year == 0 {
		year = q.Year
	}
	if year != 0 && (start == 0 || year < start || year > end) {
		return false
	}
	if q.SeasonYear != 0 && (start == 0 || q.SeasonYear < start || q.SeasonYear > end) {
		return false
	}
	return true
}
func shareCandidateTitleScore(q ShareMediaQuery, c domain.TmdbSearchResult, aliases []string) int {
	names := append([]string{c.Title, c.OriginalTitle}, aliases...)
	matches := map[string]bool{}
	for _, title := range q.Titles {
		key := canonicalShareTitle(title)
		if key == "" {
			continue
		}
		for _, name := range names {
			if key == canonicalShareTitle(name) {
				matches[key] = true
			}
		}
	}
	// 不给人气或候选顺序加分。不同语言的完整名称共同匹配才增加身份支持。
	han, other := false, false
	for name := range matches {
		if strings.ContainsFunc(name, func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
			han = true
		} else {
			other = true
		}
	}
	if han && other {
		return 2
	}
	if len(matches) > 0 {
		return 1
	}
	return 0
}
func selectShareEvidenceCandidate(q ShareMediaQuery, candidates []domain.TmdbSearchResult, aliases map[string][]string) *domain.TmdbSearchResult {
	candidates = preferAIYearCandidates(q, candidates, aliases)
	bestScore := 0
	var best *domain.TmdbSearchResult
	ambiguous := false
	for i := range candidates {
		c := &candidates[i]
		if q.MediaType != "unknown" && q.MediaType != "" && c.MediaType != q.MediaType || !shareCandidateYearMatches(q, *c) {
			continue
		}
		score := shareCandidateTitleScore(q, *c, aliases[shareCandidateIdentity(*c)])
		if score == 0 {
			continue
		}
		if score > bestScore {
			bestScore = score
			best = c
			ambiguous = false
		} else if score == bestScore && best != nil && shareCandidateIdentity(*best) != shareCandidateIdentity(*c) {
			ambiguous = true
		}
	}
	if ambiguous {
		return nil
	}
	return best
}

// preferAIYearCandidates AI 给出年份时，若通过类型/年份/标题核验的电影候选里有与 AI 年份完全一致的，
// 只在这些精确年份候选中挑选（例：我爱HK 2012 不再被 ±1 年的 2011 同系列片抢走）；没有精确命中时原样返回。
func preferAIYearCandidates(q ShareMediaQuery, candidates []domain.TmdbSearchResult, aliases map[string][]string) []domain.TmdbSearchResult {
	if q.aiYear <= 0 {
		return candidates
	}
	exact := make([]domain.TmdbSearchResult, 0, len(candidates))
	eligible := 0
	for _, c := range candidates {
		if c.MediaType != "movie" || q.MediaType != "unknown" && q.MediaType != "" && c.MediaType != q.MediaType || !shareCandidateYearMatches(q, c) {
			continue
		}
		if shareCandidateTitleScore(q, c, aliases[shareCandidateIdentity(c)]) == 0 {
			continue
		}
		eligible++
		if c.Year == q.aiYear {
			exact = append(exact, c)
		}
	}
	if len(exact) == 0 || len(exact) == eligible {
		return candidates
	}
	// 只收窄电影候选；剧集候选不受 AI 年份影响，保留参与比较。
	out := exact
	for _, c := range candidates {
		if c.MediaType != "movie" {
			out = append(out, c)
		}
	}
	return out
}

type shareRecognitionEvidence struct {
	candidates                           []domain.TmdbSearchResult
	missingYear, yearConflict, ambiguous bool
}

// markAmbiguous 标记识别结果存在歧义；未收集证据（nil）时什么也不做。
func (e *shareRecognitionEvidence) markAmbiguous() {
	if e != nil {
		e.ambiguous = true
	}
}

// isAmbiguous 返回是否已标记歧义；未收集证据时视为无歧义。
func (e *shareRecognitionEvidence) isAmbiguous() bool {
	return e != nil && e.ambiguous
}

// recordIfCollecting 在收集证据时记录候选。
func (e *shareRecognitionEvidence) recordIfCollecting(q ShareMediaQuery, candidates []domain.TmdbSearchResult) {
	if e != nil {
		e.record(q, candidates)
	}
}

// recordMatchesIfCollecting 在收集证据时记录完整匹配。
func (e *shareRecognitionEvidence) recordMatchesIfCollecting(q ShareMediaQuery, candidates []domain.TmdbSearchResult, aliases map[string][]string) {
	if e != nil {
		e.recordMatches(q, candidates, aliases)
	}
}

func (e *shareRecognitionEvidence) record(q ShareMediaQuery, candidates []domain.TmdbSearchResult) {
	seen := map[string]bool{}
	for _, c := range e.candidates {
		seen[shareCandidateIdentity(c)] = true
	}
	for _, c := range candidates {
		if q.MediaType != "unknown" && q.MediaType != "" && c.MediaType != q.MediaType {
			continue
		}
		if !seen[shareCandidateIdentity(c)] && len(e.candidates) < 20 {
			e.candidates = append(e.candidates, c)
			seen[shareCandidateIdentity(c)] = true
		}
		if shareCandidateTitleScore(q, c, nil) > 0 && q.Year > 0 {
			if c.Year == 0 {
				e.missingYear = true
			} else if !shareCandidateYearMatches(q, c) {
				e.yearConflict = true
			}
		}
	}
}
func (e *shareRecognitionEvidence) recordMatches(q ShareMediaQuery, candidates []domain.TmdbSearchResult, aliases map[string][]string) {
	matches := map[string]bool{}
	for _, c := range candidates {
		if (q.MediaType == "unknown" || q.MediaType == "" || c.MediaType == q.MediaType) && shareCandidateYearMatches(q, c) && shareCandidateTitleScore(q, c, aliases[shareCandidateIdentity(c)]) > 0 {
			matches[shareCandidateIdentity(c)] = true
		}
	}
	e.ambiguous = e.ambiguous || len(matches) > 1
}
func (e *shareRecognitionEvidence) reason() string {
	switch {
	case e.ambiguous:
		return "多个同名候选通过标题和年份核验，身份仍有冲突，请手动核对"
	case e.missingYear:
		return "候选缺少上映年份，无法核验文件年份，请手动核对"
	case e.yearConflict:
		return "片名已匹配，但文件年份与作品上映年份冲突，请手动核对"
	case len(e.candidates) > 0:
		return "找到候选，但完整片名或官方译名未通过核验，请手动核对"
	default:
		return "未找到匹配候选，请核对完整片名、年份及数据源收录情况"
	}
}
