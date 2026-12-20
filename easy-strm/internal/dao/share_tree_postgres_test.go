package dao

import (
	"context"
	"strings"
	"testing"
	"time"
)

// 隔离 PG：ESTRM_MIGRATE_PG_BIN=/usr/lib/postgresql/17/bin TMPDIR=/tmp go test ./internal/dao -run ShareTree
func TestShareTreePostgres(t *testing.T) {
	database := taskHistoryPostgres(t)
	ctx := context.Background()
	for _, statement := range []string{
		`INSERT INTO t_share_record(id,url,name) VALUES (1,'u1','剧集合集'),(2,'u2','另一个分享')`,
		`INSERT INTO t_share_media(id,title,media_year,library_media_type,media_type) VALUES (7,'绝命毒师',2008,'tv','tv')`,
		`INSERT INTO t_share_media_file(id,share_id,file_name,file_size,status,available,media_id) VALUES
		 (1,1,'根目录电影.mkv',100,'pending',true,NULL),
		 (2,1,'剧集/绝命毒师/Season 1/S01E02.mkv',20,'identified',true,7),
		 (3,1,'剧集/绝命毒师/Season 1/S01E01.mkv',10,'identified',true,7),
		 (4,1,'剧集/绝命毒师/Season 2/S02E01.mkv',30,'failed',false,NULL),
		 (5,1,'剧集\其他\a.mkv',5,'pending',true,NULL), -- 历史反斜杠路径
		 (6,1,'剧集_同前缀/x.mkv',1,'pending',true,NULL),
		 (7,1,'剧集/绝命毒师/Season 1/S01E01.mkv.bak.mkv',1,'pending',true,NULL),
		 (8,2,'剧集/绝命毒师/Season 1/S01E03.mkv',1,'pending',true,NULL)`,
		`INSERT INTO t_share_media_file_episode(file_id,season_number,episode_number) VALUES (3,1,1),(2,1,2)`,
	} {
		if _, err := database.ExecContext(ctx, statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	d := NewShareRecordDAO(database)

	root, err := d.ListShareTree(ctx, 1, "", 0, 500, 5000)
	if err != nil {
		t.Fatal(err)
	}
	if root.DirTotal != 2 || len(root.Dirs) != 2 || root.Dirs[0].Name != "剧集" || root.Dirs[0].FileCount != 5 || root.Dirs[0].TotalSize != 66 || root.Dirs[1].Name != "剧集_同前缀" {
		t.Fatalf("root dirs: %+v", root.Dirs)
	}
	if root.FileTotal != 1 || root.Files[0].ID != 1 || root.Files[0].Path != "根目录电影.mkv" || len(root.Files[0].Episodes) != 0 {
		t.Fatalf("root files: %+v", root.Files)
	}

	// 前缀必须以 "/" 结尾匹配，"剧集_同前缀" 不能混进 "剧集/" 的子目录。
	series, err := d.ListShareTree(ctx, 1, "剧集/", 0, 500, 5000)
	if err != nil {
		t.Fatal(err)
	}
	if series.DirTotal != 2 || series.Dirs[0].Path != "剧集/其他" || series.Dirs[1].Path != "剧集/绝命毒师" || series.Dirs[1].FileCount != 4 || series.FileTotal != 0 {
		t.Fatalf("series: %+v", series)
	}

	season, err := d.ListShareTree(ctx, 1, "剧集/绝命毒师/Season 1/", 0, 2, 5000)
	if err != nil {
		t.Fatal(err)
	}
	if season.FileTotal != 3 || len(season.Files) != 2 || season.Files[0].ID != 3 || season.Files[1].ID != 7 {
		t.Fatalf("season page: %+v", season.Files)
	}
	first := season.Files[0]
	if first.Title != "绝命毒师" || first.Year != 2008 || first.MediaType != "tv" || first.Status != "identified" || len(first.Episodes) != 1 || first.Episodes[0].EpisodeNumber != 1 {
		t.Fatalf("file detail: %+v", first)
	}
	next, err := d.ListShareTree(ctx, 1, "剧集/绝命毒师/Season 1/", 2, 2, 5000)
	if err != nil || len(next.Files) != 1 || next.Files[0].ID != 2 {
		t.Fatalf("next page: %+v %v", next.Files, err)
	}

	// 下标与列表顺序一致
	for want, file := range []struct {
		id   int
		name string
	}{{3, "S01E01.mkv"}, {7, "S01E01.mkv.bak.mkv"}, {2, "S01E02.mkv"}} {
		got, err := d.ShareTreeFileIndex(ctx, 1, "剧集/绝命毒师/Season 1/", file.name, file.id)
		if err != nil || got != want {
			t.Fatalf("index %s = %d (%v), want %d", file.name, got, err, want)
		}
	}
	if path, err := d.GetShareFilePath(ctx, 1, 8); err == nil {
		t.Fatalf("其他分享的文件不应返回: %s", path)
	}
	if ok, err := d.ShareRecordExists(ctx, 3); err != nil || ok {
		t.Fatalf("exists: %v %v", ok, err)
	}
}

// 7 万文件的大分享：每层查询只扫描该分享的行，应在百毫秒级返回。
func TestShareTreePostgresLargeShare(t *testing.T) {
	database := taskHistoryPostgres(t)
	ctx := context.Background()
	for _, statement := range []string{
		`INSERT INTO t_share_record(id,url,name) SELECT n,'u'||n,'s'||n FROM generate_series(1,3) n`,
		`INSERT INTO t_share_media_file(share_id,file_name,file_size,status,available)
		 SELECT 1,'合集/剧'||(n%700)||'/Season '||(n%5+1)||'/第'||n||'集.mkv',n,'pending',true FROM generate_series(1,70000) n`,
		`INSERT INTO t_share_media_file(share_id,file_name,file_size,status,available)
		 SELECT 1+(n%2)+1,'其他/'||n||'.mkv',n,'pending',true FROM generate_series(1,70000) n`,
		`ANALYZE t_share_media_file`,
	} {
		if _, err := database.ExecContext(ctx, statement); err != nil {
			t.Fatalf("%v", err)
		}
	}
	d := NewShareRecordDAO(database)
	for _, prefix := range []string{"", "合集/", "合集/剧7/", "合集/剧7/Season 3/"} {
		started := time.Now()
		page, err := d.ListShareTree(ctx, 1, prefix, 0, 500, 5000)
		elapsed := time.Since(started)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("prefix=%q dirs=%d files=%d elapsed=%s", prefix, page.DirTotal, page.FileTotal, elapsed)
		if elapsed > 2*time.Second {
			t.Fatalf("prefix %q 太慢: %s", prefix, elapsed)
		}
	}
	rows, err := database.QueryContext(ctx, "EXPLAIN "+shareTreeChildrenSQL, 1, "合集/剧7/", 500, 0, 5000)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, line)
	}
	joined := strings.Join(plan, "\n")
	if strings.Contains(joined, "Seq Scan on t_share_media_file") {
		t.Fatalf("应按 share_id 索引取行，不应全表扫描:\n%s", joined)
	}
}
