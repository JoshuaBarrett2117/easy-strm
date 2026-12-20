package service

import (
	"context"
	"easy-strm/internal/dao"
	"errors"
	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"os"
	"path/filepath"
	"testing"
)

func TestDeleteShareRejectsBusyOrInvalid(t *testing.T) {
	s := &ShareRecordService{}
	if err := s.Delete(context.Background(), 0); err == nil {
		t.Fatal("应拒绝无效ID")
	}
	for _, kind := range []string{"同步", "识别", "导出"} {
		release, err := s.Coordinator().acquire(context.Background(), nil, shareResource{key: shareKey(1)})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Delete(context.Background(), 1); err == nil {
			t.Fatal(kind + "目标处理期间不得同步删除")
		}
		release()
	}

}

func TestDeleteShareCleanupFailureKeepsRecords(t *testing.T) {
	db, mock, _ := sqlmock.New()
	defer db.Close()
	p := filepath.Join(t.TempDir(), "directory.strm")
	if err := os.Mkdir(p, 0700); err != nil {
		t.Fatal(err)
	}
	mock.ExpectQuery("SELECT url FROM t_share_record").WillReturnRows(sqlmock.NewRows([]string{"url"}).AddRow("https://115.com/s/abc"))
	mock.ExpectQuery("SELECT EXISTS").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectQuery("SELECT id FROM t_share_strm").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("entry-1"))
	mock.ExpectQuery("SELECT output_path").WillReturnRows(sqlmock.NewRows([]string{"path", "linked", "claimed"}).AddRow(p, true, false))
	// 数据库确定归属的路径不预读文件，进入路径锁后由 removeOwnedStrm 复核；复核失败时不删除分享记录。
	expectShareDeletePathLock(mock, p)
	mock.ExpectExec("INSERT INTO t_strm_export_history").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("SELECT pg_advisory_unlock_all").WillReturnResult(sqlmock.NewResult(0, 0))
	s := NewShareRecordService(dao.NewShareRecordDAO(db), nil, nil, nil)
	if err := s.Delete(context.Background(), 7); err == nil {
		t.Fatal("目录不得作为STRM删除")
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestDeleteShareRetryAfterDatabaseFailure(t *testing.T) {
	db, mock, _ := sqlmock.New()
	defer db.Close()
	p := filepath.Join(t.TempDir(), "historical.strm")
	if err := os.WriteFile(p, []byte("https://host/share-strm/entry-1"), 0600); err != nil {
		t.Fatal(err)
	}
	s := NewShareRecordService(dao.NewShareRecordDAO(db), nil, nil, nil)
	for attempt := 0; attempt < 2; attempt++ {
		mock.ExpectQuery("SELECT url FROM t_share_record").WillReturnRows(sqlmock.NewRows([]string{"url"}).AddRow("https://115.com/s/abc"))
		mock.ExpectQuery("SELECT EXISTS").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
		mock.ExpectQuery("SELECT id FROM t_share_strm").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("entry-1"))
		mock.ExpectQuery("SELECT output_path").WillReturnRows(sqlmock.NewRows([]string{"path", "linked", "claimed"}).AddRow(p, attempt > 0, false))
		expectShareDeletePathLock(mock, p)
		mock.ExpectExec("INSERT INTO t_strm_export_history").WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectBegin()
		if attempt == 0 {
			mock.ExpectExec("DELETE FROM t_strm_file").WillReturnError(errors.New("database unavailable"))
			mock.ExpectRollback()
		} else {
			for _, table := range []string{"t_strm_file", "t_strm_export_history", "t_strm_export_state", "t_share_media_selection", "t_share_strm", "t_share_record", "t_share_media"} {
				mock.ExpectExec("DELETE FROM " + table).WillReturnResult(sqlmock.NewResult(0, 1))
			}
			mock.ExpectCommit()
		}
		mock.ExpectExec("SELECT pg_advisory_unlock_all").WillReturnResult(sqlmock.NewResult(0, 0))
		err := s.Delete(context.Background(), 7)
		if (attempt == 0) != (err != nil) {
			t.Fatalf("attempt=%d err=%v", attempt, err)
		}
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("STRM未删除")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestDeleteShareWithoutExports(t *testing.T) {
	db, mock, _ := sqlmock.New()
	defer db.Close()
	mock.ExpectQuery("SELECT url FROM t_share_record").WillReturnRows(sqlmock.NewRows([]string{"url"}).AddRow("https://115.com/s/abc"))
	mock.ExpectQuery("SELECT EXISTS").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectQuery("SELECT id FROM t_share_strm").WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectBegin()
	mock.ExpectExec("DELETE FROM t_share_record").WithArgs(7).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("DELETE FROM t_share_media").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	if err := NewShareRecordService(dao.NewShareRecordDAO(db), nil, nil, nil).Delete(context.Background(), 7); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestDeleteSharePreservesMappingReferencedByOtherRecord(t *testing.T) {
	db, m, _ := sqlmock.New()
	defer db.Close()
	m.ExpectQuery("SELECT url FROM t_share_record").WithArgs(7).WillReturnRows(sqlmock.NewRows([]string{"url"}).AddRow("https://115.com/s/shared"))
	m.ExpectQuery("SELECT EXISTS").WithArgs(7, "shared").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	m.ExpectBegin()
	m.ExpectExec("DELETE FROM t_share_record").WithArgs(7).WillReturnResult(sqlmock.NewResult(0, 1))
	m.ExpectExec("DELETE FROM t_share_media m").WillReturnResult(sqlmock.NewResult(0, 0))
	m.ExpectCommit()
	if err := NewShareRecordService(dao.NewShareRecordDAO(db), nil, nil, nil).Delete(context.Background(), 7); err != nil {
		t.Fatal(err)
	}
	if err := m.ExpectationsWereMet(); err != nil {
		t.Fatal("共享映射被删除", err)
	}
}

func TestDeleteShareRemovesOnlyMatchingStrm(t *testing.T) {
	db, mock, _ := sqlmock.New()
	defer db.Close()
	dir := t.TempDir()
	own, other := filepath.Join(dir, "own.strm"), filepath.Join(dir, "other.strm")
	os.WriteFile(own, []byte("http://localhost/share-strm/entry-1\n"), 0600)
	os.WriteFile(other, []byte("http://localhost/share-strm/entry-2\n"), 0600)
	mock.ExpectQuery("SELECT url FROM t_share_record").WithArgs(7).WillReturnRows(sqlmock.NewRows([]string{"url"}).AddRow("https://115.com/s/abc"))
	mock.ExpectQuery("SELECT EXISTS").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectQuery("SELECT id FROM t_share_strm").WithArgs("abc").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("entry-1"))
	mock.ExpectQuery("SELECT output_path").WillReturnRows(sqlmock.NewRows([]string{"path", "linked", "claimed"}).AddRow(own, true, false).AddRow(other, false, false))
	expectShareDeletePathLock(mock, own)
	mock.ExpectExec("INSERT INTO t_strm_export_history").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectBegin()
	for _, table := range []string{"t_strm_file", "t_strm_export_history", "t_strm_export_state", "t_share_media_selection", "t_share_strm", "t_share_record", "t_share_media"} {
		mock.ExpectExec("DELETE FROM " + table).WillReturnResult(sqlmock.NewResult(0, 1))
	}
	mock.ExpectCommit()
	mock.ExpectExec("SELECT pg_advisory_unlock_all").WillReturnResult(sqlmock.NewResult(0, 0))
	s := NewShareRecordService(dao.NewShareRecordDAO(db), nil, nil, nil)
	if err := s.Delete(context.Background(), 7); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(own); !os.IsNotExist(err) {
		t.Fatal("关联STRM未删除")
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal("其他分享STRM被删除")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func expectShareDeletePathLock(mock sqlmock.Sqlmock, p string) {
	p, _ = NormalizeStrmOutputPath(p)
	chain := []string{}
	for q := p; ; q = filepath.Dir(q) {
		chain = append([]string{q}, chain...)
		if filepath.Dir(q) == q {
			break
		}
	}
	for i, q := range chain {
		query := "SELECT pg_try_advisory_lock_shared"
		if i == len(chain)-1 {
			query = "SELECT pg_try_advisory_lock\\("
		}
		mock.ExpectQuery(query).WithArgs(q).WillReturnRows(sqlmock.NewRows([]string{"ok"}).AddRow(true))
	}
}

func TestDeleteLargeShareRemovesStrmInBatches(t *testing.T) {
	db, mock, _ := sqlmock.New()
	defer db.Close()
	previous := shareDeletePathBatch
	shareDeletePathBatch = 1
	defer func() { shareDeletePathBatch = previous }()
	dir := t.TempDir()
	paths := []string{filepath.Join(dir, "a.strm"), filepath.Join(dir, "b.strm")}
	for _, p := range paths {
		if err := os.WriteFile(p, []byte("https://host/share-strm/entry-1"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	mock.ExpectQuery("SELECT url FROM t_share_record").WillReturnRows(sqlmock.NewRows([]string{"url"}).AddRow("https://115.com/s/abc"))
	mock.ExpectQuery("SELECT EXISTS").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectQuery("SELECT id FROM t_share_strm").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("entry-1"))
	mock.ExpectQuery("SELECT output_path").WillReturnRows(sqlmock.NewRows([]string{"path", "linked", "claimed"}).AddRow(paths[0], true, false).AddRow(paths[1], true, false))
	mock.ExpectExec("UPDATE t_share_record SET share_cancelled=TRUE").WithArgs(7).WillReturnResult(sqlmock.NewResult(0, 1))
	for _, p := range paths {
		expectShareDeletePathLock(mock, p)
		mock.ExpectExec("INSERT INTO t_strm_export_history").WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectBegin()
		for _, table := range []string{"t_strm_file", "t_strm_export_history", "t_strm_export_state"} {
			mock.ExpectExec("DELETE FROM " + table).WillReturnResult(sqlmock.NewResult(0, 1))
		}
		mock.ExpectCommit()
		mock.ExpectExec("SELECT pg_advisory_unlock_all").WillReturnResult(sqlmock.NewResult(0, 0))
	}
	mock.ExpectBegin()
	for _, table := range []string{"t_share_media_selection", "t_share_strm", "t_share_record", "t_share_media"} {
		mock.ExpectExec("DELETE FROM " + table).WillReturnResult(sqlmock.NewResult(0, 1))
	}
	mock.ExpectCommit()
	if err := NewShareRecordService(dao.NewShareRecordDAO(db), nil, nil, nil).Delete(context.Background(), 7); err != nil {
		t.Fatal(err)
	}
	for _, p := range paths {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("STRM未删除: %s", p)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

// 归属优先按数据库判定：其他映射有效持有的路径不读取、不删除（即使内容指向本分享）；
// 数据库无归属信息的历史路径才读取内容，指向本分享时删除。
func TestDeleteShareUsesDatabaseOwnershipBeforeReadingFiles(t *testing.T) {
	db, mock, _ := sqlmock.New()
	defer db.Close()
	dir := t.TempDir()
	claimed := filepath.Join(dir, "claimed.strm")
	legacyOwn := filepath.Join(dir, "legacy-own.strm")
	legacyOther := filepath.Join(dir, "legacy-other.strm")
	unreadable := filepath.Join(dir, "claimed-dir.strm")
	os.WriteFile(claimed, []byte("http://localhost/share-strm/entry-1\n"), 0600)
	os.WriteFile(legacyOwn, []byte("http://localhost/share-strm/entry-1\n"), 0600)
	os.WriteFile(legacyOther, []byte("http://localhost/share-strm/entry-2\n"), 0600)
	// 若被读取会因“不是有效播放文件”报错：证明其他归属的路径不会被读取
	if err := os.Mkdir(unreadable, 0700); err != nil {
		t.Fatal(err)
	}
	mock.ExpectQuery("SELECT url FROM t_share_record").WithArgs(7).WillReturnRows(sqlmock.NewRows([]string{"url"}).AddRow("https://115.com/s/abc"))
	mock.ExpectQuery("SELECT EXISTS").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectQuery("SELECT id FROM t_share_strm").WithArgs("abc").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("entry-1"))
	mock.ExpectQuery("SELECT output_path").WillReturnRows(sqlmock.NewRows([]string{"path", "linked", "claimed"}).
		AddRow(claimed, false, true).AddRow(unreadable, false, true).AddRow(legacyOwn, false, false).AddRow(legacyOther, false, false))
	expectShareDeletePathLock(mock, legacyOwn)
	mock.ExpectExec("INSERT INTO t_strm_export_history").WithArgs(sqlmock.AnyArg(), "share-delete:entry-1").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectBegin()
	for _, table := range []string{"t_strm_file", "t_strm_export_history", "t_strm_export_state", "t_share_media_selection", "t_share_strm", "t_share_record", "t_share_media"} {
		mock.ExpectExec("DELETE FROM " + table).WillReturnResult(sqlmock.NewResult(0, 1))
	}
	mock.ExpectCommit()
	mock.ExpectExec("SELECT pg_advisory_unlock_all").WillReturnResult(sqlmock.NewResult(0, 0))
	if err := NewShareRecordService(dao.NewShareRecordDAO(db), nil, nil, nil).Delete(context.Background(), 7); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(legacyOwn); !os.IsNotExist(err) {
		t.Fatal("无数据库归属、内容指向本分享的历史STRM应删除")
	}
	for _, p := range []string{claimed, legacyOther, unreadable} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("其他归属的STRM不得删除: %s", p)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
