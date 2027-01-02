package service

import (
	"easy-strm/internal/pkg/strmsign"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// BuildCloud115StrmContent 使用网盘全路径生成播放地址，保留旧 SHA1 入参以兼容调用方；启用签名时追加 sig 参数。
func BuildCloud115StrmContent(serverURL, cloudPath, _ string, account int) string {
	location := strings.ReplaceAll(cloudPath, "\\", "/")
	content := fmt.Sprintf("%s/direct-link?path=%s", strings.TrimRight(serverURL, "/"), url.QueryEscape(location))
	accountParam := ""
	if account > 0 {
		accountParam = strconv.Itoa(account)
		content += "&cloud115_id=" + accountParam
	}
	return strmsign.AppendDirectLinkSig(content, "", location, accountParam) + "\n"
}
