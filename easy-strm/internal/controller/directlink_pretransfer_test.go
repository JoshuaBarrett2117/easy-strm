package controller

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	driver "github.com/SheltonZhu/115driver/pkg/driver"
)

func seasonFiles() []*driver.File {
	return []*driver.File{
		{FileID: "fid", PickCode: "src-pick", Sha1: "ABCDEF", Size: 42, Name: "a.mkv"},
		{FileID: "fid-b", PickCode: "pick-b", Sha1: "BBBBBB", Size: 43, Name: "b.mkv"},
		{FileID: "fid-s", PickCode: "pick-s", Sha1: "CCCCCC", Size: 1, Name: "b.srt"},
	}
}

func TestDirectLinkTransferListsDirOnceAndPreTransfersNext(t *testing.T) {
	f := newTransferFixture(t)
	var lists atomic.Int32
	f.controller.SetListSourceDir(func(dir string, id int, _ string) ([]*driver.File, error) {
		lists.Add(1)
		if dir != "/a" || id != 3 {
			t.Errorf("unexpected list %s %d", dir, id)
		}
		return seasonFiles(), nil
	})
	names := make(chan string, 4)
	f.controller.SetRapidTransferByMetadata(func(fileID, pick, sha1 string, size int64, sourceID int, _ string, dir string, targetID int, _ string, name string) (string, error) {
		f.transfers.Add(1)
		names <- name
		return "big-" + pick, nil
	})
	done := make(chan string, 2)
	f.controller.preTransferHook = func(path string, err error) {
		if err != nil {
			t.Errorf("pretransfer err %v", err)
		}
		done <- path
	}
	response := f.get(context.Background())
	if response.Code != http.StatusFound || response.Header().Get("Location") != "https://cdn.example/big-src-pick" {
		t.Fatalf("%d %q", response.Code, response.Header().Get("Location"))
	}
	select {
	case path := <-done:
		if path != "/a/b.mkv" {
			t.Fatalf("pretransfer path %q", path)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("pretransfer did not run")
	}
	if f.infos.Load() != 0 || lists.Load() != 1 || f.transfers.Load() != 2 {
		t.Fatalf("infos=%d lists=%d transfers=%d", f.infos.Load(), lists.Load(), f.transfers.Load())
	}
	if <-names != "a.mkv" || <-names != "b.mkv" {
		t.Fatal("unexpected transfer order")
	}
	f.mu.Lock()
	next := f.redis["easy_strm:transfer_pickcode:3:/a/b.mkv"]
	_, metaB := f.redis["easy_strm:transfer_src_meta:3:/a/b.mkv"]
	f.mu.Unlock()
	if next != "big-pick-b" || !metaB {
		t.Fatalf("next=%q metaB=%v", next, metaB)
	}
	// 播放器重连再次请求：命中缓存，不再触发预秒传。
	if response := f.get(context.Background()); response.Code != http.StatusFound {
		t.Fatalf("code %d", response.Code)
	}
	select {
	case path := <-done:
		t.Fatalf("pretransfer re-triggered for %s", path)
	case <-time.After(100 * time.Millisecond):
	}
	if f.transfers.Load() != 2 || lists.Load() != 1 {
		t.Fatalf("transfers=%d lists=%d", f.transfers.Load(), lists.Load())
	}
}

func TestDirectLinkTransferFallsBackWhenDirListFails(t *testing.T) {
	f := newTransferFixture(t)
	f.controller.SetListSourceDir(func(string, int, string) ([]*driver.File, error) {
		return nil, errors.New("boom")
	})
	if response := f.get(context.Background()); response.Header().Get("Location") != "https://cdn.example/big-pick" {
		t.Fatalf("location %q", response.Header().Get("Location"))
	}
	if f.infos.Load() != 1 || f.transfers.Load() != 1 {
		t.Fatalf("infos=%d transfers=%d", f.infos.Load(), f.transfers.Load())
	}
}

func TestNextSourceFileSkipsNonVideoAndLast(t *testing.T) {
	files := []*driver.File{
		{PickCode: "3", Name: "S01E03.mkv"},
		{PickCode: "1", Name: "S01E01.mkv"},
		{PickCode: "2s", Name: "S01E02.chs.srt"},
		{PickCode: "2", Name: "S01E02.MP4"},
	}
	if next := nextSourceFile(files, "S01E01.mkv"); next == nil || next.PickCode != "2" {
		t.Fatalf("next %+v", next)
	}
	if next := nextSourceFile(files, "S01E03.mkv"); next != nil {
		t.Fatalf("expected none, got %+v", next)
	}
	if dir, name := splitSourcePath("/a/b c/x.mkv"); dir != "/a/b c" || name != "x.mkv" {
		t.Fatalf("split %q %q", dir, name)
	}
	if joinSourcePath("/", "x") != "/x" {
		t.Fatal("join root")
	}
}

func TestDirectLinkPlainAccountPrewarmsNextLink(t *testing.T) {
	f := newTransferFixture(t)
	f.controller.SetGetCloud115ByID(func(id int) (*Cloud115AccountBrief, error) {
		return &Cloud115AccountBrief{ID: id, Cookie: "big"}, nil
	})
	f.controller.SetListSourceDir(func(string, int, string) ([]*driver.File, error) { return seasonFiles(), nil })
	var picks []string
	var mu = make(chan struct{}, 1)
	mu <- struct{}{}
	f.controller.SetCachedDirectLink(func(_ context.Context, id int, _ string, pick, ua string) (string, error) {
		<-mu
		picks = append(picks, pick)
		mu <- struct{}{}
		return "https://cdn.example/" + pick, nil
	})
	done := make(chan string, 2)
	f.controller.preTransferHook = func(path string, err error) { done <- path }
	if response := f.get(context.Background()); response.Header().Get("Location") != "https://cdn.example/src-pick" {
		t.Fatalf("location %q", response.Header().Get("Location"))
	}
	select {
	case path := <-done:
		if path != "/a/b.mkv" {
			t.Fatalf("path %q", path)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("next link not prewarmed")
	}
	<-mu
	if len(picks) != 2 || picks[1] != "pick-b" || f.transfers.Load() != 0 {
		t.Fatalf("picks=%v transfers=%d", picks, f.transfers.Load())
	}
}
