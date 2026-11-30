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

func TestShareHubSummary(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	r := gin.New()
	r.GET("/summary", NewShareRecordController(service.NewShareRecordService(dao.NewShareRecordDAO(db), nil, nil, nil)).Summary)

	mock.ExpectQuery(`(?s)NOT s.share_cancelled.*f.status='pending'.*f.status='failed'.*selection_revision>s.exported_revision`).
		WillReturnRows(sqlmock.NewRows([]string{"a", "b", "c", "d"}).AddRow(2, 30, 4, 5))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/summary", nil))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var body struct {
		Data map[string]int `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"unsynced_shares": 2, "pending_files": 30, "failed_files": 4, "unapplied_selections": 5}
	for key, value := range want {
		if body.Data[key] != value {
			t.Fatalf("%s=%d want %d (%s)", key, body.Data[key], value, w.Body.String())
		}
	}

	mock.ExpectQuery("SELECT").WillReturnError(errors.New("private database error"))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/summary", nil))
	if w.Code != 500 || strings.Contains(w.Body.String(), "private") {
		t.Fatal(w.Code, w.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
