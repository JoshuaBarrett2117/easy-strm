package controller

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"easy-strm/internal/domain"

	"github.com/gin-gonic/gin"
)

type fakeStrmOutputService struct {
	filter   domain.StrmOutputFilter
	input    domain.StrmOutputInput
	attachID int
	attachTo *int
	deleted  int
	saveErr  error
}

func (f *fakeStrmOutputService) ListOutputs(filter domain.StrmOutputFilter) ([]*domain.StrmOutputView, error) {
	f.filter = filter
	id := 3
	return []*domain.StrmOutputView{{StrmConfig: domain.StrmConfig{ID: 11, MediaSourceID: &id}, MediaSourceName: "电影", Schedules: []domain.StrmOutputSchedule{{ID: 1, Handler: "full_generate"}}}}, nil
}
func (f *fakeStrmOutputService) SaveOutput(input domain.StrmOutputInput) (*domain.StrmConfig, error) {
	f.input = input
	if f.saveErr != nil {
		return nil, f.saveErr
	}
	return &domain.StrmConfig{ID: 99, MediaSourceID: input.MediaSourceID}, nil
}
func (f *fakeStrmOutputService) SetOutputMediaSource(id int, mediaSourceID *int) error {
	f.attachID, f.attachTo = id, mediaSourceID
	return nil
}
func (f *fakeStrmOutputService) DeleteConfig(id int) error {
	if id == 404 {
		return sql.ErrNoRows
	}
	f.deleted = id
	return nil
}

func strmOutputRouter(f *fakeStrmOutputService) *gin.Engine {
	gin.SetMode(gin.TestMode)
	c := NewStrmOutputController(f)
	r := gin.New()
	r.GET("/strm/outputs", c.List)
	r.POST("/strm/outputs", c.Create)
	r.PUT("/strm/outputs/:id", c.Update)
	r.PUT("/strm/outputs/:id/media-source", c.SetMediaSource)
	r.DELETE("/strm/outputs/:id", c.Delete)
	return r
}

func call(r *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	return w
}

func TestStrmOutputControllerList(t *testing.T) {
	f := &fakeStrmOutputService{}
	r := strmOutputRouter(f)
	w := call(r, "GET", "/strm/outputs?media_source_id=3", "")
	if w.Code != 200 || f.filter.MediaSourceID != 3 || f.filter.Unattached {
		t.Fatalf("%d %+v", w.Code, f.filter)
	}
	var body struct {
		Data []map[string]interface{} `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if len(body.Data) != 1 || body.Data[0]["media_source_name"] != "电影" || body.Data[0]["media_source_id"] != float64(3) || body.Data[0]["schedules"] == nil {
		t.Fatalf("响应: %s", w.Body.String())
	}
	if w = call(r, "GET", "/strm/outputs?unattached=1", ""); w.Code != 200 || !f.filter.Unattached {
		t.Fatalf("未关联筛选: %+v", f.filter)
	}
	if w = call(r, "GET", "/strm/outputs?media_source_id=x", ""); w.Code != 400 {
		t.Fatalf("非法参数: %d", w.Code)
	}
}

func TestStrmOutputControllerWrites(t *testing.T) {
	f := &fakeStrmOutputService{}
	r := strmOutputRouter(f)
	w := call(r, "POST", "/strm/outputs", `{"media_source_id":3,"local_path":"/strm","cron":"0 0 * * *"}`)
	if w.Code != 200 || f.input.ID != 0 || f.input.MediaSourceID == nil || *f.input.MediaSourceID != 3 || f.input.LocalPath != "/strm" {
		t.Fatalf("新增: %d %+v", w.Code, f.input)
	}
	if w = call(r, "PUT", "/strm/outputs/12", `{"local_path":"/x"}`); w.Code != 200 || f.input.ID != 12 {
		t.Fatalf("更新: %d %+v", w.Code, f.input)
	}
	f.saveErr = errors.New("STRM 输出的 115 账号必须与媒体源「电影」一致")
	if w = call(r, "PUT", "/strm/outputs/12", `{}`); w.Code != 400 || !strings.Contains(w.Body.String(), "必须与媒体源") {
		t.Fatalf("校验错误应 400 并带原因: %d %s", w.Code, w.Body.String())
	}
	if w = call(r, "PUT", "/strm/outputs/12/media-source", `{"media_source_id":null}`); w.Code != 200 || f.attachID != 12 || f.attachTo != nil {
		t.Fatalf("解除关联: %d %v", w.Code, f.attachTo)
	}
	if w = call(r, "PUT", "/strm/outputs/12/media-source", `{"media_source_id":5}`); w.Code != 200 || f.attachTo == nil || *f.attachTo != 5 {
		t.Fatalf("关联: %d", w.Code)
	}
	if w = call(r, "DELETE", "/strm/outputs/7", ""); w.Code != 200 || f.deleted != 7 {
		t.Fatalf("删除: %d", w.Code)
	}
	if w = call(r, "DELETE", "/strm/outputs/404", ""); w.Code != 404 {
		t.Fatalf("不存在: %d", w.Code)
	}
	if w = call(r, "DELETE", "/strm/outputs/abc", ""); w.Code != 400 {
		t.Fatalf("非法 ID: %d", w.Code)
	}
}
