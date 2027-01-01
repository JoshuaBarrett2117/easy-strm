package dbmigrate

import (
	"strings"
	"testing"
)

// TestDirectLinkSHA1Migration 在隔离库里重复执行建索引、回退和恢复。
func TestDirectLinkSHA1Migration(t *testing.T) {
	database := isolatedPostgres(t)("direct_link_sha1")
	provider, err := newProvider(database, false)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if _, err := provider.UpTo(ctx, 14); err != nil {
		t.Fatal(err)
	}
	const indices = ` FROM pg_indexes WHERE schemaname=current_schema() AND indexname IN
		('idx_strm_file_index_direct_link_sha1','idx_strm_file_direct_link_sha1')`
	check := func(want int) {
		t.Helper()
		if got := scalar[int](t, database, "SELECT count(*)"+indices); got != want {
			t.Fatalf("直链索引数=%d，期望=%d", got, want)
		}
	}
	check(0)
	if _, err := provider.UpTo(ctx, 15); err != nil {
		t.Fatal(err)
	}
	check(2)
	for table, key := range map[string]string{"t_strm_file_index": "cloud115_id", "t_strm_file": "strm_config_id"} {
		def := scalar[string](t, database, "SELECT indexdef"+indices+" AND tablename='"+table+"'")
		if !strings.Contains(def, "USING btree (lower(") || !strings.Contains(def, ", "+key+") WHERE") ||
			!strings.Contains(def, "^[0-9A-Fa-f]{40}$") || strings.Contains(def, "UNIQUE") ||
			strings.Contains(def, "NOT is_dir") != (table == "t_strm_file_index") {
			t.Fatalf("索引定义错误: %s", def)
		}
	}
	content, err := migrationFiles.ReadFile("migrations/00015_direct_link_sha1_lookup.sql")
	if err != nil {
		t.Fatal(err)
	}
	up, down, ok := strings.Cut(string(content), "-- +goose Down")
	if !ok {
		t.Fatal("缺少 Down")
	}
	if _, err := database.ExecContext(ctx, up); err != nil {
		t.Fatal(err)
	}
	check(2)
	if _, err := provider.Down(ctx); err != nil {
		t.Fatal(err)
	}
	check(0)
	if _, err := database.ExecContext(ctx, down); err != nil {
		t.Fatal(err)
	}
	check(0)
	if _, err := provider.UpTo(ctx, 15); err != nil {
		t.Fatal(err)
	}
	check(2)
}
