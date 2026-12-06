package service

import (
	"context"
	"easy-strm/internal/dao"
	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/pgtest"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// 两个 115 账号的 STRM 配置共用同一个本地输出根（线上配置1=主号、配置2=小号）。小号先登记了根目录与分类目录，
// 修复前主号任何事件都在登记祖先目录时撞上全局 UNIQUE（「STRM路径已被其他115账号占用」）被跳过。
// 隔离 PG：ESTRM_MIGRATE_PG_BIN=/usr/lib/postgresql/17/bin TMPDIR=/tmp go test ./internal/service -run SharedOutputRoot
func TestBehaviorTwoAccountsSharedOutputRootPostgres(t *testing.T) {
	database := pgtest.Start(t)
	rootPath := t.TempDir()
	for _, query := range []string{
		`INSERT INTO t_cloud_115(id,name,cookie) VALUES (2,'主号','c2'),(3,'小号','c3')`,
		fmt.Sprintf(`INSERT INTO t_strm_config(id,cloud115_id,net_disk_path,local_path,cron,extension,behavior_sync_enabled,behavior_sync_interval) VALUES
		 (1,2,'/影视资源','%[1]s','','',true,600),(2,3,'/影视资源','%[1]s','','',true,600)`, rootPath),
	} {
		if _, err := database.Exec(query); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	listing := func(account string) map[string]BehaviorListing {
		root, genre := "1"+account, "2"+account
		ancestors := []BehaviorNode{{ID: "0", ParentID: "0"}, {ID: root, ParentID: "0", Name: "影视资源"}, {ID: genre, ParentID: root, Name: "国产剧"}}
		return map[string]BehaviorListing{genre: {Ancestors: ancestors, Nodes: []BehaviorNode{{ID: "9" + account, ParentID: genre, Name: "剧" + account + ".mkv", SHA1: "S" + account}}, Count: 1}}
	}
	run := func(configID int, account string) BehaviorStats {
		t.Helper()
		remote := &fakeBehaviorRemote{resolve: map[string]string{"/影视资源": "1" + account}, listings: listing(account)}
		remote.events = func(int) (domain.BehaviorPage, error) {
			return domain.BehaviorPage{State: true, List: []domain.BehaviorEvent{{ID: 5, Type: 2, FileID: "9" + account, ParentID: "2" + account, Name: "剧" + account + ".mkv", SHA1: "S" + account}}}, nil
		}
		stats, err := NewBehaviorSyncService(dao.NewBehaviorDAO(database), remote, nil, func() string { return "http://es" }).Run(context.Background(), configID, 100)
		if err != nil {
			t.Fatalf("配置%d: %v", configID, err)
		}
		return stats
	}
	if stats := run(2, "3"); stats.Generated != 1 {
		t.Fatalf("小号生成 %+v", stats)
	}
	stats := run(1, "2")
	if stats.Generated != 1 {
		t.Fatalf("主号在共用输出根下应正常生成，stats=%+v", stats)
	}
	for _, name := range []string{"剧3.strm", "剧2.strm"} {
		if _, err := os.Stat(filepath.Join(rootPath, "国产剧", name)); err != nil {
			t.Fatalf("%s 未生成: %v", name, err)
		}
	}
	var dirs int
	if err := database.QueryRow(`SELECT count(*) FROM t_strm_file_index WHERE is_dir AND strm_path=$1`, filepath.Join(rootPath, "国产剧")).Scan(&dirs); err != nil {
		t.Fatal(err)
	}
	if dirs != 2 {
		t.Fatalf("共享目录应各账号一行，实际 %d", dirs)
	}
}
