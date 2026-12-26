package service

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// PlaybackInfo 里的分享 STRM 入口会在后台以 HEAD + 预热头请求本机；响应体原样返回；同一入口窗口内只预热一次。
func TestEmbyProxyPrewarmPlaybackInfo(t *testing.T) {
	var mu sync.Mutex
	var hits []string
	done := make(chan struct{}, 8)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits = append(hits, r.Method+" "+r.URL.Path+" "+r.Header.Get(embyProxyPrewarmHeader)+" "+r.UserAgent())
		mu.Unlock()
		w.Header().Set("Location", "https://cdn.115.example/file.mkv")
		w.WriteHeader(http.StatusFound)
		done <- struct{}{}
	}))
	defer backend.Close()
	service := newLocalLinkTestService(t, "https://estrm.example.com", backend)
	payload := `{"MediaSources":[{"Path":"https://estrm.example.com/share-strm/aaa","Protocol":"Http"},{"Path":"https://estrm.example.com/direct-link?path=x","Protocol":"Http"},{"Path":"/volume4/video/a.mkv","Protocol":"File"}]}`
	var gz bytes.Buffer
	writer := gzip.NewWriter(&gz)
	_, _ = writer.Write([]byte(payload))
	_ = writer.Close()
	run := func(body []byte, encoding string) []byte {
		request := httptest.NewRequest(http.MethodPost, "http://proxy/emby/Items/42/PlaybackInfo", nil)
		request.Header.Set("User-Agent", "Emby Theater")
		response := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body)), Request: request}
		if encoding != "" {
			response.Header.Set("Content-Encoding", encoding)
		}
		service.prewarmPlaybackInfo(response)
		out, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if out := run(gz.Bytes(), "gzip"); !bytes.Equal(out, gz.Bytes()) {
		t.Fatal("响应体必须原样返回")
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("预热未发生")
	}
	if out := run([]byte(payload), ""); string(out) != payload {
		t.Fatal("响应体必须原样返回")
	}
	time.Sleep(200 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(hits) != 1 || hits[0] != "HEAD /share-strm/aaa 1 Emby Theater" {
		t.Fatalf("预热请求不符（direct-link 不预热，重复 PlaybackInfo 不重复预热）: %v", hits)
	}
	if !embyPlaybackInfoRequest(httptest.NewRequest(http.MethodGet, "http://proxy/Items/9/PlaybackInfo", nil)) || embyPlaybackInfoRequest(httptest.NewRequest(http.MethodGet, "http://proxy/Items/9/Images", nil)) {
		t.Fatal("PlaybackInfo 识别不符")
	}
	if strings.Contains(hits[0], "direct-link") {
		t.Fatal("direct-link 不应预热")
	}
}
