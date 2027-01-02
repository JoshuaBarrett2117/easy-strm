package service

import (
	"context"
	"easy-strm/internal/domain"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestParseSubtitleExtensions(t *testing.T) {
	def := ParseSubtitleExtensions("")
	for _, ext := range DefaultSubtitleExtensions {
		if !def[ext] {
			t.Fatalf("默认列表缺少 %s", ext)
		}
	}
	custom := ParseSubtitleExtensions(" SRT, .ass ;vtt ")
	if len(custom) != 3 || !custom[".srt"] || !custom[".ass"] || !custom[".vtt"] {
		t.Fatalf("自定义列表解析错误: %v", custom)
	}
	if !IsSubtitleName("A.CHS.SRT", custom) || IsSubtitleName("a.sup", custom) || IsSubtitleName("a", custom) {
		t.Fatal("扩展名判断错误")
	}
}

func TestMatchVideoSubtitles(t *testing.T) {
	exts := ParseSubtitleExtensions("")
	names := []string{
		"Movie.mkv", "Movie.srt", "Movie.chs.srt", "Movie.zh-CN.ass", "movie.ENG.SUP",
		"Movie.Part2.mkv", "Movie.Part2.chs.srt", "Other.mkv", "Other.srt", "Movie.nfo", "poster.jpg", "chs.srt",
	}
	got := MatchVideoSubtitles("Movie.mkv", names, exts, behaviorVideo)
	want := []string{"Movie.chs.srt", "Movie.srt", "Movie.zh-CN.ass", "movie.ENG.SUP"}
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("多视频目录按最长前缀归属: got %v want %v", got, want)
	}
	if got := MatchVideoSubtitles("Movie.Part2.mkv", names, exts, behaviorVideo); !reflect.DeepEqual(got, []string{"Movie.Part2.chs.srt"}) {
		t.Fatalf("Part2 归属错误: %v", got)
	}
	// 单视频目录：全部字幕都归属它。
	single := []string{"The.Show.S01E01.1080p.mkv", "chs.srt", "Release.Name.zh.ass", "x.idx", "x.sub", "readme.txt"}
	if got := MatchVideoSubtitles("The.Show.S01E01.1080p.mkv", single, exts, behaviorVideo); len(got) != 4 {
		t.Fatalf("单视频目录应取全部字幕: %v", got)
	}
	// 视频名不在列表（列表滞后）时仍按自身参与匹配。
	if got := MatchVideoSubtitles("New.mkv", []string{"Old.mkv", "New.srt", "Old.srt"}, exts, behaviorVideo); !reflect.DeepEqual(got, []string{"New.srt"}) {
		t.Fatalf("视频不在列表时匹配错误: %v", got)
	}
	// 前缀需要点号分隔：Movie2.srt 不属于 Movie.mkv。
	if got := MatchVideoSubtitles("Movie.mkv", []string{"Movie.mkv", "Movie2.mkv", "Movie2.srt"}, exts, behaviorVideo); len(got) != 0 {
		t.Fatalf("非点号前缀不应匹配: %v", got)
	}
}

func TestSubtitleTargetName(t *testing.T) {
	cases := []struct{ video, strm, sub, want string }{
		{"Movie.2019.1080p.mkv", "Movie.2019.1080p", "Movie.2019.1080p.chs.srt", "Movie.2019.1080p.chs.srt"},
		{"Movie.2019.1080p.mkv", "电影 (2019)", "Movie.2019.1080p.zh-CN.forced.ass", "电影 (2019).zh-CN.forced.ass"},
		{"Movie.2019.1080p.mkv", "电影 (2019)", "movie.2019.1080p.srt", "电影 (2019).srt"},
		{"ep01.mkv", "剧名 S01E01", "Some.Release.zh.ass", "剧名 S01E01.zh.ass"},
		{"ep01.mkv", "剧名 S01E01", "chs.srt", "剧名 S01E01.chs.srt"},
		{"ep01.mkv", "剧名 S01E01", "简体.ass", "剧名 S01E01.简体.ass"},
		{"ep01.mkv", "剧名 S01E01", "Some.Release.720p.srt", "剧名 S01E01.srt"},
	}
	for _, c := range cases {
		if got := SubtitleTargetName(c.video, c.strm, c.sub); got != c.want {
			t.Errorf("%s → got %q want %q", c.sub, got, c.want)
		}
	}
}

func TestPlanVideoSubtitlesCollisionAndPairs(t *testing.T) {
	exts := ParseSubtitleExtensions("")
	names := []string{"ep01.mkv", "a.srt", "b.srt", "sub1.idx", "sub1.sub", "sub2.idx", "sub2.sub"}
	plan := PlanVideoSubtitles("ep01.mkv", "Show S01E01", names, exts, behaviorVideo)
	want := map[string]string{
		"a.srt": "Show S01E01.srt", "b.srt": "Show S01E01.2.srt",
		"sub1.idx": "Show S01E01.idx", "sub1.sub": "Show S01E01.sub",
		"sub2.idx": "Show S01E01.2.idx", "sub2.sub": "Show S01E01.2.sub",
	}
	if !reflect.DeepEqual(plan, want) {
		t.Fatalf("冲突改名/配对错误:\n got %v\nwant %v", plan, want)
	}
}

func TestStrmSidecarSubtitles(t *testing.T) {
	exts := ParseSubtitleExtensions("")
	names := []string{"Movie.strm", "Movie.srt", "Movie.chs.ass", "Movie.Part2.strm", "Movie.Part2.chs.srt", "Movie.nfo", "Other.srt"}
	got := StrmSidecarSubtitles("/x/Movie.strm", names, exts)
	if !reflect.DeepEqual(got, []string{"Movie.chs.ass", "Movie.srt"}) {
		t.Fatalf("伴生字幕识别错误: %v", got)
	}
	// STRM 本身已删除（不在列表）时仍按其名字识别。
	if got := StrmSidecarSubtitles("/x/Movie.Part2.strm", names[:3], exts); len(got) != 0 {
		t.Fatalf("不应把 Movie.* 当作 Part2 的字幕: %v", got)
	}
}

func TestRemoveAndMoveStrmSubtitles(t *testing.T) {
	dir := t.TempDir()
	write := func(name string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"A.strm", "A.chs.srt", "A.Part2.strm", "A.Part2.srt", "B.strm"} {
		write(name)
	}
	_ = os.MkdirAll(filepath.Join(dir, "new"), 0755)
	if n := MoveStrmSubtitles(filepath.Join(dir, "A.strm"), filepath.Join(dir, "new", "C.strm")); n != 1 {
		t.Fatalf("移动数量: %d", n)
	}
	if _, err := os.Stat(filepath.Join(dir, "new", "C.chs.srt")); err != nil {
		t.Fatal("字幕应随 STRM 改名移动")
	}
	if n := RemoveStrmSubtitles(filepath.Join(dir, "A.Part2.strm")); n != 1 {
		t.Fatalf("删除数量: %d", n)
	}
	if _, err := os.Stat(filepath.Join(dir, "A.Part2.srt")); !os.IsNotExist(err) {
		t.Fatal("Part2 字幕应删除")
	}
}

type fakeSubtitleRemote struct {
	mu        sync.Mutex
	files     []SubtitleRemoteFile
	lists     int
	downloads []string
	fail      map[string]error
	settings  map[string]string
}

func (f *fakeSubtitleRemote) deps() SubtitleSyncDeps {
	return SubtitleSyncDeps{
		Cookie: func(context.Context, int) (string, error) { return "UID=1", nil },
		List: func(_ context.Context, dir string, _ int, _ string) ([]SubtitleRemoteFile, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.lists++
			return f.files, nil
		},
		Download: func(_ context.Context, pick, target string, _ int64, _ int, _ string) (int64, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			if err := f.fail[pick]; err != nil {
				delete(f.fail, pick)
				return 0, err
			}
			f.downloads = append(f.downloads, pick)
			body := strings.Repeat("x", int(f.size(pick)))
			return int64(len(body)), os.WriteFile(target, []byte(body), 0644)
		},
		Settings: func(_ context.Context, keys ...string) (map[string]string, error) {
			out := map[string]string{}
			for _, k := range keys {
				if v, ok := f.settings[k]; ok {
					out[k] = v
				}
			}
			return out, nil
		},
	}
}

func (f *fakeSubtitleRemote) size(pick string) int64 {
	for _, file := range f.files {
		if file.PickCode == pick {
			return file.Size
		}
	}
	return 0
}

func fastSyncer(deps SubtitleSyncDeps) *SubtitleSyncer {
	s := NewSubtitleSyncer(deps)
	s.callInterval, s.playbackQuiet, s.playbackWait, s.rateBackoff = time.Millisecond, time.Millisecond, 10*time.Millisecond, time.Millisecond
	return s
}

func TestSubtitleSyncerProcess(t *testing.T) {
	dir := t.TempDir()
	strm := filepath.Join(dir, "电影 (2019).strm")
	if err := os.WriteFile(strm, []byte("http://nas/direct-link?path=x\n"), 0644); err != nil {
		t.Fatal(err)
	}
	remote := &fakeSubtitleRemote{files: []SubtitleRemoteFile{
		{Name: "Movie.2019.mkv", PickCode: "v", Size: 1 << 30},
		{Name: "Movie.2019.chs.srt", PickCode: "s1", Size: 10},
		{Name: "Movie.2019.eng.ass", PickCode: "s2", Size: 12},
		{Name: "Other.mkv", PickCode: "o", Size: 5},
		{Name: "Other.srt", PickCode: "os", Size: 5},
	}, settings: map[string]string{}}
	s := fastSyncer(remote.deps())
	job := SubtitleJob{ConfigID: 7, Account: 2, CloudDir: "/影视/电影", Video: "Movie.2019.mkv", StrmPath: strm, Source: "test"}
	res := s.Process(context.Background(), job)
	if res.Matched != 2 || res.Downloaded != 2 || res.Failed != 0 {
		t.Fatalf("首次同步: %+v", res)
	}
	for _, name := range []string{"电影 (2019).chs.srt", "电影 (2019).eng.ass"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("缺少 %s", name)
		}
	}
	// 再次执行：大小一致跳过，且目录列表命中缓存。
	res = s.Process(context.Background(), job)
	if res.Skipped != 2 || res.Downloaded != 0 || remote.lists != 1 {
		t.Fatalf("重复同步应跳过: %+v lists=%d", res, remote.lists)
	}
	// 下载失败只计失败，不报错；限流错误退避后重试一次成功。
	_ = os.Remove(filepath.Join(dir, "电影 (2019).chs.srt"))
	_ = os.Remove(filepath.Join(dir, "电影 (2019).eng.ass"))
	remote.fail = map[string]error{"s1": errors.New("boom"), "s2": errors.New("操作过于频繁")}
	res = s.Process(context.Background(), job)
	if res.Failed != 1 || res.Downloaded != 1 {
		t.Fatalf("失败/限流重试: %+v", res)
	}
	// 输出关闭字幕同步。
	remote.settings[SubtitleSyncKey(7)] = "false"
	if res = s.Process(context.Background(), job); !res.Disabled {
		t.Fatalf("关闭后不应同步: %+v", res)
	}
	// STRM 不存在时跳过。
	delete(remote.settings, SubtitleSyncKey(7))
	job.StrmPath = filepath.Join(dir, "missing.strm")
	if res = s.Process(context.Background(), job); res.Matched != 0 || res.Downloaded != 0 {
		t.Fatalf("STRM 不存在应跳过: %+v", res)
	}
}

func TestSubtitleSyncerQueue(t *testing.T) {
	dir := t.TempDir()
	remote := &fakeSubtitleRemote{settings: map[string]string{}}
	for i, name := range []string{"a", "b", "c"} {
		strm := filepath.Join(dir, name+".strm")
		_ = os.WriteFile(strm, []byte("x\n"), 0644)
		remote.files = append(remote.files, SubtitleRemoteFile{Name: name + ".mkv", PickCode: "v" + name, Size: 100}, SubtitleRemoteFile{Name: name + ".srt", PickCode: "s" + name, Size: int64(3 + i)})
	}
	s := fastSyncer(remote.deps())
	if s.Enqueue(SubtitleJob{Account: 1, Video: "a.mkv"}) {
		t.Fatal("缺少 STRM 路径不应入队")
	}
	s.Start(2)
	for _, name := range []string{"a", "b", "c"} {
		s.Enqueue(SubtitleJob{Account: 1, CloudDir: "/d", Video: name + ".mkv", StrmPath: filepath.Join(dir, name+".strm")})
	}
	s.Wait()
	if len(remote.downloads) != 3 || remote.lists != 1 {
		t.Fatalf("队列执行: downloads=%v lists=%d", remote.downloads, remote.lists)
	}
}

func TestSubtitleSyncerYieldsToPlayback(t *testing.T) {
	s := fastSyncer(SubtitleSyncDeps{})
	s.playbackQuiet, s.playbackWait = 80*time.Millisecond, time.Second
	NotePlaybackActivity()
	start := time.Now()
	if err := s.acquire(context.Background()); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) < 60*time.Millisecond {
		t.Fatal("最近有播放时应先让路")
	}
	// 让路有上限，不会无限等待。
	s.playbackQuiet, s.playbackWait = time.Hour, 50*time.Millisecond
	NotePlaybackActivity()
	start = time.Now()
	_ = s.acquire(context.Background())
	if time.Since(start) > 500*time.Millisecond {
		t.Fatal("让路超过上限")
	}
	lastPlaybackActivity.Store(0)
}

// TestSyncCloud115StrmCreatedOnlyForNew 只有本次新建的 STRM 触发字幕排队；更新/跳过/先清空重建不触发；
// 增量删除 STRM 时同时删除它的伴生字幕。
func TestSyncCloud115StrmCreatedOnlyForNew(t *testing.T) {
	h := newStrmSyncHarness(t)
	ctx := context.Background()
	owner := "cloud115:1"
	created := []string{}
	withCreated := func(req Cloud115StrmSyncRequest) Cloud115StrmSyncRequest {
		req.Created = func(file Cloud115StrmFile, strmPath string) {
			if strmPath != filepath.Join(h.root, strings.TrimSuffix(file.Key, filepath.Ext(file.Key))+".strm") {
				t.Errorf("STRM 路径不对: %s", strmPath)
			}
			created = append(created, file.Key)
		}
		return req
	}
	out := h.output(owner, true)
	if _, err := SyncCloud115Strm(ctx, out, withCreated(h.request(StrmModeFull, video("电影/a.mkv", "A1"), video("电影/b.mkv", "B1")))); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(created, []string{"电影/a.mkv", "电影/b.mkv"}) {
		t.Fatalf("首次全量应全部排队: %v", created)
	}
	created = nil
	out = h.output(owner, true)
	if _, err := SyncCloud115Strm(ctx, out, withCreated(h.request(StrmModeFull, video("电影/a.mkv", "A1"), video("电影/b.mkv", "B2")))); err != nil {
		t.Fatal(err)
	}
	if len(created) != 0 {
		t.Fatalf("更新/跳过不应排队: %v", created)
	}
	for _, name := range []string{"b.chs.srt", "a.srt"} {
		if err := os.WriteFile(filepath.Join(h.root, "电影", name), []byte("1"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	out = h.output(owner, true)
	req := withCreated(h.request(StrmModeIncremental, video("电影/a.mkv", "A1"), video("电影/d.mkv", "D1")))
	req.Existing = []StrmRecord{{Key: "电影/a.mkv", LocalPath: filepath.Join(h.root, "电影/a.strm")}, {Key: "电影/b.mkv", LocalPath: filepath.Join(h.root, "电影/b.strm")}}
	if _, err := SyncCloud115Strm(ctx, out, req); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(created, []string{"电影/d.mkv"}) {
		t.Fatalf("增量只应排队新文件: %v", created)
	}
	if h.read("电影/b.chs.srt") != "" || h.read("电影/a.srt") == "" {
		t.Fatal("删除 b.strm 应同时删除 b 的字幕，保留 a 的字幕")
	}
	created = nil
	out = h.output(owner, true)
	if _, err := SyncCloud115Strm(ctx, out, withCreated(h.request(StrmModeFullClear, video("电影/a.mkv", "A1")))); err != nil {
		t.Fatal(err)
	}
	if len(created) != 0 {
		t.Fatalf("先清空重建不应补拉字幕: %v", created)
	}
}

func captureSubtitleJobs(t *testing.T) *[]SubtitleJob {
	t.Helper()
	jobs := []SubtitleJob{}
	previous := enqueueStrmSubtitles
	enqueueStrmSubtitles = func(job SubtitleJob) { jobs = append(jobs, job) }
	t.Cleanup(func() { enqueueStrmSubtitles = previous })
	return &jobs
}

// 行为同步：新到达的视频生成 STRM 后排队字幕；改名时伴生字幕随 STRM 改名；已有 STRM 不重复排队。
func TestBehaviorNewStrmQueuesSubtitlesAndMovesSidecars(t *testing.T) {
	jobs := captureSubtitleJobs(t)
	service, _, remote, rootPath := arriveFixture(t)
	runEvents(t, service, remote, domain.BehaviorEvent{ID: 11, Type: 6, FileID: "900", ParentID: "120", Name: "Ep1.mkv"})
	target := filepath.Join(rootPath, "国产剧", "某剧 (2026)", "Ep1.strm")
	want := SubtitleJob{ConfigID: 1, Account: 2, CloudDir: "/影视资源/国产剧/某剧 (2026)", Video: "Ep1.mkv", StrmPath: target, Source: "behavior"}
	if len(*jobs) != 1 || (*jobs)[0] != want {
		t.Fatalf("字幕排队: %+v", *jobs)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(target), "Ep1.chs.srt"), []byte("1"), 0644); err != nil {
		t.Fatal(err)
	}
	remote.listings["120"] = BehaviorListing{Ancestors: remote.listings["120"].Ancestors, Nodes: []BehaviorNode{{ID: "900", ParentID: "120", Name: "Ep01.mkv", SHA1: "ABC"}}, Count: 1}
	runEvents(t, service, remote, domain.BehaviorEvent{ID: 12, Type: 24, FileID: "900", ParentID: "120", Name: "Ep01.mkv"})
	if _, err := os.Stat(filepath.Join(filepath.Dir(target), "Ep01.chs.srt")); err != nil {
		t.Fatalf("字幕未随 STRM 改名: %v", err)
	}
	if len(*jobs) != 1 {
		t.Fatalf("改名不应重新排队: %+v", *jobs)
	}
}

// 分享来源：按路径逐级定位分享目录（目录 ID 缓存），字幕按 STRM 名改名下载。
func TestSubtitleSyncerShareSource(t *testing.T) {
	dir := t.TempDir()
	strm := filepath.Join(dir, "熙娣想聊 S01E10.strm")
	_ = os.WriteFile(strm, []byte("x\n"), 0644)
	tree := map[string][]SubtitleShareEntry{
		"0":  {{ID: "10", Name: "综艺", IsDir: true}, {ID: "f0", Name: "readme.txt"}},
		"10": {{ID: "20", Name: "熙娣想聊 (2021)", IsDir: true}},
		"20": {{ID: "30", Name: "Season 1", IsDir: true}},
		"30": {{ID: "v10", Name: "ep10.mkv", Size: 1 << 30}, {ID: "s10", Name: "ep10.chs.srt", Size: 7}, {ID: "v09", Name: "ep09.mkv"}, {ID: "s09", Name: "ep09.srt", Size: 3}},
	}
	calls := map[string]int{}
	downloaded := []string{}
	var mu sync.Mutex
	deps := SubtitleSyncDeps{
		Cookie: func(context.Context, int) (string, error) { return "UID=1", nil },
		ShareList: func(_ context.Context, code, pw, dirID string, offset int) ([]SubtitleShareEntry, int, error) {
			mu.Lock()
			defer mu.Unlock()
			if code != "abc" || pw != "pw" {
				return nil, 0, errors.New("bad share")
			}
			calls[dirID]++
			entries := tree[dirID]
			// 每页 2 条，覆盖分页。
			end := offset + 2
			if end > len(entries) {
				end = len(entries)
			}
			return entries[offset:end], len(entries), nil
		},
		ShareDownload: func(_ context.Context, code, pw, fileID, target string, _ int64, account int, _ string) (int64, error) {
			downloaded = append(downloaded, fileID)
			return 7, os.WriteFile(target, []byte("1234567"), 0644)
		},
	}
	s := fastSyncer(deps)
	job := SubtitleJob{ConfigID: ShareSubtitleConfigID, Account: 3, CloudDir: "综艺/熙娣想聊 (2021)/Season 1", Video: "ep10.mkv", StrmPath: strm, Source: "share", ShareCode: "abc", SharePassword: "pw"}
	res := s.Process(context.Background(), job)
	if res.Downloaded != 1 || !reflect.DeepEqual(downloaded, []string{"s10"}) {
		t.Fatalf("分享字幕: %+v %v", res, downloaded)
	}
	if _, err := os.Stat(filepath.Join(dir, "熙娣想聊 S01E10.chs.srt")); err != nil {
		t.Fatal("分享字幕应按 STRM 名落盘")
	}
	if calls["30"] != 2 || calls["0"] != 1 {
		t.Fatalf("分页/逐级定位次数: %v", calls)
	}
	// 同季另一集：目录 ID 与目录列表都命中缓存，不再请求。
	strm9 := filepath.Join(dir, "熙娣想聊 S01E09.strm")
	_ = os.WriteFile(strm9, []byte("x\n"), 0644)
	job.Video, job.StrmPath = "ep09.mkv", strm9
	if res = s.Process(context.Background(), job); res.Downloaded != 1 || calls["30"] != 2 || calls["0"] != 1 {
		t.Fatalf("缓存未命中: %+v %v", res, calls)
	}
	// 目录不存在：失败计数，不报错。
	job.CloudDir, job.StrmPath = "综艺/不存在", strm
	_ = os.Remove(filepath.Join(dir, "熙娣想聊 S01E10.chs.srt"))
	if res = s.Process(context.Background(), job); res.Failed != 1 {
		t.Fatalf("缺失目录: %+v", res)
	}
}
