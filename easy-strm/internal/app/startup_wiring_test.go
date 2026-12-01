package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

// TestCronStartupWiring 防止路由重构遗漏后台调度启动或创建孤立调度实例。
func TestCronStartupWiring(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "../../main.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	positions := map[string]token.Pos{}
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
			positions[sel.Sel.Name] = call.Pos()
			if sel.Sel.Name == "Serve" || sel.Sel.Name == "Run" || sel.Sel.Name == "ListenAndServe" {
				positions["serve"] = call.Pos()
			}
		}
		return true
	})
	if positions["LoadTasksFromDB"] <= positions["SetupProtectedRoutes"] || positions["LoadTasksFromDB"] >= positions["serve"] {
		t.Error("必须在业务处理器注册完成后、HTTP 服务启动前装载并启动定时任务")
	}
	f, err = parser.ParseFile(fset, "protected.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "NewCronService" {
			t.Error("业务入口必须复用已注册处理器的 scheduler，不能另建调度实例")
		}
		return true
	})
	if positions["SetupProtectedRoutes"] == token.NoPos {
		t.Fatal("production setup missing")
	}
	registered := false
	ast.Inspect(f, func(node ast.Node) bool {
		if call, ok := node.(*ast.CallExpr); ok {
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "RegisterShareStrmHandlers" {
				registered = true
			}
		}
		return true
	})
	if !registered {
		t.Fatal("production assembly must register both share STRM handlers")
	}
}
