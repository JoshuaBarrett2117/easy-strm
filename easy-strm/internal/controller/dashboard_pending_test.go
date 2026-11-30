package controller

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"easy-strm/internal/domain"
	"easy-strm/internal/service"

	"github.com/gin-gonic/gin"
)

func TestDashboardPendingEndpoint(t *testing.T) {
	r := gin.New()
	c := NewDashboardController(nil)
	r.GET("/dashboard/pending", c.GetPending)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/dashboard/pending", nil))
	if w.Code != 500 {
		t.Fatalf("未注入时应返回 500: %d", w.Code)
	}

	now := time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC)
	c.SetPendingService(service.NewDashboardPendingService(service.DashboardPendingSources{
		Now:         func() time.Time { return now },
		FailedTasks: func(context.Context, time.Time, []string) (int, error) { return 2, nil },
		ReviewMedia: func(context.Context) (int, error) { return 9, nil },
		CoolingAccounts: func(context.Context) ([]*domain.Cloud115, error) {
			return []*domain.Cloud115{{ID: 1, Name: "a"}}, nil
		},
		CronTasks: func(context.Context) ([]*domain.CronTask, error) { return nil, nil },
	}))
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/dashboard/pending", nil))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var body struct {
		Data service.DashboardPending `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Data.Items) != 4 || body.Data.Items[0].Count != 2 || body.Data.Items[1].Count != 9 || body.Data.Items[2].Samples[0].Name != "a" || body.Data.Items[3].Count != 0 {
		t.Fatalf("%s", w.Body.String())
	}
	if body.Data.GeneratedAt-body.Data.Since != int64(24*time.Hour/time.Millisecond) {
		t.Fatalf("since: %+v", body.Data)
	}
}
