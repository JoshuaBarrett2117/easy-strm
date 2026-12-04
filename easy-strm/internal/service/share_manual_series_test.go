package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"easy-strm/internal/dao"
	"easy-strm/internal/domain"

	"github.com/DATA-DOG/go-sqlmock"
)

// 表征测试：锁定“同步核对同剧”批量路径在加锁后复核版本与整批保存失败时的行为。

const manualBatchQuery = "FROM t_share_record s JOIN t_share_media_file f"

func manualBatchRows(siblingVersion int) *sqlmock.Rows {
	return sqlmock.NewRows([]string{"id", "media_type", "fid", "file_name", "metadata_source", "status", "result", "version"}).
		AddRow(5, "tv", 11, "Show/Season 1/Show.S01E01.mkv", "", "pending", nil, 1).
		AddRow(5, "tv", 12, "Show/Season 1/Show.S01E02.mkv", "", "failed", nil, siblingVersion)
}

func manualSeriesRequest() domain.ShareMedia {
	return domain.ShareMedia{
		ID: 11, ShareID: 5, Version: 1, FileName: "Show/Season 1/Show.S01E01.mkv", ApplyToSeries: true,
		Episodes: []domain.ShareEpisode{{SeasonNumber: 1, EpisodeNumber: 1}},
		Result:   &domain.TmdbIdentifyResult{MediaType: "tv", Title: "Show", TmdbID: 99, SeasonNumber: 1, EpisodeNumber: 1},
	}
}

func newManualSeriesService(t *testing.T) (*ShareRecordService, sqlmock.Sqlmock) {
	t.Helper()
	database, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	return NewShareRecordService(dao.NewShareRecordDAO(database), &TmdbService{}, nil, nil), mock
}

func TestManualIdentifySeriesRejectsVersionChangedWhileWaitingForLock(t *testing.T) {
	service, mock := newManualSeriesService(t)
	mock.ExpectQuery(manualBatchQuery).WillReturnRows(manualBatchRows(1))
	mock.ExpectQuery(manualBatchQuery).WillReturnRows(manualBatchRows(2))
	count, err := service.ManualIdentifyWithCount(context.Background(), manualSeriesRequest())
	if count != 0 || err == nil || err.Error() != "媒体已更新或删除，请刷新后重试" {
		t.Fatalf("count=%d err=%v", count, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestManualIdentifySeriesReportsWholeBatchRollback(t *testing.T) {
	service, mock := newManualSeriesService(t)
	mock.ExpectQuery(manualBatchQuery).WillReturnRows(manualBatchRows(1))
	mock.ExpectQuery(manualBatchQuery).WillReturnRows(manualBatchRows(1))
	mock.ExpectBegin().WillReturnError(errors.New("db down"))
	count, err := service.ManualIdentifyWithCount(context.Background(), manualSeriesRequest())
	if count != 0 || err == nil || !strings.Contains(err.Error(), "保存同剧 2 个文件的核对结果失败") {
		t.Fatalf("count=%d err=%v", count, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestManualIdentifySeriesRequiresShare(t *testing.T) {
	service, _ := newManualSeriesService(t)
	request := manualSeriesRequest()
	request.ShareID = 0
	if _, err := service.ManualIdentifyWithCount(context.Background(), request); err == nil || err.Error() != "缺少剧集批量核对信息" {
		t.Fatalf("err=%v", err)
	}
}
