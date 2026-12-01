package controller

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func roleRouter(lookup RoleLookup, userID interface{}) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(ctx *gin.Context) {
		if userID != nil {
			ctx.Set("userID", userID)
		}
	})
	router.GET("/admin", RequireRole(lookup, "admin", ""), func(ctx *gin.Context) { ctx.String(200, "ok") })
	return router
}

func TestRequireRole(t *testing.T) {
	calls := 0
	lookup := func(id int) (string, error) {
		calls++
		switch id {
		case 1:
			return "admin", nil
		case 2:
			return "user", nil
		case 3:
			return "root", nil // 未知角色按普通用户处理
		}
		return "", errors.New("not found")
	}
	cases := []struct {
		user interface{}
		code int
	}{{1, 200}, {2, 403}, {3, 403}, {9, 403}, {nil, 403}, {"1", 403}}
	for _, c := range cases {
		response := httptest.NewRecorder()
		roleRouter(lookup, c.user).ServeHTTP(response, httptest.NewRequest("GET", "/admin", nil))
		if response.Code != c.code {
			t.Errorf("user=%v code=%d want %d", c.user, response.Code, c.code)
		}
		if c.code == 403 && !strings.Contains(response.Body.String(), "仅管理员") {
			t.Errorf("403 应返回中文提示: %s", response.Body.String())
		}
	}
	if calls != 4 {
		t.Fatalf("非 int 或缺失的 userID 不应查询角色，calls=%d", calls)
	}
}

func TestLoginAndUserInfoReturnRole(t *testing.T) {
	gin.SetMode(gin.TestMode)
	controller := NewAuthController(nil)
	controller.SetGetUserByName(func(string) (*UserInfo, error) {
		return &UserInfo{ID: 7, Name: "ops", Password: "p", Role: "admin"}, nil
	})
	controller.SetGetUserByID(func(int) (*UserInfo, error) { return &UserInfo{ID: 7, Name: "ops", Role: ""}, nil })
	controller.SetVerifyPassword(func(string, string) error { return nil })
	controller.SetGenerateToken(func(int, string) (string, error) { return "t", nil })
	controller.SetSetToken(func(int, string) error { return nil })
	router := gin.New()
	router.POST("/login", controller.Login)
	router.GET("/user/info", func(ctx *gin.Context) { ctx.Set("userID", 7) }, controller.GetUserInfo)

	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest("POST", "/login", strings.NewReader(`{"name":"ops","password":"p"}`)))
	var login map[string]interface{}
	_ = json.Unmarshal(response.Body.Bytes(), &login)
	if response.Code != http.StatusOK || login["role"] != "admin" || login["name"] != "ops" {
		t.Fatalf("登录响应缺少角色: %d %s", response.Code, response.Body.String())
	}
	response = httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest("GET", "/user/info", nil))
	var info struct {
		Data map[string]interface{} `json:"data"`
	}
	_ = json.Unmarshal(response.Body.Bytes(), &info)
	if info.Data["role"] != "user" {
		t.Fatalf("空角色应归一为 user: %s", response.Body.String())
	}
}

func TestAPIKeyUsesFirstAdminLookup(t *testing.T) {
	controller := NewAuthController(nil)
	called := false
	controller.SetGetAPIKeyUser(func() (*UserInfo, error) { called = true; return &UserInfo{ID: 5, Role: "admin"}, nil })
	controller.SetGetUserByName(func(string) (*UserInfo, error) { t.Fatal("不应再按用户名 admin 查找"); return nil, nil })
	if controller.getAPIKeyUser == nil {
		t.Fatal("未注入")
	}
	user, err := controller.getAPIKeyUser()
	if err != nil || user.ID != 5 || !called {
		t.Fatalf("%v %v", user, err)
	}
}
