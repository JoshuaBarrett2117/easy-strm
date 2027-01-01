package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"easy-strm/internal/cloud115"
	"easy-strm/internal/config"
	"easy-strm/internal/dao"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
)

// TestDirectLinkSHA1PublicRoutes 通过实际路由验证 GET 和 HEAD 均在读取账号前拒绝跨账号歧义。
func TestDirectLinkSHA1PublicRoutes(t *testing.T) {
	database, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	defer dao.Init(dao.DB, dao.RedisClient)
	dao.Init(database, nil)
	router := gin.New()
	SetupPublicRoutes(router, Deps{Config: &config.Config{}, Client: &cloud115.Client{}})
	digest := strings.Repeat("A", 40)
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		rows := sqlmock.NewRows([]string{"cloud115_id", "file_id", "pick_code", "file_path", "net_disk_path"}).
			AddRow(1, "123", "", "", "").AddRow(2, "", "other", "", "")
		mock.ExpectQuery("FROM t_strm_file_index .*LIMIT 2").WithArgs(strings.ToLower(digest)).WillReturnRows(rows)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(method, "/direct-link?path="+digest, nil))
		if response.Code != http.StatusNotFound {
			t.Fatalf("%s 状态码=%d", method, response.Code)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
