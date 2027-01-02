package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"easy-strm/internal/pkg/password"
	"easy-strm/internal/service"
	"easy-strm/internal/store"

	"github.com/gin-gonic/gin"
)

type passwordFixture struct {
	auth     *AuthController
	stored   string
	updates  int
	epoch    int64
	issued   int
	tokens   map[int]string
	authType string
}

func newPasswordFixture(t *testing.T, stored string) *passwordFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	f := &passwordFixture{stored: stored, tokens: map[int]string{}}
	auth := NewAuthController(service.NewAuthService(nil, "secret"))
	user := func() *UserInfo { return &UserInfo{ID: 1, Name: "admin", Password: f.stored, Role: "admin"} }
	auth.SetGetUserByName(func(string) (*UserInfo, error) { return user(), nil })
	auth.SetGetUserByID(func(int) (*UserInfo, error) { return user(), nil })
	auth.SetVerifyPassword(store.VerifyPassword)
	auth.SetGenerateToken(func(int, string) (string, error) { return "login-token", nil })
	auth.SetSetToken(func(id int, token string) error { f.tokens[id] = token; return nil })
	auth.SetUpdatePassword(func(_ int, hashed string) error { f.updates++; f.stored = hashed; return nil })
	auth.SetPasswordSession(func(id int) (string, error) {
		f.issued++
		f.tokens[id] = "new-token"
		return "new-token", nil
	}, func(int) int64 { return f.epoch }, func(_ int, at int64) error { f.epoch = at; return nil })
	f.auth = auth
	return f
}

func (f *passwordFixture) do(method, target, body string) *httptest.ResponseRecorder {
	router := gin.New()
	router.POST("/login", f.auth.Login)
	router.PUT("/user/password", func(ctx *gin.Context) {
		ctx.Set("userID", 1)
		if f.authType != "" {
			ctx.Set("authType", f.authType)
		}
	}, f.auth.ChangePassword)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)
	return w
}

// TestLoginLegacyMD5UpgradeAndMustChange 旧 MD5 存储用明文登录：登录成功、升级为 bcrypt、初始口令要求修改；旧页面提交 MD5 仍可登录但不升级。
func TestLoginLegacyMD5UpgradeAndMustChange(t *testing.T) {
	f := newPasswordFixture(t, password.LegacyHash("admin"))
	w := f.do(http.MethodPost, "/login", `{"name":"admin","password":"`+password.LegacyHash("admin")+`"}`)
	if w.Code != http.StatusOK || f.updates != 0 || !strings.Contains(w.Body.String(), `"must_change_password":true`) {
		t.Fatalf("旧页面 MD5 登录: %d %s 升级=%d", w.Code, w.Body, f.updates)
	}
	w = f.do(http.MethodPost, "/login", `{"name":"admin","password":"admin"}`)
	if w.Code != http.StatusOK || f.updates != 1 || !password.IsBcrypt(f.stored) || !strings.Contains(w.Body.String(), `"must_change_password":true`) {
		t.Fatalf("明文登录: %d %s 升级=%d", w.Code, w.Body, f.updates)
	}
	if ok, _ := password.Check(f.stored, "admin"); !ok {
		t.Fatal("升级后的 bcrypt 不能校验原口令")
	}
	// 升级后再用明文登录：不再升级，仍提示修改。
	if w = f.do(http.MethodPost, "/login", `{"name":"admin","password":"admin"}`); w.Code != http.StatusOK || f.updates != 1 {
		t.Fatalf("bcrypt 登录: %d 升级=%d", w.Code, f.updates)
	}
	if w = f.do(http.MethodPost, "/login", `{"name":"admin","password":"wrong"}`); w.Code != http.StatusUnauthorized {
		t.Fatalf("错误口令: %d", w.Code)
	}
}

// TestChangePassword 校验旧密码与新密码规则；成功后存 bcrypt、记录失效时间点、签发新 token；API Key 调用被拒。
func TestChangePassword(t *testing.T) {
	hashed, err := password.Hash("admin")
	if err != nil {
		t.Fatal(err)
	}
	f := newPasswordFixture(t, hashed)
	for _, tc := range []struct{ body, msg string }{
		{`{"old_password":"bad","new_password":"newpass1"}`, "旧密码错误"},
		{`{"old_password":"admin","new_password":"123"}`, "至少 6 位"},
		{`{"old_password":"admin"}`, "请填写"},
	} {
		if w := f.do(http.MethodPut, "/user/password", tc.body); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), tc.msg) {
			t.Fatalf("%s: %d %s", tc.body, w.Code, w.Body)
		}
	}
	f.authType = "api_key"
	if w := f.do(http.MethodPut, "/user/password", `{"old_password":"admin","new_password":"newpass1"}`); w.Code != http.StatusForbidden {
		t.Fatalf("API Key 改密: %d", w.Code)
	}
	f.authType = ""
	if f.updates != 0 || f.issued != 0 {
		t.Fatalf("失败请求不应写入: 更新=%d 签发=%d", f.updates, f.issued)
	}
	w := f.do(http.MethodPut, "/user/password", `{"old_password":"admin","new_password":"newpass1"}`)
	var resp struct{ Token string }
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if w.Code != http.StatusOK || resp.Token != "new-token" || f.updates != 1 || f.epoch == 0 || f.tokens[1] != "new-token" {
		t.Fatalf("改密: %d %s 更新=%d epoch=%d", w.Code, w.Body, f.updates, f.epoch)
	}
	if ok, _ := password.Check(f.stored, "newpass1"); !ok || !password.IsBcrypt(f.stored) {
		t.Fatal("新口令未以 bcrypt 保存")
	}
	if ok, _ := password.Check(f.stored, "admin"); ok {
		t.Fatal("旧口令仍可用")
	}
	if w = f.do(http.MethodPost, "/login", `{"name":"admin","password":"admin"}`); w.Code != http.StatusUnauthorized {
		t.Fatalf("旧口令登录: %d", w.Code)
	}
	if w = f.do(http.MethodPost, "/login", `{"name":"admin","password":"newpass1"}`); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"must_change_password":false`) {
		t.Fatalf("新口令登录: %d %s", w.Code, w.Body)
	}
}

// TestSessionEpochRejectsOldToken 无会话存储时，签发早于改密时间点的 token 失效，之后签发的仍有效。
func TestSessionEpochRejectsOldToken(t *testing.T) {
	authService := service.NewAuthService(nil, "secret")
	auth := NewAuthController(authService)
	old, err := authService.GenerateToken(1)
	if err != nil {
		t.Fatal(err)
	}
	var epoch int64
	auth.SetPasswordSession(nil, func(int) int64 { return epoch }, nil)
	if id, msg := auth.verifySessionToken(old); id != 1 || msg != "" {
		t.Fatalf("改密前: %d %s", id, msg)
	}
	epoch = 1 << 40 // 远在签发之后
	if _, msg := auth.verifySessionToken(old); msg == "" {
		t.Fatal("改密前签发的 token 仍有效")
	}
}
