package dao

import (
	"database/sql"
	"encoding/json"
	"testing"
	"time"

	"easy-strm/internal/domain"
)

// strmOutputPostgres 启动隔离 PG 并把包级 DB 指向它（StrmConfigDAO 使用全局 DB），测试结束恢复。
func strmOutputPostgres(t *testing.T) *sql.DB {
	t.Helper()
	database := taskHistoryPostgres(t)
	previous := DB
	DB = database
	t.Cleanup(func() { DB = previous })
	for _, query := range []string{
		`INSERT INTO t_cloud_115(id,name) VALUES (1,'主账号'),(2,'副账号')`,
		`INSERT INTO t_media_source(id,name,source_type,path,cloud115_id) VALUES (10,'电影库','cloud115','/影视/电影',1)`,
	} {
		if _, err := database.Exec(query); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	return database
}

func intPtr(v int) *int { return &v }

// 隔离 PG：ESTRM_MIGRATE_PG_BIN=/usr/lib/postgresql/17/bin TMPDIR=/tmp go test ./internal/dao -run StrmOutput
func TestStrmOutputSaveAndListPostgres(t *testing.T) {
	database := strmOutputPostgres(t)
	d := NewStrmConfigDAO()

	attached := &domain.StrmConfig{Cloud115Id: 1, NetDiskPath: "/影视/电影", LocalPath: "/strm/movie", Extension: ".mkv",
		BehaviorSyncEnabled: true, BehaviorSyncInterval: 900, MediaSourceID: intPtr(10)}
	if err := d.SaveOutput(attached); err != nil {
		t.Fatal(err)
	}
	if attached.ID == 0 || attached.CreateTime.IsZero() || attached.UpdateTime.IsZero() {
		t.Fatalf("新建未回填 id/时间: %+v", attached)
	}
	if attached.Cron != "" {
		t.Fatalf("新接口不写 cron，got %q", attached.Cron)
	}
	var syncMode string
	var maxConcurrency int
	if err := database.QueryRow(`SELECT sync_mode, max_concurrency FROM t_strm_config WHERE id=$1`, attached.ID).Scan(&syncMode, &maxConcurrency); err != nil {
		t.Fatal(err)
	}
	if syncMode != "manual" || maxConcurrency != 1 {
		t.Fatalf("默认值: sync_mode=%q max_concurrency=%d", syncMode, maxConcurrency)
	}

	unattached := &domain.StrmConfig{Cloud115Id: 2, NetDiskPath: "/其他", LocalPath: "/strm/other", Extension: ".mp4", BehaviorSyncInterval: 600}
	if err := d.SaveOutput(unattached); err != nil {
		t.Fatal(err)
	}

	// 两条定时任务：一条有 last/next（带微秒），一条全部为 NULL。
	next := time.Date(2026, 12, 1, 3, 4, 5, 123456000, time.UTC)
	last := time.Date(2026, 11, 30, 23, 59, 59, 0, time.UTC)
	if _, err := database.Exec(`INSERT INTO t_cron_task(task_name,task_type,handler,cloud115_id,strm_config_id,cron_expr,status,last_run_time,next_run_time,last_run_status,params)
		VALUES ('电影全量','full_generate','full_generate',1,$1,'0 3 * * *','enabled',$2::timestamp,$3::timestamp,'success',jsonb_build_object('cloud115_id',1,'strm_config_id',$1::integer)),
		       ('电影增量','incremental_generate','incremental_generate',1,$1,'*/30 * * * *','disabled',NULL,NULL,NULL,jsonb_build_object('cloud115_id',1,'strm_config_id',$1::integer))`,
		attached.ID, "2026-11-30 23:59:59", "2026-12-01 03:04:05.123456"); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`INSERT INTO t_strm_file(strm_config_id,file_name,file_path) VALUES ($1,'a.mkv','/影视/电影/a.mkv'),($1,'b.mkv','/影视/电影/b.mkv')`, attached.ID); err != nil {
		t.Fatal(err)
	}

	all, err := d.ListOutputs(domain.StrmOutputFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || all[0].ID != attached.ID || all[1].ID != unattached.ID {
		t.Fatalf("排序（已关联在前、未关联 NULLS LAST）: %+v", all)
	}
	got := all[0]
	if got.MediaSourceName != "电影库" || got.FileCount != 2 || got.MediaSourceID == nil || *got.MediaSourceID != 10 {
		t.Fatalf("已关联输出: name=%q files=%d source=%v", got.MediaSourceName, got.FileCount, got.MediaSourceID)
	}
	if !got.BehaviorSyncEnabled || got.BehaviorSyncInterval != 900 || got.Extension != ".mkv" {
		t.Fatalf("字段: %+v", got.StrmConfig)
	}
	if len(got.Schedules) != 2 {
		t.Fatalf("定时任务: %+v", got.Schedules)
	}
	full, incr := got.Schedules[0], got.Schedules[1]
	if full.TaskName != "电影全量" || full.Handler != "full_generate" || full.Status != "enabled" || full.LastRunStatus != "success" {
		t.Fatalf("full: %+v", full)
	}
	if full.NextRunTime == nil || !full.NextRunTime.Equal(next) || full.LastRunTime == nil || !full.LastRunTime.Equal(last) {
		t.Fatalf("时间戳: next=%v last=%v", full.NextRunTime, full.LastRunTime)
	}
	if incr.NextRunTime != nil || incr.LastRunTime != nil || incr.LastRunStatus != "" {
		t.Fatalf("NULL 时间戳/状态应为空: %+v", incr)
	}

	// 与 /cron/tasks 直接 Scan 的值在 JSON 序列化后一致（避免同一任务两处显示不同时刻）。
	var scannedNext, scannedLast time.Time
	if err := database.QueryRow(`SELECT next_run_time, last_run_time FROM t_cron_task WHERE task_name='电影全量'`).Scan(&scannedNext, &scannedLast); err != nil {
		t.Fatal(err)
	}
	wantJSON, _ := json.Marshal([]time.Time{scannedNext, scannedLast})
	gotJSON, _ := json.Marshal([]time.Time{*full.NextRunTime, *full.LastRunTime})
	if string(wantJSON) != string(gotJSON) {
		t.Fatalf("JSON 与直接 Scan 不一致: got %s want %s", gotJSON, wantJSON)
	}

	// 会话时区非 UTC 时，timestamp（无时区）的 json 输出不带偏移，结果不变。
	if _, err := database.Exec(`ALTER DATABASE postgres SET timezone TO 'Asia/Shanghai'`); err != nil {
		t.Fatal(err)
	}
	database.SetMaxIdleConns(0) // 丢弃旧连接，让新会话读到数据库级时区
	database.SetMaxIdleConns(2)
	again, err := d.ListOutputs(domain.StrmOutputFilter{MediaSourceID: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(again) != 1 || !again[0].Schedules[0].NextRunTime.Equal(next) {
		t.Fatalf("会话时区变化后: %+v", again)
	}

	only, err := d.ListOutputs(domain.StrmOutputFilter{Unattached: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(only) != 1 || only[0].ID != unattached.ID || only[0].MediaSourceName != "" || only[0].FileCount != 0 || len(only[0].Schedules) != 0 || only[0].Schedules == nil {
		t.Fatalf("未关联筛选: %+v", only)
	}
}

func TestStrmOutputSaveUpdateSyncsCronAccountPostgres(t *testing.T) {
	database := strmOutputPostgres(t)
	d := NewStrmConfigDAO()
	if _, err := database.Exec(`INSERT INTO t_strm_config(id,cloud115_id,net_disk_path,local_path,cron,sync_mode,max_concurrency,create_time,update_time)
		VALUES (5,1,'/影视/电影','/strm/movie','0 4 * * *','auto',3,'2026-01-02 03:04:05','2026-01-02 03:04:05')`); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`INSERT INTO t_cron_task(task_name,task_type,handler,cloud115_id,strm_config_id,cron_expr,status,params)
		VALUES ('电影全量','full_generate','full_generate',1,5,'0 4 * * *','enabled','{"cloud115_id":1,"strm_config_id":5,"keep":"x"}')`); err != nil {
		t.Fatal(err)
	}

	cfg := &domain.StrmConfig{ID: 5, Cloud115Id: 2, NetDiskPath: "/新目录", LocalPath: "/strm/new", Extension: ".strm", BehaviorSyncInterval: 600, MediaSourceID: intPtr(10)}
	if err := d.SaveOutput(cfg); err != nil {
		t.Fatal(err)
	}
	// 更新不改 cron、sync_mode、max_concurrency、create_time；回填库里的值。
	if cfg.Cron != "0 4 * * *" {
		t.Fatalf("cron 回填: %q", cfg.Cron)
	}
	want := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if !cfg.CreateTime.Equal(want) {
		t.Fatalf("create_time 回填: %v", cfg.CreateTime)
	}
	stored, err := d.GetByID(5)
	if err != nil {
		t.Fatal(err)
	}
	if stored.SyncMode != "auto" || stored.MaxConcurrency != 3 || stored.Cloud115Id != 2 || stored.NetDiskPath != "/新目录" || stored.MediaSourceID == nil || *stored.MediaSourceID != 10 {
		t.Fatalf("更新后: %+v", stored)
	}
	var account int
	var params, status, expr string
	if err := database.QueryRow(`SELECT cloud115_id, params::text, status, cron_expr FROM t_cron_task WHERE strm_config_id=5`).Scan(&account, &params, &status, &expr); err != nil {
		t.Fatal(err)
	}
	var decoded map[string]interface{}
	_ = json.Unmarshal([]byte(params), &decoded)
	if account != 2 || decoded["cloud115_id"] != float64(2) || decoded["keep"] != "x" || status != "enabled" || expr != "0 4 * * *" {
		t.Fatalf("定时任务账号同步: account=%d params=%s status=%s expr=%s", account, params, status, expr)
	}

	// 解除关联
	if err := d.SetOutputMediaSource(5, nil); err != nil {
		t.Fatal(err)
	}
	if stored, _ = d.GetByID(5); stored.MediaSourceID != nil {
		t.Fatalf("解除关联后 media_source_id=%v", *stored.MediaSourceID)
	}
	if err := d.SetOutputMediaSource(999, intPtr(10)); err != sql.ErrNoRows {
		t.Fatalf("不存在的输出应返回 ErrNoRows, got %v", err)
	}
	// 删除媒体源时输出保留为未关联（FK ON DELETE SET NULL）
	if err := d.SetOutputMediaSource(5, intPtr(10)); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`DELETE FROM t_media_source WHERE id=10`); err != nil {
		t.Fatal(err)
	}
	if stored, _ = d.GetByID(5); stored == nil || stored.MediaSourceID != nil {
		t.Fatalf("删除媒体源后: %+v", stored)
	}
}
