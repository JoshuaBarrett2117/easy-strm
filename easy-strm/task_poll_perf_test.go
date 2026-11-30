package main

import (
	"context"
	"errors"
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

// TestSharedTaskServiceIsSingleton cron 与路由拿到的是同一个实例，取消函数互相可见。
func TestSharedTaskServiceIsSingleton(t *testing.T) {
	_, tasks := useTestTaskService(t)
	if sharedTaskService() != tasks || sharedTaskService() != sharedTaskService() {
		t.Fatal("共享任务服务不是单例")
	}
	cancelled := false
	if err := tasks.Create("running", "strm_generate", "测试"); err != nil {
		t.Fatal(err)
	}
	if err := tasks.UpdateStatus("running", "running"); err != nil {
		t.Fatal(err)
	}
	tasks.RegisterCancel("running", func() { cancelled = true })
	if err := sharedTaskService().Cancel("running"); err != nil {
		t.Fatal(err)
	}
	if !cancelled || !sharedTaskService().IsCancelled("running") {
		t.Fatal("通过共享实例取消时未调用已注册的取消函数")
	}
}
