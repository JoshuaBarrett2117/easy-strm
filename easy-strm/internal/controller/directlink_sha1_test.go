package controller

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"easy-strm/internal/domain"
	"easy-strm/internal/service"

	driver "github.com/SheltonZhu/115driver/pkg/driver"
	"github.com/gin-gonic/gin"
)

const directLinkTestSHA1 = "AbCdEf0123456789abcdEf0123456789abcdef01"

func directLinkRequest(router http.Handler, method, query string) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(method, "/direct-link?"+query, nil))
	return response
}

func TestDirectLinkSHA1RejectsInvalidAccountBeforeLookup(t *testing.T) {
	f := newTransferFixture(t)
	var calls int
	f.controller.SetDirectLinkSHA1(func(context.Context, string, int) (domain.DirectLinkSHA1Source, error) {
		calls++
		return domain.DirectLinkSHA1Source{}, domain.ErrDirectLinkSHA1NotFound
	}, nil)
	f.controller.SetGetAllCloud115(func(string, string) ([]*Cloud115AccountBrief, error) {
		calls++
		return nil, nil
	})
	f.controller.SetGetCloud115ByID(func(id int) (*Cloud115AccountBrief, error) {
		calls++
		return &Cloud115AccountBrief{ID: id}, nil
	})
	for _, id := range []string{"", "0", "-1", "2suffix", "2.0", "%2B3", "2147483648", "2&cloud115_id=3"} {
		response := directLinkRequest(f.router, http.MethodGet, "path="+directLinkTestSHA1+"&cloud115_id="+id)
		if response.Code != http.StatusBadRequest || calls != 0 {
			t.Errorf("cloud115_id=%q 状态码=%d 账号读取=%d", id, response.Code, calls)
		}
	}
}

func TestDirectLinkSHA1LookupBeforeAccountAndRedirect(t *testing.T) {
	for _, tc := range []struct {
		query, method, path, pick string
		scope                     int
	}{
		{"path=%2541" + directLinkTestSHA1[1:], http.MethodHead, "/影视/a.mkv", "", 0},
		{"path=" + directLinkTestSHA1 + "&cloud115_id=7", http.MethodGet, "", "indexed-pick", 7},
	} {
		f := newTransferFixture(t)
		f.router.HEAD("/direct-link", f.controller.GetDirectLink)
		var lookup, accounts, paths, links, records int
		f.controller.SetDirectLinkSHA1(func(ctx context.Context, digest string, scope int) (domain.DirectLinkSHA1Source, error) {
			lookup++
			if ctx == nil || !strings.EqualFold(digest, directLinkTestSHA1) || scope != tc.scope {
				t.Fatalf("摘要=%q 账号=%d", digest, scope)
			}
			return domain.DirectLinkSHA1Source{Cloud115ID: 7, FilePath: tc.path, PickCode: tc.pick}, nil
		}, nil)
		f.controller.SetGetCloud115ByID(func(id int) (*Cloud115AccountBrief, error) {
			accounts++
			if lookup != 1 || id != 7 {
				t.Fatalf("反查次数=%d 账号=%d", lookup, id)
			}
			return &Cloud115AccountBrief{ID: 7, Cookie: "fixture"}, nil
		})
		f.controller.SetGetPickCodeByPath(func(path string, id int, _ string) (string, error) {
			paths++
			if tc.pick != "" || path != tc.path || id != 7 {
				t.Fatalf("不应使用路径 %q 账号=%d", path, id)
			}
			return "indexed-pick", nil
		})
		f.controller.SetCachedDirectLink(func(_ context.Context, id int, cookie, pick, ua string) (string, error) {
			links++
			if id != 7 || cookie != "fixture" || pick != "indexed-pick" {
				t.Fatal("直链缓存来源错误")
			}
			return "https://cdn.example/play", nil
		})
		f.controller.SetRecordPlayback(func(path, pick string, account int, link, ip, method string) {
			records++
			if path != tc.path || pick != "indexed-pick" || account != 7 || method != tc.method || link != "https://cdn.example/play" {
				t.Fatal("播放记录来源错误")
			}
		})
		for range 2 {
			response := directLinkRequest(f.router, tc.method, tc.query)
			if response.Code != http.StatusFound || response.Header().Get("Location") != "https://cdn.example/play" {
				t.Fatalf("状态码=%d 响应=%s", response.Code, response.Body)
			}
			if lookup != 1 || accounts != 1 || links != 1 || records != 1 {
				t.Fatalf("反查=%d 账号=%d 直链=%d 记录=%d", lookup, accounts, links, records)
			}
			lookup, accounts, links, records = 0, 0, 0, 0
		}
		if tc.path != "" && paths != 1 {
			t.Fatalf("路径缓存未复用，读取=%d", paths)
		}
	}
}

func TestDirectLinkSHA1ErrorsStopBeforeAccountOrPath(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		status int
	}{
		{"未命中", domain.ErrDirectLinkSHA1NotFound, 404},
		{"多义", domain.ErrDirectLinkSHA1Ambiguous, 404},
		{"账号越界", nil, 404},
		{"数据库故障", errors.New("private-database-detail"), 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := NewDirectLinkController()
			c.SetDirectLinkSHA1(func(context.Context, string, int) (domain.DirectLinkSHA1Source, error) {
				return domain.DirectLinkSHA1Source{Cloud115ID: 8, PickCode: "other"}, tc.err
			}, nil)
			router := gin.New()
			router.GET("/direct-link", c.GetDirectLink)
			response := directLinkRequest(router, http.MethodGet, "path="+directLinkTestSHA1+"&cloud115_id=7")
			if response.Code != tc.status || strings.Contains(response.Body.String(), "private") {
				t.Fatalf("状态码=%d 响应=%s", response.Code, response.Body)
			}
		})
	}
}

func TestDirectLinkSHA1Bypass(t *testing.T) {
	f := newTransferFixture(t)
	f.controller.SetDirectLinkSHA1(func(context.Context, string, int) (domain.DirectLinkSHA1Source, error) {
		t.Fatal("普通路径或显式 pickcode 触发了反查")
		return domain.DirectLinkSHA1Source{}, nil
	}, nil)
	f.controller.SetGetAllCloud115(func(string, string) ([]*Cloud115AccountBrief, error) {
		return []*Cloud115AccountBrief{{ID: 7}}, nil
	})
	for _, path := range []string{"/" + directLinkTestSHA1, " " + directLinkTestSHA1, directLinkTestSHA1 + "0", directLinkTestSHA1[:39], directLinkTestSHA1[1:] + "g", directLinkTestSHA1 + "\n", "/影视/a.mkv"} {
		response := directLinkRequest(f.router, http.MethodGet, "path="+url.QueryEscape(path))
		if response.Header().Get("Location") != "https://cdn.example/src-pick" {
			t.Fatalf("路径 %q 播放失败", path)
		}
	}
	response := directLinkRequest(f.router, http.MethodGet, "path="+directLinkTestSHA1+"&pickcode=explicit")
	if response.Header().Get("Location") != "https://cdn.example/explicit" {
		t.Fatal("显式 pickcode 未优先")
	}
}

func TestDirectLinkSHA1PrewarmUsesCloudPath(t *testing.T) {
	f := newTransferFixture(t)
	f.controller.SetDirectLinkSHA1(func(context.Context, string, int) (domain.DirectLinkSHA1Source, error) {
		return domain.DirectLinkSHA1Source{Cloud115ID: 7, FilePath: "/电影/a.mkv", PickCode: "src-pick"}, nil
	}, nil)
	f.controller.SetListSourceDir(func(dir string, id int, _ string) ([]*driver.File, error) {
		if dir != "/电影" || id != 7 {
			t.Errorf("预热目录或账号错误: %q %d", dir, id)
		}
		return seasonFiles(), nil
	})
	done := make(chan string, 1)
	f.controller.preTransferHook = func(path string, err error) { done <- path }
	response := directLinkRequest(f.router, http.MethodGet, "path="+directLinkTestSHA1)
	if response.Code != http.StatusFound {
		t.Fatalf("状态码=%d", response.Code)
	}
	select {
	case next := <-done:
		if next != "/电影/b.mkv" {
			t.Fatalf("预热路径=%q", next)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("未预热下一集")
	}
}

func TestDirectLinkSHA1BehaviorTransfer(t *testing.T) {
	f := newTransferFixture(t)
	find := func(context.Context, string, int) ([]domain.DirectLinkSHA1Source, error) {
		return []domain.DirectLinkSHA1Source{{Cloud115ID: 3, FileID: "123"}}, nil
	}
	resolve := func(ctx context.Context, fileID string, id int, cookie string) (*driver.File, error) {
		if id != 3 || cookie != "small" || fileID != "123" {
			t.Fatal("按 ID 查询使用了错误的源账号或文件")
		}
		return &driver.File{FileID: "123", PickCode: "verified", Sha1: directLinkTestSHA1, Size: 42, Name: "a.mkv"}, nil
	}
	s := service.NewDirectLinkSHA1Service(find, resolve)
	f.controller.SetDirectLinkSHA1(s.Lookup, s.VerifyFile)
	f.controller.SetGetPickCodeByPath(nil)
	f.controller.SetListSourceDir(func(string, int, string) ([]*driver.File, error) {
		t.Error("仅有文件 ID 时不应列目录")
		return nil, nil
	})
	f.controller.SetRapidTransferByMetadata(func(fid, pick, sha string, _ int64, _ int, _, _ string, _ int, _, _ string) (string, error) {
		f.transfers.Add(1)
		if fid != "123" || pick != "verified" || !strings.EqualFold(sha, directLinkTestSHA1) {
			t.Error("秒传未使用已核验的元数据")
		}
		return "target", nil
	})
	for range 2 {
		response := directLinkRequest(f.router, http.MethodGet, "path="+directLinkTestSHA1)
		if response.Header().Get("Location") != "https://cdn.example/target" {
			t.Fatalf("状态码=%d 响应=%s", response.Code, response.Body)
		}
	}
	if f.transfers.Load() != 1 || f.infos.Load() != 0 || f.walks.Load() != 0 {
		t.Fatal("秒传缓存或元数据复用失败")
	}
}

func TestDirectLinkPickCodeOnlyTransferCache(t *testing.T) {
	f := newTransferFixture(t)
	f.controller.SetGetFileInfo(func(pick string, _ int, _ string) (*driver.File, error) {
		f.infos.Add(1)
		return &driver.File{PickCode: pick, Sha1: "sha-" + pick, Size: 42, Name: "video.mkv"}, nil
	})
	f.controller.SetRapidTransferByMetadata(func(_, pick, _ string, _ int64, _ int, _, _ string, _ int, _, _ string) (string, error) {
		f.transfers.Add(1)
		return "target-" + pick, nil
	})
	for _, pick := range []string{"first", "second", "first"} {
		response := directLinkRequest(f.router, http.MethodGet, "cloud115_id=3&pickcode="+pick)
		if got := response.Header().Get("Location"); got != "https://cdn.example/target-"+pick {
			t.Errorf("pickcode=%s 跳转到 %q", pick, got)
		}
	}
	if f.transfers.Load() != 2 || f.infos.Load() != 2 {
		t.Fatalf("秒传=%d 元数据读取=%d", f.transfers.Load(), f.infos.Load())
	}
}
