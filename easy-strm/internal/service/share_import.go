package service

import (
	"easy-strm/internal/domain"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

var (
	importLinkRE       = regexp.MustCompile(`(?i)(?:https?://|/)?(?:(?:www\.)?(?:115cdn\.com|115\.com)/s/|share\.115\.com/)([a-z0-9_]+)(?:\?[^\s\[\]()<>#]*)?(?:#[^\s\[\]()<>]*)?`)
	importMarkdownRE   = regexp.MustCompile(`\[([^\]\n]*)\]\((https?://[^\s)]+)\)`)
	importBareCodeRE   = regexp.MustCompile(`^\s*([A-Za-z0-9]{4})(?:\s+|$)`)
	importDecorationRE = regexp.MustCompile(`^(?:🔗\s*)?(?:【115】|\[115\])?\s*(?:大包[：:]\s*)?`)
	importHTTPRE       = regexp.MustCompile(`https?://\S+`)
)

// importOccurrence 是文案中出现的一次分享链接及其同行前后文。
type importOccurrence struct {
	entry  domain.ShareImportEntry
	line   int
	before string
	after  string
}

const (
	copyHintMarker            = "复制这段"
	importIndependentPrefixes = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789./_-"

	warnNamesAroundLink   = "链接前后均有名称，请核对原文"
	warnAmbiguousTitle    = "相邻标题归属不明确，请核对原文"
	warnMissingName       = "未确定名称，请补充"
	warnMultipleNames     = "同一分享有多个名称，请选择或修改"
	warnConflictPasswords = "访问码冲突，请核对"
)

// ParseImport 解析混合分享文案；不调用网盘、不写库，歧义及冲突交给预览确认。
// 解析分为五步：规范化文本 → 扫描链接 → 认领同行/后置分享块的名称与访问码
// → 认领相邻标题 → 按分享码合并并生成告警。
func (s *ShareRecordService) ParseImport(text string) (domain.ShareImportPreview, error) {
	out := domain.ShareImportPreview{Records: []domain.ShareImportEntry{}, Ignored: []string{}}
	if strings.TrimSpace(text) == "" {
		return out, fmt.Errorf("请输入分享内容")
	}
	parser := newShareImportParser(normalizeImportText(text))
	parser.scanLinks()
	parser.claimInlineBlocks()
	parser.claimNeighborTitles()
	out.Records, out.Duplicates = mergeImportOccurrences(parser.occurrences)
	finalizeImportRecords(out.Records)
	out.Ignored = parser.ignoredLines()
	if len(out.Records) == 0 {
		return out, fmt.Errorf("未识别到115分享链接")
	}
	return out, nil
}

// normalizeImportText 统一换行、去掉 Markdown 转义，并把 Markdown 链接展开为“标题 链接”。
func normalizeImportText(text string) string {
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\\&", "&", "\\_", "_", "\\(", "(", "\\)", ")").Replace(text)
	return importMarkdownRE.ReplaceAllStringFunc(text, func(v string) string {
		m := importMarkdownRE.FindStringSubmatch(v)
		label, link := m[1], m[2]
		if importLinkRE.MatchString(label) || strings.HasPrefix(label, "http") {
			return link
		}
		return label + " " + link
	})
}

// shareImportParser 持有逐行解析状态：哪些行已被某条分享认领、哪些行含链接。
type shareImportParser struct {
	lines       []string
	used        []bool
	hasLink     []bool
	occurrences []importOccurrence
}

func newShareImportParser(text string) *shareImportParser {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimSpace(strings.TrimRight(line, "\\"))
	}
	return &shareImportParser{lines: lines, used: make([]bool, len(lines)), hasLink: make([]bool, len(lines))}
}

// isFree 表示该行既未被认领也不含链接，可以作为标题候选。
func (p *shareImportParser) isFree(index int) bool {
	return index >= 0 && index < len(p.lines) && !p.used[index] && !p.hasLink[index]
}

func (p *shareImportParser) scanLinks() {
	for i, line := range p.lines {
		matches := importLinkRE.FindAllStringSubmatchIndex(line, -1)
		for n, m := range matches {
			// 域名必须独立，避免把其他网址路径或域名后缀误判为分享。
			if m[0] > 0 && strings.ContainsAny(line[m[0]-1:m[0]], importIndependentPrefixes) {
				continue
			}
			entry, ok := newImportEntry(line[m[0]:m[1]], line[m[2]:m[3]], i)
			if !ok {
				continue
			}
			before := ""
			if n == 0 {
				before = line[:m[0]]
			}
			end := len(line)
			if n+1 < len(matches) {
				end = matches[n+1][0]
			}
			p.occurrences = append(p.occurrences, importOccurrence{entry: entry, line: i, before: before, after: line[m[1]:end]})
			p.hasLink[i], p.used[i] = true, true
		}
	}
}

// newImportEntry 规范化链接并读取其中的 password 参数；链接无法解析时返回 false。
func newImportEntry(raw, code string, lineIndex int) (domain.ShareImportEntry, bool) {
	raw = strings.TrimRight(raw, "，。；")
	if !strings.HasPrefix(strings.ToLower(raw), "http") {
		raw = "https://" + strings.TrimLeft(raw, "/")
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return domain.ShareImportEntry{}, false
	}
	entry := domain.ShareImportEntry{ShareCode: code, URL: "https://115.com/s/" + code, Lines: []int{lineIndex + 1}, Names: []string{}, Passwords: []string{}, Warnings: []string{}}
	entry.Passwords = appendImportCandidate(entry.Passwords, parsed.Query().Get("password"))
	return entry, true
}

// claimInlineBlocks 先处理明确的同行名称和带访问码/复制提示的后置分享块，防止下一条抢走前一条名称。
func (p *shareImportParser) claimInlineBlocks() {
	for k := range p.occurrences {
		o := &p.occurrences[k]
		body, last := p.trailingBlock(k)
		for _, m := range shareAccessCodePattern.FindAllStringSubmatch(body, -1) {
			o.entry.Passwords = appendImportCandidate(o.entry.Passwords, m[1])
		}
		after := o.after
		if m := importBareCodeRE.FindStringSubmatch(after); m != nil {
			o.entry.Passwords = appendImportCandidate(o.entry.Passwords, m[1])
			after = ""
		}
		o.entry.Name = firstNonEmpty(cleanImportName(o.before), cleanImportName(after))
		if isExplicitShareBlock(body) && last > o.line {
			p.claimBlockLines(o, last)
		}
	}
}

// trailingBlock 返回链接之后、到空行或下一条链接为止的文本，以及其中最后一个访问码/复制提示行。
func (p *shareImportParser) trailingBlock(k int) (string, int) {
	o := p.occurrences[k]
	end := len(p.lines)
	if k+1 < len(p.occurrences) {
		end = p.occurrences[k+1].line
	}
	body, last := o.after, o.line
	for j := o.line + 1; j < end && p.lines[j] != ""; j++ {
		body += "\n" + p.lines[j]
		if shareAccessCodePattern.MatchString(p.lines[j]) || strings.Contains(p.lines[j], copyHintMarker) {
			last = j
		}
		if strings.Contains(p.lines[j], copyHintMarker) {
			break
		}
	}
	return body, last
}

func isExplicitShareBlock(body string) bool {
	return shareAccessCodePattern.MatchString(body) || strings.Contains(body, copyHintMarker)
}

// claimBlockLines 认领后置分享块的各行，尚无名称时取其中第一个有效名称。
func (p *shareImportParser) claimBlockLines(o *importOccurrence, last int) {
	for j := o.line + 1; j <= last; j++ {
		if o.entry.Name == "" {
			o.entry.Name = cleanImportName(p.lines[j])
		}
		p.used[j] = true
	}
}

// claimNeighborTitles 其次取未被消费的前置标题；没有前置标题时才尝试后置标题。
func (p *shareImportParser) claimNeighborTitles() {
	ambiguousTitles := map[int]bool{}
	for k := range p.occurrences {
		o := &p.occurrences[k]
		if o.entry.Name != "" {
			p.noteConflictingPrecedingTitle(o)
			continue
		}
		if p.claimPrecedingTitle(o, ambiguousTitles) {
			continue
		}
		p.claimFollowingTitle(o, ambiguousTitles)
	}
}

// noteConflictingPrecedingTitle 链接已有同行名称、前一行又是不同标题时，保留两者并告警。
func (p *shareImportParser) noteConflictingPrecedingTitle(o *importOccurrence) {
	prev := o.line - 1
	if !p.isFree(prev) {
		return
	}
	if name := cleanImportName(p.lines[prev]); name != "" && name != o.entry.Name {
		o.entry.Names = appendImportCandidate(o.entry.Names, o.entry.Name)
		o.entry.Names = appendImportCandidate(o.entry.Names, name)
		o.entry.Warnings = append(o.entry.Warnings, warnNamesAroundLink)
		p.used[prev] = true
	}
}

func (p *shareImportParser) claimPrecedingTitle(o *importOccurrence, ambiguousTitles map[int]bool) bool {
	prev := o.line - 1
	if !p.isFree(prev) {
		return false
	}
	name := cleanImportName(p.lines[prev])
	if name == "" {
		return false
	}
	o.entry.Name = name
	if ambiguousTitles[prev] {
		o.entry.Warnings = append(o.entry.Warnings, warnAmbiguousTitle)
	}
	p.used[prev] = true
	return true
}

func (p *shareImportParser) claimFollowingTitle(o *importOccurrence, ambiguousTitles map[int]bool) {
	next := o.line + 1
	if !p.isFree(next) {
		return
	}
	name := cleanImportName(p.lines[next])
	if name == "" {
		return
	}
	// 紧贴下一条链接时可能是下一条的前置标题，保留歧义而不擅自挪用。
	if next+1 < len(p.lines) && p.hasLink[next+1] {
		ambiguousTitles[next] = true
		o.entry.Warnings = append(o.entry.Warnings, warnAmbiguousTitle)
		return
	}
	o.entry.Name = name
	p.used[next] = true
}

func (p *shareImportParser) ignoredLines() []string {
	ignored := []string{}
	for i, line := range p.lines {
		if !p.used[i] && line != "" {
			ignored = append(ignored, fmt.Sprintf("第%d行：%s", i+1, line))
		}
	}
	return ignored
}

// mergeImportOccurrences 按分享码合并重复出现的链接，返回合并后的记录与重复次数。
func mergeImportOccurrences(occurrences []importOccurrence) ([]domain.ShareImportEntry, int) {
	records := []domain.ShareImportEntry{}
	duplicates := 0
	byCode := map[string]int{}
	for _, o := range occurrences {
		entry := o.entry
		entry.Names = appendImportCandidate(entry.Names, entry.Name)
		index, exists := byCode[entry.ShareCode]
		if !exists {
			byCode[entry.ShareCode] = len(records)
			records = append(records, entry)
			continue
		}
		mergeImportEntry(&records[index], entry)
		duplicates++
	}
	return records, duplicates
}

func mergeImportEntry(target *domain.ShareImportEntry, source domain.ShareImportEntry) {
	target.Lines = append(target.Lines, source.Lines...)
	target.Names = appendImportCandidates(target.Names, source.Names)
	target.Passwords = appendImportCandidates(target.Passwords, source.Passwords)
	target.Warnings = appendImportCandidates(target.Warnings, source.Warnings)
}

// finalizeImportRecords 选定首个名称与访问码，并对缺失或冲突给出告警。
func finalizeImportRecords(records []domain.ShareImportEntry) {
	for i := range records {
		e := &records[i]
		if len(e.Names) > 0 {
			e.Name = e.Names[0]
		} else {
			e.Warnings = append(e.Warnings, warnMissingName)
		}
		if len(e.Passwords) > 0 {
			e.Password = e.Passwords[0]
		}
		if len(e.Names) > 1 {
			e.Warnings = append(e.Warnings, warnMultipleNames)
		}
		if len(e.Passwords) > 1 {
			e.Warnings = append(e.Warnings, warnConflictPasswords)
		}
	}
}

func appendImportCandidates(values, candidates []string) []string {
	for _, candidate := range candidates {
		values = appendImportCandidate(values, candidate)
	}
	return values
}

func appendImportCandidate(values []string, value string) []string {
	value = strings.TrimSpace(value)
	if value == "" {
		return values
	}
	for _, v := range values {
		if v == value {
			return values
		}
	}
	return append(values, value)
}

func cleanImportName(value string) string {
	value = strings.TrimSpace(value)
	if strings.Contains(value, copyHintMarker) || strings.Contains(value, "随手转发") || strings.Contains(value, "全球顶级封装") || strings.Contains(value, "官方VIP") {
		return ""
	}
	value = importHTTPRE.ReplaceAllString(value, "")
	if m := shareAccessCodePattern.FindStringIndex(value); m != nil {
		value = value[:m[0]]
	}
	value = importDecorationRE.ReplaceAllString(value, "")
	value = strings.Trim(value, " \t：:")
	if value == "列表" || value == "有效" || value == "永久有效" {
		return ""
	}
	return value
}
