package service

import (
	"regexp"
	"strings"
)

var (
	// 文件名以季集号开头、前面没有片名：S01E01.480p.国语.mp4、S00E07 [DBD-Raws].mkv。
	bareLeadingSxeRE = regexp.MustCompile(`(?i)^\[?\s*S\d{1,3}E\d{1,4}`)
	// 季目录、特别篇目录、画质目录等不含片名的父目录，回退片名时跳过。
	seasonLikeDirRE   = regexp.MustCompile(`(?i)^(?:S\d{1,3}|Season\s*\d{1,3}|第\s*\d{1,3}\s*季|Specials?|SPs?|Extras?|特别篇|特典|OVA|OAD|Movies?|剧场版)(?:\s|$)`)
	parentYearRE      = regexp.MustCompile(`[(（\[【]\s*(?:19|20)\d{2}\s*[)）\]】]|\b(?:19|20)\d{2}\b`)
	emptyBracketRE    = regexp.MustCompile(`[(（\[【]\s*[)）\]】]`)
	parentTitleTailRE = regexp.MustCompile(`(?i)\s+(?:\d{3,4}p|4K|全\d+集|完结|国语|中字)\b.*$`)
)

// withParentTitleForBareSxe 文件名只有季集号时，用最近一个含片名的父目录补上片名，
// 让“片名 + SxxExx”规则能解析出季集。文件名里已有片名时原样返回，父目录不会覆盖文件名信息。
func withParentTitleForBareSxe(leaf string, segments []string) string {
	normalized := normalizeFilenameRecognitionInput(leaf, true)
	if !bareLeadingSxeRE.MatchString(normalized) {
		return leaf
	}
	for i := len(segments) - 2; i >= 0 && len(segments)-i <= 4; i-- {
		title := parentTitleFromSegment(segments[i])
		if title == "" {
			continue
		}
		return title + " " + leaf
	}
	return leaf
}

// parentTitleFromSegment 从父目录名取片名；季目录、特别篇目录或取不到片名时返回空。
func parentTitleFromSegment(segment string) string {
	name := normalizeFilenameRecognitionInput(segment, false)
	if name == "" || seasonLikeDirRE.MatchString(name) {
		return ""
	}
	name = parentYearRE.ReplaceAllString(name, " ")
	name = emptyBracketRE.ReplaceAllString(name, " ")
	name = parentTitleTailRE.ReplaceAllString(name, "")
	name = strings.TrimSpace(regexp.MustCompile(`\s+`).ReplaceAllString(name, " "))
	if name == "" || seasonLikeDirRE.MatchString(name) || bareLeadingSxeRE.MatchString(name) {
		return ""
	}
	return name
}

var shareSpecialDirRE = regexp.MustCompile(`(?i)(?:^|/)(?:Specials?|SPs?|特别篇|特典|OVA|OAD|Movies?|剧场版|电影版)(?:/|$)`)
var shareSpecialNameRE = regexp.MustCompile(`(?i)剧场版|劇場版|电影版|\bMovie\b|\bThe Movie\b`)

// shareSpecialRouteReason 剧集分享里的剧场版或 Specials 文件没有季集号时，给出需要人工确认的原因；
// 不是这类文件时返回空，调用方沿用原失败原因。
func shareSpecialRouteReason(fileName string) string {
	p := strings.ReplaceAll(fileName, "\\", "/")
	dir := p
	if i := strings.LastIndex(p, "/"); i >= 0 {
		dir = p[:i]
	} else {
		dir = ""
	}
	base := p[strings.LastIndex(p, "/")+1:]
	switch {
	case shareSpecialNameRE.MatchString(base) || shareSpecialDirRE.MatchString(dir) && regexp.MustCompile(`(?i)(?:^|/)(?:Movies?|剧场版|电影版)(?:/|$)`).MatchString(dir):
		return "缺少季集信息：剧场版文件，请人工确认为电影或特别篇（S00）"
	case shareSpecialDirRE.MatchString(dir):
		return "缺少季集信息：特别篇目录下无季集号，请人工确认对应的特别篇（S00）集号"
	}
	return ""
}
