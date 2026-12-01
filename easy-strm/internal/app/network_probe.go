package app

import (
	"easy-strm/internal/netproxy"
	"encoding/json"
	"time"
)

// runNetworkProbe 网络测试：默认探测 Telegram / GitHub / TMDB，可被请求传入的站点列表替换。
func runNetworkProbe(sites interface{}, timeout time.Duration) interface{} {
	probeSites := []netproxy.ProbeSite{
		{Name: "Telegram API", URL: "https://api.telegram.org"},
		{Name: "Telegram Web", URL: "https://t.me"},
		{Name: "GitHub", URL: "https://github.com"},
		{Name: "GitHub API", URL: "https://api.github.com"},
		{Name: "TMDB API", URL: "https://api.themoviedb.org/3/configuration"},
	}
	if sites != nil {
		raw, err := json.Marshal(sites)
		if err == nil {
			var customSites []netproxy.ProbeSite
			if unmarshalErr := json.Unmarshal(raw, &customSites); unmarshalErr == nil && len(customSites) > 0 {
				probeSites = customSites
			}
		}
	}
	return netproxy.RunProbe(probeSites, timeout)
}
