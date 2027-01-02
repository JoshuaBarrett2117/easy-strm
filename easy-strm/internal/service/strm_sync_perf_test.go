package service

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"easy-strm/internal/pkg/pgtest"
)

// TestStrmFullGeneratePerf 度量普通 STRM 全量生成（首次新增 + 再次全部跳过）的耗时与 PG 往返次数。
// 需要隔离 PG 且显式开启：ESTRM_PERF=1 ESTRM_MIGRATE_PG_BIN=/usr/lib/postgresql/17/bin TMPDIR=/tmp go test ./internal/service -run StrmFullGeneratePerf -v
func TestStrmFullGeneratePerf(t *testing.T) {
	if os.Getenv("ESTRM_PERF") == "" {
		t.Skip("设置 ESTRM_PERF=1 运行性能度量")
	}
	_, dsn := pgtest.StartDSN(t)
	db, counter := pgtest.OpenCounted(t, dsn)
	if _, err := db.Exec(`INSERT INTO t_cloud_115(id,name,cookie) VALUES(1,'a','c') ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO t_strm_config(id,cloud115_id,net_disk_path,local_path,cron) VALUES(1,1,'/影视','/tmp/x','')`); err != nil {
		t.Fatal(err)
	}
	root, err := NormalizeStrmOutputPath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const n = 2459
	files := make([]Cloud115StrmFile, 0, n)
	for i := 0; i < n; i++ {
		files = append(files, video(fmt.Sprintf("剧集%03d/Season 01/E%04d.mkv", i/20, i), fmt.Sprintf("SHA%040d", i)))
	}
	record := func(file Cloud115StrmFile, localPath string) error {
		_, err := db.Exec(`INSERT INTO t_strm_file (strm_config_id, file_name, file_path, pick_code, sha1, file_size, local_strm_path)
		VALUES ($1,$2,$3,$4,$5,$6,$7) ON CONFLICT (strm_config_id, file_path) DO UPDATE SET file_name=$2,pick_code=$4,sha1=$5,file_size=$6,local_strm_path=$7`,
			1, file.Name, file.Key, file.PickCode, file.Sha1, file.Size, localPath)
		return err
	}
	for round, label := range []string{"首次（全部新增）", "再次（全部跳过）"} {
		ctx := context.Background()
		output, err := waitStrmOutput(ctx, db, root, "cloud115:1", fmt.Sprintf("perf-%d", round), nil, true)
		if err != nil {
			t.Fatal(err)
		}
		progressCalls, cancelCalls := 0, 0
		req := Cloud115StrmSyncRequest{Mode: StrmModeFull, Root: root, ServerURL: "http://nas", CloudBase: "/影视", Extension: ".strm", Files: files,
			Record:    record,
			Progress:  func(total, processed, success, failed int) { progressCalls++ },
			Cancelled: func() bool { cancelCalls++; return false }}
		setPerfBatchRecord(&req, db)
		counter.Reset()
		start := time.Now()
		result, err := SyncCloud115Strm(ctx, output, req)
		elapsed := time.Since(start)
		output.Store.Close()
		if err != nil || result.Written != n {
			t.Fatalf("%s: %+v %v", label, result, err)
		}
		t.Logf("PERF %s files=%d elapsed=%s pg_calls=%d progress_calls=%d cancel_checks=%d added=%d skipped=%d",
			label, n, elapsed.Round(time.Millisecond), counter.Load(), progressCalls, cancelCalls, output.Added, output.Skipped)
	}
	var rows int
	if err := db.QueryRow(`SELECT count(*) FROM t_strm_file WHERE strm_config_id=1`).Scan(&rows); err != nil || rows != n {
		t.Fatalf("t_strm_file rows=%d err=%v", rows, err)
	}
}
