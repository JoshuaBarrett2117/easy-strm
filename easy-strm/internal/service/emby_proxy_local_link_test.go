package service

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"easy-strm/internal/domain"
)

func newLocalLinkTestService(t *testing.T, public string, backend *httptest.Server) *EmbyProxyService {
	t.Helper()
	service, err := NewEmbyProxyServiceWithConfig(nil, nil, domain.DefaultEmbyProxyConfig())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.cancelRelay)
	if err := service.SetLocalPlaybackOrigin(func() string { return public }, backend.URL); err != nil {
		t.Fatal(err)
	}
	return service
}

// 只有本服务公网地址下的 /share-strm/<id> 与 /direct-link 走本机回环；其他地址原样保留。
func TestEmbyProxyLocalPlaybackPathMatching(t *testing.T) {
	backend := httptest.NewServer(http.NotFoundHandler())
	defer backend.Close()
	for _, tc := range []struct {
		public, location, want string
	}{
		{"https://estrm.example.com", "https://estrm.example.com/share-strm/0b6d?x=1", backend.URL + "/share-strm/0b6d?x=1"},
		{"https://estrm.example.com/", "https://ESTRM.example.com:443/direct-link?path=%2Fa%2Fb.mkv&cloud115_id=2", backend.URL + "/direct-link?path=%2Fa%2Fb.mkv&cloud115_id=2"},
		{"https://example.com/estrm", "https://example.com/estrm/share-strm/abc", backend.URL + "/share-strm/abc"},
		{"https://estrm.example.com", "http://estrm.example.com/share-strm/abc", ""},
		{"https://estrm.example.com", "https://estrm.example.com:8443/share-strm/abc", ""},
		{"https://estrm.example.com", "https://other.example.com/share-strm/abc", ""},
		{"https://estrm.example.com", "https://estrm.example.com/share-strm/", ""},
		{"https://estrm.example.com", "https://estrm.example.com/share-strm/a/b", ""},
		{"https://estrm.example.com", "https://estrm.example.com/api/settings", ""},
		{"https://example.com/estrm", "https://example.com/share-strm/abc", ""},
		{"https://estrm.example.com", "https://user:pw@estrm.example.com/share-strm/abc", ""},
	} {
		service := newLocalLinkTestService(t, tc.public, backend)
		got, ok := service.localLink.localPlaybackPath(tc.location)
		if tc.want == "" {
			if ok {
				t.Fatalf("%s 不应改走本机: %s", tc.location, got)
			}
			continue
		}
		if !ok || got.String() != tc.want {
			t.Fatalf("%s => %v %v，期望 %s", tc.location, got, ok, tc.want)
		}
	}
	var unset *embyProxyLocalLink
	if _, ok := unset.localPlaybackPath("https://estrm.example.com/share-strm/abc"); ok {
		t.Fatal("未配置时不应匹配")
	}
}

// 本机返回 302 时改用直链，并透传 UA、方法与客户端地址；非 302 或不安全地址时保留原地址。
func TestEmbyProxyLocalizePlaybackLocation(t *testing.T) {
	var status atomic.Int32
	status.Store(http.StatusFound)
	var location atomic.Value
	location.Store("https://cdnfhnfile.115cdn.net/file.mkv?t=1")
	var gotUA, gotMethod, gotForwarded atomic.Value
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA.Store(r.UserAgent())
		gotMethod.Store(r.Method)
		gotForwarded.Store(r.Header.Get("X-Forwarded-For"))
		if r.URL.Path != "/share-strm/abc" || r.URL.RawQuery != "k=v" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Location", location.Load().(string))
		w.WriteHeader(int(status.Load()))
	}))
	defer backend.Close()
	service := newLocalLinkTestService(t, "https://estrm.example.com", backend)
	original := "https://estrm.example.com/share-strm/abc?k=v"
	incoming := httptest.NewRequest(http.MethodHead, "http://proxy/Videos/1/stream", nil)
	incoming.Header.Set("User-Agent", "Infuse/7.0")
	incoming.RemoteAddr = "192.168.31.50:51234"
	if got := service.localizePlaybackLocation(incoming, original); got != "https://cdnfhnfile.115cdn.net/file.mkv?t=1" {
		t.Fatalf("应改用直链，实际 %s", got)
	}
	if gotUA.Load() != "Infuse/7.0" || gotMethod.Load() != http.MethodHead || gotForwarded.Load() != "192.168.31.50" {
		t.Fatalf("透传不符: ua=%v method=%v xff=%v", gotUA.Load(), gotMethod.Load(), gotForwarded.Load())
	}
	for name, setup := range map[string]func(){
		"service_unavailable": func() { status.Store(http.StatusServiceUnavailable) },
		"unsafe_location":     func() { status.Store(http.StatusFound); location.Store("file:///etc/passwd") },
		"loop":                func() { status.Store(http.StatusFound); location.Store(original) },
	} {
		setup()
		if got := service.localizePlaybackLocation(incoming, original); got != original {
			t.Fatalf("%s: 应保留原地址，实际 %s", name, got)
		}
	}
	other := "https://other.example.com/video.mkv"
	if got := service.localizePlaybackLocation(incoming, other); got != other {
		t.Fatalf("外部地址不应改写: %s", got)
	}
	backend.Close()
	status.Store(http.StatusFound)
	if got := service.localizePlaybackLocation(incoming, original); got != original {
		t.Fatalf("本机不可用时应保留原地址: %s", got)
	}
}

// 本机取链超过等待上限时立即回退原地址，后台请求继续直到完成，不被客户端的超时取消。
func TestEmbyProxyLocalizePlaybackLocationTimeoutKeepsBackgroundRequest(t *testing.T) {
	release := make(chan struct{})
	finished := make(chan struct{})
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
			t.Error("后台取链不应被取消")
			return
		}
		w.Header().Set("Location", "https://cdn.115.example/file.mkv")
		w.WriteHeader(http.StatusFound)
		close(finished)
	}))
	defer backend.Close()
	service := newLocalLinkTestService(t, "https://estrm.example.com", backend)
	original := "https://estrm.example.com/share-strm/abc"
	incoming := httptest.NewRequest(http.MethodGet, "http://proxy/Videos/1/stream", nil)
	started := time.Now()
	if got := service.localizePlaybackLocation(incoming, original); got != original {
		t.Fatalf("超时应回退原地址，实际 %s", got)
	}
	if elapsed := time.Since(started); elapsed < embyProxyLocalLinkTimeout || elapsed > embyProxyLocalLinkTimeout+2*time.Second {
		t.Fatalf("等待时长 %v 与上限 %v 不符", elapsed, embyProxyLocalLinkTimeout)
	}
	close(release)
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("后台取链未完成")
	}
}
