package controller

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"easy-strm/internal/dao"
	"easy-strm/internal/service"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
)

func shareTreeRouter(t *testing.T) (*gin.Engine, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	c := NewShareRecordController(service.NewShareRecordService(dao.NewShareRecordDAO(db), nil, nil, nil))
	r := gin.New()
	r.GET("/share-records/:id/tree", c.ShareTree)
	r.GET("/share-records/:id/tree/reveal", c.RevealShareTree)
	return r, mock
}

func serveShareTree(r *gin.Engine, url string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", url, nil))
	return w
}

func TestShareTreeController(t *testing.T) {
	r, mock := shareTreeRouter(t)
	for _, url := range []string{"/share-records/x/tree", "/share-records/1/tree?limit=0", "/share-records/1/tree?limit=2001", "/share-records/1/tree?offset=-1", "/share-records/1/tree?path=a/../b", "/share-records/1/tree/reveal?file_id=-2"} {
		if w := serveShareTree(r, url); w.Code != 400 {
			t.Fatalf("%s: %d %s", url, w.Code, w.Body.String())
		}
	}

	mock.ExpectQuery(`SELECT EXISTS`).WithArgs(9).WillReturnRows(sqlmock.NewRows([]string{"e"}).AddRow(false))
	if w := serveShareTree(r, "/share-records/9/tree"); w.Code != 404 {
		t.Fatalf("missing share: %d", w.Code)
	}

	mock.ExpectQuery(`SELECT EXISTS`).WithArgs(1).WillReturnRows(sqlmock.NewRows([]string{"e"}).AddRow(true))
	mock.ExpectQuery(`(?s)starts_with\(replace\(f.file_name,chr\(92\),'/'\),\$2::text\).*COLLATE "C"`).WithArgs(1, "剧集/S1/", 500, 0, 5000).
		WillReturnRows(sqlmock.NewRows([]string{"a", "b", "c", "d"}).AddRow(1, 1,
			[]byte(`[{"name":"花絮","path":"剧集/S1/花絮","file_count":2,"total_size":9}]`),
			[]byte(`[{"id":5,"name":"e1.mkv","path":"剧集/S1/e1.mkv","file_size":3,"available":true,"status":"identified","media_id":7,"title":"T","year":2008,"media_type":"tv","episodes":[{"season_number":1,"episode_number":1}]}]`)))
	w := serveShareTree(r, "/share-records/1/tree?path=/剧集//S1/")
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var body struct {
		Data struct {
			Path  string                  `json:"path"`
			Dirs  []struct{ Path string } `json:"dirs"`
			Files []struct {
				ID       int `json:"id"`
				Episodes []struct {
					EpisodeNumber int `json:"episode_number"`
				} `json:"episodes"`
			} `json:"files"`
			FileTotal int `json:"file_total"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Data.Path != "剧集/S1" || body.Data.Dirs[0].Path != "剧集/S1/花絮" || body.Data.Files[0].ID != 5 || body.Data.Files[0].Episodes[0].EpisodeNumber != 1 || body.Data.FileTotal != 1 {
		t.Fatalf("body: %s", w.Body.String())
	}

	mock.ExpectQuery(`SELECT EXISTS`).WithArgs(1).WillReturnRows(sqlmock.NewRows([]string{"e"}).AddRow(true))
	mock.ExpectQuery(`starts_with`).WillReturnError(errors.New("private database error"))
	if w := serveShareTree(r, "/share-records/1/tree"); w.Code != 500 || strings.Contains(w.Body.String(), "private") {
		t.Fatal(w.Code, w.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestRevealShareTreeController(t *testing.T) {
	r, mock := shareTreeRouter(t)
	mock.ExpectQuery(`SELECT EXISTS`).WithArgs(1).WillReturnRows(sqlmock.NewRows([]string{"e"}).AddRow(true))
	mock.ExpectQuery(`SELECT replace\(file_name,chr\(92\),'/'\) FROM t_share_media_file`).WithArgs(42, 1).WillReturnRows(sqlmock.NewRows([]string{"f"}).AddRow("剧集/绝命毒师/Season 1/e2.mkv"))
	mock.ExpectQuery(`(?s)SELECT count\(\*\).*id<\$4`).WithArgs(1, "剧集/绝命毒师/Season 1/", "e2.mkv", 42).WillReturnRows(sqlmock.NewRows([]string{"n"}).AddRow(1))
	w := serveShareTree(r, "/share-records/1/tree/reveal?file_id=42")
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var body struct {
		Data struct {
			Dir       string   `json:"dir"`
			Ancestors []string `json:"ancestors"`
			FileID    int      `json:"file_id"`
			FileIndex int      `json:"file_index"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Data.Dir != "剧集/绝命毒师/Season 1" || len(body.Data.Ancestors) != 3 || body.Data.Ancestors[1] != "剧集/绝命毒师" || body.Data.FileID != 42 || body.Data.FileIndex != 1 {
		t.Fatalf("reveal: %s", w.Body.String())
	}

	mock.ExpectQuery(`SELECT EXISTS`).WithArgs(1).WillReturnRows(sqlmock.NewRows([]string{"e"}).AddRow(true))
	mock.ExpectQuery(`SELECT replace\(file_name,chr\(92\),'/'\) FROM t_share_media_file`).WithArgs(43, 1).WillReturnRows(sqlmock.NewRows([]string{"f"}))
	if w := serveShareTree(r, "/share-records/1/tree/reveal?file_id=43"); w.Code != 404 {
		t.Fatal(w.Code, w.Body.String())
	}

	mock.ExpectQuery(`SELECT EXISTS`).WithArgs(1).WillReturnRows(sqlmock.NewRows([]string{"e"}).AddRow(true))
	w = serveShareTree(r, "/share-records/1/tree/reveal?path=a/b")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"ancestors":["a","a/b"]`) {
		t.Fatal(w.Code, w.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
