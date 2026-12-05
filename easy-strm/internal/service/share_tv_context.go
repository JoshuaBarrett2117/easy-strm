package service

import (
	"context"
	"errors"
	"path"
	"regexp"
	"strconv"
	"strings"

	"easy-strm/internal/domain"
)

var (
	shareOnlyEpisode   = regexp.MustCompile(`^(?:第([0-9]{1,3})[集话話]|([0-9]{1,3}))(?:[（(][0-9]+[）)])?$`)
	shareOnlySxe       = regexp.MustCompile(`(?i)^S([0-9]{1,3})E([0-9]{1,3})$`)
	shareJoinedQuality = regexp.MustCompile(`(?i)(S[0-9]{1,3}E[0-9]{1,3})(2160P|1080P|720P)$`)
	shareNumericTitle  = regexp.MustCompile(`^[0-9]+$|^第[0-9]+[集话話]$|(?i)^S[0-9]+$`)
	shareSeasonToken   = regexp.MustCompile(`(?i)(?:^|[ ._（(])S([0-9]{1,3})(?:[ ._（）)(]|$)|(?:^|[ ._])Season[ ._]*([0-9]{1,3})(?:[ ._（）)(]|$)|第([一二三四五六七八九十0-9]+)季`)
)

func shareContextSeason(name string) (int, bool) {
	m := shareSeasonToken.FindStringSubmatch(name)
	if m == nil {
		return 0, false
	}
	for _, v := range m[1:] {
		if v != "" {
			if n, e := strconv.Atoi(v); e == nil {
				return n, true
			}
			n := 0
			for _, r := range v {
				if r == '十' {
					if n == 0 {
						n = 1
					}
					n *= 10
				} else {
					for index, digit := range []rune("一二三四五六七八九") {
						if digit == r {
							n += index + 1
							break
						}
					}
				}
			}
			return n, n > 0
		}
	}
	return 0, false
}

// shareTVDirectoryContext 只在明确剧集路径中提取最近的作品目录，季目录单独返回年份。
func shareTVDirectoryContext(filename, forcedType string) (title string, season, workYear, seasonYear int, ok bool) {
	if forcedType == "movie" {
		return
	}
	segments := strings.Split(strings.ReplaceAll(filename, "\\", "/"), "/")
	ok = forcedType == "tv"
	for _, v := range segments[:len(segments)-1] {
		if strings.Contains(v, "剧集") || strings.Contains(v, "电视剧") || shareSeriesRE.MatchString(v) {
			ok = true
		}
	}
	if !ok {
		return
	}
	season = 1
	seasonFound := false
	for i := len(segments) - 2; i >= 0; i-- {
		v := segments[i]
		n, isSeason := shareContextSeason(v)
		y, _ := shareTitleYear(shareYearRangeRE.ReplaceAllString(v, " "))
		if isSeason && !seasonFound {
			season = n
			seasonYear = y
			seasonFound = true
		}
		names, _ := cleanShareTitles(v)
		if len(names) == 0 {
			continue
		}
		candidate := names[0]
		// 清除季目录的画质，不让“4K”等标签成为作品名。
		candidate = regexp.MustCompile(`(?i)(?:[ ._-]|^)(?:4K|HDR|Dolby|Atmos).*$`).ReplaceAllString(candidate, "")
		candidate = strings.TrimSpace(candidate)
		if candidate == "" || shareNumericTitle.MatchString(candidate) || shareContainerName(candidate) || strings.Contains(candidate, "合集") || strings.Contains(candidate, "系列") || strings.Contains(candidate, "剧集") || candidate == "Season" {
			continue
		}
		if title == "" {
			title = candidate
		}
		if !isSeason && y > 0 {
			workYear = y
			break
		}
		if !isSeason {
			break
		}
	}
	ok = ok && title != ""
	return
}

func contextualShareTVInput(filename, forcedType string) string {
	title, season, _, _, ok := shareTVDirectoryContext(filename, forcedType)
	if !ok {
		return filename
	}
	normalized := strings.ReplaceAll(filename, "\\", "/")
	base := path.Base(normalized)
	ext := path.Ext(base)
	name := strings.TrimSuffix(base, ext)
	episode := 0
	explicitSxe := false
	// 只有“第0集/第0话”这种明确写法才把 0 当集号（第 0 集按季目录的季号处理），裸数字 0 不算。
	explicitZero := false
	if m := shareOnlyEpisode.FindStringSubmatch(name); m != nil {
		value := m[1]
		if value == "" {
			value = m[2]
		}
		episode, _ = strconv.Atoi(value)
		explicitZero = m[1] != "" && episode == 0
	}
	if m := shareOnlySxe.FindStringSubmatch(name); m != nil {
		explicitSxe = true
		season, _ = strconv.Atoi(m[1])
		episode, _ = strconv.Atoi(m[2])
	}
	if episode > 0 || explicitSxe || explicitZero {
		return path.Join(path.Dir(normalized), fmtShareEpisode(title, season, episode)+ext)
	}
	// 仅拆分明确的画质后缀，避免把任意连续数字截成集号。
	if shareJoinedQuality.MatchString(name) {
		return path.Join(path.Dir(normalized), shareJoinedQuality.ReplaceAllString(name, "${1}.${2}")+ext)
	}
	brackets := shareBracketRE.FindAllStringSubmatch(name, -1)
	for i, m := range brackets {
		v := m[1]
		if v == "" {
			v = m[2]
		}
		if canonicalShareTitle(v) != canonicalShareTitle(title) || i+1 >= len(brackets) {
			continue
		}
		v = brackets[i+1][1]
		if v == "" {
			v = brackets[i+1][2]
		}
		if len(v) > 3 || !shareNumericTitle.MatchString(v) {
			continue
		}
		episode, _ = strconv.Atoi(v)
		if episode > 0 {
			return path.Join(path.Dir(normalized), fmtShareEpisode(title, season, episode)+ext)
		}
	}
	return filename
}

func fmtShareEpisode(title string, season, episode int) string {
	return title + " S" + fmtShareNumber(season) + "E" + fmtShareNumber(episode)
}
func fmtShareNumber(n int) string {
	v := strconv.Itoa(n)
	if n < 10 {
		return "0" + v
	}
	return v
}

func applyShareTVContext(q *ShareMediaQuery, filename string, p *ParsedFilename) {
	if q.MediaType != "tv" || p.Episode <= 0 && len(p.Episodes) == 0 {
		return
	}
	q.Season = p.Season
	q.episode = p.Episode
	if q.episode <= 0 && len(p.Episodes) > 0 {
		q.episode = p.Episodes[0]
	}
	title, _, workYear, seasonYear, ok := shareTVDirectoryContext(filename, "tv")
	if !ok {
		return
	}
	if title != "" {
		q.Titles = appendImportCandidate(q.Titles, title)
	}
	if p.Season > 1 {
		if seasonYear == 0 {
			seasonYear = q.fileYear
			if seasonYear == 0 && q.rangeStart == 0 && q.YearSource != "work_directory" {
				seasonYear = q.Year
			}
		}
		q.SeasonYear = seasonYear
		q.Year = workYear
		q.YearFromDirectory = workYear > 0
		q.YearSource = "season_directory"
		if workYear > 0 {
			q.YearSource = "work_directory"
		}
	} else if workYear > 0 {
		q.Year = workYear
		q.YearFromDirectory = true
		q.YearSource = "work_directory"
	}
}

// shareSeasonEvidence 使用季名与播出年份核验映射，不以人气或候选顺序选择作品。
func shareSeasonEvidence(q ShareMediaQuery, c domain.TmdbSearchResult, detail map[string]interface{}, aliases []string) (int, bool) {
	if _, exists := q.tvYears[shareCandidateIdentity(c)]; !exists {
		q.tvYears = map[string]shareTVYears{shareCandidateIdentity(c): shareDetailYears(detail, c)}
	}
	direct := shareCandidateTitleScore(q, c, aliases) > 0
	seasons, _ := detail["seasons"].([]interface{})
	if direct && len(seasons) == 0 {
		return q.Season, shareCandidateYearMatches(q, c)
	}
	mapped := -1
	for _, raw := range seasons {
		item, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		number, ok := item["season_number"].(float64)
		if !ok {
			continue
		}
		n := int(number)
		name, _ := item["name"].(string)
		named := false
		if n > 0 && name != "" && !shareSeasonRE.MatchString(name) {
			for _, title := range q.Titles {
				for _, variant := range []string{name, c.Title + name, c.Title + "之" + name} {
					if canonicalShareTitle(title) == canonicalShareTitle(variant) && (q.Season < 1 || shareSeasonNameDistinctive(title, name, c)) {
						named = true
					}
				}
			}
		}
		if !named && (!direct || n != q.Season) {
			continue
		}
		seasonQuery := q
		seasonQuery.Season = n
		if !shareCandidateYearMatches(seasonQuery, c) {
			continue
		}
		if mapped >= 0 && mapped != n {
			q.Evidence.markAmbiguous()
			return 0, false
		}
		mapped = n
	}
	return mapped, mapped >= 0
}

// selectShareTVCandidate 在剧集候选中选出唯一身份：
//  1. 主标题直接命中且年份吻合的多个不同作品无法核验区分时，判为歧义；
//  2. 通过官方别名、指定季详情扩展出相关候选；
//  3. 主标题命中者优先，仅靠别名命中者作为次级证据；同分不同作品判为歧义。
func (s *TmdbService) selectShareTVCandidate(ctx context.Context, q ShareMediaQuery, candidates []domain.TmdbSearchResult) (*domain.TmdbSearchResult, error) {
	direct := directTitleMatches(q, candidates)
	q, err := s.enrichShareYearEvidence(ctx, q, direct)
	if err != nil {
		return nil, err
	}
	if hasUnverifiableDirectMatches(q, direct) {
		q.Evidence.recordIfCollecting(q, candidates)
		q.Evidence.markAmbiguous()
		return nil, nil
	}
	q, relevant, aliases, err := s.relevantShareTVCandidates(ctx, q, candidates)
	if err != nil {
		return nil, err
	}
	q.Evidence.recordIfCollecting(q, candidates)

	var primary, alias shareCandidateRanking
	for index := range relevant {
		candidate := &relevant[index]
		score, primaryHit, err := s.scoreShareTVCandidate(ctx, q, *candidate, aliases[shareCandidateIdentity(*candidate)])
		if err != nil {
			return nil, err
		}
		if score == 0 {
			continue
		}
		// 主标题/原名命中的候选优先；仅靠官方别名命中的候选作为次级证据，避免无关作品的别名把身份判成歧义。
		if primaryHit {
			primary.offer(candidate, score)
		} else {
			alias.offer(candidate, score)
		}
	}
	winner := primary
	if winner.best == nil {
		winner = alias
	}
	if winner.ambiguous && !q.Evidence.isAmbiguous() {
		best, err := s.breakShareTVTie(ctx, q, q.filename, winner.tied)
		if err != nil || best != nil {
			return best, err
		}
	}
	if winner.ambiguous {
		q.Evidence.markAmbiguous()
		return nil, nil
	}
	if q.Evidence.isAmbiguous() {
		return nil, nil
	}
	return winner.best, nil
}

func directTitleMatches(q ShareMediaQuery, candidates []domain.TmdbSearchResult) []domain.TmdbSearchResult {
	direct := make([]domain.TmdbSearchResult, 0, len(candidates))
	for _, candidate := range candidates {
		if shareCandidateTitleScore(q, candidate, nil) > 0 {
			direct = append(direct, candidate)
		}
	}
	return direct
}

// hasUnverifiableDirectMatches 主标题与年份同时吻合的作品不止一个，且无法用已核验证据区分。
func hasUnverifiableDirectMatches(q ShareMediaQuery, direct []domain.TmdbSearchResult) bool {
	return countDirectShareMatches(q, direct) > 1 && selectVerifiedShareCandidate(q, direct) == nil
}

// relevantShareTVCandidates 返回标题、别名或具名季能对上的候选，以及按身份缓存的官方别名。
func (s *TmdbService) relevantShareTVCandidates(ctx context.Context, q ShareMediaQuery, candidates []domain.TmdbSearchResult) (ShareMediaQuery, []domain.TmdbSearchResult, map[string][]string, error) {
	aliases := map[string][]string{}
	relevant := make([]domain.TmdbSearchResult, 0, len(candidates))
	for _, candidate := range candidates {
		key := shareCandidateIdentity(candidate)
		if _, exists := aliases[key]; !exists && shareCandidateTitleScore(q, candidate, nil) == 0 {
			names, err := s.shareAliases(ctx, "tv", candidate.TmdbID)
			if err != nil {
				return q, nil, nil, err
			}
			aliases[key] = names
		}
		var matched bool
		var err error
		q, matched, err = s.shareTVCandidateRelevant(ctx, q, candidate, aliases[key])
		if err != nil {
			return q, nil, nil, err
		}
		if matched {
			relevant = append(relevant, candidate)
		}
	}
	q, err := s.enrichShareYearEvidence(ctx, q, relevant)
	return q, relevant, aliases, err
}

// shareTVCandidateRelevant 标题或别名命中即相关；否则在指定季存在时用剧集详情核验具名季。
func (s *TmdbService) shareTVCandidateRelevant(ctx context.Context, q ShareMediaQuery, candidate domain.TmdbSearchResult, aliases []string) (ShareMediaQuery, bool, error) {
	if shareCandidateTitleScore(q, candidate, aliases) > 0 {
		return q, true, nil
	}
	if q.Season <= 0 {
		return q, false, nil
	}
	// 先读取指定季核验具名季，404仅表示该季不存在，其他故障不能当作无关证据。
	_, err := s.getTVSeasonDetailContext(ctx, candidate.TmdbID, q.Season)
	if errors.Is(err, errTVSeasonNotFound) {
		return q, false, nil
	}
	if err != nil {
		return q, false, err
	}
	// 季存在时还需详情核验其他具名季，不能仅凭指定季名称排除合法映射。
	detail, err := s.shareTVDetail(ctx, candidate.TmdbID)
	if err != nil {
		return q, false, err
	}
	q, err = s.enrichShareYearEvidence(ctx, q, []domain.TmdbSearchResult{candidate})
	if err != nil {
		return q, false, err
	}
	_, matched := shareSeasonEvidence(q, candidate, detail, aliases)
	return q, matched, nil
}

// scoreShareTVCandidate 返回候选得分（0 表示不合格）及是否由主标题命中；
// 具名季证据可让仅凭季命中的候选得到最低分，并视为年份吻合。
func (s *TmdbService) scoreShareTVCandidate(ctx context.Context, q ShareMediaQuery, candidate domain.TmdbSearchResult, aliases []string) (int, bool, error) {
	primaryScore := shareCandidateTitleScore(q, candidate, nil)
	score := primaryScore
	if score == 0 {
		score = shareCandidateTitleScore(q, candidate, aliases)
	}
	yearMatches := shareCandidateYearMatches(q, candidate)
	if q.Season > 0 {
		detail, err := s.shareTVDetail(ctx, candidate.TmdbID)
		if err != nil {
			return 0, false, err
		}
		if _, ok := shareSeasonEvidence(q, candidate, detail, aliases); ok {
			yearMatches = true
			score = max(score, 1)
		}
	}
	if !yearMatches {
		return 0, false, nil
	}
	return score, primaryScore > 0, nil
}

// shareCandidateRanking 记录最高分候选；不同作品同分时标记歧义。
type shareCandidateRanking struct {
	best      *domain.TmdbSearchResult
	score     int
	ambiguous bool
	// tied 为最高分的全部不同作品（含 best），供平局裁决使用。
	tied []*domain.TmdbSearchResult
}

func (r *shareCandidateRanking) offer(candidate *domain.TmdbSearchResult, score int) {
	switch {
	case score > r.score:
		r.best, r.score, r.ambiguous = candidate, score, false
		r.tied = []*domain.TmdbSearchResult{candidate}
	case score == r.score && r.best != nil && shareCandidateIdentity(*r.best) != shareCandidateIdentity(*candidate):
		r.ambiguous = true
		for _, existing := range r.tied {
			if shareCandidateIdentity(*existing) == shareCandidateIdentity(*candidate) {
				return
			}
		}
		r.tied = append(r.tied, candidate)
	}
}

func (s *TmdbService) selectShareSeasonCandidate(ctx context.Context, q ShareMediaQuery, candidates []domain.TmdbSearchResult, aliases map[string][]string) (*domain.TmdbSearchResult, error) {
	if q.MediaType != "tv" || q.Season <= 0 {
		return nil, nil
	}
	seen := map[string]bool{}
	var best *domain.TmdbSearchResult
	for i := range candidates {
		c := &candidates[i]
		key := shareCandidateIdentity(*c)
		if c.MediaType != "tv" || c.TmdbID <= 0 || seen[key] {
			continue
		}
		seen[key] = true
		detail, err := s.shareTVDetail(ctx, c.TmdbID)
		if err != nil {
			return nil, err
		}
		if _, ok := shareSeasonEvidence(q, *c, detail, aliases[key]); !ok {
			continue
		}
		if best != nil {
			q.Evidence.markAmbiguous()
			return nil, nil
		}
		best = c
	}
	return best, nil
}

// shareSeasonNameDistinctive 判断季名能否作为“具名季”证据。TMDB 常把第 1 季命名为剧名本身
// （摇曳百合 / 亚人），或只比剧名多出标点符号（摇曳百合♪♪、我们无法一起学习！）；这类季名
// 与剧名规范化后相同，查询标题（通常就是剧名目录）命中它不能说明文件属于该季，否则会与文件
// 明确的 SxxEyy 季号冲突而被误判为歧义。仅当查询标题逐字（忽略大小写和空白）带出了季名里
// 区别于剧名的符号时，才仍视为具名季证据。
func shareSeasonNameDistinctive(title, seasonName string, c domain.TmdbSearchResult) bool {
	seasonKey := canonicalShareTitle(seasonName)
	if seasonKey != canonicalShareTitle(c.Title) && seasonKey != canonicalShareTitle(c.OriginalTitle) {
		return true
	}
	strict := func(v string) string { return strings.ToLower(strings.Join(strings.Fields(v), "")) }
	return strict(title) == strict(seasonName) && strict(seasonName) != strict(c.Title) && strict(seasonName) != strict(c.OriginalTitle)
}
