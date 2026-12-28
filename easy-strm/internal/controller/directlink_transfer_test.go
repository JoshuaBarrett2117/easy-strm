package controller

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	driver "github.com/SheltonZhu/115driver/pkg/driver"
	"github.com/gin-gonic/gin"
)

type transferFixture struct {
	controller *DirectLinkController
	router     *gin.Engine
	mu         sync.Mutex
	redis      map[string]string
	transfers  atomic.Int32
	infos      atomic.Int32
	cids       atomic.Int32
	walks      atomic.Int32
	release    chan struct{}
	links      func(pick string) (string, error)
}

func newTransferFixture(t *testing.T) *transferFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	f := &transferFixture{controller: NewDirectLinkController(), redis: map[string]string{}, release: make(chan struct{})}
	close(f.release)
	c := f.controller
	c.SetGetCloud115ByID(func(id int) (*Cloud115AccountBrief, error) {
		if id == 3 {
			return &Cloud115AccountBrief{ID: 3, Cookie: "small", TransferAccountID: 2, TransferMethod: "alist", TransferDirectory: "/EmbyCache"}, nil
		}
		return &Cloud115AccountBrief{ID: id, Cookie: "big"}, nil
	})
	c.SetGetPickCodeByPath(func(string, int, string) (string, error) { return "src-pick", nil })
	c.SetRedisGet(func(key string) (string, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if v, ok := f.redis[key]; ok {
			return v, nil
		}
		return "", errors.New("miss")
	})
	c.SetRedisSet(func(key, value string, _ int) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.redis[key] = value
		return nil
	})
	c.SetRedisDel(func(key string) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		delete(f.redis, key)
		return nil
	})
	c.SetGetCIDByPath(func(string, int, string) (string, error) { f.cids.Add(1); return "cid-1", nil })
	c.SetGetFileInfo(func(pick string, id int, _ string) (*driver.File, error) {
		f.infos.Add(1)
		return &driver.File{FileID: "fid", PickCode: pick, Sha1: "ABCDEF", Size: 42, Name: "a.mkv"}, nil
	})
	c.SetRapidTransferByMetadata(func(fileID, pick, sha1 string, size int64, sourceID int, _ string, dir string, targetID int, _ string, name string) (string, error) {
		f.transfers.Add(1)
		<-f.release
		if fileID != "fid" || dir != "cid-1" || targetID != 2 || sourceID != 3 || name != "a.mkv" {
			t.Errorf("unexpected transfer args %s %s %d %d %s", fileID, dir, targetID, sourceID, name)
		}
		return "big-pick", nil
	})
	c.SetRapidTransferByMethod(func(string, string, int, string, string, int, string, string, string, string, string) (string, error) {
		f.walks.Add(1)
		return "", errors.New("walk should not run")
	})
	f.links = func(pick string) (string, error) { return "https://cdn.example/" + pick, nil }
	c.SetGetFileDirectLink(func(_ int, pick string, _ int, _ string, _ string) (interface{}, error) {
		link, err := f.links(pick)
		if err != nil {
			return nil, err
		}
		return link, nil
	})
	f.router = gin.New()
	f.router.GET("/direct-link", c.GetDirectLink)
	return f
}

func (f *transferFixture) get(ctx context.Context) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, "/direct-link?path=%2Fa%2Fa.mkv&cloud115_id=3", nil).WithContext(ctx)
	response := httptest.NewRecorder()
	f.router.ServeHTTP(response, request)
	return response
}

func TestDirectLinkTransferUsesMetadataAndCaches(t *testing.T) {
	f := newTransferFixture(t)
	for i := 0; i < 3; i++ {
		response := f.get(context.Background())
		if response.Code != http.StatusFound || response.Header().Get("Location") != "https://cdn.example/big-pick" {
			t.Fatalf("round %d: %d %q", i, response.Code, response.Header().Get("Location"))
		}
	}
	if f.transfers.Load() != 1 || f.walks.Load() != 0 || f.infos.Load() != 1 || f.cids.Load() != 1 {
		t.Fatalf("transfers=%d walks=%d infos=%d cids=%d", f.transfers.Load(), f.walks.Load(), f.infos.Load(), f.cids.Load())
	}
	if f.redis["easy_strm:sha1:cache:abcdef"] != "big-pick" {
		t.Fatal("sha1 cache not written")
	}
}

func TestDirectLinkTransferMergesConcurrentAndSurvivesCancel(t *testing.T) {
	f := newTransferFixture(t)
	f.release = make(chan struct{})
	// 第一个请求像 ffprobe 一样短超时断开，后面的请求应加入同一次秒传。
	short, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	first := f.get(short)
	if first.Code == http.StatusFound {
		t.Fatal("canceled request should not redirect")
	}
	var wg sync.WaitGroup
	codes := make([]int, 4)
	for i := range codes {
		wg.Add(1)
		go func(i int) { defer wg.Done(); codes[i] = f.get(context.Background()).Code }(i)
	}
	time.Sleep(50 * time.Millisecond)
	close(f.release)
	wg.Wait()
	for i, code := range codes {
		if code != http.StatusFound {
			t.Fatalf("request %d code %d", i, code)
		}
	}
	if n := f.transfers.Load(); n != 1 {
		t.Fatalf("transfer ran %d times, want 1", n)
	}
}

func TestDirectLinkTransferReusesSHA1Cache(t *testing.T) {
	f := newTransferFixture(t)
	f.redis["easy_strm:sha1:cache:abcdef"] = "known-pick"
	response := f.get(context.Background())
	if response.Header().Get("Location") != "https://cdn.example/known-pick" || f.transfers.Load() != 0 {
		t.Fatalf("location %q transfers %d", response.Header().Get("Location"), f.transfers.Load())
	}
}

func TestDirectLinkTransferRetriesWhenCachedFileGone(t *testing.T) {
	f := newTransferFixture(t)
	f.redis["easy_strm:transfer_pickcode:3:/a/a.mkv"] = "stale-pick"
	f.links = func(pick string) (string, error) {
		if pick == "stale-pick" {
			return "", errors.New("file gone")
		}
		return "https://cdn.example/" + pick, nil
	}
	response := f.get(context.Background())
	if response.Header().Get("Location") != "https://cdn.example/big-pick" || f.transfers.Load() != 1 {
		t.Fatalf("location %q transfers %d", response.Header().Get("Location"), f.transfers.Load())
	}
}

func TestDirectLinkTransferFailureFallsBackToSource(t *testing.T) {
	f := newTransferFixture(t)
	f.controller.SetRapidTransferByMetadata(func(string, string, string, int64, int, string, string, int, string, string) (string, error) {
		return "", errors.New("sign check failed")
	})
	response := f.get(context.Background())
	if response.Header().Get("Location") != "https://cdn.example/src-pick" {
		t.Fatalf("location %q", response.Header().Get("Location"))
	}
}

func TestDirectLinkUsesCachedDirectLinkWhenInjected(t *testing.T) {
	f := newTransferFixture(t)
	var calls atomic.Int32
	f.controller.SetCachedDirectLink(func(ctx context.Context, id int, cookie, pick, ua string) (string, error) {
		calls.Add(1)
		return "https://cached.example/" + pick, nil
	})
	response := f.get(context.Background())
	if response.Header().Get("Location") != "https://cached.example/big-pick" || calls.Load() != 1 {
		t.Fatalf("location %q calls %d", response.Header().Get("Location"), calls.Load())
	}
}

func TestDirectLinkTransferLocatesByPathOnceAndCachesMeta(t *testing.T) {
	f := newTransferFixture(t)
	f.controller.SetGetFileInfo(func(string, int, string) (*driver.File, error) {
		f.infos.Add(1)
		return nil, errors.New("pickcode不存在或文件已删除")
	})
	var locates atomic.Int32
	f.controller.SetLocateSourceFile(func(path string, id int, _ string) (*driver.File, error) {
		locates.Add(1)
		if path != "/a/a.mkv" || id != 3 {
			t.Errorf("unexpected locate %s %d", path, id)
		}
		return &driver.File{FileID: "fid", Sha1: "ABCDEF", Size: 42, Name: "a.mkv"}, nil
	})
	if response := f.get(context.Background()); response.Header().Get("Location") != "https://cdn.example/big-pick" {
		t.Fatalf("location %q", response.Header().Get("Location"))
	}
	// 模拟大号 /EmbyCache 被定时清理：秒传结果与 SHA1 缓存都失效后重新秒传。
	f.mu.Lock()
	delete(f.redis, "easy_strm:transfer_pickcode:3:/a/a.mkv")
	delete(f.redis, "easy_strm:sha1:cache:abcdef")
	f.mu.Unlock()
	if response := f.get(context.Background()); response.Code != http.StatusFound {
		t.Fatalf("code %d", response.Code)
	}
	if locates.Load() != 1 || f.transfers.Load() != 2 || f.walks.Load() != 0 || f.infos.Load() != 1 {
		t.Fatalf("locates=%d transfers=%d walks=%d infos=%d", locates.Load(), f.transfers.Load(), f.walks.Load(), f.infos.Load())
	}
}

func TestDirectLinkTransferDropsStaleSHA1AfterCleanup(t *testing.T) {
	f := newTransferFixture(t)
	f.redis["easy_strm:sha1:cache:abcdef"] = "gone-pick"
	f.links = func(pick string) (string, error) {
		if pick == "gone-pick" {
			return "", errors.New("errno=50015")
		}
		return "https://cdn.example/" + pick, nil
	}
	response := f.get(context.Background())
	if response.Header().Get("Location") != "https://cdn.example/big-pick" || f.transfers.Load() != 1 {
		t.Fatalf("location %q transfers %d", response.Header().Get("Location"), f.transfers.Load())
	}
}
