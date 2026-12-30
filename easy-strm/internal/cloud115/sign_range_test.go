package cloud115

import (
	"crypto/sha1"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestFetchSignRangeRetriesAndHashes(t *testing.T) {
	data := []byte("0123456789abcdefghij")
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if r.Header.Get("Range") != "bytes=3-7" || r.Header.Get("User-Agent") != "ua-x" {
			t.Errorf("headers %q %q", r.Header.Get("Range"), r.Header.Get("User-Agent"))
		}
		w.Header().Set("Content-Range", "bytes 3-7/20")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(data[3:8])
	}))
	defer server.Close()
	value, attempts, err := fetchSignRange(server.URL, map[string]string{"User-Agent": "ua-x"}, 3, 7)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha1.Sum(data[3:8])
	if value != strings.ToUpper(hex.EncodeToString(sum[:])) || attempts != 2 {
		t.Fatalf("value %s attempts %d", value, attempts)
	}
}

func TestFetchSignRangeRejectsShortBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write([]byte("ab"))
	}))
	defer server.Close()
	if _, attempts, err := fetchSignRange(server.URL, nil, 0, 9); err == nil || attempts != signRangeAttemptLimit {
		t.Fatalf("err %v attempts %d", err, attempts)
	}
}
