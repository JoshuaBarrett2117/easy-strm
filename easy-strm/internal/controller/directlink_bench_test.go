package controller

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
)

// BenchmarkDirectLinkPlayback302 起播 302 热路径（pickcode 缓存命中 + 直链缓存命中）的处理耗时，
// 并报告每个请求的账号查询（PG）与 Redis 调用次数，作为 M2 改动前后“不增加往返”的对照。
// go test ./internal/controller -run '^$' -bench DirectLinkPlayback302 -benchmem
func BenchmarkDirectLinkPlayback302(b *testing.B) {
	gin.SetMode(gin.ReleaseMode)
	var accountCalls, redisGets, redisSets atomic.Int64
	c := NewDirectLinkController()
	c.SetGetCloud115ByID(func(id int) (*Cloud115AccountBrief, error) {
		accountCalls.Add(1)
		return &Cloud115AccountBrief{ID: id, Cookie: "cookie"}, nil
	})
	c.SetRedisGet(func(key string) (string, error) { redisGets.Add(1); return "cached-pickcode", nil })
	c.SetRedisSet(func(key string, value string, expirationSec int) error { redisSets.Add(1); return nil })
	c.SetCachedDirectLink(func(ctx context.Context, cloud115ID int, cookie, pickcode, ua string) (string, error) {
		return "https://cdn.example.test/v.mkv?t=1", nil
	})
	c.SetGetFileDirectLink(func(uid int, pickCode string, cloud115ID int, cookie string, userAgent string) (interface{}, error) {
		return "https://cdn.example.test/v.mkv?t=1", nil
	})
	c.SetGetPickCodeByPath(func(path string, cloud115ID int, cookie string) (string, error) { return "cached-pickcode", nil })
	router := gin.New()
	router.GET("/direct-link", c.GetDirectLink)
	request := httptest.NewRequest(http.MethodGet, "/direct-link?path=%2F%E5%BD%B1%E8%A7%86%2Fa.mkv&cloud115_id=3", nil)
	request.Header.Set("User-Agent", "Emby/4.9")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Code != http.StatusFound {
			b.Fatalf("status %d", response.Code)
		}
	}
	b.StopTimer()
	n := float64(b.N)
	b.ReportMetric(float64(accountCalls.Load())/n, "pg_account/op")
	b.ReportMetric(float64(redisGets.Load()+redisSets.Load())/n, "redis/op")
}
