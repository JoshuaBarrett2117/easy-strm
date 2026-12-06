package service

import (
	"context"
	"easy-strm/internal/domain"
	"os"
	"path/filepath"
	"testing"
)

// 网盘结构：0 → 100 影视资源（配置根）→ 110 国产剧 → 120 某剧 → 900 Ep1.mkv；50 未整理（配置外）。
func arriveFixture(t *testing.T) (*BehaviorSyncService, *fakeBehaviorSession, *fakeBehaviorRemote, string) {
	t.Helper()
	rootPath := t.TempDir()
	session := &fakeBehaviorSession{cookie: "c", cloudID: 2, roots: []domain.BehaviorRoot{{ID: 1, CloudPath: "/影视资源", LocalPath: rootPath}}, index: map[string]*domain.BehaviorIndex{}}
	ancestors := []BehaviorNode{{ID: "0", ParentID: "0"}, {ID: "100", ParentID: "0", Name: "影视资源"}, {ID: "110", ParentID: "100", Name: "国产剧"}}
	remote := &fakeBehaviorRemote{
		resolve: map[string]string{"/影视资源": "100"},
		listings: map[string]BehaviorListing{
			"50":  {Ancestors: []BehaviorNode{{ID: "0", ParentID: "0"}, {ID: "50", ParentID: "0", Name: "影视资源-未整理"}}},
			"110": {Ancestors: ancestors, Nodes: []BehaviorNode{{ID: "120", ParentID: "110", Name: "某剧 (2026)", IsDir: true}}, Count: 1},
			"120": {Ancestors: append(append([]BehaviorNode{}, ancestors...), BehaviorNode{ID: "120", ParentID: "110", Name: "某剧 (2026)"}),
				Nodes: []BehaviorNode{{ID: "900", ParentID: "120", Name: "Ep1.mkv", SHA1: "ABC", Size: 9}, {ID: "901", ParentID: "120", Name: "Ep1.nfo"}}, Count: 2},
		},
	}
	service := NewBehaviorSyncService(&fakeBehaviorRepository{session: session}, remote, &fakeBehaviorRefresher{}, func() string { return "http://es:8082" })
	return service, session, remote, rootPath
}

func runEvents(t *testing.T, service *BehaviorSyncService, remote *fakeBehaviorRemote, events ...domain.BehaviorEvent) BehaviorStats {
	t.Helper()
	remote.events = func(int) (domain.BehaviorPage, error) {
		return domain.BehaviorPage{State: true, List: events}, nil
	}
	stats, err := service.Run(context.Background(), 1, 100)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return stats
}

// 整理=从配置外移入：先在未整理目录里改名（type 24），再移动进配置子树（type 6），都没有旧索引。
// 修复前两条都「缺少旧索引」跳过；现在移入事件按新到达生成 STRM，改名事件因对象已不在原目录而跳过。
func TestBehaviorUnindexedFileMovedInFromOutsideGeneratesStrm(t *testing.T) {
	service, session, remote, rootPath := arriveFixture(t)
	stats := runEvents(t, service, remote,
		domain.BehaviorEvent{ID: 10, Type: 24, FileID: "900", ParentID: "50", Name: "Ep1.mkv"},
		domain.BehaviorEvent{ID: 11, Type: 6, FileID: "900", ParentID: "120", Name: "Ep1.mkv"},
	)
	target := filepath.Join(rootPath, "国产剧", "某剧 (2026)", "Ep1.strm")
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("移入文件未生成 STRM: %v", err)
	}
	if want := BuildCloud115StrmContent("http://es:8082", "/影视资源/国产剧/某剧 (2026)/Ep1.mkv", "ABC", 2); string(data) != want {
		t.Fatalf("STRM 内容 %q，期望 %q", data, want)
	}
	if stats.Generated != 1 {
		t.Fatalf("生成数 %d，期望 1（stats=%+v）", stats.Generated, stats)
	}
	item := session.index["900"]
	if item == nil || !item.Owned || item.Path != target || item.ParentID != "120" {
		t.Fatalf("文件索引不正确: %+v", item)
	}
	for _, dir := range []string{"100", "110", "120"} {
		if row := session.index[dir]; row == nil || !row.IsDir {
			t.Fatalf("目录 %s 未登记: %+v", dir, row)
		}
	}
	// 之后在配置内改名：已有索引，走正常移动。
	remote.listings["120"] = BehaviorListing{Ancestors: remote.listings["120"].Ancestors, Nodes: []BehaviorNode{{ID: "900", ParentID: "120", Name: "Ep01.mkv", SHA1: "ABC"}}, Count: 1}
	runEvents(t, service, remote, domain.BehaviorEvent{ID: 12, Type: 24, FileID: "900", ParentID: "120", Name: "Ep01.mkv"})
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("改名后旧 STRM 应被移走: %v", err)
	}
	if _, err := os.Stat(filepath.Join(rootPath, "国产剧", "某剧 (2026)", "Ep01.strm")); err != nil {
		t.Fatalf("改名后新 STRM 不存在: %v", err)
	}
}

// 移到配置外（无索引）只跳过，不访问父目录枚举以外的东西，也不写文件。
func TestBehaviorUnindexedMoveOutsideSubtreeSkips(t *testing.T) {
	service, session, remote, rootPath := arriveFixture(t)
	stats := runEvents(t, service, remote, domain.BehaviorEvent{ID: 10, Type: 6, FileID: "900", ParentID: "50", Name: "Ep1.mkv"})
	if stats.Generated != 0 || stats.Skipped != 1 || len(session.index) != 0 {
		t.Fatalf("配置外移动应跳过且不登记: stats=%+v index=%d", stats, len(session.index))
	}
	entries, _ := os.ReadDir(rootPath)
	if len(entries) != 0 {
		t.Fatalf("不应写任何文件，实际 %d 项", len(entries))
	}
}

// 目标处已有 STRM：只登记不覆盖。内容正是全量生成格式（网盘全路径 + 本账号）时登记为已归属，SHA1 置空；
// 他人内容保持未归属。
func TestBehaviorUnindexedMoveExistingStrmRegistersWithoutOverwrite(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content string
		owned   bool
	}{
		{"全量生成内容", BuildCloud115StrmContent("http://es:8082", "/影视资源/国产剧/某剧 (2026)/Ep1.mkv", "", 2), true},
		{"他账号内容", BuildCloud115StrmContent("http://es:8082", "/影视资源/国产剧/某剧 (2026)/Ep1.mkv", "", 3), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, session, remote, rootPath := arriveFixture(t)
			target := filepath.Join(rootPath, "国产剧", "某剧 (2026)", "Ep1.strm")
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(target, []byte(tc.content), 0o644); err != nil {
				t.Fatal(err)
			}
			stats := runEvents(t, service, remote, domain.BehaviorEvent{ID: 11, Type: 6, FileID: "900", ParentID: "120", Name: "Ep1.mkv"})
			data, _ := os.ReadFile(target)
			if string(data) != tc.content {
				t.Fatalf("已有 STRM 被覆盖: %q", data)
			}
			if stats.Generated != 0 {
				t.Fatalf("不应计为生成: %+v", stats)
			}
			item := session.index["900"]
			if item == nil || item.Owned != tc.owned || item.Path != target {
				t.Fatalf("索引 %+v，期望 owned=%v", item, tc.owned)
			}
			if tc.owned && (item.SHA1 != "" || item.ContentHash != behaviorHash(tc.content)) {
				t.Fatalf("全量格式应登记空 SHA1 与内容指纹: %+v", item)
			}
		})
	}
}

// 无索引的目录改名/移入（type 20）：按新到达递归生成目录内视频。
func TestBehaviorUnindexedDirectoryArrivalGeneratesRecursively(t *testing.T) {
	service, session, remote, rootPath := arriveFixture(t)
	stats := runEvents(t, service, remote, domain.BehaviorEvent{ID: 20, Type: 20, FileID: "120", ParentID: "110", Name: "某剧 (2026)"})
	if _, err := os.Stat(filepath.Join(rootPath, "国产剧", "某剧 (2026)", "Ep1.strm")); err != nil {
		t.Fatalf("目录移入后未递归生成: %v (stats=%+v)", err, stats)
	}
	if _, err := os.Stat(filepath.Join(rootPath, "国产剧", "某剧 (2026)", "Ep1.strm.nfo")); !os.IsNotExist(err) {
		t.Fatal("非视频不应生成")
	}
	if row := session.index["120"]; row == nil || !row.IsDir {
		t.Fatalf("目录未登记: %+v", row)
	}
}

// 已登记文件被外部改写：保留文件并跳过，不让整轮失败卡住检查点。
func TestBehaviorExternallyModifiedIndexedFileSkipsInsteadOfFailing(t *testing.T) {
	service, session, remote, rootPath := arriveFixture(t)
	runEvents(t, service, remote, domain.BehaviorEvent{ID: 11, Type: 2, FileID: "900", ParentID: "120", Name: "Ep1.mkv", SHA1: "ABC"})
	target := filepath.Join(rootPath, "国产剧", "某剧 (2026)", "Ep1.strm")
	if err := os.WriteFile(target, []byte("edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stats := runEvents(t, service, remote, domain.BehaviorEvent{ID: 12, Type: 23, FileID: "900", ParentID: "120", Name: "Ep1.mkv", SHA1: "ABC"})
	if session.cursor != 12 {
		t.Fatalf("检查点应推进到 12，实际 %d（stats=%+v）", session.cursor, stats)
	}
	if data, _ := os.ReadFile(target); string(data) != "edited\n" {
		t.Fatalf("外部修改被覆盖: %q", data)
	}
}

// 回填：只为尚无索引的条目枚举所在目录；内容与计划一致才登记已归属；目录逐级登记。
func TestBehaviorBackfillIndexesFullGenerateOutput(t *testing.T) {
	service, session, remote, rootPath := arriveFixture(t)
	dir := filepath.Join(rootPath, "国产剧", "某剧 (2026)")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	planned := PlanCloud115Strm(rootPath, "http://es:8082", "", "/影视资源", Cloud115StrmFile{Dir: filepath.Join("国产剧", "某剧 (2026)"), Filename: "Ep1.mkv", Sha1: "/影视资源/国产剧/某剧 (2026)/Ep1.mkv", Account: 2})
	if err := os.WriteFile(planned.Path, []byte(planned.Content), 0o644); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(dir, "Ep2.strm")
	if err := os.WriteFile(foreign, []byte("other\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	remote.listings["100"] = BehaviorListing{Nodes: []BehaviorNode{{ID: "110", ParentID: "100", Name: "国产剧", IsDir: true}}, Count: 1}
	listing := remote.listings["120"]
	listing.Nodes = append(listing.Nodes, BehaviorNode{ID: "902", ParentID: "120", Name: "Ep2.mkv"})
	listing.Count = len(listing.Nodes)
	remote.listings["120"] = listing
	entries := []BehaviorBackfillEntry{
		{Path: planned.Path, Dir: "国产剧/某剧 (2026)", Filename: "Ep1.mkv", Content: planned.Content},
		{Path: foreign, Dir: "国产剧/某剧 (2026)", Filename: "Ep2.mkv", Content: "planned\n"},
		{Path: filepath.Join(rootPath, "国产剧", "已删除", "X.strm"), Dir: "国产剧/已删除", Filename: "X.mkv", Content: "x\n"},
	}
	stats, err := service.Backfill(context.Background(), 1, entries)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Inserted != 3 || stats.Unowned != 1 || stats.Missing != 1 {
		t.Fatalf("回填统计 %+v，期望新增 3（国产剧、某剧、Ep1）、未归属 1、缺失 1", stats)
	}
	if item := session.index["900"]; item == nil || !item.Owned || item.SHA1 != "" || item.ParentID != "120" || item.ContentHash != behaviorHash(planned.Content) {
		t.Fatalf("Ep1 回填不正确: %+v", item)
	}
	if session.index["902"] != nil {
		t.Fatal("内容不符的 STRM 不应登记")
	}
	// 第二次回填：全部已索引或无变化，不再枚举已登记目录。
	listed := stats.Listed
	stats, err = service.Backfill(context.Background(), 1, entries[:1])
	if err != nil {
		t.Fatal(err)
	}
	if stats.Indexed != 1 || stats.Listed != 0 {
		t.Fatalf("重复回填应直接跳过（首次枚举 %d 次）: %+v", listed, stats)
	}
	// 回填后的文件能跟随移动：移动时按旧内容扩展名重写路径（全量格式）。
	remote.listings["110"] = BehaviorListing{Ancestors: remote.listings["110"].Ancestors, Nodes: []BehaviorNode{{ID: "120", ParentID: "110", Name: "某剧 (2026)", IsDir: true}}, Count: 1}
	remote.listings["120"] = BehaviorListing{Ancestors: remote.listings["120"].Ancestors, Nodes: []BehaviorNode{{ID: "900", ParentID: "120", Name: "S01E01.mkv"}}, Count: 1}
	runEvents(t, service, remote, domain.BehaviorEvent{ID: 30, Type: 24, FileID: "900", ParentID: "120", Name: "S01E01.mkv"})
	moved := filepath.Join(dir, "S01E01.strm")
	data, err := os.ReadFile(moved)
	if err != nil {
		t.Fatalf("回填文件改名未跟随: %v", err)
	}
	if want := BuildCloud115StrmContent("http://es:8082", "/影视资源/国产剧/某剧 (2026)/S01E01.mkv", "", 2); string(data) != want {
		t.Fatalf("改名后内容 %q，期望 %q", data, want)
	}
}
