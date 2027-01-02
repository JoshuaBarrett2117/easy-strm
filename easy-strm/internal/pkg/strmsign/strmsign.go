// Package strmsign 为 STRM 播放入口（/direct-link、/share-strm/:id）生成并校验 HMAC 签名。
//
// 签名只依赖进程内存里的密钥：生成与校验都是纯本地计算（一次 HMAC-SHA256，微秒级），
// 不查数据库、不查 Redis、不走网络，不拖慢起播。密钥在启动时从 t_system_config 载入一次。
package strmsign

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

// Param 是签名在 STRM 地址里的查询参数名。
const Param = "sig"

// sigLen 截断后的签名长度（base64url 字符，22 个约 128 位）。
const sigLen = 22

// Result 是一次校验的结论。
type Result int

const (
	// Valid 签名正确（或未配置密钥，签名功能未启用）。
	Valid Result = iota
	// Unsigned 请求没有签名，但尚未强制签名，放行。
	Unsigned
	// Rejected 签名错误，或强制签名时缺少签名，应拒绝。
	Rejected
)

type state struct {
	keys    [][]byte // keys[0] 为当前密钥，其后为仍接受的旧密钥（轮换过渡）
	enforce bool
}

var current atomic.Pointer[state]

var (
	unsignedCount atomic.Int64
	rejectedCount atomic.Int64
	lastUnsigned  atomic.Int64
)

// Configure 设置当前密钥、仍接受的旧密钥以及是否强制签名；current 为空表示关闭签名。
func Configure(currentKey, previousKey []byte, enforce bool) {
	if len(currentKey) == 0 {
		current.Store(nil)
		return
	}
	keys := [][]byte{append([]byte(nil), currentKey...)}
	if len(previousKey) > 0 {
		keys = append(keys, append([]byte(nil), previousKey...))
	}
	current.Store(&state{keys: keys, enforce: enforce})
}

// SetEnforce 切换是否拒绝无签名请求；未配置密钥时无效果。
func SetEnforce(enforce bool) {
	old := current.Load()
	if old == nil {
		return
	}
	current.Store(&state{keys: old.keys, enforce: enforce})
}

// Enabled 表示已配置密钥，生成的 STRM 会带签名。
func Enabled() bool { return current.Load() != nil }

// Enforced 表示无签名请求会被拒绝。
func Enforced() bool {
	s := current.Load()
	return s != nil && s.enforce
}

// Stats 返回进程启动以来放行的无签名请求数、拒绝数与最近一次无签名请求的 Unix 秒。
func Stats() (unsigned, rejected, lastUnsignedUnix int64) {
	return unsignedCount.Load(), rejectedCount.Load(), lastUnsigned.Load()
}

func mac(key []byte, canonical string) string {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(canonical))
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil))[:sigLen]
}

func directCanonical(pickcode, path, cloud115ID string) string {
	return "direct-link\x00" + pickcode + "\x00" + path + "\x00" + cloud115ID
}

func shareCanonical(id string) string { return "share-strm\x00" + strings.ToLower(id) }

func sign(canonical string) string {
	s := current.Load()
	if s == nil {
		return ""
	}
	return mac(s.keys[0], canonical)
}

// DirectLinkSig 计算 /direct-link 的签名；参数取查询串解码后的原值，cloud115ID 缺省时传空串。未启用时返回空串。
func DirectLinkSig(pickcode, path, cloud115ID string) string {
	return sign(directCanonical(pickcode, path, cloud115ID))
}

// ShareSig 计算 /share-strm/:id 的签名；未启用时返回空串。
func ShareSig(id string) string { return sign(shareCanonical(id)) }

func verify(canonical, sig string, now func() int64) Result {
	s := current.Load()
	if s == nil {
		return Valid
	}
	if sig == "" {
		if s.enforce {
			rejectedCount.Add(1)
			return Rejected
		}
		unsignedCount.Add(1)
		lastUnsigned.Store(now())
		return Unsigned
	}
	if len(sig) == sigLen {
		for _, key := range s.keys {
			if hmac.Equal([]byte(mac(key, canonical)), []byte(sig)) {
				return Valid
			}
		}
	}
	rejectedCount.Add(1)
	return Rejected
}

// VerifyDirectLink 校验 /direct-link 请求的签名。
func VerifyDirectLink(pickcode, path, cloud115ID, sig string) Result {
	return verify(directCanonical(pickcode, path, cloud115ID), sig, nowUnix)
}

// VerifyShare 校验 /share-strm/:id 请求的签名。
func VerifyShare(id, sig string) Result {
	return verify(shareCanonical(id), sig, nowUnix)
}

// AppendDirectLinkSig 在已拼好的 /direct-link 地址（不含换行）末尾追加签名参数；未启用时原样返回。
func AppendDirectLinkSig(link, pickcode, path, cloud115ID string) string {
	sig := DirectLinkSig(pickcode, path, cloud115ID)
	if sig == "" {
		return link
	}
	return link + "&" + Param + "=" + sig
}

// AppendShareSig 在 /share-strm/:id 地址末尾追加签名参数；未启用时原样返回。
func AppendShareSig(link, id string) string {
	sig := ShareSig(id)
	if sig == "" {
		return link
	}
	return link + "?" + Param + "=" + sig
}

// kind 识别播放入口类型：返回 "direct"、"share"（附播放 ID）或空串。
func kind(parsed *url.URL) (string, string) {
	p := parsed.Path
	if strings.HasSuffix(p, "/direct-link") {
		return "direct", ""
	}
	if i := strings.LastIndex(p, "/share-strm/"); i >= 0 {
		id := p[i+len("/share-strm/"):]
		if id != "" && !strings.Contains(id, "/") {
			return "share", id
		}
	}
	return "", ""
}

// stripQuery 去掉查询串中的签名参数，保持其余参数原顺序与原编码。
func stripQuery(raw string) string {
	if raw == "" {
		return ""
	}
	parts := strings.Split(raw, "&")
	kept := parts[:0]
	for _, part := range parts {
		if part == "" || part == Param || strings.HasPrefix(part, Param+"=") {
			continue
		}
		kept = append(kept, part)
	}
	return strings.Join(kept, "&")
}

// splitLine 拆出 STRM 内容的地址行与末尾换行，并识别播放入口；base 为问号前的原文（保持原编码）。
func splitLine(content string) (line, suffix, base, rawQuery, k, id string) {
	line = strings.TrimRight(content, "\r\n")
	suffix = content[len(line):]
	parsed, err := url.Parse(line)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.Fragment != "" || strings.ContainsAny(line, " \t") {
		return line, suffix, "", "", "", ""
	}
	k, id = kind(parsed)
	base, rawQuery = line, ""
	if i := strings.IndexByte(line, '?'); i >= 0 {
		base, rawQuery = line[:i], line[i+1:]
	}
	return line, suffix, base, rawQuery, k, id
}

// Strip 去掉 STRM 内容（可带末尾换行）里的签名参数，用于“同一播放入口”的内容比较；不是播放地址时原样返回。
func Strip(content string) string {
	_, suffix, base, rawQuery, k, _ := splitLine(content)
	if k == "" {
		return content
	}
	if q := stripQuery(rawQuery); q != "" {
		return base + "?" + q + suffix
	}
	return base + suffix
}

// Resign 按当前密钥重签 STRM 内容（可带末尾换行）：去掉旧签名，按地址里的参数重新计算并追加。
// 返回新内容与是否为本服务播放入口；未启用签名时只去掉旧签名。
func Resign(content string) (string, bool) {
	_, suffix, base, rawQuery, k, id := splitLine(content)
	if k == "" {
		return content, false
	}
	stripped := stripQuery(rawQuery)
	if k == "share" {
		if stripped != "" {
			return content, false
		}
		return AppendShareSig(base, id) + suffix, true
	}
	values, err := url.ParseQuery(stripped)
	if err != nil || (values.Get("path") == "" && values.Get("pickcode") == "") {
		return content, false
	}
	return AppendDirectLinkSig(base+"?"+stripped, values.Get("pickcode"), values.Get("path"), values.Get("cloud115_id")) + suffix, true
}

var nowUnix = func() int64 { return timeNow().Unix() }
var timeNow = time.Now

// OnlySig 表示查询串为空或只含签名参数（分享播放地址唯一允许的查询串）。
func OnlySig(rawQuery string) bool { return stripQuery(rawQuery) == "" }
