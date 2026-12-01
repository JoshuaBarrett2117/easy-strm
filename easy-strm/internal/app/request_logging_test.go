package app

import (
	"bytes"
	"easy-strm/internal/store"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	pkglogger "easy-strm/internal/pkg/logger"

	"github.com/gin-gonic/gin"
)

func TestRequestLoggingAndRecoveryDoNotDumpUntrustedInput(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var output bytes.Buffer
	pkglogger.SetOutputs(&output, &output, &output, &output)
	pkglogger.SetLevel(pkglogger.DEBUG)
	pkglogger.SetFormat("json")
	t.Cleanup(func() {
		pkglogger.SetOutputs(os.Stdout, os.Stdout, os.Stderr, os.Stderr)
		pkglogger.SetLevel(pkglogger.INFO)
		pkglogger.SetFormat("")
	})
	router := gin.New()
	router.Use(requestLoggingMiddleware(), safeRecoveryMiddleware())
	router.POST("/play/:id", func(ctx *gin.Context) {
		if pkglogger.RequestID(ctx.Request.Context()) == "" {
			t.Error("请求上下文缺少标识")
		}
		panic("unlabelled-synthetic-private-panic")
	})
	request := httptest.NewRequest("POST", "/play/synthetic-private-id?api_key=synthetic-private-key", strings.NewReader("synthetic-private-body"))
	request.Header.Set("Authorization", "Bearer synthetic-private-auth")
	request.Header.Set("Cookie", "synthetic-private-cookie")
	request.Header.Set("User-Agent", "synthetic-private-header")
	request.Header.Set("X-Request-ID", "upstream-safe-id")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != 500 || response.Header().Get("X-Request-ID") == "" {
		t.Fatal("恢复状态或请求标识错误")
	}
	if strings.Contains(output.String(), "synthetic-private") || strings.Count(output.String(), "\n") != 2 {
		t.Fatal("框架日志不得输出路径参数、原始请求或异常值")
	}
	for _, line := range bytes.Split(bytes.TrimSpace(output.Bytes()), []byte("\n")) {
		var entry map[string]interface{}
		if json.Unmarshal(line, &entry) != nil || entry["request_id"] != response.Header().Get("X-Request-ID") {
			t.Fatal("框架日志格式或请求关联错误")
		}
	}
	if !strings.Contains(output.String(), `"route":"/play/:id"`) {
		t.Fatal("应记录路由模板而非原始 URL")
	}
	output.Reset()
	if store.VerifyPassword("synthetic-private-hash", "synthetic-private-input") == nil {
		t.Fatal("密码不匹配必须失败")
	}
	if strings.Contains(output.String(), "synthetic-private") || !strings.Contains(output.String(), `"module":"db_user"`) {
		t.Fatal("旧主程序 API 应通过统一模板且不得输出密码")
	}
}

func TestLegacyCredentialSourcesDoNotPassRawValuesToLogs(t *testing.T) {
	for _, file := range []string{"../cloud115/client.go", "../store/db_user.go", "../store/db_cloud115.go", "../store/db_system_config.go"} {
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(parsed, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			name := ""
			switch function := call.Fun.(type) {
			case *ast.Ident:
				name = function.Name
			case *ast.SelectorExpr:
				if pkg, ok := function.X.(*ast.Ident); ok && pkg.Name == "pkglogger" {
					name = function.Sel.Name
				}
			}
			if name != "Debug" && name != "Info" && name != "Warn" && name != "Error" {
				return true
			}
			for _, argument := range call.Args {
				if selector, ok := argument.(*ast.SelectorExpr); ok {
					switch selector.Sel.Name {
					case "UID", "Name", "UserName", "Cookie", "Password", "ConfigVal":
						t.Errorf("%s 向日志传入了敏感字段 %s", file, selector.Sel.Name)
					}
				}
			}
			return true
		})
	}
}
