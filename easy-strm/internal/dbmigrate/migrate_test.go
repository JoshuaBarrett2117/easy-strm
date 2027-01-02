package dbmigrate

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	_ "github.com/lib/pq"
)

// TestMigrationFilesAreSequentialAndAnnotated 约束迁移文件命名、版本连续以及 goose 注解完整。
func TestMigrationFilesAreSequentialAndAnnotated(t *testing.T) {
	entries, err := fs.ReadDir(migrationFiles, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	pattern := regexp.MustCompile(`^(\d{5})_[a-z0-9_]+\.sql$`)
	var versions []int
	for _, entry := range entries {
		match := pattern.FindStringSubmatch(entry.Name())
		if match == nil {
			t.Fatalf("迁移文件名必须是 NNNNN_snake_case.sql：%s", entry.Name())
		}
		version, _ := strconv.Atoi(match[1])
		versions = append(versions, version)
		content, err := fs.ReadFile(migrationFiles, "migrations/"+entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		text := string(content)
		for _, required := range []string{"-- +goose Up", "-- +goose StatementBegin", "-- +goose StatementEnd"} {
			if !strings.Contains(text, required) {
				t.Errorf("%s 缺少 %q", entry.Name(), required)
			}
		}
		// goose 自带事务；文件内再写 BEGIN/COMMIT 会提前提交，破坏失败回滚。
		if regexp.MustCompile(`(?m)^\s*(BEGIN|COMMIT|ROLLBACK)\s*;`).MatchString(text) {
			t.Errorf("%s 不得自带 BEGIN/COMMIT", entry.Name())
		}
	}
	sort.Ints(versions)
	for index, version := range versions {
		if version != int(BaselineVersion)+1+index {
			t.Fatalf("迁移版本必须从 %d 起连续，实际 %v", BaselineVersion+1, versions)
		}
	}
}

// TestBaselineIsSchemaNeutral 基线必须能在任意 schema 下执行（存量库校验依赖这一点）。
func TestBaselineIsSchemaNeutral(t *testing.T) {
	if strings.Contains(baselineSQL, "public.") {
		t.Fatal("基线不得包含 public. 限定名")
	}
	for _, forbidden := range []string{"search_path", "\\restrict", "OWNER TO", "GRANT "} {
		if strings.Contains(baselineSQL, forbidden) {
			t.Fatalf("基线不得包含 %q", forbidden)
		}
	}
	for _, table := range []string{"t_user", "t_cloud_115", "t_strm_config", "t_system_config", "t_cron_task", "t_share_media", "t_share_transfer_log", "t_emby_server"} {
		if !strings.Contains(baselineSQL, "CREATE TABLE "+table+" (") {
			t.Errorf("基线缺少 %s", table)
		}
	}
}

// 以下测试需要本机 PostgreSQL 二进制目录（含 initdb/postgres），例如
// ESTRM_MIGRATE_PG_BIN=/usr/lib/postgresql/17/bin TMPDIR=/tmp go test ./internal/dbmigrate
func isolatedPostgres(t *testing.T) func(name string) *sql.DB {
	t.Helper()
	bin := os.Getenv("ESTRM_MIGRATE_PG_BIN")
	if bin == "" {
		t.Skip("设置 ESTRM_MIGRATE_PG_BIN 后在 TMPDIR 下启动隔离 PostgreSQL 运行迁移集成测试")
	}
	root, err := os.MkdirTemp(os.Getenv("TMPDIR"), "migrate-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	data := filepath.Join(root, "data")
	if output, err := exec.Command(filepath.Join(bin, "initdb"), "-D", data, "-A", "trust", "-U", "migrate_test", "--no-locale", "-E", "UTF8").CombinedOutput(); err != nil {
		t.Fatalf("initdb: %v: %s", err, output)
	}
	logFile, err := os.Create(filepath.Join(root, "postgres.log"))
	if err != nil {
		t.Fatal(err)
	}
	server := exec.Command(filepath.Join(bin, "postgres"), "-D", data, "-k", root, "-p", "55441", "-c", "listen_addresses=")
	server.Stdout, server.Stderr = logFile, logFile
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = server.Process.Signal(syscall.SIGTERM)
		_ = server.Wait()
		_ = logFile.Close()
	})
	open := func(name string) *sql.DB {
		database, err := sql.Open("postgres", fmt.Sprintf("host=%s port=55441 user=migrate_test dbname=%s sslmode=disable", root, name))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = database.Close() })
		return database
	}
	admin := open("postgres")
	deadline := time.Now().Add(15 * time.Second)
	for admin.Ping() != nil {
		if time.Now().After(deadline) {
			t.Fatal("isolated PostgreSQL 启动超时")
		}
		time.Sleep(50 * time.Millisecond)
	}
	return func(name string) *sql.DB {
		if _, err := admin.Exec("CREATE DATABASE " + name); err != nil {
			t.Fatal(err)
		}
		return open(name)
	}
}

func latestVersion(t *testing.T) int64 {
	t.Helper()
	entries, err := fs.ReadDir(migrationFiles, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	return BaselineVersion + int64(len(entries))
}

func scalar[T any](t *testing.T, database *sql.DB, query string) T {
	t.Helper()
	var value T
	if err := database.QueryRow(query).Scan(&value); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return value
}

func TestUpOnEmptyAndLegacyDatabases(t *testing.T) {
	create := isolatedPostgres(t)
	ctx := context.Background()
	latest := latestVersion(t)

	t.Run("empty", func(t *testing.T) {
		database := create("empty_db")
		if err := Up(ctx, database); err != nil {
			t.Fatal(err)
		}
		if err := Up(ctx, database); err != nil {
			t.Fatalf("重复启动应为空操作: %v", err)
		}
		current, target, err := Status(ctx, database)
		if err != nil || current != latest || target != latest {
			t.Fatalf("版本 %d/%d, err=%v", current, target, err)
		}
		if count := scalar[int](t, database, `SELECT count(*) FROM t_cron_task WHERE builtin`); count != 3 {
			t.Fatalf("内置定时任务 %d", count)
		}
		if count := scalar[int](t, database, `SELECT count(*) FROM t_media_category`); count != 15 {
			t.Fatalf("默认分类 %d", count)
		}
		for _, table := range []string{"t_share_export_consumer", "t_share_media_selection", "t_cron_cleanup_target", "t_behavior_checkpoint", "t_strm_file_index", "t_task_history"} {
			if !scalar[bool](t, database, `SELECT to_regclass('`+table+`') IS NOT NULL`) {
				t.Errorf("缺少 %s", table)
			}
		}
	})

	t.Run("task_history_rerun", func(t *testing.T) {
		database := create("task_history_db")
		if err := Up(ctx, database); err != nil {
			t.Fatal(err)
		}
		if _, err := database.Exec(`UPDATE t_system_config SET config_val='7' WHERE config_key='task_history_retention_days'`); err != nil {
			t.Fatal(err)
		}
		if _, err := database.Exec(`INSERT INTO t_task_history(id, task_type, status) VALUES('keep','strm_generate','completed')`); err != nil {
			t.Fatal(err)
		}
		// 模拟生产库上已手工执行过 / 重复执行该迁移：整段 SQL 再跑一次不得报错、不得覆盖配置或数据。
		content, err := fs.ReadFile(migrationFiles, "migrations/00007_task_history.sql")
		if err != nil {
			t.Fatal(err)
		}
		tx, err := database.Begin()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(string(content)); err != nil {
			_ = tx.Rollback()
			t.Fatalf("迁移重复执行失败: %v", err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		if value := scalar[string](t, database, `SELECT config_val FROM t_system_config WHERE config_key='task_history_retention_days'`); value != "7" {
			t.Fatalf("保留天数被覆盖: %s", value)
		}
		if count := scalar[int](t, database, `SELECT count(*) FROM t_task_history`); count != 1 {
			t.Fatalf("历史数据被改动: %d", count)
		}
		if count := scalar[int](t, database, `SELECT count(*) FROM pg_indexes WHERE tablename='t_task_history' AND indexname LIKE 'idx_task_history_%'`); count != 4 {
			t.Fatalf("索引数 %d", count)
		}
	})

	t.Run("legacy", func(t *testing.T) {
		database := create("legacy_db")
		// 模拟旧启动代码建成的库：结构与基线一致但没有版本表，并带一条用户数据。
		if _, err := database.Exec(baselineSQL); err != nil {
			t.Fatal(err)
		}
		if _, err := database.Exec(`UPDATE t_media_category SET target_path='/custom' WHERE name='国漫'`); err != nil {
			t.Fatal(err)
		}
		if err := Up(ctx, database); err != nil {
			t.Fatal(err)
		}
		if path := scalar[string](t, database, `SELECT target_path FROM t_media_category WHERE name='国漫'`); path != "/custom" {
			t.Fatalf("已有库不应重跑基线默认数据: %s", path)
		}
		if count := scalar[int](t, database, `SELECT count(*) FROM t_media_category`); count != 15 {
			t.Fatalf("已有库默认分类被重复插入: %d", count)
		}
		if version := scalar[int64](t, database, `SELECT max(version_id) FROM goose_db_version`); version != latest {
			t.Fatalf("版本 %d", version)
		}
		if scalar[bool](t, database, `SELECT to_regnamespace('`+probeSchema+`') IS NOT NULL`) {
			t.Fatal("临时校验 schema 未清理")
		}
	})

	t.Run("legacy_missing_column", func(t *testing.T) {
		database := create("legacy_old_db")
		if _, err := database.Exec(baselineSQL + `; ALTER TABLE t_strm_config DROP COLUMN behavior_sync_enabled;`); err != nil {
			t.Fatal(err)
		}
		err := Up(ctx, database)
		if err == nil || !strings.Contains(err.Error(), "t_strm_config.behavior_sync_enabled") {
			t.Fatalf("应拒绝早于基线的库: %v", err)
		}
		if scalar[bool](t, database, `SELECT EXISTS(SELECT 1 FROM goose_db_version WHERE version_id=1)`) {
			t.Fatal("失败时不得标记基线")
		}
	})
}

// TestMediaSourceStrmOutputMigration 在“第 4 阶段结构 + 真实形态数据”的库上执行 00008：
// STRM 配置按规则挂到媒体源、匹配不上保留为未关联输出、只为缺调度的配置补建停用任务、角色回填，
// 并验证整段重复执行与重复启动都不改动数据（包括用户之后手动解除的关联）。
func TestMediaSourceStrmOutputMigration(t *testing.T) {
	create := isolatedPostgres(t)
	ctx := context.Background()
	database := create("phase4_db")
	provider, err := newProvider(database, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(ctx, 7); err != nil {
		t.Fatal(err)
	}
	seed := `
INSERT INTO t_user(id,name,password) VALUES (1,'admin','x'),(2,'guest','y');
INSERT INTO t_cloud_115(id,name) VALUES (1,'主账号'),(2,'副账号');
INSERT INTO t_media_source(id,name,source_type,path,cloud115_id,priority,organize_target_path) VALUES
 (1,'电影','cloud115','/待整理/电影',1,10,'/已整理/电影'),
 (2,'剧集','cloud115','/待整理/剧集',1,5,'/已整理/剧集/'),
 (3,'本地','local','/data/media',NULL,10,'/data/out'),
 (4,'副账号库','cloud115','/副账号',2,10,''),
 (5,'根目录','cloud115','/',1,1,'');
INSERT INTO t_strm_config(id,cloud115_id,net_disk_path,local_path,cron,extension) VALUES
 (11,1,'/已整理/电影','/strm/movie','0 0 3 * * *','.mkv'),
 (12,1,'已整理/剧集/国产','/strm/tv','0 30 3 * * *','.mkv'),
 (13,1,'/待整理/电影/','/strm/raw','',''),
 (14,1,'/其他','/strm/other','0 0 4 * * *',''),
 (15,2,'/副账号/动画','/strm/anime','not a cron',''),
 (16,2,'/已整理/电影','/strm/cross','0 0 5 * *','');
INSERT INTO t_cron_task(task_key,task_name,task_type,handler,params,timezone,cloud115_id,strm_config_id,cron_expr,status) VALUES
 ('task:a','STRM全量生成-11','full_generate','full_generate','{"strm_config_id":11,"cloud115_id":1}','Local',1,11,'0 0 3 * * *','enabled'),
 ('task:b','剧集增量','incremental_sync','incremental_sync','{"strm_config_id":12,"cloud115_id":1}','Local',1,12,'0 */30 * * * *','enabled');
INSERT INTO t_strm_file(strm_config_id,file_name,file_path,local_strm_path) VALUES (11,'a.mkv','a.mkv','/strm/movie/a.strm');
SELECT setval('t_strm_config_id_seq', 16); SELECT setval('t_user_id_seq', 2);`
	if _, err := database.Exec(seed); err != nil {
		t.Fatal(err)
	}
	if err := Up(ctx, database); err != nil {
		t.Fatal(err)
	}
	expect := map[int]string{11: "1", 12: "2", 13: "1", 14: "", 15: "4", 16: ""}
	check := func(label string) {
		t.Helper()
		for id, want := range expect {
			got := scalar[string](t, database, fmt.Sprintf(`SELECT COALESCE(media_source_id::text,'') FROM t_strm_config WHERE id=%d`, id))
			if got != want {
				t.Errorf("%s: 配置 %d 关联媒体源 %q，期望 %q", label, id, got, want)
			}
		}
		if n := scalar[int](t, database, `SELECT count(*) FROM t_cron_task WHERE task_type IN ('full_generate','incremental_sync')`); n != 5 {
			t.Errorf("%s: STRM 调度数 %d，期望 5（原 2 + 补建 12/14/16）", label, n)
		}
		if status := scalar[string](t, database, `SELECT string_agg(strm_config_id||':'||status||':'||cron_expr, ',' ORDER BY strm_config_id) FROM t_cron_task WHERE task_key LIKE 'migrated:%'`); status != "12:disabled:0 30 3 * * *,14:disabled:0 0 4 * * *,16:disabled:0 0 5 * *" {
			t.Errorf("%s: 补建任务 %s", label, status)
		}
		if status := scalar[string](t, database, `SELECT status||':'||cron_expr FROM t_cron_task WHERE task_key='task:a'`); status != "enabled:0 0 3 * * *" {
			t.Errorf("%s: 已有任务被改动 %s", label, status)
		}
		if roles := scalar[string](t, database, `SELECT string_agg(name||'='||role, ',' ORDER BY id) FROM t_user`); roles != "admin=admin,guest=user" {
			t.Errorf("%s: 角色 %s", label, roles)
		}
		// 00008 的只读快照 t_strm_config_backup_v8 由 00014 删除；这里只核对业务表（重复执行 00008 时会重新建快照，不影响）。
		if n := scalar[int](t, database, `SELECT count(*) FROM t_strm_file WHERE strm_config_id=11`); n != 1 {
			t.Errorf("%s: STRM 文件记录被改动", label)
		}
	}
	check("首次迁移")
	if v := scalar[int64](t, database, `SELECT max(version_id) FROM goose_db_version`); v != latestVersion(t) {
		t.Fatalf("版本 %d", v)
	}

	// 用户之后手动解除关联、新增用户：整段重复执行与重复启动都不得覆盖。
	if _, err := database.Exec(`UPDATE t_strm_config SET media_source_id=NULL WHERE id=13; INSERT INTO t_user(name,password) VALUES('admin2','z')`); err != nil {
		t.Fatal(err)
	}
	expect[13] = ""
	content, err := fs.ReadFile(migrationFiles, "migrations/00008_media_source_strm_output_and_role.sql")
	if err != nil {
		t.Fatal(err)
	}
	tx, err := database.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(string(content)); err != nil {
		_ = tx.Rollback()
		t.Fatalf("重复执行失败: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := Up(ctx, database); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`DELETE FROM t_user WHERE name='admin2'`); err != nil {
		t.Fatal(err)
	}
	check("重复执行")

	// 删除媒体源：输出保留为未关联；非法角色被约束拒绝。
	if _, err := database.Exec(`DELETE FROM t_media_source WHERE id=2`); err != nil {
		t.Fatal(err)
	}
	if got := scalar[string](t, database, `SELECT COALESCE(media_source_id::text,'null') FROM t_strm_config WHERE id=12`); got != "null" {
		t.Fatalf("删除媒体源后输出应保留并置空: %s", got)
	}
	if _, err := database.Exec(`UPDATE t_user SET role='root' WHERE id=2`); err == nil {
		t.Fatal("非法角色应被约束拒绝")
	}
}

// TestStrmFileIndexSharedDirsMigration 00009：目录行按 (账号, 路径) 唯一、文件行全局唯一；
// Down 删除跨账号重复的目录行后恢复全局唯一约束，再次 Up 可重复执行。
func TestStrmFileIndexSharedDirsMigration(t *testing.T) {
	create := isolatedPostgres(t)
	ctx := context.Background()
	database := create("strm_index_db")
	provider, err := newProvider(database, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(ctx, 8); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`INSERT INTO t_cloud_115(id,name) VALUES (2,'主号'),(3,'小号');
INSERT INTO t_strm_file_index(cloud115_id,file_id,parent_id,strm_path,is_dir) VALUES (3,'300','0','/strm/root',true),(3,'302','300','/strm/root/A.strm',false);`); err != nil {
		t.Fatal(err)
	}
	sharedDir := `INSERT INTO t_strm_file_index(cloud115_id,file_id,parent_id,strm_path,is_dir) VALUES (2,'200','0','/strm/root',true)`
	if _, err := database.Exec(sharedDir); err == nil {
		t.Fatal("迁移前跨账号同路径目录应被全局唯一约束拒绝")
	}
	if _, err := provider.UpTo(ctx, 9); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(sharedDir); err != nil {
		t.Fatalf("迁移后跨账号共享目录应允许: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO t_strm_file_index(cloud115_id,file_id,parent_id,strm_path,is_dir) VALUES (2,'202','200','/strm/root/A.strm',false)`); err == nil {
		t.Fatal("迁移后跨账号同路径文件仍应被拒绝")
	}
	if _, err := database.Exec(`INSERT INTO t_strm_file_index(cloud115_id,file_id,parent_id,strm_path,is_dir) VALUES (2,'201','0','/strm/root',true)`); err == nil {
		t.Fatal("同账号同路径目录应被 (账号, 路径) 唯一拒绝")
	}
	// 整段重复执行（模拟手工执行过）不报错。
	content, err := fs.ReadFile(migrationFiles, "migrations/00009_strm_file_index_shared_dirs.sql")
	if err != nil {
		t.Fatal(err)
	}
	up := strings.SplitN(string(content), "-- +goose Down", 2)[0]
	tx, err := database.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(up); err != nil {
		_ = tx.Rollback()
		t.Fatalf("重复执行失败: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	if _, err := provider.Down(ctx); err != nil {
		t.Fatalf("Down 失败: %v", err)
	}
	if v := scalar[int64](t, database, `SELECT max(version_id) FROM goose_db_version WHERE is_applied`); v != 8 {
		t.Fatalf("Down 后版本 %d", v)
	}
	if n := scalar[int](t, database, `SELECT count(*) FROM t_strm_file_index WHERE strm_path='/strm/root'`); n != 1 {
		t.Fatalf("Down 应只保留一行共享目录，实际 %d", n)
	}
	if owner := scalar[int](t, database, `SELECT cloud115_id FROM t_strm_file_index WHERE strm_path='/strm/root'`); owner != 2 {
		t.Fatalf("Down 应保留 cloud115_id 最小的目录行，实际 %d", owner)
	}
	if !scalar[bool](t, database, `SELECT EXISTS(SELECT 1 FROM pg_constraint WHERE conname='t_strm_file_index_strm_path_key')`) {
		t.Fatal("Down 未恢复全局唯一约束")
	}
	if err := Up(ctx, database); err != nil {
		t.Fatalf("Down 后再次 Up 失败: %v", err)
	}
	if scalar[bool](t, database, `SELECT EXISTS(SELECT 1 FROM pg_constraint WHERE conname='t_strm_file_index_strm_path_key')`) {
		t.Fatal("再次 Up 后全局唯一约束应已删除")
	}
}

// TestShareExportSourceMediaIndexMigration 00010：为触发器按 media_id 反查 t_share_export_source_state 补索引；
// 整段重复执行幂等，Down 删除索引后再次 Up 可恢复。
func TestShareExportSourceMediaIndexMigration(t *testing.T) {
	create := isolatedPostgres(t)
	ctx := context.Background()
	database := create("share_src_media_db")
	provider, err := newProvider(database, false)
	if err != nil {
		t.Fatal(err)
	}
	const exists = `SELECT EXISTS(SELECT 1 FROM pg_indexes WHERE tablename='t_share_export_source_state' AND indexname='idx_share_export_src_media')`
	if _, err := provider.UpTo(ctx, 9); err != nil {
		t.Fatal(err)
	}
	if scalar[bool](t, database, exists) {
		t.Fatal("00010 之前不应存在 media_id 索引")
	}
	if _, err := provider.UpTo(ctx, 10); err != nil {
		t.Fatal(err)
	}
	if !scalar[bool](t, database, exists) {
		t.Fatal("00010 未创建 idx_share_export_src_media")
	}
	if def := scalar[string](t, database, `SELECT indexdef FROM pg_indexes WHERE indexname='idx_share_export_src_media'`); !strings.Contains(def, "(media_id)") {
		t.Fatalf("索引定义不符: %s", def)
	}
	content, err := fs.ReadFile(migrationFiles, "migrations/00010_share_export_source_media_index.sql")
	if err != nil {
		t.Fatal(err)
	}
	up := strings.SplitN(string(content), "-- +goose Down", 2)[0]
	tx, err := database.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(up); err != nil {
		_ = tx.Rollback()
		t.Fatalf("重复执行失败: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Down(ctx); err != nil {
		t.Fatalf("Down 失败: %v", err)
	}
	if scalar[bool](t, database, exists) {
		t.Fatal("Down 未删除索引")
	}
	if err := Up(ctx, database); err != nil {
		t.Fatalf("Down 后再次 Up 失败: %v", err)
	}
	if !scalar[bool](t, database, exists) {
		t.Fatal("再次 Up 后索引应存在")
	}
}

// TestDropUnusedPathIndexesMigration 00011：删除 share_media_file_path_idx 与（定义符合预期时）idx_strm_file_file_path，
// 保留 share_media_selection_pending；定义不符的同名索引不动；Down 按原定义重建，再次 Up 可重复执行。
func TestDropUnusedPathIndexesMigration(t *testing.T) {
	create := isolatedPostgres(t)
	ctx := context.Background()
	indexDef := func(database *sql.DB, name string) string {
		var def sql.NullString
		if err := database.QueryRow(`SELECT pg_get_indexdef(to_regclass($1))`, name).Scan(&def); err != nil {
			t.Fatal(err)
		}
		return def.String
	}
	for _, tc := range []struct {
		name, legacyIndex string
		dropped           bool
	}{
		{"drop_plain_db", `CREATE INDEX idx_strm_file_file_path ON t_strm_file(file_path)`, true},
		{"keep_pattern_db", `CREATE INDEX idx_strm_file_file_path ON t_strm_file(file_path varchar_pattern_ops)`, false},
	} {
		database := create(tc.name)
		provider, err := newProvider(database, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := provider.UpTo(ctx, 10); err != nil {
			t.Fatal(err)
		}
		originalMD5 := indexDef(database, "share_media_file_path_idx")
		if originalMD5 == "" {
			t.Fatal("基线应含 share_media_file_path_idx")
		}
		if _, err := database.Exec(tc.legacyIndex); err != nil {
			t.Fatal(err)
		}
		originalPath := indexDef(database, "idx_strm_file_file_path")
		if _, err := provider.UpTo(ctx, 11); err != nil {
			t.Fatal(err)
		}
		if indexDef(database, "share_media_file_path_idx") != "" {
			t.Fatal("share_media_file_path_idx 应已删除")
		}
		if (indexDef(database, "idx_strm_file_file_path") == "") != tc.dropped {
			t.Fatalf("%s: idx_strm_file_file_path 删除结果不符合预期", tc.name)
		}
		if indexDef(database, "share_media_selection_pending") == "" {
			t.Fatal("share_media_selection_pending 必须保留")
		}
		if !tc.dropped {
			continue
		}
		if _, err := provider.Down(ctx); err != nil {
			t.Fatalf("Down 失败: %v", err)
		}
		if got := indexDef(database, "share_media_file_path_idx"); got != originalMD5 {
			t.Fatalf("Down 重建定义不一致: %q vs %q", got, originalMD5)
		}
		if got := indexDef(database, "idx_strm_file_file_path"); got != originalPath {
			t.Fatalf("Down 重建定义不一致: %q vs %q", got, originalPath)
		}
		if err := Up(ctx, database); err != nil {
			t.Fatalf("Down 后再次 Up 失败: %v", err)
		}
		if indexDef(database, "share_media_file_path_idx") != "" || indexDef(database, "idx_strm_file_file_path") != "" {
			t.Fatal("再次 Up 后索引应已删除")
		}
	}
}

// TestShareEpisodeAllowZeroMigration 00012：t_share_media_file_episode 的集号约束从 > 0 放宽为 >= 0；
// 存量库里名称不同的同义约束也会被替换；整段重复执行幂等，Down 恢复 > 0 后再次 Up 可恢复。
func TestShareEpisodeAllowZeroMigration(t *testing.T) {
	create := isolatedPostgres(t)
	ctx := context.Background()
	const checks = `SELECT COALESCE(string_agg(conname || '=' || pg_get_constraintdef(oid), ';' ORDER BY conname), '') FROM pg_constraint WHERE conrelid = 't_share_media_file_episode'::regclass AND contype = 'c' AND pg_get_constraintdef(oid) LIKE '%episode_number%'`
	const relaxed = "t_share_media_file_episode_episode_number_check=CHECK ((episode_number >= 0))"
	for _, legacyName := range []string{"", "legacy_episode_positive"} {
		database := create("share_episode_zero_db" + legacyName)
		provider, err := newProvider(database, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := provider.UpTo(ctx, 11); err != nil {
			t.Fatal(err)
		}
		if legacyName != "" {
			// 模拟存量库：约束名与基线不同。
			if _, err := database.Exec(`ALTER TABLE t_share_media_file_episode DROP CONSTRAINT t_share_media_file_episode_episode_number_check; ALTER TABLE t_share_media_file_episode ADD CONSTRAINT ` + legacyName + ` CHECK (episode_number > 0)`); err != nil {
				t.Fatal(err)
			}
		}
		if got := scalar[string](t, database, checks); !strings.Contains(got, "episode_number > 0") {
			t.Fatalf("00012 之前应为 > 0 约束: %s", got)
		}
		if _, err := provider.UpTo(ctx, 12); err != nil {
			t.Fatal(err)
		}
		if got := scalar[string](t, database, checks); got != relaxed {
			t.Fatalf("00012 未放宽约束: %s", got)
		}
		content, err := fs.ReadFile(migrationFiles, "migrations/00012_share_episode_allow_zero.sql")
		if err != nil {
			t.Fatal(err)
		}
		up := strings.SplitN(string(content), "-- +goose Down", 2)[0]
		tx, err := database.Begin()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(up); err != nil {
			_ = tx.Rollback()
			t.Fatalf("重复执行失败: %v", err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		if got := scalar[string](t, database, checks); got != relaxed {
			t.Fatalf("重复执行后约束不符: %s", got)
		}
		if _, err := provider.Down(ctx); err != nil {
			t.Fatalf("Down 失败: %v", err)
		}
		if got := scalar[string](t, database, checks); got != "t_share_media_file_episode_episode_number_check=CHECK ((episode_number > 0))" {
			t.Fatalf("Down 未恢复约束: %s", got)
		}
		if err := Up(ctx, database); err != nil {
			t.Fatalf("Down 后再次 Up 失败: %v", err)
		}
		if got := scalar[string](t, database, checks); got != relaxed {
			t.Fatalf("再次 Up 后约束不符: %s", got)
		}
	}
}

// TestStrmFileLocalPathIndexMigration 00013：t_strm_file 按 local_strm_path 等值查找的 hash 索引，可重复执行，Down 删除后可再次 Up。
func TestStrmFileLocalPathIndexMigration(t *testing.T) {
	create := isolatedPostgres(t)
	ctx := context.Background()
	database := create("strm_file_local_path_db")
	provider, err := newProvider(database, false)
	if err != nil {
		t.Fatal(err)
	}
	const exists = `SELECT EXISTS(SELECT 1 FROM pg_indexes WHERE tablename='t_strm_file' AND indexname='idx_strm_file_local_strm_path')`
	if _, err := provider.UpTo(ctx, 12); err != nil {
		t.Fatal(err)
	}
	if scalar[bool](t, database, exists) {
		t.Fatal("00013 之前不应存在 local_strm_path 索引")
	}
	if _, err := provider.UpTo(ctx, 13); err != nil {
		t.Fatal(err)
	}
	if !scalar[bool](t, database, exists) {
		t.Fatal("00013 未创建 idx_strm_file_local_strm_path")
	}
	if def := scalar[string](t, database, `SELECT indexdef FROM pg_indexes WHERE indexname='idx_strm_file_local_strm_path'`); !strings.Contains(def, "USING hash (local_strm_path)") {
		t.Fatalf("索引定义不符: %s", def)
	}
	content, err := fs.ReadFile(migrationFiles, "migrations/00013_strm_file_local_path_index.sql")
	if err != nil {
		t.Fatal(err)
	}
	up := strings.SplitN(string(content), "-- +goose Down", 2)[0]
	tx, err := database.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(up); err != nil {
		_ = tx.Rollback()
		t.Fatalf("重复执行失败: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Down(ctx); err != nil {
		t.Fatalf("Down 失败: %v", err)
	}
	if scalar[bool](t, database, exists) {
		t.Fatal("Down 未删除索引")
	}
	if err := Up(ctx, database); err != nil {
		t.Fatalf("Down 后再次 Up 失败: %v", err)
	}
	if !scalar[bool](t, database, exists) {
		t.Fatal("再次 Up 后索引应存在")
	}
}

// TestDropLegacyTablesMigration 00014：按生产形态造出遗留表（互相引用的外键、no_delete/no_truncate 行触发器、
// 专用触发器函数、备份表），Up 后全部删除并补 pick_code 索引、日志保留天数提升到 7；
// 整段重复执行幂等，Down 只删索引，再次 Up 可恢复；空库直接 Up 也能通过（IF EXISTS）。
func TestDropLegacyTablesMigration(t *testing.T) {
	create := isolatedPostgres(t)
	ctx := context.Background()
	database := create("drop_legacy_db")
	provider, err := newProvider(database, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(ctx, 13); err != nil {
		t.Fatal(err)
	}
	legacy := `
CREATE FUNCTION share_export_recovery_ledger_no_delete() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN RAISE EXCEPTION 'no delete'; END$$;
CREATE FUNCTION share_export_recovery_ledger_no_truncate() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN RAISE EXCEPTION 'no truncate'; END$$;
CREATE FUNCTION share_export_recovery_token_guard() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN RETURN NEW; END$$;
CREATE FUNCTION share_export_recovery_catalog_guard() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN RETURN NEW; END$$;
CREATE FUNCTION update_media_library_timestamp() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN NEW.updated_at=now(); RETURN NEW; END$$;
CREATE TABLE t_share_export_recovery_token(id bigint PRIMARY KEY);
CREATE TABLE t_share_export_recovery_fence(owner_key text PRIMARY KEY, bootstrap_id bigint, active_reconciliation_id bigint);
CREATE TABLE t_share_export_recovery_bootstrap(id bigint PRIMARY KEY, owner_key text REFERENCES t_share_export_recovery_fence(owner_key));
CREATE TABLE t_share_export_recovery_catalog(id bigint PRIMARY KEY, owner_key text REFERENCES t_share_export_recovery_fence(owner_key));
CREATE TABLE t_share_export_reconciliation(id bigint PRIMARY KEY, owner_key text REFERENCES t_share_export_recovery_fence(owner_key), bootstrap_id bigint REFERENCES t_share_export_recovery_bootstrap(id));
ALTER TABLE t_share_export_recovery_fence ADD CONSTRAINT share_export_recovery_fence_bootstrap_fk FOREIGN KEY (bootstrap_id) REFERENCES t_share_export_recovery_bootstrap(id);
ALTER TABLE t_share_export_recovery_fence ADD CONSTRAINT share_export_recovery_fence_active_fk FOREIGN KEY (active_reconciliation_id) REFERENCES t_share_export_reconciliation(id);
CREATE TABLE t_share_export_reconciliation_member(reconciliation_id bigint REFERENCES t_share_export_reconciliation(id), member_kind text, PRIMARY KEY(reconciliation_id, member_kind));
CREATE TABLE t_share_export_reconciliation_ack(reconciliation_id bigint, member_kind text, FOREIGN KEY(reconciliation_id, member_kind) REFERENCES t_share_export_reconciliation_member);
CREATE TABLE t_share_export_reconciliation_action(reconciliation_id bigint, member_kind text, FOREIGN KEY(reconciliation_id, member_kind) REFERENCES t_share_export_reconciliation_member);
INSERT INTO t_share_export_recovery_fence(owner_key) VALUES ('share:default');
DO $$DECLARE t text; BEGIN
 FOREACH t IN ARRAY ARRAY['t_share_export_recovery_token','t_share_export_recovery_fence','t_share_export_recovery_bootstrap','t_share_export_recovery_catalog','t_share_export_reconciliation','t_share_export_reconciliation_member','t_share_export_reconciliation_ack','t_share_export_reconciliation_action'] LOOP
  EXECUTE format('CREATE TRIGGER %I BEFORE DELETE ON %I FOR EACH ROW EXECUTE FUNCTION share_export_recovery_ledger_no_delete()', t||'_a2_no_delete', t);
  EXECUTE format('CREATE TRIGGER %I BEFORE TRUNCATE ON %I FOR EACH STATEMENT EXECUTE FUNCTION share_export_recovery_ledger_no_truncate()', t||'_a2_no_truncate', t);
 END LOOP; END$$;
CREATE TRIGGER t_share_export_recovery_token_a2_monotonic BEFORE UPDATE ON t_share_export_recovery_token FOR EACH ROW EXECUTE FUNCTION share_export_recovery_token_guard();
CREATE TRIGGER t_share_export_recovery_catalog_a2_interval BEFORE INSERT ON t_share_export_recovery_catalog FOR EACH ROW EXECUTE FUNCTION share_export_recovery_catalog_guard();
CREATE TABLE t_task_step(id serial PRIMARY KEY, updated_at timestamptz);
CREATE TABLE t_pending_media_item(id serial PRIMARY KEY, updated_at timestamptz);
CREATE TABLE t_media_sync_index(id serial PRIMARY KEY, updated_at timestamptz);
CREATE TRIGGER update_task_step_timestamp_trigger BEFORE UPDATE ON t_task_step FOR EACH ROW EXECUTE FUNCTION update_media_library_timestamp();
CREATE TRIGGER update_pending_media_item_timestamp_trigger BEFORE UPDATE ON t_pending_media_item FOR EACH ROW EXECUTE FUNCTION update_media_library_timestamp();
CREATE TRIGGER update_media_sync_index_timestamp_trigger BEFORE UPDATE ON t_media_sync_index FOR EACH ROW EXECUTE FUNCTION update_media_library_timestamp();
CREATE TABLE t_strm_file_bak_20261019 AS SELECT * FROM t_strm_file;
UPDATE t_system_config SET config_val='1' WHERE config_key='log_save_day_limit';
INSERT INTO t_system_config(config_key, config_val) SELECT 'log_save_day_limit','1' WHERE NOT EXISTS (SELECT 1 FROM t_system_config WHERE config_key='log_save_day_limit');`
	if _, err := database.Exec(legacy); err != nil {
		t.Fatalf("构造遗留表失败: %v", err)
	}
	if !scalar[bool](t, database, `SELECT to_regclass('t_strm_config_backup_v8') IS NOT NULL`) {
		t.Fatal("00008 应已建 t_strm_config_backup_v8")
	}
	const legacyTables = `SELECT count(*) FROM pg_class WHERE relkind='r' AND relname IN ('t_share_export_recovery_token','t_share_export_recovery_fence','t_share_export_recovery_bootstrap','t_share_export_recovery_catalog','t_share_export_reconciliation','t_share_export_reconciliation_member','t_share_export_reconciliation_ack','t_share_export_reconciliation_action','t_task_step','t_pending_media_item','t_media_sync_index','t_strm_file_bak_20261019','t_strm_config_backup_v8')`
	const legacyFuncs = `SELECT count(*) FROM pg_proc WHERE proname IN ('share_export_recovery_ledger_no_delete','share_export_recovery_ledger_no_truncate','share_export_recovery_token_guard','share_export_recovery_catalog_guard','update_media_library_timestamp')`
	const pickIndex = `SELECT EXISTS(SELECT 1 FROM pg_indexes WHERE tablename='t_strm_file' AND indexname='idx_strm_file_pick_code')`
	if n := scalar[int](t, database, legacyTables); n != 13 {
		t.Fatalf("构造后遗留表 %d 张，期望 13", n)
	}
	if _, err := provider.UpTo(ctx, 14); err != nil {
		t.Fatalf("00014 失败: %v", err)
	}
	if n := scalar[int](t, database, legacyTables); n != 0 {
		t.Fatalf("00014 后仍有 %d 张遗留表", n)
	}
	if n := scalar[int](t, database, legacyFuncs); n != 0 {
		t.Fatalf("00014 后仍有 %d 个遗留函数", n)
	}
	if !scalar[bool](t, database, pickIndex) {
		t.Fatal("00014 未创建 idx_strm_file_pick_code")
	}
	if v := scalar[string](t, database, `SELECT config_val FROM t_system_config WHERE config_key='log_save_day_limit'`); v != "7" {
		t.Fatalf("日志保留天数 %s，期望 7", v)
	}
	// 用户之后自行设置的更大值不被改动；整段重复执行幂等。
	if _, err := database.Exec(`UPDATE t_system_config SET config_val='14' WHERE config_key='log_save_day_limit'`); err != nil {
		t.Fatal(err)
	}
	content, err := fs.ReadFile(migrationFiles, "migrations/00014_drop_legacy_tables.sql")
	if err != nil {
		t.Fatal(err)
	}
	up := strings.SplitN(string(content), "-- +goose Down", 2)[0]
	tx, err := database.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(up); err != nil {
		_ = tx.Rollback()
		t.Fatalf("重复执行失败: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if v := scalar[string](t, database, `SELECT config_val FROM t_system_config WHERE config_key='log_save_day_limit'`); v != "14" {
		t.Fatalf("已配置的 14 天被改为 %s", v)
	}
	if _, err := provider.Down(ctx); err != nil {
		t.Fatalf("Down 失败: %v", err)
	}
	if scalar[bool](t, database, pickIndex) {
		t.Fatal("Down 未删除 pick_code 索引")
	}
	if err := Up(ctx, database); err != nil {
		t.Fatalf("Down 后再次 Up 失败: %v", err)
	}
	if !scalar[bool](t, database, pickIndex) {
		t.Fatal("再次 Up 后 pick_code 索引应存在")
	}

	// 全新库：没有任何遗留对象，直接 Up 到最新。
	fresh := create("drop_legacy_fresh_db")
	if err := Up(ctx, fresh); err != nil {
		t.Fatalf("空库 Up 失败: %v", err)
	}
	if !scalar[bool](t, fresh, pickIndex) || scalar[int](t, fresh, legacyTables) != 0 {
		t.Fatal("空库 Up 后状态不符")
	}
	if v := scalar[string](t, fresh, `SELECT config_val FROM t_system_config WHERE config_key='log_save_day_limit'`); v != "7" {
		t.Fatalf("空库日志保留天数 %s，期望 7", v)
	}
}

// TestEmbyServerUnifyWeeklyKeepMigration 00016：空 t_emby_server 时用旧 emby_url 回填默认实例并删旧配置；
// 仍是初始形态（停用、未清空、每天 0 点）的全量任务改为每周日 05:00 保留模式（仍停用），改过的任务不动；重复执行幂等；Down 还原周期。
func TestEmbyServerUnifyWeeklyKeepMigration(t *testing.T) {
	database := isolatedPostgres(t)("emby_unify_weekly_keep")
	provider, err := newProvider(database, false)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if _, err := provider.UpTo(ctx, 15); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`INSERT INTO t_system_config(config_key, config_val) VALUES ('emby_url', ' http://192.168.31.12:8096 '), ('emby_api_key', 'k1'), ('emby_enabled', 'true')`,
		`INSERT INTO t_cloud_115(id, name) VALUES (2, '主号'), (3, '小号')`,
		`INSERT INTO t_strm_config(id, cloud115_id, net_disk_path, local_path, cron) VALUES (1, 2, '/a', '/l/a', '0 0 * * *'), (2, 2, '/b', '/l/b', '0 0 * * *'), (3, 3, '/c', '/l/c', '0 0 * * *')`,
		`INSERT INTO t_cron_task(id, task_name, task_type, strm_config_id, cron_expr, status, handler, params) VALUES
			(901, 'STRM全量生成-/a', 'x', 1, '0 0 * * *', 'disabled', 'full_generate', '{}'),
			(902, 'STRM全量生成-/b', 'x', 2, '0 0 * * *', 'enabled', 'full_generate', '{}'),
			(903, 'STRM全量生成-/c', 'x', 3, '0 0 * * *', 'disabled', 'full_generate', '{"clear_before_generate": true}'),
			(904, '其他', 'x', NULL, '0 0 * * *', 'disabled', 'behavior_sync', '{}')`,
	} {
		if _, err := database.ExecContext(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	check := func(stage string) {
		t.Helper()
		if n := scalar[int](t, database, `SELECT count(*) FROM t_emby_server WHERE is_default AND enabled AND base_url='http://192.168.31.12:8096' AND api_key='k1'`); n != 1 {
			t.Fatalf("%s: 默认 Emby 实例 %d 条，期望 1", stage, n)
		}
		if n := scalar[int](t, database, `SELECT count(*) FROM t_emby_server`); n != 1 {
			t.Fatalf("%s: Emby 实例 %d 条，期望 1", stage, n)
		}
		if n := scalar[int](t, database, `SELECT count(*) FROM t_system_config WHERE config_key IN ('emby_url','emby_api_key')`); n != 0 {
			t.Fatalf("%s: 旧 Emby 配置仍有 %d 条", stage, n)
		}
		if n := scalar[int](t, database, `SELECT count(*) FROM t_system_config WHERE config_key='emby_enabled'`); n != 1 {
			t.Fatalf("%s: emby_enabled 不应删除", stage)
		}
		got := scalar[string](t, database, `SELECT string_agg(id||':'||cron_expr||':'||status||':'||task_name, '|' ORDER BY id) FROM t_cron_task WHERE id>900`)
		want := "901:0 0 5 * * 0:disabled:STRM每周全量（保留）-/a|902:0 0 * * *:enabled:STRM全量生成-/b|903:0 0 * * *:disabled:STRM全量生成-/c|904:0 0 * * *:disabled:其他"
		if got != want {
			t.Fatalf("%s: 任务 %s，期望 %s", stage, got, want)
		}
		if got := scalar[string](t, database, `SELECT string_agg(id||':'||cron, '|' ORDER BY id) FROM t_strm_config`); got != "1:0 0 5 * * 0|2:0 0 * * *|3:0 0 * * *" {
			t.Fatalf("%s: t_strm_config.cron %s", stage, got)
		}
	}
	if _, err := provider.UpTo(ctx, 16); err != nil {
		t.Fatalf("00016 失败: %v", err)
	}
	check("Up")
	// 重复执行：即使又出现旧配置，也因 t_emby_server 非空而不重复回填，只删旧配置。
	if _, err := database.ExecContext(ctx, `INSERT INTO t_system_config(config_key, config_val) VALUES ('emby_url', 'http://other:8096')`); err != nil {
		t.Fatal(err)
	}
	content, err := fs.ReadFile(migrationFiles, "migrations/00016_emby_server_unify_weekly_keep.sql")
	if err != nil {
		t.Fatal(err)
	}
	up, down, ok := strings.Cut(string(content), "-- +goose Down")
	if !ok {
		t.Fatal("缺少 Down")
	}
	if _, err := database.ExecContext(ctx, up); err != nil {
		t.Fatalf("重复执行失败: %v", err)
	}
	check("重复执行")
	if _, err := provider.Down(ctx); err != nil {
		t.Fatalf("Down 失败: %v", err)
	}
	if got := scalar[string](t, database, `SELECT string_agg(id||':'||cron_expr||':'||task_name, '|' ORDER BY id) FROM t_cron_task WHERE id=901`); got != "901:0 0 * * *:STRM全量生成-/a" {
		t.Fatalf("Down 后任务 %s", got)
	}
	if got := scalar[string](t, database, `SELECT cron FROM t_strm_config WHERE id=1`); got != "0 0 * * *" {
		t.Fatalf("Down 后 t_strm_config.cron %s", got)
	}
	if _, err := database.ExecContext(ctx, down); err != nil {
		t.Fatalf("Down 重复执行失败: %v", err)
	}
	if err := Up(ctx, database); err != nil {
		t.Fatalf("Down 后再次 Up 失败: %v", err)
	}
	check("再次 Up")

	// 已有 Emby 实例时不回填，旧配置照删。
	other := isolatedPostgres(t)("emby_unify_existing")
	p2, err := newProvider(other, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p2.UpTo(ctx, 15); err != nil {
		t.Fatal(err)
	}
	if _, err := other.ExecContext(ctx, `INSERT INTO t_emby_server(name, base_url, is_default) VALUES ('现有', 'http://e:8096', true);
		INSERT INTO t_system_config(config_key, config_val) VALUES ('emby_url', 'http://old:8096'), ('emby_api_key', 'k')`); err != nil {
		t.Fatal(err)
	}
	if _, err := p2.UpTo(ctx, 16); err != nil {
		t.Fatal(err)
	}
	if got := scalar[string](t, other, `SELECT string_agg(base_url, ',') FROM t_emby_server`); got != "http://e:8096" {
		t.Fatalf("已有实例被改: %s", got)
	}
	if n := scalar[int](t, other, `SELECT count(*) FROM t_system_config WHERE config_key IN ('emby_url','emby_api_key')`); n != 0 {
		t.Fatalf("旧配置未删: %d", n)
	}
}
