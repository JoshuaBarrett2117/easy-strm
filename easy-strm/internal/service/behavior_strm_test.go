package service

import (
	"context"
	"easy-strm/internal/domain"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	behaviorTestSHA1   = "0123456789abcdef0123456789abcdef01234567"
	behaviorLegacyLine = "http://es/direct-link?path=0123456789ABCDEF0123456789ABCDEF01234567&cloud115_id=2\n"
	behaviorPathLine   = "http://es/direct-link?path=%2Fmedia%2Fold%2FA.mkv&cloud115_id=2\n"
)

func TestBuildCloud115StrmContentUsesCloudPath(t *testing.T) {
	const base = "https://es/prefix/direct-link?path=%2F%E5%89%A7%2FA+B%2B%26%23%3F%25.mkv"
	for _, tc := range []struct {
		account int
		want    string
	}{
		{2, base + "&cloud115_id=2\n"},
		{0, base + "\n"},
		{-1, base + "\n"},
	} {
		for _, hash := range []string{behaviorTestSHA1, "ABC", ""} {
			if got := BuildCloud115StrmContent("https://es/prefix///", "\\剧\\A B+&#?%.mkv", hash, tc.account); got != tc.want {
				t.Errorf("账号 %d，SHA1 %q，生成 %q，期望 %q", tc.account, hash, got, tc.want)
			}
		}
	}
}

type behaviorMigrationStore struct{ *fakeBehaviorSession }

func (s *behaviorMigrationStore) Tree(ctx context.Context, id string) ([]domain.BehaviorIndex, error) {
	return s.Under(ctx, s.index[id].Path)
}

// 用独立的旧版文件字节和内存索引模拟升级，所在目录 10 下有 old（11）和 new（12）。
func behaviorMigrationFixture(t *testing.T, content string) (*behaviorRun, *behaviorMigrationStore, string) {
	t.Helper()
	root := t.TempDir()
	source := filepath.Join(root, "old", "A.strm")
	if err := os.MkdirAll(filepath.Dir(source), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	store := &behaviorMigrationStore{&fakeBehaviorSession{index: map[string]*domain.BehaviorIndex{
		"11": {CloudID: 2, FileID: "11", ParentID: "10", Path: filepath.Dir(source), IsDir: true},
		"20": {CloudID: 2, FileID: "20", ParentID: "11", Path: source, SHA1: behaviorTestSHA1, Owned: true, ContentHash: behaviorHash("过期指纹")},
	}}}
	chain := []BehaviorNode{{ID: "0"}, {ID: "10", ParentID: "0", Name: "media"}}
	remote := &fakeBehaviorRemote{listings: map[string]BehaviorListing{
		"10": {Ancestors: chain},
		"11": {Ancestors: append(chain, BehaviorNode{ID: "11", ParentID: "10", Name: "old"})},
		"12": {Ancestors: append(chain, BehaviorNode{ID: "12", ParentID: "10", Name: "new"})},
	}}
	run := &behaviorRun{
		service: &BehaviorSyncService{serverURL: func() string { return "http://es/" }, remote: remote},
		store:   store, account: 2, stats: &BehaviorStats{}, changed: map[string]bool{},
		roots: []behaviorScope{{BehaviorRoot: domain.BehaviorRoot{LocalPath: root, CloudPath: "/media"}, cid: "10"}},
	}
	return run, store, source
}

func checkBehaviorStrm(t *testing.T, filename, want string) {
	t.Helper()
	data, err := os.ReadFile(filename)
	if err != nil || string(data) != want {
		t.Fatalf("%s 内容 %q，期望 %q，错误 %v", filename, data, want, err)
	}
}

func TestBehaviorLegacyStrmClaimThenMigrate(t *testing.T) {
	run, store, source := behaviorMigrationFixture(t, behaviorLegacyLine)
	delete(store.index, "20")
	event := domain.BehaviorEvent{Type: 2, FileID: "20", ParentID: "11", Name: "A.mkv", SHA1: behaviorTestSHA1}
	if err := run.handle(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	checkBehaviorStrm(t, source, behaviorLegacyLine)
	if item := store.index["20"]; !item.Owned || item.ContentHash != behaviorHash(behaviorLegacyLine) || run.stats.Generated != 0 {
		t.Fatalf("无索引时只应认领旧内容，索引 %+v，统计 %+v", item, run.stats)
	}
	event.SHA1 = ""
	if err := run.handle(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	checkBehaviorStrm(t, source, behaviorPathLine)
	if store.index["20"].ContentHash != behaviorHash(behaviorPathLine) || !run.changed[source] {
		t.Fatalf("迁移未更新指纹或刷新路径 %+v", store.index["20"])
	}
	first, err := os.Stat(source)
	if err != nil {
		t.Fatal(err)
	}
	run.changed = map[string]bool{}
	if err := run.handle(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	second, err := os.Stat(source)
	if err != nil || !os.SameFile(first, second) || len(run.changed) != 0 {
		t.Fatalf("重复同步改写了文件，错误 %v，变更 %v", err, run.changed)
	}
}

func TestBehaviorIndexedStrmStaleFingerprint(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		kind                    int
		disk, indexed, incoming string
	}{
		{"同步用节点校验", 23, behaviorLegacyLine, "", behaviorTestSHA1},
		{"同路径移动用索引校验", 6, behaviorLegacyLine, behaviorTestSHA1, ""},
		{"同路径改名用节点校验", 24, behaviorLegacyLine, "", behaviorTestSHA1},
		{"文件已替换但指纹未提交", 2, behaviorPathLine, behaviorTestSHA1, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run, store, source := behaviorMigrationFixture(t, tc.disk)
			store.index["20"].SHA1 = tc.indexed
			event := domain.BehaviorEvent{Type: tc.kind, FileID: "20", ParentID: "11", Name: "A.mkv", SHA1: tc.incoming}
			if err := run.handle(t.Context(), event); err != nil {
				t.Fatal(err)
			}
			checkBehaviorStrm(t, source, behaviorPathLine)
			if item := store.index["20"]; !item.Owned || item.ContentHash != behaviorHash(behaviorPathLine) || item.PendingPath != "" {
				t.Fatalf("索引未收敛 %+v", item)
			}
		})
	}
}

func TestBehaviorSamePathUnownedStrmRequiresNodeHash(t *testing.T) {
	run, store, source := behaviorMigrationFixture(t, behaviorLegacyLine)
	store.index["20"].Owned = false
	event := domain.BehaviorEvent{Type: 6, FileID: "20", ParentID: "11", Name: "A.mkv"}
	if err := run.handle(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	checkBehaviorStrm(t, source, behaviorLegacyLine)
	if store.index["20"].Owned {
		t.Fatal("未归属索引的哈希不能作为认领依据")
	}
	event.SHA1 = behaviorTestSHA1
	if err := run.handle(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	checkBehaviorStrm(t, source, behaviorPathLine)
	if item := store.index["20"]; !item.Owned || item.ContentHash != behaviorHash(behaviorPathLine) {
		t.Fatalf("当前节点已确认旧内容，索引未更新 %+v", item)
	}
}

func TestBehaviorStrmRechecksBeforeReplace(t *testing.T) {
	run, _, source := behaviorMigrationFixture(t, "edited\n")
	if err := run.publish(source, behaviorPathLine, behaviorLegacyLine); err == nil {
		t.Fatal("文件已变化，替换应失败")
	}
	checkBehaviorStrm(t, source, "edited\n")
	files, err := os.ReadDir(filepath.Dir(source))
	if err != nil || len(files) != 1 {
		t.Fatalf("临时文件未清理 %v，错误 %v", files, err)
	}
}

func TestBehaviorLegacyStrmProtectsOtherContent(t *testing.T) {
	for _, tc := range []struct {
		name, content, hash string
	}{
		{"外部编辑", "edited\n", behaviorTestSHA1},
		{"其他账号", strings.Replace(behaviorLegacyLine, "id=2", "id=3", 1), behaviorTestSHA1},
		{"其他服务", strings.Replace(behaviorLegacyLine, "//es/", "//other/", 1), behaviorTestSHA1},
		{"错误哈希", strings.Replace(behaviorLegacyLine, "0123", "1123", 1), behaviorTestSHA1},
		{"额外参数", strings.Replace(behaviorLegacyLine, "id=2", "id=2&x=1", 1), behaviorTestSHA1},
		{"重复参数", strings.Replace(behaviorLegacyLine, "id=2", "id=2&cloud115_id=2", 1), behaviorTestSHA1},
		{"多一行", behaviorLegacyLine + "\n", behaviorTestSHA1},
		{"短哈希", "http://es/direct-link?path=ABC&cloud115_id=2\n", "ABC"},
		{"非十六进制", "http://es/direct-link?path=" + strings.Repeat("z", 40) + "&cloud115_id=2\n", strings.Repeat("z", 40)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run, store, source := behaviorMigrationFixture(t, tc.content)
			item := store.index["20"]
			item.SHA1 = tc.hash
			event := domain.BehaviorEvent{Type: 2, FileID: "20", ParentID: "11", Name: "A.mkv", SHA1: tc.hash}
			if err := run.handle(t.Context(), event); err != nil {
				t.Fatal(err)
			}
			checkBehaviorStrm(t, source, tc.content)
			if store.index["20"].ContentHash != behaviorHash("过期指纹") {
				t.Fatal("不应刷新外部内容的指纹")
			}
			// 即使历史指纹相同，移动也不能把不匹配的地址当成本账号文件。
			item.ContentHash = behaviorHash(tc.content)
			event.Type, event.Name = 24, "B.mp4"
			if err := run.handle(t.Context(), event); err != nil {
				t.Fatal(err)
			}
			checkBehaviorStrm(t, source, tc.content)
			if len(run.changed) != 0 || store.index["20"].PendingPath != "" {
				t.Fatal("外部内容被移动或登记为待移动")
			}
			delete(store.index, "20")
			event.Type, event.Name = 2, "A.mkv"
			if err := run.handle(t.Context(), event); err != nil {
				t.Fatal(err)
			}
			if store.index["20"].Owned {
				t.Fatal("不应认领不匹配的文件")
			}
		})
	}
}

func TestBehaviorMoveStrmUsesVideoName(t *testing.T) {
	for _, tc := range []struct {
		name, disk string
		kind       int
	}{
		{"移动旧链接", behaviorLegacyLine, 6},
		{"改名旧链接", behaviorLegacyLine, 24},
		{"同步时路径已变", behaviorLegacyLine, 23},
		{"路径格式仍有哈希元数据", behaviorPathLine, 24},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run, store, source := behaviorMigrationFixture(t, tc.disk)
			if tc.disk == behaviorPathLine {
				store.index["20"].ContentHash = behaviorHash(tc.disk)
			}
			event := domain.BehaviorEvent{Type: tc.kind, FileID: "20", ParentID: "12", Name: "B +.MP4"}
			if err := run.handle(t.Context(), event); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(run.roots[0].LocalPath, "new", "B +.strm")
			const want = "http://es/direct-link?path=%2Fmedia%2Fnew%2FB+%2B.MP4&cloud115_id=2\n"
			checkBehaviorStrm(t, target, want)
			if _, err := os.Stat(source); !os.IsNotExist(err) {
				t.Fatalf("旧文件未移走 %v", err)
			}
			if item := store.index["20"]; item.Path != target || item.ContentHash != behaviorHash(want) || item.PendingPath != "" || item.ParentID != "12" {
				t.Fatalf("移动索引不正确 %+v", item)
			}
		})
	}
}

func TestBehaviorMoveDirectoryStrmFindsLegacyVideoByID(t *testing.T) {
	run, store, source := behaviorMigrationFixture(t, behaviorLegacyLine)
	store.index["20"].ContentHash = behaviorHash(behaviorLegacyLine)
	event := domain.BehaviorEvent{Type: 20, FileID: "11", ParentID: "10", Name: "renamed"}
	if err := run.handle(t.Context(), event); err == nil {
		t.Fatal("未找到源文件名时应保留索引供重试")
	}
	checkBehaviorStrm(t, source, behaviorLegacyLine)
	if store.index["20"].PendingPath != "" {
		t.Fatal("缺少扩展名时不应写入待移动内容")
	}
	run.listings = nil
	run.service.remote.(*fakeBehaviorRemote).listings["11"] = BehaviorListing{Count: 2, Nodes: []BehaviorNode{
		{ID: "21", ParentID: "11", Name: "A.avi"},
		{ID: "20", ParentID: "11", Name: "A.M2TS", SHA1: behaviorTestSHA1},
	}}
	if err := run.handle(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(run.roots[0].LocalPath, "renamed", "A.strm")
	checkBehaviorStrm(t, target, "http://es/direct-link?path=%2Fmedia%2Frenamed%2FA.M2TS&cloud115_id=2\n")
}

func TestBehaviorMoveDirectoryStrmUsesVerifiedPathWithSHA1(t *testing.T) {
	run, store, _ := behaviorMigrationFixture(t, behaviorPathLine)
	store.index["20"].ContentHash = behaviorHash(behaviorPathLine)
	delete(run.service.remote.(*fakeBehaviorRemote).listings, "11")
	event := domain.BehaviorEvent{Type: 20, FileID: "11", ParentID: "10", Name: "renamed"}
	if err := run.handle(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(run.roots[0].LocalPath, "renamed", "A.strm")
	checkBehaviorStrm(t, target, "http://es/direct-link?path=%2Fmedia%2Frenamed%2FA.mkv&cloud115_id=2\n")
}

func TestBehaviorPendingStrmProtectsConflictingTarget(t *testing.T) {
	run, store, source := behaviorMigrationFixture(t, behaviorLegacyLine)
	item := *store.index["20"]
	item.PendingPath = filepath.Join(filepath.Dir(source), "B.strm")
	item.PendingContent = "http://es/direct-link?path=%2Fmedia%2Fold%2FB.mp4&cloud115_id=2\n"
	store.pending = []domain.BehaviorIndex{item}
	if err := os.WriteFile(item.PendingPath, []byte("edited\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := run.recoverPending(t.Context()); err == nil {
		t.Fatal("应拒绝覆盖冲突目标")
	}
	checkBehaviorStrm(t, source, behaviorLegacyLine)
	checkBehaviorStrm(t, item.PendingPath, "edited\n")
}

func TestBehaviorRecoverPendingLegacyStrm(t *testing.T) {
	for _, stage := range []string{"待发布", "已发布", "已删除源文件", "已替换目标"} {
		t.Run(stage, func(t *testing.T) {
			run, store, source := behaviorMigrationFixture(t, behaviorLegacyLine)
			target := filepath.Join(filepath.Dir(source), "B.strm")
			const want = "http://es/direct-link?path=%2Fmedia%2Fold%2FB.ts&cloud115_id=2\n"
			item := *store.index["20"]
			item.PendingPath, item.PendingContent = target, behaviorLegacyLine
			store.pending = []domain.BehaviorIndex{item}
			run.service.remote.(*fakeBehaviorRemote).listings["11"] = BehaviorListing{Count: 1, Nodes: []BehaviorNode{
				{ID: "20", ParentID: "11", Name: "B.ts", SHA1: behaviorTestSHA1},
			}}
			if stage != "待发布" {
				line := behaviorLegacyLine
				if stage == "已替换目标" {
					line = want
				}
				if err := os.WriteFile(target, []byte(line), 0644); err != nil {
					t.Fatal(err)
				}
			}
			if stage == "已删除源文件" {
				if err := os.Remove(source); err != nil {
					t.Fatal(err)
				}
			}
			if err := run.recoverPending(t.Context()); err != nil {
				t.Fatal(err)
			}
			checkBehaviorStrm(t, target, want)
			if row := store.index["20"]; row.Path != target || row.PendingPath != "" || row.PendingContent != "" || row.ContentHash != behaviorHash(want) {
				t.Fatalf("恢复后索引不正确 %+v", row)
			}
		})
	}
}
