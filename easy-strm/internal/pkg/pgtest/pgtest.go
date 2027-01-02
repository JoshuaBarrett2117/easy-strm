// Package pgtest 为集成测试启动隔离的 PostgreSQL（TMPDIR 下 initdb + unix socket），并执行全部迁移。
// 未设置 ESTRM_MIGRATE_PG_BIN（含 initdb/postgres 的目录）时调用方测试被跳过，CI 默认不需要 PG。
//
//	ESTRM_MIGRATE_PG_BIN=/usr/lib/postgresql/17/bin TMPDIR=/tmp go test ./internal/service -run Strm
package pgtest

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"easy-strm/internal/dbmigrate"

	_ "github.com/lib/pq"
)

// Start 启动一个全新的数据库并迁移到最新版本；测试结束自动停止并删除数据目录。
func Start(t testing.TB) *sql.DB {
	database, _ := StartDSN(t)
	return database
}

// StartDSN 同 Start，额外返回连接串（供测试另开计数连接池等）。
func StartDSN(t testing.TB) (*sql.DB, string) {
	t.Helper()
	bin := os.Getenv("ESTRM_MIGRATE_PG_BIN")
	if bin == "" {
		t.Skip("设置 ESTRM_MIGRATE_PG_BIN 后在 TMPDIR 下启动隔离 PostgreSQL 运行该集成测试")
	}
	root, err := os.MkdirTemp(os.Getenv("TMPDIR"), "pgtest-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	data := filepath.Join(root, "data")
	if output, err := exec.Command(filepath.Join(bin, "initdb"), "-D", data, "-A", "trust", "-U", "pgtest", "--no-locale", "-E", "UTF8").CombinedOutput(); err != nil {
		t.Fatalf("initdb: %v: %s", err, output)
	}
	logFile, err := os.Create(filepath.Join(root, "postgres.log"))
	if err != nil {
		t.Fatal(err)
	}
	// 只监听 root 下的 unix socket，端口号只决定 socket 文件名，不同测试互不冲突。
	server := exec.Command(filepath.Join(bin, "postgres"), "-D", data, "-k", root, "-p", "55450", "-c", "listen_addresses=")
	server.Stdout, server.Stderr = logFile, logFile
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = server.Process.Signal(syscall.SIGTERM)
		_ = server.Wait()
		_ = logFile.Close()
	})
	dsn := fmt.Sprintf("host=%s port=55450 user=pgtest dbname=postgres sslmode=disable", root)
	database, err := sql.Open("postgres", dsn)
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
	return database, dsn
}
