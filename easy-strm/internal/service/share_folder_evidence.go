package service

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
)

// 整理过的剧集目录常写成“中文名 (首播年)”，如“冰海战记 (2019)”“红白黑黄 (2013)”。
var shareShowFolderRE = regexp.MustCompile(`^(.+?)[ ._]*[（(]((?:19|20)[0-9]{2})[）)]`)

// shareAnimePathRE 路径里明确标注动漫/动画时，平局候选优先日语原作。
var shareAnimePathRE = regexp.MustCompile(`(?i)动漫|动画|番剧|anime`)

// shareShowFolder 从文件所在目录向上最多三级，找到第一个“中文名 (年份)”的剧集目录，跳过季目录。
func shareShowFolder(filename string) (string, int, bool) {
	segments := strings.Split(strings.ReplaceAll(filename, "\\", "/"), "/")
	for i := len(segments) - 2; i >= 0 && i >= len(segments)-4; i-- {
		segment := strings.TrimSpace(segments[i])
		m := shareShowFolderRE.FindStringSubmatch(segment)
		if m == nil {
			continue
		}
		title := strings.TrimSpace(strings.Trim(m[1], " .-_[]【】"))
		if _, isSeason := shareContextSeason(title); isSeason {
			continue
		}
		if title == "" || shareContainerName(title) || strings.Contains(title, "合集") || strings.Contains(title, "系列") ||
			!strings.ContainsFunc(title, func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
			continue
		}
		year, _ := strconv.Atoi(m[2])
		return title, year, true
	}
	return "", 0, false
}

// selectShareFolderCandidate 常规核验失败后的目录证据兜底（仅 TMDB 剧集）：
//  1. 用“中文名 (年份)”剧集目录检索，标题（含官方别名/译名）完全一致且首播年 ±1 的作品必须唯一；
//  2. 文件明确的季、集必须在该作品中存在；
//  3. 文件名自身的片名必须与该作品一致（完全一致、去掉季标记后一致，或拉丁文片名的小拼写差异），
//     S00 特别篇改为：文件名关键词在第 0 季中只命中一个特别篇且编号一致；防止目录放错（如“尼尔：机械纪元 (2023)”目录里实际是 Gleipnir）时按目录误认。
//
// 任一条件不满足都返回 nil，保持“不确定就不识别”。
func (s *TmdbService) selectShareFolderCandidate(ctx context.Context, q ShareMediaQuery, filename string) (*domain.TmdbSearchResult, error) {
	if q.MediaType != "tv" || q.Season < 0 || q.episode < 1 {
		return nil, nil
	}
	folder, year, ok := shareShowFolder(filename)
	if !ok {
		return nil, nil
	}
	found, err := s.searchTVContext(ctx, folder, 0)
	if err != nil {
		return nil, err
	}
	folderKey := canonicalShareTitle(folder)
	seen := map[int]bool{}
	var matched []domain.TmdbSearchResult
	names := map[int][]string{}
	for i, c := range found {
		if c.TmdbID <= 0 || seen[c.TmdbID] || i >= 10 {
			continue
		}
		seen[c.TmdbID] = true
		c.MediaType = "tv"
		if c.Year == 0 || c.Year < year-1 || c.Year > year+1 {
			continue
		}
		aliases, err := s.shareAliases(ctx, "tv", c.TmdbID)
		if err != nil {
			return nil, err
		}
		all := append([]string{c.Title, c.OriginalTitle}, aliases...)
		hit := false
		for _, name := range all {
			if canonicalShareTitle(name) == folderKey {
				hit = true
				break
			}
		}
		if hit {
			matched = append(matched, c)
			names[c.TmdbID] = all
		}
	}
	if len(matched) != 1 {
		logger.Debugf("[ShareIdentify] 目录证据兜底未采用：目录标题候选不唯一 | file=%q | folder=%q | year=%d | matched=%d", filename, folder, year, len(matched))
		return nil, nil
	}
	best := matched[0]
	detail, err := s.shareTVDetail(ctx, best.TmdbID)
	if err != nil {
		return nil, err
	}
	if !shareSeasonHasEpisode(detail, q.Season, q.episode) {
		logger.Debugf("[ShareIdentify] 目录证据兜底未采用：季集不存在 | file=%q | tmdb_id=%d | season=%d | episode=%d", filename, best.TmdbID, q.Season, q.episode)
		return nil, nil
	}
	if q.Season == 0 {
		// S00Exx 特别篇的文件名片名常是“Mini”“Vol 01”“SP”，改用更严格的证据：
		// 文件名关键词在该作品第 0 季里只命中一个特别篇，且编号与文件一致。
		matched, err := s.shareSpecialKeywordMatch(ctx, best.TmdbID, filename, q.episode, append([]string{folder}, names[best.TmdbID]...))
		if err != nil {
			return nil, err
		}
		if !matched {
			logger.Debugf("[ShareIdentify] 目录证据兜底未采用：特别篇没有唯一关键词匹配 | file=%q | tmdb_id=%d | episode=%d", filename, best.TmdbID, q.episode)
			return nil, nil
		}
	} else if !shareOwnTitlesConsistent(q, folder, names[best.TmdbID]) {
		logger.Debugf("[ShareIdentify] 目录证据兜底未采用：文件名片名与目录作品不一致 | file=%q | tmdb_id=%d | own=%q", filename, best.TmdbID, q.ownTitles)
		return nil, nil
	}
	logger.Debugf("[ShareIdentify] 目录证据兜底核验通过 | file=%q | folder=%q | tmdb_id=%d | season=%d | episode=%d", filename, folder, best.TmdbID, q.Season, q.episode)
	return &best, nil
}

// shareSeasonHasEpisode 剧集详情中存在该季，且该季集数不少于文件集号。
func shareSeasonHasEpisode(detail map[string]interface{}, season, episode int) bool {
	seasons, _ := detail["seasons"].([]interface{})
	for _, raw := range seasons {
		item, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		number, _ := item["season_number"].(float64)
		count, _ := item["episode_count"].(float64)
		if int(number) == season {
			return episode >= 1 && int(count) >= episode
		}
	}
	return false
}

// shareOwnTitlesConsistent 文件名自身片名至少有一个与作品名称一致；文件名没有片名（只有集号）时视为一致。
// 拉丁文片名允许去掉季标记后一致，或长度足够时的小拼写差异（≥8 字符差 1，≥15 字符差 2）。
func shareOwnTitlesConsistent(q ShareMediaQuery, folder string, names []string) bool {
	own := make([]string, 0, len(q.ownTitles))
	for _, title := range q.ownTitles {
		if canonicalShareTitle(title) != "" && !shareNumericTitle.MatchString(title) {
			own = append(own, title)
		}
	}
	if len(own) == 0 {
		return true
	}
	keys := map[string]bool{}
	latinKeys := []string{}
	for _, name := range names {
		key := canonicalShareTitle(name)
		if key == "" {
			continue
		}
		keys[key] = true
		if shareLatinOnly(name) {
			latinKeys = append(latinKeys, key)
		}
	}
	folderKey := canonicalShareTitle(folder)
	for _, title := range own {
		variants := []string{title}
		if stripped := shareSeasonlessTitle(title, q.Season); stripped != "" {
			variants = append(variants, stripped)
		}
		for _, variant := range variants {
			key := canonicalShareTitle(variant)
			if keys[key] || key == folderKey {
				return true
			}
			if !shareLatinOnly(variant) {
				continue
			}
			for _, name := range latinKeys {
				if shareTitleTypo(key, name) {
					return true
				}
			}
		}
	}
	return false
}

// shareTitleTypo 判断两个规范化拉丁文片名是否只差小拼写错误（Vindland Saga / Vinland Saga）。
func shareTitleTypo(a, b string) bool {
	if a == b {
		return true
	}
	ra, rb := []rune(a), []rune(b)
	short := min(len(ra), len(rb))
	limit := 0
	switch {
	case short >= 15:
		limit = 2
	case short >= 8:
		limit = 1
	default:
		return false
	}
	if len(ra)-len(rb) > limit || len(rb)-len(ra) > limit {
		return false
	}
	return shareEditDistance(ra, rb, limit) <= limit
}

// shareEditDistance 计算编辑距离，超过 limit 时提前返回 limit+1。
func shareEditDistance(a, b []rune, limit int) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		rowMin := cur[0]
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(min(prev[j]+1, cur[j-1]+1), prev[j-1]+cost)
			rowMin = min(rowMin, cur[j])
		}
		if rowMin > limit {
			return limit + 1
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

// breakShareTVTie 同分候选的平局裁决：只保留文件季、集确实存在的候选；仍有多个且路径标注为动漫时，
// 只保留日语原作。恰好剩一个才采用，否则仍判歧义。
func (s *TmdbService) breakShareTVTie(ctx context.Context, q ShareMediaQuery, filename string, tied []*domain.TmdbSearchResult) (*domain.TmdbSearchResult, error) {
	if q.Season < 1 || q.episode < 1 || len(tied) < 2 {
		return nil, nil
	}
	var fit []*domain.TmdbSearchResult
	for _, c := range tied {
		detail, err := s.shareTVDetail(ctx, c.TmdbID)
		if err != nil {
			return nil, err
		}
		if shareSeasonHasEpisode(detail, q.Season, q.episode) {
			fit = append(fit, c)
		}
	}
	if len(fit) > 1 && shareAnimePathRE.MatchString(filename) {
		var ja []*domain.TmdbSearchResult
		for _, c := range fit {
			if c.Language == "ja" {
				ja = append(ja, c)
			}
		}
		fit = ja
	}
	if len(fit) != 1 {
		return nil, nil
	}
	logger.Debugf("[ShareIdentify] 同分候选平局裁决通过 | file=%q | tmdb_id=%d | tied=%d", filename, fit[0].TmdbID, len(tied))
	return fit[0], nil
}

// shareAliasSeasonRE 从 TMDB 别名的 type 里读出季号（“第三季”“Season 3”“S3”“第3期”）。
var shareAliasSeasonRE = regexp.MustCompile(`(?i)第([一二三四五六七八九十0-9]+)[季期部]|season[ ._-]*([0-9]{1,2})|^s([0-9]{1,2})$|([0-9]{1,2})(?:st|nd|rd|th)[ ._-]*season`)

// shareSeasonAliasConflict 文件片名恰好是该作品某一季的专属别名（TMDB 别名 type 标注了季，如
// “Jashin-chan Dropkick X” → 第三季），而文件季号不是那一季时，说明字幕组按自己的季号编号，
// 季集映射不可信，返回冲突的季号。文件季号为 0（特别篇）、别名未标季、或片名就是剧名时不判冲突。
func (s *TmdbService) shareSeasonAliasConflict(ctx context.Context, q ShareMediaQuery, c domain.TmdbSearchResult) (int, error) {
	id := c.TmdbID
	if q.Season < 1 || id <= 0 {
		return 0, nil
	}
	// 只看文件名自身的片名；剧名本身（目录名常用）即使被 TMDB 标成“第一季”别名也不算季专属。
	own := map[string]bool{}
	for _, title := range q.ownTitles {
		if key := canonicalShareTitle(title); key != "" && key != canonicalShareTitle(c.Title) && key != canonicalShareTitle(c.OriginalTitle) {
			own[key] = true
		}
	}
	if len(own) == 0 {
		return 0, nil
	}
	detail, err := s.shareAliasDetail(ctx, "tv", id)
	if err != nil {
		return 0, err
	}
	for _, field := range []string{"results", "titles"} {
		list, _ := detail[field].([]interface{})
		for _, raw := range list {
			item, _ := raw.(map[string]interface{})
			title, _ := item["title"].(string)
			kind, _ := item["type"].(string)
			if title == "" || kind == "" || !own[canonicalShareTitle(title)] {
				continue
			}
			m := shareAliasSeasonRE.FindStringSubmatch(strings.TrimSpace(kind))
			if m == nil {
				continue
			}
			season := 0
			for _, v := range m[1:] {
				if v != "" {
					season, _ = shareContextSeason("第" + v + "季")
					break
				}
			}
			if season > 0 && season != q.Season {
				return season, nil
			}
		}
	}
	return 0, nil
}
