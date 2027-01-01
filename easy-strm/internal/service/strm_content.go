package service

import (
	"fmt"
	"net/url"
	"strings"
)

// BuildCloud115StrmContent 使用网盘全路径生成播放地址，保留旧 SHA1 入参以兼容调用方。
func BuildCloud115StrmContent(serverURL, cloudPath, _ string, account int) string {
	content := fmt.Sprintf("%s/direct-link?path=%s", strings.TrimRight(serverURL, "/"), url.QueryEscape(strings.ReplaceAll(cloudPath, "\\", "/")))
	if account > 0 {
		content += fmt.Sprintf("&cloud115_id=%d", account)
	}
	return content + "\n"
}
