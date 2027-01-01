package domain

import (
	"errors"
	"regexp"
)

// DirectLinkSHA1Source 表示同一账号下的候选文件。本地 STRM 路径仅用于关联，不作为云端定位返回。
type DirectLinkSHA1Source struct {
	Cloud115ID  int
	FileID      string
	PickCode    string
	FilePath    string
	NetDiskPath string
}

var (
	ErrDirectLinkSHA1NotFound  = errors.New("SHA1 未命中有效文件")
	ErrDirectLinkSHA1Ambiguous = errors.New("SHA1 对应多个文件或定位冲突")
	ErrDirectLinkSHA1Upstream  = errors.New("115 文件信息查询失败")
	directLinkSHA1Pattern      = regexp.MustCompile(`^[0-9A-Fa-f]{40}$`)
)

// IsDirectLinkSHA1 仅识别完整的十六进制摘要，保留普通路径中的空格和分隔符。
func IsDirectLinkSHA1(value string) bool {
	return len(value) == 40 && directLinkSHA1Pattern.MatchString(value)
}
