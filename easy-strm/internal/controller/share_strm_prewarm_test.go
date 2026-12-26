package controller

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

// 只有不经 nginx 的本机回环请求带预热头时才跳过播放记录。
func TestSharePlaybackPrewarmOnlyFromDirectLoopback(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name, remote string
		headers      map[string]string
		want         bool
	}{
		{"loopback_prewarm", "127.0.0.1:5000", map[string]string{"X-Easy-Strm-Prewarm": "1"}, true},
		{"no_header", "127.0.0.1:5000", nil, false},
		{"via_nginx", "127.0.0.1:5000", map[string]string{"X-Easy-Strm-Prewarm": "1", "X-Forwarded-For": "8.8.8.8"}, false},
		{"via_nginx_real_ip", "127.0.0.1:5000", map[string]string{"X-Easy-Strm-Prewarm": "1", "X-Real-IP": "8.8.8.8"}, false},
		{"remote", "192.168.31.50:5000", map[string]string{"X-Easy-Strm-Prewarm": "1"}, false},
	} {
		recorder := httptest.NewRecorder()
		x, _ := gin.CreateTestContext(recorder)
		x.Request = httptest.NewRequest("HEAD", "/share-strm/abc", nil)
		x.Request.RemoteAddr = tc.remote
		for key, value := range tc.headers {
			x.Request.Header.Set(key, value)
		}
		if got := sharePlaybackPrewarm(x); got != tc.want {
			t.Fatalf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}
}
