package controller

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"easy-strm/internal/dao"
	"easy-strm/internal/service"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gin-gonic/gin"
)

// 表征测试：锁定 JWTMiddleware 在 API Key 与 JWT 两条认证路径上的全部分支行为。

type middlewareResult struct {
	code     int
	body     string
	userID   interface{}
	authType interface{}
}

func runAuthMiddleware(t *testing.T, auth *AuthController, headers map[string]string) middlewareResult {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	var result middlewareResult
	router.GET("/p", auth.JWTMiddleware(), func(ctx *gin.Context) {
		result.userID, _ = ctx.Get("userID")
		result.authType, _ = ctx.Get("authType")
		ctx.Status(http.StatusOK)
	})
	request := httptest.NewRequest(http.MethodGet, "/p", nil)
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	result.code, result.body = recorder.Code, recorder.Body.String()
	return result
}

func expectUnauthorized(t *testing.T, got middlewareResult, message string) {
	t.Helper()
	if got.code != http.StatusUnauthorized || !strings.Contains(got.body, message) {
		t.Fatalf("want 401 %q, got %d %s", message, got.code, got.body)
	}
}

func sessionAuth(verifyErr error, stored string, storeErr error) *AuthController {
	auth := NewAuthController(service.NewAuthService(nil, "secret"))
	auth.SetGenerateToken(func(int, string) (string, error) { return "", nil })
	auth.SetGetToken(func(int) (string, error) { return stored, storeErr })
	auth.SetVerifyTokenAndReturnUserID(func(string, string) (int, error) { return 42, verifyErr })
	return auth
}

func TestJWTMiddlewareSessionPath(t *testing.T) {
	expectUnauthorized(t, runAuthMiddleware(t, sessionAuth(nil, "tok", nil), nil), "Authorization header is required")

	ok := runAuthMiddleware(t, sessionAuth(nil, "tok", nil), map[string]string{"Authorization": "Bearer tok"})
	if ok.code != http.StatusOK || ok.userID != 42 || ok.authType != nil {
		t.Fatalf("bearer session should pass: %#v", ok)
	}
	raw := runAuthMiddleware(t, sessionAuth(nil, "tok", nil), map[string]string{"Authorization": "tok"})
	if raw.code != http.StatusOK {
		t.Fatalf("raw token without Bearer prefix should pass: %#v", raw)
	}
	expectUnauthorized(t, runAuthMiddleware(t, sessionAuth(nil, "other", nil), map[string]string{"Authorization": "Bearer tok"}), "Invalid token")
	expectUnauthorized(t, runAuthMiddleware(t, sessionAuth(nil, "", errors.New("redis down")), map[string]string{"Authorization": "Bearer tok"}), "Failed to validate token")
	expectUnauthorized(t, runAuthMiddleware(t, sessionAuth(errors.New("bad"), "tok", nil), map[string]string{"Authorization": "Bearer tok"}), "Invalid token")
}

func TestJWTMiddlewareFallsBackToServiceVerification(t *testing.T) {
	withoutCallbacks := NewAuthController(service.NewAuthService(nil, "secret"))
	expectUnauthorized(t, runAuthMiddleware(t, withoutCallbacks, map[string]string{"Authorization": "Bearer not-a-jwt"}), "Invalid token")

	withoutVerifier := sessionAuth(nil, "tok", nil)
	withoutVerifier.SetVerifyTokenAndReturnUserID(nil)
	expectUnauthorized(t, runAuthMiddleware(t, withoutVerifier, map[string]string{"Authorization": "Bearer not-a-jwt"}), "Invalid token")
}

func withGlobalAPIKey(t *testing.T, enabled, key string, queryErr error) (*service.GlobalAPIService, func()) {
	t.Helper()
	database, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	oldDatabase := dao.DB
	dao.DB = database
	expectation := mock.ExpectQuery("SELECT config_key,config_val")
	if queryErr != nil {
		expectation.WillReturnError(queryErr)
	} else {
		expectation.WillReturnRows(sqlmock.NewRows([]string{"key", "value"}).
			AddRow(service.GlobalAPIEnabledKey, enabled).AddRow(service.GlobalAPIKeyKey, key))
	}
	return service.NewGlobalAPIService(dao.NewSystemConfigDAO()), func() {
		dao.InvalidateSystemConfigCache(database)
		dao.DB = oldDatabase
		_ = database.Close()
	}
}

func apiKeyAuth(t *testing.T, queryErr error, lookup func() (*UserInfo, error)) (*AuthController, func()) {
	apiService, cleanup := withGlobalAPIKey(t, "true", "k-1", queryErr)
	auth := sessionAuth(nil, "tok", nil)
	auth.SetGlobalAPIService(apiService)
	if lookup != nil {
		auth.SetGetAPIKeyUser(lookup)
	}
	return auth, cleanup
}

func TestJWTMiddlewareAPIKeyPath(t *testing.T) {
	admin := func() (*UserInfo, error) { return &UserInfo{ID: 7}, nil }

	auth, cleanup := apiKeyAuth(t, nil, admin)
	got := runAuthMiddleware(t, auth, map[string]string{"X-API-Key": "k-1"})
	cleanup()
	if got.code != http.StatusOK || got.userID != 7 || got.authType != "api_key" {
		t.Fatalf("valid X-API-Key should pass: %#v", got)
	}

	auth, cleanup = apiKeyAuth(t, nil, admin)
	got = runAuthMiddleware(t, auth, map[string]string{"Authorization": "ApiKey  k-1 "})
	cleanup()
	if got.code != http.StatusOK || got.authType != "api_key" {
		t.Fatalf("Authorization ApiKey should pass: %#v", got)
	}

	auth, cleanup = apiKeyAuth(t, nil, admin)
	expectUnauthorized(t, runAuthMiddleware(t, auth, map[string]string{"X-API-Key": "wrong"}), "Invalid API key")
	cleanup()

	auth, cleanup = apiKeyAuth(t, errors.New("db down"), admin)
	expectUnauthorized(t, runAuthMiddleware(t, auth, map[string]string{"X-API-Key": "k-1"}), "API key validation failed")
	cleanup()

	auth, cleanup = apiKeyAuth(t, nil, func() (*UserInfo, error) { return nil, nil })
	expectUnauthorized(t, runAuthMiddleware(t, auth, map[string]string{"X-API-Key": "k-1"}), "API key user unavailable")
	cleanup()

	auth, cleanup = apiKeyAuth(t, nil, nil)
	expectUnauthorized(t, runAuthMiddleware(t, auth, map[string]string{"X-API-Key": "k-1"}), "API key user unavailable")
	cleanup()

	auth, cleanup = apiKeyAuth(t, nil, nil)
	auth.SetGetUserByName(func(name string) (*UserInfo, error) { return &UserInfo{ID: 9, Name: name}, nil })
	got = runAuthMiddleware(t, auth, map[string]string{"X-API-Key": "k-1"})
	cleanup()
	if got.code != http.StatusOK || got.userID != 9 {
		t.Fatalf("admin-by-name fallback should pass: %#v", got)
	}

	auth, cleanup = apiKeyAuth(t, nil, admin)
	got = runAuthMiddleware(t, auth, map[string]string{"Authorization": "Bearer tok"})
	cleanup()
	if got.code != http.StatusOK || got.userID != 42 || got.authType != nil {
		t.Fatalf("no API key should fall through to JWT: %#v", got)
	}
}
