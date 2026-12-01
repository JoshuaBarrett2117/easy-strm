package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSharedTaskContextPointReadAndCancellation 单任务读取透传请求取消、缺失返回 nil、Redis 故障返回错误。
func TestSharedTaskContextPointReadAndCancellation(t *testing.T) {
	client, tasks := useTestTaskService(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := tasks.GetContext(ctx, "cancelled"); !errors.Is(err, context.Canceled) {
		t.Fatalf("已取消读取不能访问Redis：%v", err)
	}
	if err := tasks.Create("fixture", "strm", "测试任务"); err != nil {
		t.Fatal(err)
	}
	if task, err := tasks.GetContext(context.Background(), "fixture"); err != nil || task == nil || task["task_id"] != "fixture" {
		t.Fatalf("单任务响应改变：%+v %v", task, err)
	}
	if task, err := tasks.GetContext(context.Background(), "missing"); err != nil || task != nil {
		t.Fatalf("缺失任务响应改变：%+v %v", task, err)
	}
	client.Close()
	if _, err := tasks.GetContext(context.Background(), "fixture"); err == nil {
		t.Fatal("Redis故障不得返回成功")
	}
}

// TestSharedTaskServiceIsSingleton 路由与调度器拿到的是同一个实例，取消函数互相可见：
// 生产代码只允许 app.NewSharedTaskService 创建 TaskService，且 main 只调用一次并同时交给 Deps 与 scheduler.New。
func TestSharedTaskServiceIsSingleton(t *testing.T) {
	for _, dir := range []string{".", "../scheduler"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range files {
			if strings.HasSuffix(name, "_test.go") || filepath.Base(name) == "tasks.go" {
				continue
			}
			content, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(content), "NewTaskService(") {
				t.Errorf("%s 不能另建 TaskService，必须使用 main 传入的共享实例", name)
			}
		}
	}
	mainSource, err := os.ReadFile("../../main.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(mainSource)
	if strings.Count(text, "app.NewSharedTaskService()") != 1 || !strings.Contains(text, "scheduler.New(tasks)") || !strings.Contains(text, "Tasks: tasks") {
		t.Fatal("main 必须只创建一个共享 TaskService，并同时交给路由与调度器")
	}

	_, tasks := useTestTaskService(t)
	cancelled := false
	if err := tasks.Create("running", "strm_generate", "测试"); err != nil {
		t.Fatal(err)
	}
	if err := tasks.UpdateStatus("running", "running"); err != nil {
		t.Fatal(err)
	}
	tasks.RegisterCancel("running", func() { cancelled = true })
	if err := tasks.Cancel("running"); err != nil {
		t.Fatal(err)
	}
	if !cancelled || !tasks.IsCancelled("running") {
		t.Fatal("通过共享实例取消时未调用已注册的取消函数")
	}
}
