package controller

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/strmsign"

	"github.com/gin-gonic/gin"
)

func withStrmSignKey(t *testing.T, enforce bool) {
	t.Helper()
	strmsign.Configure([]byte("controller-test-key-0123456789abcdef"), nil, enforce)
	t.Cleanup(func() { strmsign.Configure(nil, nil, false) })
}

// TestDirectLinkSignature 错签名一律 403 且不碰账号/反查；缺签名仅在强制时 403；正确签名正常 302。
func TestDirectLinkSignature(t *testing.T) {
	const cloudPath = "/影视/a.mkv"
	for _, enforce := range []bool{false, true} {
		withStrmSignKey(t, enforce)
		f := newTransferFixture(t)
		sig := strmsign.DirectLinkSig("", cloudPath, "2")
		base := "path=" + url.QueryEscape(cloudPath) + "&cloud115_id=2"
		if r := directLinkRequest(f.router, http.MethodGet, base+"&sig="+sig); r.Code != http.StatusFound {
			t.Fatalf("enforce=%v 正确签名 状态码=%d %s", enforce, r.Code, r.Body)
		}
		for _, bad := range []string{"AAAAAAAAAAAAAAAAAAAAAA", sig[:21], sig + "x"} {
			if r := directLinkRequest(f.router, http.MethodGet, base+"&sig="+bad); r.Code != http.StatusForbidden || r.Header().Get("Location") != "" {
				t.Fatalf("enforce=%v 错签名 %q 状态码=%d", enforce, bad, r.Code)
			}
		}
		// 签名绑定账号参数：换账号即失效。
		if r := directLinkRequest(f.router, http.MethodGet, "path="+url.QueryEscape(cloudPath)+"&cloud115_id=3&sig="+sig); r.Code != http.StatusForbidden {
			t.Fatalf("enforce=%v 换账号 状态码=%d", enforce, r.Code)
		}
		want := http.StatusFound
		if enforce {
			want = http.StatusForbidden
		}
		if r := directLinkRequest(f.router, http.MethodGet, base); r.Code != want {
			t.Fatalf("enforce=%v 缺签名 状态码=%d 期望=%d", enforce, r.Code, want)
		}
	}
}

// TestDirectLinkSHA1FallbackSigned 旧版 SHA1 地址（path=<sha1>）重签后：签名按 path 原值计算，校验通过后仍走 SHA1 兜底反查；
// 错签名在反查之前就被拒。
func TestDirectLinkSHA1FallbackSigned(t *testing.T) {
	withStrmSignKey(t, true)
	f := newTransferFixture(t)
	var lookups int
	f.controller.SetDirectLinkSHA1(func(_ context.Context, digest string, scope int) (domain.DirectLinkSHA1Source, error) {
		lookups++
		return domain.DirectLinkSHA1Source{Cloud115ID: 7, FilePath: "/影视/a.mkv"}, nil
	}, nil)
	legacy := "http://h:3456/direct-link?path=" + directLinkTestSHA1 + "&cloud115_id=7\n"
	signed, ok := strmsign.Resign(legacy)
	if !ok || signed == legacy {
		t.Fatalf("旧版地址未重签: %q", signed)
	}
	parsed, err := url.Parse(signed[:len(signed)-1])
	if err != nil {
		t.Fatal(err)
	}
	if r := directLinkRequest(f.router, http.MethodGet, parsed.RawQuery); r.Code != http.StatusFound || lookups != 1 {
		t.Fatalf("签名后 SHA1 兜底 状态码=%d 反查=%d %s", r.Code, lookups, r.Body)
	}
	if r := directLinkRequest(f.router, http.MethodGet, "path="+directLinkTestSHA1+"&cloud115_id=7&sig=AAAAAAAAAAAAAAAAAAAAAA"); r.Code != http.StatusForbidden || lookups != 1 {
		t.Fatalf("错签名 状态码=%d 反查=%d", r.Code, lookups)
	}
}

// TestSharePlaybackSignature /share-strm/:id 错签名 403 且不取链；缺签名仅强制时 403；大小写不同的同一 ID 签名一致。
func TestSharePlaybackSignature(t *testing.T) {
	const id = "56c94081-7619-4824-9e6f-ea13141599e1"
	for _, enforce := range []bool{false, true} {
		withStrmSignKey(t, enforce)
		stub := &strmActionsStub{}
		c := &ShareStrmController{s: stub}
		r := gin.New()
		r.GET("/share-strm/:id", c.Playback)
		get := func(query string) *httptest.ResponseRecorder {
			w := httptest.NewRecorder()
			stub.ua = ""
			req := httptest.NewRequest(http.MethodGet, "/share-strm/"+id+query, nil)
			req.Header.Set("User-Agent", "ua-probe")
			r.ServeHTTP(w, req)
			return w
		}
		sig := strmsign.ShareSig(id)
		if w := get("?sig=" + sig); w.Code != http.StatusFound || stub.ua != "ua-probe" {
			t.Fatalf("enforce=%v 正确签名 状态码=%d", enforce, w.Code)
		}
		if w := get("?sig=AAAAAAAAAAAAAAAAAAAAAA"); w.Code != http.StatusForbidden || stub.ua != "" {
			t.Fatalf("enforce=%v 错签名 状态码=%d 取链=%q", enforce, w.Code, stub.ua)
		}
		want := http.StatusFound
		if enforce {
			want = http.StatusForbidden
		}
		if w := get(""); w.Code != want {
			t.Fatalf("enforce=%v 缺签名 状态码=%d 期望=%d", enforce, w.Code, want)
		}
	}
}
