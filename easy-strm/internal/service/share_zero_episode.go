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

	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
)

// 第 0 集（SxxE00 / 第0集）的对应规则：
//  1. TMDB 第 xx 季真的收录了第 0 集 → 直接保存为 SxxE00（集号 0 是合法集号，未知集号用空季集列表表示）；
//  2. 否则只有单个第 0 集（不含多集合一、不是 S00E00）才在 TMDB 特别篇（第 0 季）里找唯一对应：
//     a. 文件名中的关键词（去掉片名、季集号与压制信息后）只命中一个特别篇名称；
//     b. 或该季第 1 集播出前 14 天内（不含首播当天）只播出过一个特别篇（第 0 集通常是先导片/面试篇）；
//     标了别的季（“第三季 先导片”“Season 2”）的特别篇不参与；
//  3. 都不唯一、或非 TMDB 数据源无法核验时保持待核对并写明原因，用户可在手动核对中直接保存集号 0 或指定特别篇。
const shareZeroEpisodePremiereWindow = 14 * 24 * time.Hour

// shareExplicitSeasonRE 文件名（不含目录）里明确写了季号：S03E00 / S03 / 第三季 / Season 3。
var shareExplicitSeasonRE = regexp.MustCompile(`(?i)(?:^|[^a-z])S[0-9]{1,3}(?:E[0-9]|[^0-9a-z]|$)|第[一二三四五六七八九十两0-9]+季|season[ ._-]*[0-9]`)

// shareZeroEpisodeSeason 第 0 集文件名没写季号（如“中餐厅 第0集”）时，按最近的季目录（Season 3 / S03 / 第3季）取季号。
func shareZeroEpisodeSeason(filename string, parsed *ParsedFilename) int {
	normalized := strings.ReplaceAll(filename, "\\", "/")
	base := path.Base(normalized)
	if shareExplicitSeasonRE.MatchString(strings.TrimSuffix(base, path.Ext(base))) {
		return parsed.Season
	}
	segments := strings.Split(path.Dir(normalized), "/")
	for i := len(segments) - 1; i >= 0 && i >= len(segments)-2; i-- {
		if season, ok := shareContextSeason(segments[i]); ok && season >= 1 {
			return season
		}
	}
	return parsed.Season
}

// shareSpecialSeasonLabelRE 特别篇名称里的季标记：第三季 / 第3季 / Season 3。
var shareSpecialSeasonLabelRE = regexp.MustCompile(`(?i)第\s*([一二三四五六七八九十两0-9]{1,3})\s*季|season\s*([0-9]{1,2})`)

// shareZeroKeywordRE 文件名关键词：至少 2 个汉字，或至少 4 个拉丁字母。
var shareZeroKeywordRE = regexp.MustCompile(`\p{Han}{2,}|[A-Za-z]{4,}`)

var shareZeroKeywordStop = map[string]bool{
	"repack": true, "proper": true, "bluray": true, "remux": true, "hevc": true, "flac": true, "webrip": true, "bdrip": true,
	"hdtv": true, "truehd": true, "atmos": true, "dovi": true, "complete": true, "season": true, "episode": true,
	"special": true, "specials": true, "mini": true, "uncut": true, "extended": true, "internal": true, "limited": true,
	"国语": true, "粤语": true, "中字": true, "字幕": true, "高清": true, "超清": true, "蓝光": true, "原盘": true, "特效": true,
	"双语": true, "中英": true, "简体": true, "繁体": true, "简繁": true, "内封": true, "内嵌": true, "外挂": true, "无水印": true,
	"正片": true, "特别篇": true, "特辑": true, "番外": true, "合集": true, "字幕组": true, "国英": true, "多音轨": true,
}

type shareSpecialEpisode struct {
	number int
	name   string
	air    time.Time
	label  int
}

// resolveShareZeroEpisode 作品已识别、文件含明确第 0 集时核验并对应：TMDB 该季有第 0 集则保留 SxxE00，
// 否则尝试对应到唯一特别篇；对应不上则标记待核对并写明原因。
func (s *TmdbService) resolveShareZeroEpisode(ctx context.Context, result *domain.TmdbIdentifyResult, filename string, parsed *ParsedFilename) error {
	pending := func(reason string) {
		markZeroEpisodePending(result, parsed, reason)
		logger.Debugf("[ShareIdentify] 第0集未对应 | file=%q | tmdb_id=%d | season=%d | reason=%s", filename, result.TmdbID, parsed.Season, reason)
	}
	zero := *parsed
	zero.Season = shareZeroEpisodeSeason(filename, parsed)
	parsed = &zero
	if result.MetadataProvider != "" || result.TmdbID <= 0 {
		pending("当前数据源无法核验第 0 集")
		return nil
	}
	if parsed.Season < 0 {
		pending("季号无效")
		return nil
	}
	seasonDetail, err := s.getTVSeasonDetailContext(ctx, result.TmdbID, parsed.Season)
	if errors.Is(err, errTVSeasonNotFound) {
		pending(fmt.Sprintf("TMDB 未收录第 %d 季", parsed.Season))
		return nil
	}
	if err != nil {
		return err
	}
	regular := shareSpecialEpisodes(seasonDetail)
	for _, ep := range regular {
		if ep.number == 0 {
			result.SeasonNumber, result.EpisodeNumber = parsed.Season, 0
			result.Message += fmt.Sprintf("；第0集与 TMDB 第 %d 季第 0 集「%s」对应", parsed.Season, ep.name)
			logger.Debugf("[ShareIdentify] 第0集对应本季第0集 | file=%q | tmdb_id=%d | season=%d", filename, result.TmdbID, parsed.Season)
			return nil
		}
	}
	if parsed.Season == 0 {
		pending("TMDB 特别篇（第 0 季）没有第 0 集")
		return nil
	}
	if len(parsed.Episodes) > 1 {
		pending(fmt.Sprintf("多集文件包含第 0 集，但 TMDB 第 %d 季没有第 0 集", parsed.Season))
		return nil
	}
	specialDetail, err := s.getTVSeasonDetailContext(ctx, result.TmdbID, 0)
	if errors.Is(err, errTVSeasonNotFound) {
		pending(fmt.Sprintf("TMDB 第 %d 季没有第 0 集，且没有特别篇（第 0 季）", parsed.Season))
		return nil
	}
	if err != nil {
		return err
	}
	var specials []shareSpecialEpisode
	for _, ep := range shareSpecialEpisodes(specialDetail) {
		if ep.number >= 1 && (ep.label == 0 || ep.label == parsed.Season) {
			specials = append(specials, ep)
		}
	}
	if len(specials) == 0 {
		pending(fmt.Sprintf("TMDB 第 %d 季没有第 0 集，特别篇中也没有属于该季的条目", parsed.Season))
		return nil
	}
	exclude := []string{result.Title, result.OriginalTitle}
	exclude = append(exclude, result.QueryAfterAI...)
	if aliases, aliasErr := s.shareAliases(ctx, "tv", result.TmdbID); aliasErr == nil {
		exclude = append(exclude, aliases...)
	}
	keywords := shareZeroEpisodeKeywords(filename, exclude)
	byKeyword := shareSpecialsByKeywords(specials, keywords)
	inWindow := shareSpecialsInPremiereWindow(specials, regular)
	var chosen *shareSpecialEpisode
	evidence := ""
	switch {
	case len(byKeyword) == 1:
		chosen, evidence = &byKeyword[0], "文件名关键词唯一命中特别篇名称"
	case len(byKeyword) > 1:
		narrowed := shareSpecialIntersect(byKeyword, inWindow)
		if len(narrowed) != 1 {
			pending(fmt.Sprintf("文件名关键词命中 %d 个特别篇，无法唯一对应", len(byKeyword)))
			return nil
		}
		chosen, evidence = &narrowed[0], "关键词与首播前播出日期共同唯一命中"
	case len(inWindow) == 1:
		chosen, evidence = &inWindow[0], fmt.Sprintf("第 %d 季首播前 14 天内唯一播出的特别篇", parsed.Season)
	default:
		if len(inWindow) == 0 {
			pending(fmt.Sprintf("TMDB 第 %d 季没有第 0 集，特别篇中没有第 1 集播出前 14 天内的条目", parsed.Season))
		} else {
			pending(fmt.Sprintf("TMDB 第 %d 季第 1 集播出前 14 天内有 %d 个特别篇，无法唯一对应", parsed.Season, len(inWindow)))
		}
		return nil
	}
	result.SeasonNumber, result.EpisodeNumber = 0, chosen.number
	result.Message += fmt.Sprintf("；第0集对应特别篇 S00E%02d「%s」（%s）", chosen.number, chosen.name, evidence)
	logger.Debugf("[ShareIdentify] 第0集对应特别篇 | file=%q | tmdb_id=%d | season=%d | special=%d | name=%q | evidence=%s", filename, result.TmdbID, parsed.Season, chosen.number, chosen.name, evidence)
	return nil
}

// markZeroEpisodePending 第 0 集无法核验或唯一对应时保留为待核对，原因写入提示。
func markZeroEpisodePending(result *domain.TmdbIdentifyResult, parsed *ParsedFilename, reason string) {
	message := fmt.Sprintf("第0集待核对：%s，请手动核对（可直接保存集号 0，或指定特别篇 S00Exx）", reason)
	result.Success = false
	result.SeasonNumber, result.EpisodeNumber = parsed.Season, parsed.Episode
	result.Message, result.FailureReason = message, message
}

func shareSpecialEpisodes(detail map[string]interface{}) []shareSpecialEpisode {
	raw, _ := detail["episodes"].([]interface{})
	out := make([]shareSpecialEpisode, 0, len(raw))
	for _, item := range raw {
		ep, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		number, ok := ep["episode_number"].(float64)
		if !ok {
			continue
		}
		name, _ := ep["name"].(string)
		value := shareSpecialEpisode{number: int(number), name: strings.TrimSpace(name), label: shareSpecialSeasonLabel(name)}
		if air, _ := ep["air_date"].(string); air != "" {
			value.air, _ = time.Parse("2006-01-02", air)
		}
		out = append(out, value)
	}
	return out
}

// shareSpecialSeasonLabel 读取特别篇名称里标注的季号，没有标注返回 0。
func shareSpecialSeasonLabel(name string) int {
	m := shareSpecialSeasonLabelRE.FindStringSubmatch(name)
	if m == nil {
		return 0
	}
	if m[2] != "" {
		n, _ := strconv.Atoi(m[2])
		return n
	}
	return chineseSeasonNumber(m[1])
}

// chineseSeasonNumber 解析 1–99 的阿拉伯或中文数字（三、十一、二十）。
func chineseSeasonNumber(text string) int {
	if n, err := strconv.Atoi(text); err == nil {
		return n
	}
	digits := map[rune]int{'一': 1, '二': 2, '两': 2, '三': 3, '四': 4, '五': 5, '六': 6, '七': 7, '八': 8, '九': 9}
	runes := []rune(text)
	switch {
	case len(runes) == 1 && runes[0] == '十':
		return 10
	case len(runes) == 1:
		return digits[runes[0]]
	case len(runes) == 2 && runes[0] == '十':
		return 10 + digits[runes[1]]
	case len(runes) == 2 && runes[1] == '十':
		return digits[runes[0]] * 10
	case len(runes) == 3 && runes[1] == '十':
		return digits[runes[0]]*10 + digits[runes[2]]
	}
	return 0
}

// shareZeroEpisodeKeywords 从文件名（不含目录）提取可用于匹配特别篇名称的关键词，去掉片名/别名与压制信息。
func shareZeroEpisodeKeywords(filename string, exclude []string) []string {
	base := path.Base(strings.ReplaceAll(filename, "\\", "/"))
	base = strings.TrimSuffix(base, path.Ext(base))
	excluded := make([]string, 0, len(exclude))
	for _, title := range exclude {
		if key := canonicalShareTitle(title); key != "" {
			excluded = append(excluded, key)
		}
	}
	seen := map[string]bool{}
	var out []string
	for _, token := range shareZeroKeywordRE.FindAllString(base, -1) {
		key := canonicalShareTitle(token)
		if key == "" || seen[key] || shareZeroKeywordStop[key] {
			continue
		}
		skip := false
		for _, title := range excluded {
			if strings.Contains(title, key) {
				skip = true
				break
			}
		}
		if !skip {
			seen[key] = true
			out = append(out, key)
		}
	}
	return out
}

func shareSpecialsByKeywords(specials []shareSpecialEpisode, keywords []string) []shareSpecialEpisode {
	if len(keywords) == 0 {
		return nil
	}
	var out []shareSpecialEpisode
	for _, ep := range specials {
		name := canonicalShareTitle(ep.name)
		for _, key := range keywords {
			if name != "" && strings.Contains(name, key) {
				out = append(out, ep)
				break
			}
		}
	}
	return out
}

// shareSpecialsInPremiereWindow 该季第 1 集播出前 14 天内（不含首播当天）播出的特别篇：第 0 集应早于第 1 集。
func shareSpecialsInPremiereWindow(specials, regular []shareSpecialEpisode) []shareSpecialEpisode {
	var premiere time.Time
	for _, ep := range regular {
		if ep.number == 1 && !ep.air.IsZero() {
			premiere = ep.air
		}
	}
	if premiere.IsZero() {
		return nil
	}
	var out []shareSpecialEpisode
	for _, ep := range specials {
		if !ep.air.IsZero() && ep.air.Before(premiere) && !ep.air.Before(premiere.Add(-shareZeroEpisodePremiereWindow)) {
			out = append(out, ep)
		}
	}
	return out
}

func shareSpecialIntersect(a, b []shareSpecialEpisode) []shareSpecialEpisode {
	var out []shareSpecialEpisode
	for _, x := range a {
		for _, y := range b {
			if x.number == y.number {
				out = append(out, x)
				break
			}
		}
	}
	return out
}

// shareSpecialKeywordMatch S00Exx 文件：文件名关键词在第 0 季中只命中一个特别篇，且编号与文件一致时才算唯一匹配。
func (s *TmdbService) shareSpecialKeywordMatch(ctx context.Context, tmdbID int, filename string, episode int, exclude []string) (bool, error) {
	detail, err := s.getTVSeasonDetailContext(ctx, tmdbID, 0)
	if errors.Is(err, errTVSeasonNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	matched := shareSpecialsByKeywords(shareSpecialEpisodes(detail), shareZeroEpisodeKeywords(filename, exclude))
	return len(matched) == 1 && matched[0].number == episode, nil
}
