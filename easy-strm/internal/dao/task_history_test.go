package dao

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"easy-strm/internal/dbmigrate"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
)

// taskHistoryPostgres 在 TMPDIR 下启动全新 PostgreSQL 并执行全部迁移；未设置 PG 二进制目录时跳过。
// 例如：ESTRM_MIGRATE_PG_BIN=/usr/lib/postgresql/17/bin TMPDIR=/tmp go test ./internal/dao -run TaskHistory
func taskHistoryPostgres(t *testing.T) *sql.DB {
	t.Helper()
	bin := os.Getenv("ESTRM_TASK_PG_BIN")
	if bin == "" {
		bin = os.Getenv("ESTRM_MIGRATE_PG_BIN")
	}
	if bin == "" {
		t.Skip("设置 ESTRM_MIGRATE_PG_BIN（或 ESTRM_TASK_PG_BIN）后在 TMPDIR 下启动隔离 PostgreSQL 运行任务历史测试")
	}
	root, err := os.MkdirTemp(os.Getenv("TMPDIR"), "task-history-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	data := filepath.Join(root, "data")
	if output, err := exec.Command(filepath.Join(bin, "initdb"), "-D", data, "-A", "trust", "-U", "task_test", "--no-locale", "-E", "UTF8").CombinedOutput(); err != nil {
		t.Fatalf("initdb: %v: %s", err, output)
	}
	logFile, err := os.Create(filepath.Join(root, "postgres.log"))
	if err != nil {
		t.Fatal(err)
	}
	server := exec.Command(filepath.Join(bin, "postgres"), "-D", data, "-k", root, "-p", "55443", "-c", "listen_addresses=")
	server.Stdout, server.Stderr = logFile, logFile
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = server.Process.Signal(syscall.SIGTERM)
		_ = server.Wait()
		_ = logFile.Close()
	})
	database, err := sql.Open("postgres", fmt.Sprintf("host=%s port=55443 user=task_test dbname=postgres sslmode=disable", root))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	deadline := time.Now().Add(15 * time.Second)
	for database.Ping() != nil {
		if time.Now().After(deadline) {
			t.Fatal("isolated PostgreSQL 启动超时")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := dbmigrate.Up(context.Background(), database); err != nil {
		t.Fatal(err)
	}
	return database
}

func newHistoryStore(t *testing.T) (*miniredis.Miniredis, *TaskRedisDAO, *sql.DB) {
	t.Helper()
	database := taskHistoryPostgres(t)
	mini := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mini.Addr()})
	t.Cleanup(func() { client.Close() })
	lastTaskArchive.Range(func(key, _ interface{}) bool { lastTaskArchive.Delete(key); return true })
	return mini, NewTaskRedisDAO(client).WithHistory(NewTaskHistoryDAO(database)), database
}

func historyScalar[T any](t *testing.T, database *sql.DB, query string, args ...interface{}) T {
	t.Helper()
	var value T
	if err := database.QueryRow(query, args...).Scan(&value); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return value
}

func TestTaskHistoryArchiveLifecycle(t *testing.T) {
	mini, store, database := newHistoryStore(t)

	if err := store.Create("t1", "share_transfer", "转存 A"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateStatus("t1", "transferring"); err != nil {
		t.Fatal(err)
	}
	running, _ := store.Get("t1")
	if running["start_time"] == nil || running["end_time"] != nil {
		t.Fatalf("进入执行状态应写 start_time: %v", running)
	}
	if count := historyScalar[int](t, database, `SELECT count(*) FROM t_task_history`); count != 0 {
		t.Fatalf("活跃任务不应落库: %d", count)
	}
	if err := store.UpdateMetadata("t1", map[string]interface{}{
		"share_transfer_password": "secret-pass", "share_code": "abc",
		"failed_items": []interface{}{map[string]interface{}{"file_name": "Movie.2024.mkv", "reason": "空间不足", "category": "cloud115_failed"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateProgress("t1", 2, 2, 1, 1); err != nil {
		t.Fatal(err)
	}
	if err := store.SetError("t1", "部分失败"); err != nil {
		t.Fatal(err)
	}

	row := map[string]interface{}{}
	var metadataRaw, failedRaw []byte
	var effective string
	var failedCount int
	var finished sql.NullTime
	if err := database.QueryRow(`SELECT metadata, failed_items, failed_item_count, effective_status, finished_at FROM t_task_history WHERE id='t1'`).
		Scan(&metadataRaw, &failedRaw, &failedCount, &effective, &finished); err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(metadataRaw, &row)
	if strings.Contains(string(metadataRaw), "secret-pass") || row["share_transfer_password"] != nil || row[TaskCredentialsRedactedKey] != true {
		t.Fatalf("落库 metadata 未脱敏: %s", metadataRaw)
	}
	if row["failed_items"] != nil || failedCount != 1 || !strings.Contains(string(failedRaw), "Movie.2024.mkv") {
		t.Fatalf("失败项应单独存列: %s %d %s", metadataRaw, failedCount, failedRaw)
	}
	if effective != "partial_success" || !finished.Valid {
		t.Fatalf("有效状态/结束时间错误: %s %v", effective, finished)
	}
	// 带提取码的任务 Redis 仍保留 24h（重试需要原值）
	if ttl := mini.TTL(taskKeyPrefix + "t1"); ttl < 23*time.Hour {
		t.Fatalf("敏感任务 Redis TTL 应保持 24h: %v", ttl)
	}

	// 普通任务归档后 TTL 缩到 1h
	if err := store.Create("t2", "strm_generate", "STRM 生成"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateStatus("t2", "completed"); err != nil {
		t.Fatal(err)
	}
	if ttl := mini.TTL(taskKeyPrefix + "t2"); ttl > time.Hour || ttl <= 0 {
		t.Fatalf("已归档任务 Redis TTL 应为 1h: %v", ttl)
	}

	// Redis 过期后从 PG 读取完整数据（含失败项，不含提取码）
	mini.Del(taskKeyPrefix + "t1")
	task, err := store.Get("t1")
	if err != nil || task == nil {
		t.Fatalf("应回落 PG: %v %v", task, err)
	}
	metadata := task["metadata"].(map[string]interface{})
	if items, _ := metadata["failed_items"].([]interface{}); len(items) != 1 || metadata["share_transfer_password"] != nil {
		t.Fatalf("PG 详情错误: %v", metadata)
	}
	if _, ok := task["progress"].(float64); !ok {
		t.Fatalf("数字类型应与 Redis JSON 一致(float64): %T", task["progress"])
	}
	if task["start_time"] == nil || task["end_time"] == nil {
		t.Fatalf("PG 详情缺开始/结束时间: %v", task)
	}

	// GetAll 清理过期 ID；GetUnified 合并 PG 最近任务
	all, err := store.GetAll()
	if err != nil || len(all) != 1 {
		t.Fatalf("GetAll 应只剩 Redis 中的 t2: %v %v", all, err)
	}
	if ids, _ := mini.List(taskListKey); len(ids) != 1 || ids[0] != "t2" {
		t.Fatalf("过期 ID 未从列表清理: %v", ids)
	}
	unified, err := store.GetUnified()
	if err != nil || len(unified) != 2 {
		t.Fatalf("GetUnified 应合并 Redis 与 PG: %d %v", len(unified), err)
	}

	// Delete 同时删 PG
	if err := store.Delete("t1"); err != nil {
		t.Fatal(err)
	}
	if task, _ := store.Get("t1"); task != nil {
		t.Fatal("删除后仍可读到")
	}
}

func TestTaskHistoryDebounceAndBackfill(t *testing.T) {
	mini, store, database := newHistoryStore(t)
	if err := store.Create("d1", "organize", "整理"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateStatus("d1", "completed"); err != nil {
		t.Fatal(err)
	}
	// 紧接着的终态更新在去抖窗口内，只登记待归档
	if err := store.UpdateMetadata("d1", map[string]interface{}{"result_summary": "ok"}); err != nil {
		t.Fatal(err)
	}
	if members, _ := mini.Members(taskUnarchivedKey); len(members) != 1 {
		t.Fatalf("应登记待归档: %v", members)
	}
	lastTaskArchive.Delete("d1")
	if archived, err := store.ArchiveTerminalTasks(false); err != nil || archived != 1 {
		t.Fatalf("重试归档: %d %v", archived, err)
	}
	if summary := historyScalar[string](t, database, `SELECT metadata->>'result_summary' FROM t_task_history WHERE id='d1'`); summary != "ok" {
		t.Fatalf("重试后应写入最终状态: %s", summary)
	}

	// 升级前的旧任务：只在 Redis，没有 metadata / end_time
	legacy := `{"task_id":"old","task_type":"strm_generate","task_name":"旧任务","status":"failed","priority":5,"progress":10,"total_files":0,"processed_files":0,"success_files":0,"failed_files":0,"error_message":"x","create_time":"2026-11-01 10:00:00","update_time":"2026-11-01 10:05:00"}`
	mini.Set(taskKeyPrefix+"old", legacy)
	mini.RPush(taskListKey, "old")
	if archived, err := store.ArchiveTerminalTasks(true); err != nil || archived < 1 {
		t.Fatalf("启动补写: %d %v", archived, err)
	}
	if finished := historyScalar[string](t, database, `SELECT to_char(finished_at,'YYYY-MM-DD HH24:MI:SS') FROM t_task_history WHERE id='old'`); finished != "2026-11-01 10:05:00" {
		t.Fatalf("旧任务结束时间应取 update_time: %s", finished)
	}
	// 重复补写幂等
	if _, err := store.ArchiveTerminalTasks(true); err != nil {
		t.Fatal(err)
	}
	if count := historyScalar[int](t, database, `SELECT count(*) FROM t_task_history WHERE id='old'`); count != 1 {
		t.Fatalf("重复补写产生重复行: %d", count)
	}

	// 保留天数清理
	deleted, err := store.History().DeleteFinishedBefore(context.Background(), time.Date(2026, 11, 2, 0, 0, 0, 0, time.Local))
	if err != nil || deleted != 1 {
		t.Fatalf("保留天数清理: %d %v", deleted, err)
	}
}

func seedHistoryTask(t *testing.T, store *TaskRedisDAO, id, kind, name, created, status string, metadata map[string]interface{}) {
	t.Helper()
	task := map[string]interface{}{
		"task_id": id, "task_type": kind, "task_name": name, "status": status, "priority": 5, "progress": 100,
		"total_files": 1, "processed_files": 1, "success_files": 0, "failed_files": 0, "error_message": "",
		"metadata": metadata, "create_time": created, "update_time": created, "end_time": created,
	}
	if err := store.History().Upsert(context.Background(), task); err != nil {
		t.Fatal(err)
	}
}

func TestTaskHistoryListPageFilters(t *testing.T) {
	_, store, _ := newHistoryStore(t)
	for index := 0; index < 25; index++ {
		status := "completed"
		if index%5 == 0 {
			status = "failed"
		}
		metadata := map[string]interface{}{"server_id": index % 2}
		if index == 7 {
			metadata["failed_items"] = []interface{}{map[string]interface{}{"file_name": "Special_Episode%01.mkv"}}
		}
		kind := "strm_generate"
		if index%3 == 0 {
			kind = "emby_refresh"
		}
		seedHistoryTask(t, store, fmt.Sprintf("h%02d", index), kind, fmt.Sprintf("历史任务 %d", index), fmt.Sprintf("2026-11-%02d 08:00:00", index+1), status, metadata)
	}
	// h24 已在 PG 中，又以同 ID 重新运行（恢复/重试）：列表中只能出现 Redis 里的活跃版本
	if err := store.Create("h24", "strm_generate", "运行中任务"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateStatus("h24", "running"); err != nil {
		t.Fatal(err)
	}

	page1, err := store.ListPage(TaskListFilter{Page: 1, PageSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	if page1.Total != 25 || len(page1.Tasks) != 10 || page1.Tasks[0]["task_id"] != "h24" || page1.Tasks[0]["status"] != "running" || page1.ActiveCount != 1 {
		t.Fatalf("第一页应置顶运行中任务: total=%d len=%d first=%v active=%d", page1.Total, len(page1.Tasks), page1.Tasks[0]["task_id"], page1.ActiveCount)
	}
	if page1.Tasks[1]["task_id"] != "h23" || page1.Tasks[2]["task_id"] != "h22" {
		t.Fatalf("历史按创建时间倒序: %v %v", page1.Tasks[1]["task_id"], page1.Tasks[2]["task_id"])
	}
	page3, err := store.ListPage(TaskListFilter{Page: 3, PageSize: 10})
	if err != nil || len(page3.Tasks) != 5 || page3.Tasks[4]["task_id"] != "h00" {
		t.Fatalf("末页错误: %v %v", page3, err)
	}
	seen := map[string]bool{}
	for page := 1; page <= 3; page++ {
		result, _ := store.ListPage(TaskListFilter{Page: page, PageSize: 10})
		for _, task := range result.Tasks {
			id := task["task_id"].(string)
			if seen[id] {
				t.Fatalf("分页重复: %s", id)
			}
			seen[id] = true
		}
	}
	if len(seen) != 25 {
		t.Fatalf("分页遗漏: %d", len(seen))
	}

	failed, err := store.ListPage(TaskListFilter{Statuses: []string{"failed"}, PageSize: 50})
	if err != nil || failed.Total != 5 || failed.StatusCounts["completed"] != 19 || failed.StatusCounts["running"] != 1 {
		t.Fatalf("状态筛选/计数: total=%d counts=%v err=%v", failed.Total, failed.StatusCounts, err)
	}
	typed, _ := store.ListPage(TaskListFilter{Types: []string{"emby_refresh"}, ServerID: "1", PageSize: 50})
	if typed.Total != 4 { // index 3,9,15,21
		t.Fatalf("类型+实例筛选: %d", typed.Total)
	}
	keyword, _ := store.ListPage(TaskListFilter{Keyword: "episode%01", PageSize: 50})
	if keyword.Total != 1 || keyword.Tasks[0]["task_id"] != "h07" {
		t.Fatalf("失败文件名关键字（含通配符转义）: %v", keyword.Tasks)
	}
	byName, _ := store.ListPage(TaskListFilter{Keyword: "运行中", PageSize: 50})
	if byName.Total != 1 || byName.Tasks[0]["task_id"] != "h24" {
		t.Fatalf("活跃任务关键字: %v", byName.Tasks)
	}
	ranged, _ := store.ListPage(TaskListFilter{CreatedFrom: "2026-11-10 00:00:00", CreatedTo: "2026-11-12 23:59:59", PageSize: 50})
	if ranged.Total != 3 {
		t.Fatalf("时间范围: %d", ranged.Total)
	}

	trend, err := store.DailyTrend([]string{"strm_generate"}, time.Date(2026, 11, 1, 0, 0, 0, 0, time.Local))
	if err != nil || trend["2026-11-02"].Total != 1 || trend["2026-11-06"].Failed != 1 || trend["2026-11-04"].Total != 0 || trend["2026-11-11"].Failed != 1 {
		t.Fatalf("按天统计: %v %v", trend, err)
	}

	deleted, err := store.CleanupFinished(nil, "2026-11-05 00:00:00", nil)
	if err != nil || len(deleted) != 4 {
		t.Fatalf("按时间清理: %v %v", deleted, err)
	}
	deleted, err = store.CleanupFinished([]string{"h24", "h10"}, "", nil)
	if err != nil || len(deleted) != 1 || deleted[0] != "h10" {
		t.Fatalf("勾选清理不得删除活跃任务: %v %v", deleted, err)
	}
	deleted, err = store.CleanupFinished(nil, "", []string{"failed"})
	if err != nil {
		t.Fatal(err)
	}
	if live, _ := store.Get("h24"); live == nil || live["status"] != "running" {
		t.Fatal("活跃任务被清理")
	}
	if old, _ := store.History().Get(context.Background(), "h24"); old == nil {
		t.Fatal("已恢复为活跃的任务的旧历史不应被批量清理")
	}
}

// GetRecent 在 SQL 中限量读取历史，结果须与 GetUnified 的前 N 条一致；GetUnifiedSince 只取水位之后更新的历史。
func TestTaskHistoryRecentLimitAndSince(t *testing.T) {
	_, store, database := newHistoryStore(t)
	now := time.Now()
	for index := 0; index < 6; index++ {
		created := now.Add(-time.Duration(60-index) * time.Minute).Format(TaskTimeLayout)
		if _, err := database.Exec(`INSERT INTO t_task_history(id, task_type, status, effective_status, created_at, updated_at)
VALUES($1, 'organize', 'completed', 'completed', $2::timestamp, $2::timestamp)`, fmt.Sprintf("h%d", index), created); err != nil {
			t.Fatal(err)
		}
	}
	// 过期历史不应进入任何结果
	if _, err := database.Exec(`INSERT INTO t_task_history(id, status, created_at, updated_at) VALUES('stale', 'completed', $1::timestamp, $1::timestamp)`,
		now.Add(-48*time.Hour).Format(TaskTimeLayout)); err != nil {
		t.Fatal(err)
	}
	if err := store.Create("active", "organize", "运行中"); err != nil {
		t.Fatal(err)
	}

	all, err := store.GetUnified()
	if err != nil || len(all) != 7 {
		t.Fatalf("GetUnified 应含 Redis 1 条 + 24h 内历史 6 条: %d %v", len(all), err)
	}
	recent, err := store.GetRecent(3)
	if err != nil || len(recent) != 3 {
		t.Fatalf("GetRecent(3) 结果数错误: %d %v", len(recent), err)
	}
	for index := range recent {
		if recent[index]["task_id"] != all[index]["task_id"] {
			t.Fatalf("GetRecent 应与 GetUnified 前 N 条一致: %v vs %v", recent[index]["task_id"], all[index]["task_id"])
		}
	}

	since, err := store.GetUnifiedSince(now.Add(-57*time.Minute - 30*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, task := range since {
		ids = append(ids, fmt.Sprint(task["task_id"]))
	}
	if strings.Join(ids, ",") != "active,h5,h4,h3" {
		t.Fatalf("GetUnifiedSince 应只含 Redis 任务与水位后的历史: %v", ids)
	}
	wide, err := store.GetUnifiedSince(now.Add(-72 * time.Hour))
	if err != nil || len(wide) != 7 {
		t.Fatalf("since 早于 24h 时应按 24h 截断: %d %v", len(wide), err)
	}
}

// TestTaskHistorySurvivesRedisFlush 专用 Redis 被清空（换实例、FLUSHALL、数据丢失）后，
// 已结束任务的历史与详情仍从 PG 读出：PG 是终态任务的真源。
func TestTaskHistorySurvivesRedisFlush(t *testing.T) {
	mini, store, _ := newHistoryStore(t)
	for id, status := range map[string]string{"done": "completed", "bad": "failed", "stop": "cancelled"} {
		if err := store.Create(id, "strm_generate", "任务 "+id); err != nil {
			t.Fatal(err)
		}
		if status == "failed" {
			if err := store.SetError(id, "115请求失败"); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := store.UpdateStatus(id, status); err != nil {
			t.Fatal(err)
		}
	}
	mini.FlushAll()
	unified, err := store.GetUnified()
	if err != nil || len(unified) != 3 {
		t.Fatalf("清空 Redis 后应从 PG 读到 3 条历史: %d %v", len(unified), err)
	}
	task, err := store.Get("bad")
	if err != nil || task == nil || task["status"] != "failed" || task["error_message"] == nil {
		t.Fatalf("清空 Redis 后失败任务详情应从 PG 读取: %v %v", task, err)
	}
}
