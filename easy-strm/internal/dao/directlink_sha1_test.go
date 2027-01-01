package dao

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"

	"easy-strm/internal/domain"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/lib/pq"
)

func TestDirectLinkSHA1Query(t *testing.T) {
	defer Init(DB, RedisClient)
	defer InitDAO(db)
	mock, cleanup := setupMockDB(t)
	defer cleanup()
	d := NewStrmConfigDAO()
	digest := strings.Repeat("a", 40)
	columns := []string{"cloud115_id", "file_id", "pick_code", "file_path", "net_disk_path"}
	pattern := regexp.QuoteMeta("sha1 ~ '^[0-9A-Fa-f]{40}$'")
	scoped := `FROM t_strm_file_index .*NOT is_dir.*` + pattern + `.*lower\(sha1\) = \$1.*cloud115_id = \$2.*FROM t_strm_file .*JOIN t_strm_config .*` +
		pattern + `.*lower\(f.sha1\) = \$1.*cloud115_id = \$2.*LIMIT 2$`
	mock.ExpectQuery(scoped).WithArgs(digest, 7).WillReturnRows(
		sqlmock.NewRows(columns).AddRow(7, "123", "", "", "")).RowsWillBeClosed()
	got, err := d.FindDirectLinkSHA1(t.Context(), digest, 7)
	if err != nil || len(got) != 1 || got[0] != (domain.DirectLinkSHA1Source{Cloud115ID: 7, FileID: "123"}) {
		t.Fatalf("限定账号结果=%+v 错误=%v", got, err)
	}
	const global = `FROM t_strm_file_index .*FROM t_strm_file .*LIMIT 2$`
	mock.ExpectQuery(global).WithArgs(digest).WillReturnRows(sqlmock.NewRows(columns).
		AddRow(7, "123", "", "", "").
		AddRow(8, "", "legacy", "movie.mkv", "/电影"))
	got, err = d.FindDirectLinkSHA1(t.Context(), digest, 0)
	if err != nil || len(got) != 2 || got[1].PickCode != "legacy" || got[1].NetDiskPath != "/电影" {
		t.Fatalf("跨账号结果=%+v 错误=%v", got, err)
	}
	failure := errors.New("query failed")
	mock.ExpectQuery(global).WithArgs(digest).WillReturnError(failure)
	mock.ExpectQuery(global).WithArgs(digest).WillReturnRows(sqlmock.NewRows(columns).AddRow(7, "123", "", "", "").RowError(0, failure))
	for range 2 {
		if _, err := d.FindDirectLinkSHA1(t.Context(), digest, 0); !errors.Is(err, failure) {
			t.Fatalf("丢失查询错误: %v", err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := d.FindDirectLinkSHA1(ctx, digest, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("未传递取消: %v", err)
	}
	// 仅预期一次主查询，缺表时必须直接返回原始错误。
	missingTable := &pq.Error{Code: "42P01", Message: `relation "t_strm_file" does not exist`}
	mock.ExpectQuery(scoped).WithArgs(digest, 7).WillReturnError(missingTable)
	got, err = d.FindDirectLinkSHA1(t.Context(), digest, 7)
	if err != missingTable || got != nil {
		t.Fatalf("缺表时应原样返回 42P01，结果=%+v 错误=%v", got, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

// TestDirectLinkSHA1Postgres 复用仓库的临时库，未配置隔离 PG 二进制时跳过。
func TestDirectLinkSHA1Postgres(t *testing.T) {
	database := taskHistoryPostgres(t)
	defer Init(DB, RedisClient)
	Init(database, nil)
	d := NewStrmConfigDAO()
	digest := strings.Repeat("ab", 20)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := database.ExecContext(t.Context(), query, args...); err != nil {
			t.Fatal(err)
		}
	}
	check := func(account, count int) domain.DirectLinkSHA1Source {
		t.Helper()
		rows, err := d.FindDirectLinkSHA1(t.Context(), digest, account)
		if err != nil || len(rows) != count {
			t.Fatalf("账号=%d 期望=%d 结果=%+v 错误=%v", account, count, rows, err)
		}
		if count == 1 {
			return rows[0]
		}
		return domain.DirectLinkSHA1Source{}
	}
	exec(`INSERT INTO t_cloud_115(id,name) VALUES (1,'主账号'),(2,'副账号')`)
	exec(`INSERT INTO t_strm_config(id,cloud115_id,net_disk_path,local_path,cron)
		VALUES (11,1,'/电影','/local',''),(22,2,'/剧集','/local','')`)
	const legacy = `INSERT INTO t_strm_file(strm_config_id,file_name,file_path,pick_code,sha1,local_strm_path)
		VALUES ($1,'a.mkv',$2,$3,$4,$5)`
	const indexed = `INSERT INTO t_strm_file_index(cloud115_id,file_id,parent_id,strm_path,sha1,is_dir)
		VALUES (1,$1,'0',$2,$3,$4)`
	exec(legacy, -1, "share.mkv", "share", digest, "/local/a.strm")
	exec(legacy, 22, "path.mkv", "foreign", "/电影/"+digest, "/local/a.strm")
	exec(indexed, "1", "/local", digest, true)
	check(0, 0)
	exec(indexed, "123", "/local/a.strm", strings.ToUpper(digest), false)
	if got := check(0, 1); got != (domain.DirectLinkSHA1Source{Cloud115ID: 1, FileID: "123"}) {
		t.Fatalf("独立行为索引=%+v", got)
	}
	check(2, 0)
	exec(legacy, 22, "other.mkv", "other", digest, "/local/a.strm")
	check(0, 2)
	if got := check(2, 1); got.Cloud115ID != 2 || got.FileID != "" || got.PickCode != "other" {
		t.Fatalf("旧记录账号错误=%+v", got)
	}
	exec(legacy, 11, "a.mkv", "same", strings.ToUpper(digest), "/local/a.strm")
	if got := check(1, 1); got.FileID != "123" || got.PickCode != "same" || got.FilePath != "a.mkv" || got.NetDiskPath != "/电影" {
		t.Fatalf("双表未正确合并=%+v", got)
	}
	exec(legacy, 11, "b.mkv", "conflict", digest, "/local/a.strm")
	check(1, 2)
	check(0, 2)
	exec(`DELETE FROM t_strm_file WHERE file_path='b.mkv'`)
	exec(`UPDATE t_strm_file SET local_strm_path='/local/b.strm' WHERE strm_config_id=11`)
	check(1, 2)
	for _, path := range []string{"", "   ", "/local/../a.strm", "/local/a.strm/"} {
		t.Logf("双表使用相同无效路径 %q", path)
		exec(`UPDATE t_strm_file SET local_strm_path=$1 WHERE strm_config_id=11`, path)
		exec(`UPDATE t_strm_file_index SET strm_path=$1 WHERE file_id='123'`, path)
		check(1, 2)
	}
	exec(`DELETE FROM t_strm_file WHERE strm_config_id=11`)
	exec(indexed, "124", "/local/b.strm", digest, false)
	check(1, 2)
}
