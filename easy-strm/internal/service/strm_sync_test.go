package service

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"easy-strm/internal/pkg/pgtest"
)

func TestPlanCloud115StrmMatchesLegacyGenerator(t *testing.T) {
	root := "/strm/out"
	entry := PlanCloud115Strm(root, "http://nas:8082", ".strm", "/影视/电影", Cloud115StrmFile{Key: "A/a.mkv", Dir: "A", Filename: "a.mkv", Sha1: "SHA1VALUE", Account: 3})
	if entry.Path != "/strm/out/A/a.strm" || entry.Key != "A/a.mkv" {
		t.Fatalf("路径: %+v", entry)
	}
	if entry.Content != "http://nas:8082/direct-link?path=SHA1VALUE&cloud115_id=3\n" {
		t.Fatalf("SHA1 优先: %q", entry.Content)
	}
	entry = PlanCloud115Strm(root, "http://nas:8082", "", `\影视\电影`, Cloud115StrmFile{Key: "b c.mp4", Filename: "b c.mp4"})
	if entry.Path != "/strm/out/b c.strm" {
		t.Fatalf("默认扩展名: %s", entry.Path)
	}
	if entry.Content != "http://nas:8082/direct-link?path=%2F%E5%BD%B1%E8%A7%86%2F%E7%94%B5%E5%BD%B1%2Fb+c.mp4\n" {
		t.Fatalf("无 SHA1 时使用网盘全路径（反斜杠转正斜杠、QueryEscape、无账号参数）: %q", entry.Content)
	}
	entry = PlanCloud115Strm(root, "http://nas:8082", ".strm", "/x", Cloud115StrmFile{Filename: "noext"})
	if entry.Path != "/strm/out/noext.strm" {
		t.Fatalf("无扩展名文件: %s", entry.Path)
	}
}

func TestSyncCloud115StrmUnknownMode(t *testing.T) {
	if _, err := SyncCloud115Strm(context.Background(), &StrmOutput{}, Cloud115StrmSyncRequest{Mode: "weird"}); err == nil {
		t.Fatal("未知模式应报错")
	}
}

type strmSyncHarness struct {
	t     *testing.T
	db    *sql.DB
	root  string
	run   int
	saved map[string]string
	open  []*StrmOutput
}

func newStrmSyncHarness(t *testing.T) *strmSyncHarness {
	t.Helper()
	database := pgtest.Start(t)
	root, err := NormalizeStrmOutputPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := &strmSyncHarness{t: t, db: database, root: root, saved: map[string]string{}}
	t.Cleanup(h.closeAll)
	return h
}

func (h *strmSyncHarness) closeAll() {
	for _, output := range h.open {
		output.Store.Close()
	}
	h.open = nil
}

// output 先释放之前打开的输出（目录共享锁），再打开新的一次运行；清空目录需要独占锁。
func (h *strmSyncHarness) output(owner string, full bool) *StrmOutput {
	h.t.Helper()
	h.closeAll()
	return h.extra(owner, full)
}

// extra 在保留已打开输出的情况下再打开一个（模拟并发的另一个 owner）。
func (h *strmSyncHarness) extra(owner string, full bool) *StrmOutput {
	h.t.Helper()
	h.run++
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	output, err := waitStrmOutput(ctx, h.db, h.root, owner, "run-"+owner+"-"+string(rune('a'+h.run)), nil, full)
	if err != nil {
		h.t.Fatal(err)
	}
	h.open = append(h.open, output)
	return output
}

func (h *strmSyncHarness) read(rel string) string {
	h.t.Helper()
	data, err := os.ReadFile(filepath.Join(h.root, rel))
	if err != nil {
		return ""
	}
	return string(data)
}

func (h *strmSyncHarness) states(owner, state string) int {
	h.t.Helper()
	var n int
	if err := h.db.QueryRow(`SELECT count(*) FROM t_strm_export_state WHERE owner_key=$1 AND state=$2`, owner, state).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

func (h *strmSyncHarness) request(mode Cloud115StrmSyncMode, files ...Cloud115StrmFile) Cloud115StrmSyncRequest {
	return Cloud115StrmSyncRequest{Mode: mode, Root: h.root, ServerURL: "http://nas", CloudBase: "/影视", Extension: ".strm", Files: files,
		Record: func(file Cloud115StrmFile, localPath string) error { h.saved[file.Key] = localPath; return nil }}
}

func video(key, sha string) Cloud115StrmFile {
	dir, name := filepath.Split(key)
	return Cloud115StrmFile{Key: key, Dir: strings.TrimSuffix(dir, "/"), Filename: name, Name: name, Sha1: sha, Account: 1}
}

// TestSyncCloud115StrmModes 覆盖普通 STRM 四种模式的新增、更新、删除与归属冲突。
func TestSyncCloud115StrmModes(t *testing.T) {
	h := newStrmSyncHarness(t)
	ctx := context.Background()
	owner := "cloud115:1"

	// 全量（保留）：新增两个文件，登记清单。
	out := h.output(owner, true)
	result, err := SyncCloud115Strm(ctx, out, h.request(StrmModeFull, video("电影/a.mkv", "A1"), video("电影/b.mkv", "B1")))
	if err != nil || result.Written != 2 || result.Failed != 0 || out.Added != 2 {
		t.Fatalf("全量新增: %+v added=%d err=%v", result, out.Added, err)
	}
	if got := h.read("电影/a.strm"); got != "http://nas/direct-link?path=A1&cloud115_id=1\n" {
		t.Fatalf("内容: %q", got)
	}
	if h.states(owner, "active") != 2 || h.saved["电影/b.mkv"] != filepath.Join(h.root, "电影/b.strm") {
		t.Fatalf("清单/记录未登记: %v", h.saved)
	}

	// 全量再次执行：一个内容变化（更新）、一个不变（跳过），外来文件保留。
	if err := os.WriteFile(filepath.Join(h.root, "电影", "a.srt"), []byte("字幕"), 0644); err != nil {
		t.Fatal(err)
	}
	out = h.output(owner, true)
	if _, err = SyncCloud115Strm(ctx, out, h.request(StrmModeFull, video("电影/a.mkv", "A1"), video("电影/b.mkv", "B2"))); err != nil {
		t.Fatal(err)
	}
	if out.Updated != 1 || out.Skipped != 1 || out.Added != 0 || h.read("电影/b.strm") != "http://nas/direct-link?path=B2&cloud115_id=1\n" || h.read("电影/a.srt") == "" {
		t.Fatalf("全量更新: added=%d updated=%d skipped=%d", out.Added, out.Updated, out.Skipped)
	}

	// 整理后生成：语义同全量保留，只写不删。
	out = h.output(owner, true)
	if result, err = SyncCloud115Strm(ctx, out, h.request(StrmModeOrganize, video("电影/c.mkv", "C1"))); err != nil || result.Written != 1 || result.Removed != 0 {
		t.Fatalf("整理后生成: %+v %v", result, err)
	}
	if h.read("电影/a.strm") == "" || h.read("电影/c.strm") == "" {
		t.Fatal("整理后生成不应删除已有文件")
	}

	// 分享 STRM 占用的路径：普通 STRM 写入记为失败与冲突，返回汇总错误，不覆盖。
	share := h.output("share:default", false)
	if _, err = share.Publish(ctx, StrmEntry{Key: "share-x", Path: filepath.Join(h.root, "电影", "x.strm"), Content: "http://nas/share-strm/1\n", Playback: "1"}); err != nil {
		t.Fatal(err)
	}
	out = h.output(owner, true)
	result, err = SyncCloud115Strm(ctx, out, h.request(StrmModeFull, video("电影/a.mkv", "A1"), video("电影/x.mkv", "X1")))
	if err == nil || err.Error() != "生成结束：成功1，失败1" || result.Failed != 1 || out.Conflicts != 1 {
		t.Fatalf("归属冲突: %+v conflicts=%d err=%v", result, out.Conflicts, err)
	}
	if h.read("电影/x.strm") != "http://nas/share-strm/1\n" {
		t.Fatal("分享 STRM 被普通 STRM 覆盖")
	}

	// 增量：登记记录指向其他归属的文件时与旧实现一致——报归属冲突并中止，不删除该文件。
	out = h.output(owner, true)
	req := h.request(StrmModeIncremental, video("电影/a.mkv", "A1"))
	req.Existing = []StrmRecord{{Key: "电影/x.mkv", LocalPath: filepath.Join(h.root, "电影/x.strm")}}
	if _, err = SyncCloud115Strm(ctx, out, req); err == nil || !strings.Contains(err.Error(), "归属冲突") || h.read("电影/x.strm") == "" {
		t.Fatalf("跨归属记录应中止且保留文件: %v", err)
	}

	// 增量：删除网盘已不存在的本配置文件（调用 Forget），未登记归属的文件保留，再写入全部视频。
	if err := os.WriteFile(filepath.Join(h.root, "电影", "y.strm"), []byte("手工\n"), 0644); err != nil {
		t.Fatal(err)
	}
	forgotten := []string{}
	out = h.output(owner, true)
	req = h.request(StrmModeIncremental, video("电影/a.mkv", "A1"), video("电影/d.mkv", "D1"))
	req.Existing = []StrmRecord{
		{Key: "电影/a.mkv", LocalPath: filepath.Join(h.root, "电影/a.strm")},
		{Key: "电影/b.mkv", LocalPath: filepath.Join(h.root, "电影/b.strm")},
		{Key: "电影/y.mkv", LocalPath: filepath.Join(h.root, "电影/y.strm")},
	}
	req.Forget = func(record StrmRecord) error { forgotten = append(forgotten, record.Key); return nil }
	result, err = SyncCloud115Strm(ctx, out, req)
	if err != nil || result.Removed != 1 || result.Written != 2 || len(forgotten) != 1 || forgotten[0] != "电影/b.mkv" {
		t.Fatalf("增量: %+v forgotten=%v err=%v", result, forgotten, err)
	}
	if h.read("电影/b.strm") != "" || h.read("电影/d.strm") == "" || h.read("电影/x.strm") == "" || h.read("电影/y.strm") == "" {
		t.Fatal("增量删除/新增结果不对，或删除了未归属本配置的文件")
	}

	// 全量先清空：清空目录全部内容（含外来字幕和分享 STRM），再写入。
	out = h.output(owner, true)
	if result, err = SyncCloud115Strm(ctx, out, h.request(StrmModeFullClear, video("电影/a.mkv", "A1"))); err != nil || result.Written != 1 {
		t.Fatalf("先清空: %+v %v", result, err)
	}
	if h.read("电影/a.srt") != "" || h.read("电影/d.strm") != "" || h.read("电影/x.strm") != "" || h.read("电影/a.strm") == "" {
		t.Fatal("先清空模式应只剩本次写入的文件")
	}

	// 取消：开始前取消返回错误；进行中取消返回已完成部分且不报错。
	out = h.output(owner, true)
	req = h.request(StrmModeFull, video("电影/a.mkv", "A1"))
	req.Cancelled = func() bool { return true }
	if _, err = SyncCloud115Strm(ctx, out, req); !errors.Is(err, ErrStrmSyncCancelled) {
		t.Fatalf("开始前取消: %v", err)
	}
	calls := 0
	req = h.request(StrmModeFull, video("电影/a.mkv", "A1"), video("电影/e.mkv", "E1"))
	req.Cancelled = func() bool { calls++; return calls > 2 }
	if result, err = SyncCloud115Strm(ctx, out, req); err != nil || !result.Cancelled || result.Written != 1 {
		t.Fatalf("进行中取消: %+v %v", result, err)
	}
}

// TestShareStrmPublishAndReconcile 覆盖分享 STRM 经公共模块的新增、更新、跳过、对账与删除。
func TestShareStrmPublishAndReconcile(t *testing.T) {
	h := newStrmSyncHarness(t)
	ctx := context.Background()
	owner := "share:default"
	entry := func(key, id string) StrmEntry {
		return StrmEntry{Key: key, Path: filepath.Join(h.root, key+".strm"), Content: "http://nas/share-strm/" + id + "\n", Mapping: `{"id":"` + id + `"}`, Playback: id}
	}

	out := h.output(owner, true)
	for _, e := range []StrmEntry{entry("剧/s01e01", "1"), entry("剧/s01e02", "2"), entry("电影/m", "3")} {
		if _, err := out.Publish(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	if unseen, err := out.Reconcile(ctx); err != nil || unseen != 0 || out.Added != 3 {
		t.Fatalf("首次全量: unseen=%d added=%d err=%v", unseen, out.Added, err)
	}

	// 第二次全量：e01 不变、e02 播放映射变化、电影未出现 → 对账标记 stale，文件保留。
	out = h.output(owner, true)
	if _, err := out.Publish(ctx, entry("剧/s01e01", "1")); err != nil {
		t.Fatal(err)
	}
	if changed, err := out.Publish(ctx, entry("剧/s01e02", "22")); err != nil || !changed {
		t.Fatalf("更新: %v %v", changed, err)
	}
	unseen, err := out.Reconcile(ctx)
	if err != nil || unseen != 1 || out.Skipped != 1 || out.Updated != 1 {
		t.Fatalf("对账: unseen=%d skipped=%d updated=%d err=%v", unseen, out.Skipped, out.Updated, err)
	}
	if h.states(owner, "stale") != 1 || h.states(owner, "active") != 2 || h.read("电影/m.strm") == "" {
		t.Fatal("对账只标记未见清单为 stale，不删除文件")
	}

	// 普通 STRM 不能删除分享文件；分享 owner 自己可以删除并清理记录。
	normal := h.extra("cloud115:9", false)
	if removed, err := normal.RemoveOwned(ctx, "电影/m", filepath.Join(h.root, "电影/m.strm"), nil); removed || err == nil {
		t.Fatalf("跨 owner 删除应被拒绝: removed=%v err=%v", removed, err)
	}
	forgot := false
	if removed, err := out.RemoveOwned(ctx, "电影/m", filepath.Join(h.root, "电影/m.strm"), func() error { forgot = true; return nil }); !removed || err != nil || !forgot {
		t.Fatalf("本 owner 删除: removed=%v forgot=%v err=%v", removed, forgot, err)
	}
	if h.read("电影/m.strm") != "" {
		t.Fatal("文件未删除")
	}
	// 未登记的文件不被删除。
	stray := filepath.Join(h.root, "stray.strm")
	if err := os.WriteFile(stray, []byte("x\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if removed, err := out.RemoveOwned(ctx, "stray", stray, nil); removed || err != nil {
		t.Fatalf("未登记文件应保留: %v %v", removed, err)
	}
}
