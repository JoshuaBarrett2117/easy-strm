package strmsign

import (
	"net/url"
	"strings"
	"testing"
)

func withKey(t *testing.T, enforce bool) {
	t.Helper()
	Configure([]byte("0123456789abcdef0123456789abcdef"), nil, enforce)
	t.Cleanup(func() { Configure(nil, nil, false) })
}

func TestDisabledIsNoop(t *testing.T) {
	Configure(nil, nil, false)
	if DirectLinkSig("", "/a.mkv", "2") != "" || ShareSig("x") != "" {
		t.Fatal("未配置密钥时不应生成签名")
	}
	if VerifyDirectLink("", "/a", "", "") != Valid || VerifyShare("x", "bad") != Valid {
		t.Fatal("未配置密钥时校验应放行")
	}
	if got, ok := Resign("https://h/direct-link?path=%2Fa&sig=old\n"); !ok || got != "https://h/direct-link?path=%2Fa\n" {
		t.Fatalf("未启用时 Resign 只去旧签名: %q %v", got, ok)
	}
}

func TestDirectLinkRoundTrip(t *testing.T) {
	withKey(t, false)
	loc := "/影视资源/电影/A (2024) {tmdbid-1}/A+B.mkv"
	link := AppendDirectLinkSig("https://h.example/direct-link?path="+url.QueryEscape(loc)+"&cloud115_id=2", "", loc, "2")
	u, _ := url.Parse(link)
	q := u.Query()
	if VerifyDirectLink(q.Get("pickcode"), q.Get("path"), q.Get("cloud115_id"), q.Get(Param)) != Valid {
		t.Fatal("签名应校验通过")
	}
	if VerifyDirectLink("", q.Get("path"), "3", q.Get(Param)) != Rejected {
		t.Fatal("改 cloud115_id 应拒绝")
	}
	if VerifyDirectLink("", q.Get("path")+"x", "2", q.Get(Param)) != Rejected {
		t.Fatal("改 path 应拒绝")
	}
	if VerifyDirectLink("", q.Get("path"), "2", "") != Unsigned {
		t.Fatal("未强制时无签名应放行")
	}
}

func TestEnforceRejectsUnsigned(t *testing.T) {
	withKey(t, true)
	if VerifyShare("5b044ea6-af82-5b9b-9686-7e189ec0383b", "") != Rejected {
		t.Fatal("强制签名时无签名应拒绝")
	}
	SetEnforce(false)
	if VerifyShare("5b044ea6-af82-5b9b-9686-7e189ec0383b", "") != Unsigned {
		t.Fatal("关闭强制后应放行")
	}
}

func TestRotationAcceptsPrevious(t *testing.T) {
	Configure([]byte("old-key-old-key-old-key-old-key!"), nil, true)
	oldSig := ShareSig("abc")
	Configure([]byte("new-key-new-key-new-key-new-key!"), []byte("old-key-old-key-old-key-old-key!"), true)
	defer Configure(nil, nil, false)
	if VerifyShare("abc", oldSig) != Valid || VerifyShare("abc", ShareSig("abc")) != Valid {
		t.Fatal("轮换期间新旧签名都应接受")
	}
	if ShareSig("abc") == oldSig {
		t.Fatal("新签名应使用新密钥")
	}
}

func TestResignAndStrip(t *testing.T) {
	withKey(t, false)
	share := "https://h/share-strm/5b044ea6-af82-5b9b-9686-7e189ec0383b\n"
	signed, ok := Resign(share)
	if !ok || !strings.HasPrefix(signed, strings.TrimSuffix(share, "\n")+"?sig=") || !strings.HasSuffix(signed, "\n") {
		t.Fatalf("分享地址重签: %q", signed)
	}
	again, _ := Resign(signed)
	if again != signed || Strip(signed) != share {
		t.Fatal("重签应幂等，Strip 应还原")
	}
	direct := "https://h/direct-link?path=%2F%E5%BD%B1+%282024%29.mkv&cloud115_id=2\n"
	signedDirect, ok := Resign(direct)
	if !ok || Strip(signedDirect) != direct {
		t.Fatalf("直链重签: %q", signedDirect)
	}
	u, _ := url.Parse(strings.TrimSpace(signedDirect))
	if VerifyDirectLink("", u.Query().Get("path"), u.Query().Get("cloud115_id"), u.Query().Get(Param)) != Valid {
		t.Fatal("重签后应校验通过")
	}
	for _, other := range []string{"/local/file.mkv\n", "https://h/other?path=1\n", "https://h/share-strm/a?x=1\n", "not a url"} {
		if got, ok := Resign(other); ok || got != other {
			t.Fatalf("非播放入口不应改动: %q", other)
		}
	}
}

// BenchmarkVerifyDirectLink 热路径上每个请求增加的签名校验开销。
func BenchmarkVerifyDirectLink(b *testing.B) {
	Configure([]byte("0123456789abcdef0123456789abcdef"), nil, true)
	defer Configure(nil, nil, false)
	path := "/影视资源/动画电影/哆啦A梦：大雄的地球交响乐 (2024) {tmdbid-1148677}/哆啦A梦：大雄的地球交响乐 (2024) {tmdbid-1148677}.mkv"
	sig := DirectLinkSig("", path, "2")
	b.ReportAllocs()
	for b.Loop() {
		if VerifyDirectLink("", path, "2", sig) != Valid {
			b.Fatal("invalid")
		}
	}
}

// BenchmarkVerifyShare 分享播放入口的签名校验开销。
func BenchmarkVerifyShare(b *testing.B) {
	Configure([]byte("0123456789abcdef0123456789abcdef"), nil, true)
	defer Configure(nil, nil, false)
	sig := ShareSig("5b044ea6-af82-5b9b-9686-7e189ec0383b")
	b.ReportAllocs()
	for b.Loop() {
		if VerifyShare("5b044ea6-af82-5b9b-9686-7e189ec0383b", sig) != Valid {
			b.Fatal("invalid")
		}
	}
}
