package dao

import (
	"context"
	"database/sql/driver"
	"easy-strm/internal/domain"
	"errors"
	"github.com/DATA-DOG/go-sqlmock"
	"testing"
)

func TestIdentifyBatchEpisodesAtomic(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "commit", true: "rollback"}[fail], func(t *testing.T) {
			db, m, _ := sqlmock.New()
			defer db.Close()
			m.ExpectBegin()
			m.ExpectExec("UPDATE t_share_media_file SET status").WillReturnResult(sqlmock.NewResult(0, 1))
			m.ExpectQuery("SELECT media_id").WillReturnRows(sqlmock.NewRows([]string{"media_id"}).AddRow(nil))
			m.ExpectQuery("INSERT INTO t_share_media").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(11))
			m.ExpectExec("UPDATE t_share_media_file SET media_id").WillReturnResult(sqlmock.NewResult(0, 1))
			m.ExpectExec("DELETE FROM t_share_media_file_episode").WillReturnResult(sqlmock.NewResult(0, 0))
			insert := m.ExpectExec(`INSERT INTO t_share_media_file_episode.*VALUES\(\$1,\$2,\$3\),\(\$4,\$5,\$6\)`).WithArgs(7, 1, 1, 7, 1, 2)
			if fail {
				insert.WillReturnError(errors.New("insert failed"))
				m.ExpectRollback()
			} else {
				insert.WillReturnResult(sqlmock.NewResult(0, 2))
				m.ExpectCommit()
			}
			err := NewShareRecordDAO(db).Identify(context.Background(), domain.ShareMedia{ID: 7, Version: 2}, "identified", &domain.TmdbIdentifyResult{Success: true, Title: "Show", MediaType: "tv", TmdbID: 1}, "", domain.ShareEpisode{SeasonNumber: 1, EpisodeNumber: 1}, domain.ShareEpisode{SeasonNumber: 1, EpisodeNumber: 2})
			if (err != nil) != fail {
				t.Fatalf("err=%v", err)
			}
			if err = m.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

type emptyPGArray struct{}

func (emptyPGArray) Match(v driver.Value) bool { return v == "{}" }

// TMDB 没有类型/国家的作品（如「宫锁珠帘」genre_ids=[]），批量核对时克隆出的结果可能是 nil 切片；
// 写库必须是空数组而不是 NULL（genre_ids/country_codes 为 NOT NULL），否则整批 409。
func TestIdentifyBatchWritesEmptyArraysForNilGenres(t *testing.T) {
	db, m, _ := sqlmock.New()
	defer db.Close()
	m.ExpectBegin()
	m.ExpectExec("UPDATE t_share_media_file SET status").WillReturnResult(sqlmock.NewResult(0, 1))
	m.ExpectQuery("SELECT media_id").WillReturnRows(sqlmock.NewRows([]string{"media_id"}).AddRow(nil))
	any := sqlmock.AnyArg()
	m.ExpectQuery("INSERT INTO t_share_media").WithArgs(any, any, any, any, any, any, any, any, any, any, any, emptyPGArray{}, emptyPGArray{}, any).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(11))
	m.ExpectExec("UPDATE t_share_media_file SET media_id").WillReturnResult(sqlmock.NewResult(0, 1))
	m.ExpectExec("DELETE FROM t_share_media_file_episode").WillReturnResult(sqlmock.NewResult(0, 0))
	m.ExpectExec("INSERT INTO t_share_media_file_episode").WillReturnResult(sqlmock.NewResult(0, 1))
	m.ExpectCommit()
	r := &domain.TmdbIdentifyResult{Success: true, Title: "宫锁珠帘", MediaType: "tv", TmdbID: 215026}
	err := NewShareRecordDAO(db).IdentifyBatch(context.Background(), []domain.ShareMedia{{ID: 7, Version: 2, Result: r, Episodes: []domain.ShareEpisode{{SeasonNumber: 1, EpisodeNumber: 2}}}})
	if err != nil {
		t.Fatal(err)
	}
	if err = m.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestListManualBatchContextFiltersByDirPrefix(t *testing.T) {
	db, m, _ := sqlmock.New()
	defer db.Close()
	m.ExpectQuery(`left\(f.file_name, char_length\(\$2\)\)=\$2`).WithArgs(37, "剧集/宫锁珠帘  合集/").WillReturnRows(sqlmock.NewRows([]string{"id", "media_type", "fid", "file_name", "metadata_source", "status", "result", "version"}).AddRow(37, "tv", 1, "剧集/宫锁珠帘  合集/a/E01.ts", "", "failed", nil, 2))
	records, err := NewShareRecordDAO(db).ListManualBatchContext(context.Background(), 37, "剧集/宫锁珠帘  合集/")
	if err != nil || len(records) != 1 || len(records[0].Media) != 1 {
		t.Fatalf("records=%+v err=%v", records, err)
	}
}
