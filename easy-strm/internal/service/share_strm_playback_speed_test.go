package service

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"easy-strm/internal/dao"
	"easy-strm/internal/domain"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
)

func useShareSpeedRedis(t *testing.T) *redis.Client {
	t.Helper()
	previous := dao.GetGlobalRedisClient()
	mini := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mini.Addr()})
	dao.InitTaskRedisDAO(client)
	t.Cleanup(func() { dao.InitTaskRedisDAO(previous); client.Close() })
	return client
}

// 已缓存 PickCode 时直接取链，不再访问 115 目录（不建目录、不列目录）。
func TestShareStrmPlaybackCachedPickSkipsDirectoryWalk(t *testing.T) {
	useShareSpeedRedis(t)
	service, _, client := strmFixture(t)
	client.present = true
	counter := &shareLinkDirectoryCounter{Cloud115Client: client}
	service.client = counter
	if _, err := service.Playback(context.Background(), "entry", "Player/1"); err != nil {
		t.Fatal(err)
	}
	if counter.mkdir.Load() != 1 || counter.list.Load() != 1 {
		t.Fatalf("cold path mkdir=%d list=%d", counter.mkdir.Load(), counter.list.Load())
	}
	// 清掉内存直链缓存，模拟直链过期后的再次播放。
	service.playbackLinks = newPlaybackLinkCache()
	if _, err := service.Playback(context.Background(), "entry", "Player/1"); err != nil {
		t.Fatal(err)
	}
	if counter.mkdir.Load() != 1 || counter.list.Load() != 1 {
		t.Fatalf("warm path touched 115 directory: mkdir=%d list=%d", counter.mkdir.Load(), counter.list.Load())
	}
}

// 缓存的 PickCode 取链失败（文件已删）时清缓存并重新定位一次。
func TestShareStrmPlaybackStaleCachedPickRelocates(t *testing.T) {
	rdb := useShareSpeedRedis(t)
	service, _, client := strmFixture(t)
	client.present = true
	snapshot, err := service.playbackSnapshot(context.Background(), "entry")
	if err != nil {
		t.Fatal(err)
	}
	snapshot.config.TransferPath = "/播放"
	key := shareTransferPickCodeKey(snapshot)
	rdb.Set(context.Background(), key, "stale", 0)
	var picks []string
	service.SetPlaybackDirectLink(func(_ context.Context, pick string, _ int, _ string, _ string) (string, error) {
		picks = append(picks, pick)
		if pick == "stale" {
			return "", errors.New("文件不存在")
		}
		return "https://cdn.example/video?t=4102444800", nil
	})
	if _, err := service.Playback(context.Background(), "entry", "Player/1"); err != nil {
		t.Fatal(err)
	}
	if len(picks) != 2 || picks[0] != "stale" || picks[1] != "saved" {
		t.Fatalf("picks = %v", picks)
	}
	if got, _ := rdb.Get(context.Background(), key).Result(); got != "saved" {
		t.Fatalf("pick cache = %q, want saved", got)
	}
}

type shareDirMakerClient struct {
	Cloud115Client
	mkdirAll, mkdir atomic.Int32
	mkdirErr        error
}

func (c *shareDirMakerClient) MkdirAll115(string, int, string) (string, error) {
	c.mkdirAll.Add(1)
	return "all", nil
}

func (c *shareDirMakerClient) Mkdir115(parent, name string, _ int, _ string) (string, error) {
	c.mkdir.Add(1)
	if c.mkdirErr != nil {
		return "", c.mkdirErr
	}
	return parent + "/" + name, nil
}

// 转存根目录只逐级定位一次，新映射目录直接在根目录下新建，目录 CID 进缓存。
func TestShareTransferDirCachesRootAndCreatesChildDirectly(t *testing.T) {
	useShareSpeedRedis(t)
	service, _, _ := strmFixture(t)
	client := &shareDirMakerClient{}
	account := &domain.Cloud115{ID: 7}
	ctx := context.Background()
	first, err := service.ensureTransferDir(ctx, client, account, "/播放/a")
	if err != nil || first != "all/a" {
		t.Fatalf("first = %q, %v", first, err)
	}
	second, err := service.ensureTransferDir(ctx, client, account, "/播放/b")
	if err != nil || second != "all/b" {
		t.Fatalf("second = %q, %v", second, err)
	}
	again, err := service.ensureTransferDir(ctx, client, account, "/播放/a")
	if err != nil || again != "all/a" {
		t.Fatalf("again = %q, %v", again, err)
	}
	if client.mkdirAll.Load() != 1 || client.mkdir.Load() != 2 {
		t.Fatalf("mkdirAll=%d mkdir=%d", client.mkdirAll.Load(), client.mkdir.Load())
	}
}

// 直接新建失败（例如目录已存在）时回退逐级定位。
func TestShareTransferDirFallsBackWhenMkdirFails(t *testing.T) {
	useShareSpeedRedis(t)
	service, _, _ := strmFixture(t)
	client := &shareDirMakerClient{mkdirErr: errors.New("目录已存在")}
	cid, err := service.ensureTransferDir(context.Background(), client, &domain.Cloud115{ID: 7}, "/播放/a")
	if err != nil || cid != "all" || client.mkdirAll.Load() != 2 {
		t.Fatalf("cid=%q err=%v mkdirAll=%d", cid, err, client.mkdirAll.Load())
	}
}

// 没有 Redis 时行为与原来一致：每次逐级定位。
func TestShareTransferDirWithoutRedis(t *testing.T) {
	previous := dao.GetGlobalRedisClient()
	dao.InitTaskRedisDAO(nil)
	t.Cleanup(func() { dao.InitTaskRedisDAO(previous) })
	service, _, _ := strmFixture(t)
	client := &shareDirMakerClient{}
	if _, err := service.ensureTransferDir(context.Background(), client, &domain.Cloud115{ID: 7}, "/播放/a"); err != nil {
		t.Fatal(err)
	}
	if client.mkdirAll.Load() != 1 || client.mkdir.Load() != 1 {
		t.Fatalf("mkdirAll=%d mkdir=%d", client.mkdirAll.Load(), client.mkdir.Load())
	}
}
