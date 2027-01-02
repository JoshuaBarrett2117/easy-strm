package service

import (
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// 字幕伴生文件：匹配与命名（纯函数，不做 IO）。
//
// 归属规则：
//   - 字幕文件名（去扩展名）等于视频名（去扩展名），或以「视频名.」开头（Movie.chs.srt、Movie.zh-CN.ass）；
//     同目录有多个视频互为前缀时（Movie / Movie.Part2），字幕归属最长匹配的视频；
//   - 目录里只有一个视频时，目录内全部字幕都归属它（字幕常被命名为 chs.srt、简体.ass 等）。
//
// 命名规则：落盘名 = STRM 文件名（去 .strm）+ 保留的后缀。前缀匹配时后缀为字幕名去掉视频名的部分
// （语言/标记 + 扩展名原样保留）；单视频目录里名字对不上的字幕，只保留末尾可识别的语言/标记段。

// DefaultSubtitleExtensions 默认同步的字幕扩展名。
var DefaultSubtitleExtensions = []string{".srt", ".ass", ".ssa", ".vtt", ".sub", ".idx", ".sup"}

// ParseSubtitleExtensions 解析逗号/空白分隔的扩展名列表（大小写、前导点随意），为空时返回默认列表。
func ParseSubtitleExtensions(raw string) map[string]bool {
	set := map[string]bool{}
	for _, item := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' }) {
		item = strings.ToLower(strings.TrimSpace(item))
		item = "." + strings.TrimLeft(item, ".")
		if len(item) < 2 || len(item) > 10 || strings.ContainsAny(item, "/\\") {
			continue
		}
		set[item] = true
	}
	if len(set) == 0 {
		for _, ext := range DefaultSubtitleExtensions {
			set[ext] = true
		}
	}
	return set
}

// IsSubtitleName 判断文件名是否为字幕扩展名。
func IsSubtitleName(name string, exts map[string]bool) bool {
	ext := strings.ToLower(path.Ext(name))
	return ext != "" && exts[ext]
}

func subtitleStem(name string) string { return strings.TrimSuffix(name, path.Ext(name)) }

// subtitleOwner 返回字幕归属的视频名（videos 为同目录视频文件名），没有归属返回空串。
func subtitleOwner(subtitle string, videos []string) string {
	if len(videos) == 1 {
		return videos[0]
	}
	stem := strings.ToLower(subtitleStem(subtitle))
	best, bestLen := "", -1
	for _, video := range videos {
		v := strings.ToLower(subtitleStem(video))
		if v == "" {
			continue
		}
		if (stem == v || strings.HasPrefix(stem, v+".")) && len(v) > bestLen {
			best, bestLen = video, len(v)
		}
	}
	return best
}

// MatchVideoSubtitles 从同目录文件名中选出属于 video 的字幕（按名称排序）。
// names 为目录内全部文件名；视频由 isVideo 判定，字幕由 exts 判定。
func MatchVideoSubtitles(video string, names []string, exts map[string]bool, isVideo func(string) bool) []string {
	videos := []string{}
	subs := []string{}
	for _, name := range names {
		switch {
		case isVideo(name):
			videos = append(videos, name)
		case IsSubtitleName(name, exts):
			subs = append(subs, name)
		}
	}
	found := false
	for _, v := range videos {
		if v == video {
			found = true
			break
		}
	}
	if !found {
		videos = append(videos, video)
	}
	out := []string{}
	for _, sub := range subs {
		if subtitleOwner(sub, videos) == video {
			out = append(out, sub)
		}
	}
	sort.Strings(out)
	return out
}

var subtitleTagPattern = regexp.MustCompile(`^(?i:[a-z]{2,3}([-_][a-z0-9]{2,4})?|forced|default|sdh|cc|hi|chs&eng|cht&eng|chs_eng|cht_eng|简体|繁体|简中|繁中|中文|双语|简英|繁英|中英|简日|繁日|中日)$`)

// subtitleTags 取字幕名末尾可识别的语言/标记段（最多 3 段），如 "Some.Release.zh-CN.forced" → ".zh-CN.forced"。
func subtitleTags(stem string) string {
	parts := strings.Split(stem, ".")
	tags := []string{}
	for i := len(parts) - 1; i >= 1 && len(tags) < 3; i-- {
		if !subtitleTagPattern.MatchString(parts[i]) {
			break
		}
		tags = append([]string{parts[i]}, tags...)
	}
	if len(tags) == 0 {
		// 单段名字本身就是语言（chs.srt、简体.ass）。
		if len(parts) == 1 && subtitleTagPattern.MatchString(parts[0]) {
			return "." + parts[0]
		}
		return ""
	}
	return "." + strings.Join(tags, ".")
}

// SubtitleTargetName 计算字幕落盘名：strmBase 为 STRM 文件名去掉扩展名。
func SubtitleTargetName(video, strmBase, subtitle string) string {
	ext := path.Ext(subtitle)
	stem := subtitleStem(subtitle)
	v := subtitleStem(video)
	if len(stem) >= len(v) && strings.EqualFold(stem[:len(v)], v) && (len(stem) == len(v) || stem[len(v)] == '.') {
		return strmBase + stem[len(v):] + ext
	}
	return strmBase + subtitleTags(stem) + ext
}

// PlanVideoSubtitles 返回 字幕原名 → 落盘名；落盘名冲突时追加 .2、.3（同一原始主干如 .idx/.sub 共用同一后缀）。
func PlanVideoSubtitles(video, strmBase string, names []string, exts map[string]bool, isVideo func(string) bool) map[string]string {
	plan := map[string]string{}
	used := map[string]bool{}
	stemSuffix := map[string]string{}
	for _, sub := range MatchVideoSubtitles(video, names, exts, isVideo) {
		base := SubtitleTargetName(video, strmBase, sub)
		with := func(suffix string) string { return subtitleStem(base) + suffix + path.Ext(base) }
		key := strings.ToLower(subtitleStem(sub))
		suffix, known := stemSuffix[key]
		if !known {
			for n := 2; used[strings.ToLower(with(suffix))]; n++ {
				suffix = "." + strconv.Itoa(n)
			}
			stemSuffix[key] = suffix
		}
		target := with(suffix)
		if used[strings.ToLower(target)] {
			continue
		}
		used[strings.ToLower(target)] = true
		plan[sub] = target
	}
	return plan
}

// StrmSidecarSubtitles 返回 strmPath 同目录中属于该 STRM 的字幕文件名（names 为目录内文件名）。
// 归属按最长 STRM 名前缀判定，避免删除 Movie.strm 时误删 Movie.Part2.chs.srt。
func StrmSidecarSubtitles(strmPath string, names []string, exts map[string]bool) []string {
	base := strings.TrimSuffix(path.Base(strmSlash(strmPath)), path.Ext(strmPath))
	strms := []string{base + ".strm"}
	for _, name := range names {
		if strings.EqualFold(path.Ext(name), ".strm") && !strings.EqualFold(name, base+".strm") {
			strms = append(strms, name)
		}
	}
	out := []string{}
	for _, name := range names {
		if !IsSubtitleName(name, exts) {
			continue
		}
		stem := strings.ToLower(subtitleStem(name))
		best, bestLen := "", -1
		for _, s := range strms {
			v := strings.ToLower(subtitleStem(s))
			if (stem == v || strings.HasPrefix(stem, v+".")) && len(v) > bestLen {
				best, bestLen = s, len(v)
			}
		}
		if strings.EqualFold(best, base+".strm") {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func strmSlash(p string) string { return strings.ReplaceAll(p, "\\", "/") }
