package service

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// 拉丁文（英文/罗马音）片名末尾的季标记。字幕组常把季名写进片名（Yuru Yuri San Hai!、
// Yuruyuri2、RWBY Volume 7、Ajin 2nd Season），而 TMDB 只收录剧名，季在剧集详情里。
// 去掉季标记后的片名只作为额外查询/核验标题，仍需年份、季号核验通过。
var (
	shareLatinSeasonNumbered = regexp.MustCompile(`(?i)[ ._-]+(?:(\d{1,2})(?:st|nd|rd|th)[ ._-]*season|season[ ._-]*(\d{1,2})|s(\d{1,2})|vol(?:ume)?[ ._-]*(\d{1,2}))$`)
	shareLatinSeasonPart     = regexp.MustCompile(`(?i)[ ._-]+(?:(?:the[ ._-]+)?final[ ._-]+season(?:[ ._-]+part[ ._-]*\d{1,2})?|part[ ._-]*\d{1,2}|cour[ ._-]*\d{1,2})$`)
	shareLatinSeasonRoman    = regexp.MustCompile(`[ ._-]+(II|III|IV|V|VI|VII|VIII|IX|X)$`)
	shareLatinSeasonGlued    = regexp.MustCompile(`^(.*[A-Za-z]{3,})([2-9])$`)
	shareLatinSeasonRomaji   = regexp.MustCompile(`(?i)[ ._-]+(ni|san|yon|roku|nana|hachi|kyuu|juu)(?:[ ._-]*(?:ki|hai|high|期))?$`)
)

var shareRomanNumbers = map[string]int{"II": 2, "III": 3, "IV": 4, "V": 5, "VI": 6, "VII": 7, "VIII": 8, "IX": 9, "X": 10}
var shareRomajiNumbers = map[string]int{"ni": 2, "san": 3, "yon": 4, "roku": 6, "nana": 7, "hachi": 8, "kyuu": 9, "juu": 10}

// shareSeasonlessTitle 去掉拉丁文片名末尾与文件季号一致的季标记；无法确认是季标记时返回空串。
// “Final Season / Part N / Cour N” 不带可比较的季号，只在季号大于 1 时去掉。
func shareSeasonlessTitle(title string, season int) string {
	if season < 1 || !shareLatinOnly(title) {
		return ""
	}
	// 末尾的 ! ? ☆ 等符号不影响季标记判断（San Hai!）。
	trimmed := strings.TrimRightFunc(strings.TrimSpace(title), func(r rune) bool {
		return unicode.IsPunct(r) || unicode.IsSymbol(r)
	})
	result := ""
	if m := shareLatinSeasonNumbered.FindStringSubmatchIndex(trimmed); m != nil {
		number := 0
		for group := 1; group <= 4; group++ {
			if m[2*group] >= 0 {
				number, _ = strconv.Atoi(trimmed[m[2*group]:m[2*group+1]])
			}
		}
		if number == season {
			result = trimmed[:m[0]]
		}
	} else if m := shareLatinSeasonPart.FindStringIndex(trimmed); m != nil && season > 1 {
		result = trimmed[:m[0]]
	} else if m := shareLatinSeasonRoman.FindStringSubmatchIndex(trimmed); m != nil {
		if shareRomanNumbers[trimmed[m[2]:m[3]]] == season {
			result = trimmed[:m[0]]
		}
	} else if m := shareLatinSeasonRomaji.FindStringSubmatchIndex(trimmed); m != nil && season > 1 {
		if shareRomajiNumbers[strings.ToLower(trimmed[m[2]:m[3]])] == season {
			result = trimmed[:m[0]]
		}
	} else if m := shareLatinSeasonGlued.FindStringSubmatch(trimmed); m != nil && season > 1 {
		if n, _ := strconv.Atoi(m[2]); n == season {
			result = m[1]
		}
	}
	result = strings.TrimSpace(strings.Trim(result, " ._-"))
	letters := 0
	for _, r := range result {
		if unicode.IsLetter(r) {
			letters++
		}
	}
	if letters < 3 {
		return ""
	}
	return result
}

// shareLatinOnly 片名只含拉丁字母、数字、空白和符号（不含汉字/假名）且至少有一个字母。
func shareLatinOnly(title string) bool {
	hasLetter := false
	for _, r := range title {
		if unicode.IsLetter(r) {
			if r > unicode.MaxLatin1 && !unicode.In(r, unicode.Latin) {
				return false
			}
			hasLetter = true
		}
	}
	return hasLetter
}

// appendSeasonlessTitles 为剧集查询补充去掉季标记的拉丁文片名。
func appendSeasonlessTitles(q *ShareMediaQuery) {
	if q.MediaType != "tv" || q.Season < 1 {
		return
	}
	for _, title := range append([]string(nil), q.Titles...) {
		if stripped := shareSeasonlessTitle(title, q.Season); stripped != "" {
			q.Titles = appendImportCandidate(q.Titles, stripped)
		}
	}
}
