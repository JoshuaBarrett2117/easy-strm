package dao

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"easy-strm/internal/domain"
)

// behaviorPostgres 两个 115 账号的两个 STRM 配置共用同一个本地输出根（线上配置1/配置2 的形态）。
func behaviorPostgres(t *testing.T) *sql.DB {
	t.Helper()
	database := taskHistoryPostgres(t)
	for _, query := range []string{
		`INSERT INTO t_cloud_115(id,name,cookie) VALUES (2,'主号','c2'),(3,'小号','c3')`,
		`INSERT INTO t_strm_config(id,cloud115_id,net_disk_path,local_path,cron,extension,behavior_sync_enabled,behavior_sync_interval) VALUES
		 (1,2,'/影视资源','/strm/115/影视资源','','',true,600),(2,3,'/影视资源','/strm/115/影视资源','','',true,600)`,
	} {
		if _, err := database.Exec(query); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	return database
}

// 隔离 PG：ESTRM_MIGRATE_PG_BIN=/usr/lib/postgresql/17/bin TMPDIR=/tmp go test ./internal/dao -run Behavior
func TestBehaviorIndexSharedOutputRootPostgres(t *testing.T) {
	database := behaviorPostgres(t)
	ctx := context.Background()
	repo := NewBehaviorDAO(database)
	lock := func(configID int) BehaviorSession {
		t.Helper()
		session, err := repo.Lock(ctx, configID)
		if err != nil {
			t.Fatal(err)
		}
		return session
	}

	// 小号先登记了根目录、分类目录和一个文件（线上 10-19 的状态）。
	small := lock(2)
	for _, item := range []domain.BehaviorIndex{
		{FileID: "300", ParentID: "0", Path: "/strm/115/影视资源", IsDir: true},
		{FileID: "301", ParentID: "300", Path: "/strm/115/影视资源/国产剧", IsDir: true},
		{FileID: "302", ParentID: "301", Path: "/strm/115/影视资源/国产剧/A.strm", Owned: true, ContentHash: "h"},
	} {
		if err := small.Put(ctx, item); err != nil {
			t.Fatalf("小号登记 %s: %v", item.Path, err)
		}
	}
	if err := small.Close(); err != nil {
		t.Fatal(err)
	}

	main := lock(1)
	// 主号登记同名目录不再冲突（原全局 UNIQUE 下第一个根目录就失败，导致整个事件被跳过）。
	for _, item := range []domain.BehaviorIndex{
		{FileID: "200", ParentID: "0", Path: "/strm/115/影视资源", IsDir: true},
		{FileID: "201", ParentID: "200", Path: "/strm/115/影视资源/国产剧", IsDir: true},
		{FileID: "202", ParentID: "201", Path: "/strm/115/影视资源/国产剧/B.strm", Owned: true, ContentHash: "h"},
	} {
		if err := main.Put(ctx, item); err != nil {
			t.Fatalf("主号登记 %s: %v", item.Path, err)
		}
	}
	// 文件仍然全局唯一：同一个 .strm 不能被两个账号同时归属。
	if err := main.Put(ctx, domain.BehaviorIndex{FileID: "203", ParentID: "201", Path: "/strm/115/影视资源/国产剧/A.strm"}); !errors.Is(err, ErrBehaviorPathConflict) {
		t.Fatalf("跨账号同名文件应返回 ErrBehaviorPathConflict，got %v", err)
	}
	// 同账号同路径目录换了 file_id（目录删除后重建）：旧目录行被替换，不报唯一冲突。
	if err := main.Put(ctx, domain.BehaviorIndex{FileID: "211", ParentID: "200", Path: "/strm/115/影视资源/国产剧", IsDir: true}); err != nil {
		t.Fatalf("同账号目录重建: %v", err)
	}
	// 删除只作用于本账号行。
	if err := main.Delete(ctx, "211"); err != nil {
		t.Fatal(err)
	}
	var smallRows, mainRows int
	if err := database.QueryRow(`SELECT count(*) FILTER (WHERE cloud115_id=3), count(*) FILTER (WHERE cloud115_id=2) FROM t_strm_file_index`).Scan(&smallRows, &mainRows); err != nil {
		t.Fatal(err)
	}
	if smallRows != 3 || mainRows != 2 {
		t.Fatalf("删除越界：小号 %d 行（期望 3）、主号 %d 行（期望 2）", smallRows, mainRows)
	}

	// Under 只返回本账号、根及其子路径，不误中同名前缀的兄弟目录。
	if _, err := database.Exec(`INSERT INTO t_strm_file_index(cloud115_id,file_id,parent_id,strm_path,is_dir) VALUES (2,'299','0','/strm/115/影视资源2',true)`); err != nil {
		t.Fatal(err)
	}
	under, err := main.Under(ctx, "/strm/115/影视资源")
	if err != nil {
		t.Fatal(err)
	}
	if len(under) != 2 {
		t.Fatalf("Under 返回 %d 行，期望 2（根目录 + B.strm）: %+v", len(under), under)
	}

	// PutBatch：新行插入；已存在的同身份行、他账号占用的文件路径保持原状。
	inserted, err := main.PutBatch(ctx, []domain.BehaviorIndex{
		{FileID: "202", ParentID: "x", Path: "/strm/115/影视资源/国产剧/B-改.strm", Owned: true, ContentHash: "new"},
		{FileID: "204", ParentID: "201", Path: "/strm/115/影视资源/国产剧/A.strm", Owned: true},
		{FileID: "205", ParentID: "201", Path: "/strm/115/影视资源/国产剧/C.strm", Owned: true, ContentHash: "c"},
		{FileID: "201", ParentID: "200", Path: "/strm/115/影视资源/国产剧", IsDir: true},
		{FileID: "205", ParentID: "201", Path: "/strm/115/影视资源/国产剧/C.strm", Owned: true, ContentHash: "c"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if inserted != 2 {
		t.Fatalf("PutBatch 新增 %d 行，期望 2（C.strm 与国产剧目录）", inserted)
	}
	var path, hash string
	if err := database.QueryRow(`SELECT strm_path, content_hash FROM t_strm_file_index WHERE cloud115_id=2 AND file_id='202'`).Scan(&path, &hash); err != nil {
		t.Fatal(err)
	}
	if path != "/strm/115/影视资源/国产剧/B.strm" || hash != "h" {
		t.Fatalf("PutBatch 覆盖了已有行: %s %s", path, hash)
	}
	if err := main.Close(); err != nil {
		t.Fatal(err)
	}
}
