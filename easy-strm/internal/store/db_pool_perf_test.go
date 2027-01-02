package store

import (
	"database/sql"
	"os"
	"sync"
	"testing"
	"time"

	"easy-strm/internal/config"
	"easy-strm/internal/pkg/pgtest"
)

// TestPoolChurnPerf 对比默认池（MaxIdle=2、不限上限）与配置池在 32 个并发工作协程下新建的 PG 会话数和耗时。
// ESTRM_PERF=1 ESTRM_MIGRATE_PG_BIN=/usr/lib/postgresql/17/bin TMPDIR=/tmp go test ./internal/store -run PoolChurnPerf -v
func TestPoolChurnPerf(t *testing.T) {
	if os.Getenv("ESTRM_PERF") == "" {
		t.Skip("设置 ESTRM_PERF=1 运行性能度量")
	}
	admin, dsn := pgtest.StartDSN(t)
	sessions := func() int64 {
		time.Sleep(1200 * time.Millisecond)
		var n int64
		if err := admin.QueryRow(`SELECT sessions FROM pg_stat_database WHERE datname='postgres'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	run := func(label string, configure func(*sql.DB)) {
		database, err := sql.Open("postgres", dsn)
		if err != nil {
			t.Fatal(err)
		}
		configure(database)
		before := sessions()
		start := time.Now()
		var wg sync.WaitGroup
		peak := 0
		var mu sync.Mutex
		for w := 0; w < 32; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 0; i < 50; i++ {
					if _, err := database.Exec(`SELECT pg_sleep(0.002)`); err != nil {
						t.Error(err)
						return
					}
					mu.Lock()
					if open := database.Stats().OpenConnections; open > peak {
						peak = open
					}
					mu.Unlock()
					time.Sleep(time.Duration(i%3) * time.Millisecond)
				}
			}()
		}
		wg.Wait()
		elapsed := time.Since(start)
		database.Close()
		t.Logf("PERF %s queries=1600 elapsed=%s new_sessions=%d peak_open=%d", label, elapsed.Round(time.Millisecond), sessions()-before, peak)
	}
	run("默认池(MaxIdle=2,无上限)", func(*sql.DB) {})
	run("配置池(默认 40/10)", func(database *sql.DB) { applyPool(database, config.DefaultPostgreSQLPool()) })
}
