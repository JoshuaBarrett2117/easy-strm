package dao

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"easy-strm/internal/domain"

	"github.com/DATA-DOG/go-sqlmock"
)

// 回归：作品主行冲突时不得用新编码覆盖已有 work_key（带空格的历史 JSON 与 Go 紧凑 JSON 表示同一身份），
// 否则整部作品的导出键翻转，已存在的 STRM 全部判为“输出路径归属冲突”。
func TestShareMediaUpsertKeepsExistingWorkKey(t *testing.T) {
	if strings.Contains(shareMediaUpsertSQL, "work_key=EXCLUDED.work_key") {
		t.Fatal("upsert 不得用 EXCLUDED.work_key 覆盖已有作品键")
	}
	if !strings.Contains(shareMediaUpsertSQL, "work_key=COALESCE(NULLIF(t_share_media.work_key,''),EXCLUDED.work_key)") {
		t.Fatal("upsert 应保留已有非空 work_key，仅空值时采用新键")
	}
	if !strings.Contains(shareMediaUpsertSQL, "ON CONFLICT(metadata_source,metadata_provider,media_type,external_id)") {
		t.Fatal("冲突目标必须仍是作品外部身份")
	}
}

func TestShareMediaIdentityUsesCompactJSONForNewRows(t *testing.T) {
	_, _, _, key, err := shareMediaIdentity(&domain.TmdbIdentifyResult{Success: true, MediaType: "tv", TmdbID: 237020})
	if err != nil || key != `["tmdb","","tv","237020"]` {
		t.Fatalf("新作品仍用 Go 紧凑编码: key=%q err=%v", key, err)
	}
}

func TestIdentifyReidentifyDoesNotRewriteWorkKey(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	r := &domain.TmdbIdentifyResult{Success: true, MediaType: "tv", TmdbID: 237020, Title: "百家讲坛"}
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE t_share_media_file SET status=\$1`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(`SELECT media_id FROM t_share_media_file WHERE id=\$1 FOR UPDATE`).WithArgs(11).
		WillReturnRows(sqlmock.NewRows([]string{"media_id"}).AddRow(322070))
	mock.ExpectQuery(regexp.QuoteMeta(`work_key=COALESCE(NULLIF(t_share_media.work_key,''),EXCLUDED.work_key)`)).
		WithArgs("tmdb", "", "237020", "tv", 237020, "百家讲坛", "", 0, "", sqlmock.AnyArg(), `["tmdb","","tv","237020"]`, sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(322070))
	mock.ExpectExec(`UPDATE t_share_media_file SET media_id=\$1`).WithArgs(int64(322070), "tmdb", 11).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`DELETE FROM t_share_media_file_episode WHERE file_id=\$1`).WithArgs(11).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`INSERT INTO t_share_media_file_episode`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	err = NewShareRecordDAO(db).Identify(context.Background(), domain.ShareMedia{ID: 11, Version: 3}, "identified", r, "", domain.ShareEpisode{SeasonNumber: 99, EpisodeNumber: 12})
	if err != nil {
		t.Fatal(err)
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
