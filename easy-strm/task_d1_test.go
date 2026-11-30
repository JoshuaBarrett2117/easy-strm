package main

import (
	"encoding/json"
	"strings"
	"testing"

	"easy-strm/internal/dao"
	"easy-strm/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
)

// useTestTaskService 把共享任务服务指向 miniredis，测试结束后恢复。
func useTestTaskService(t *testing.T) (*redis.Client, *service.TaskService) {
	t.Helper()
	client := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { client.Close() })
	previous := sharedTasks
	sharedTasks = service.NewTaskService(dao.NewTaskRedisDAO(client))
	t.Cleanup(func() { sharedTasks = previous })
	return client, sharedTasks
}

// TestD1SharedTaskResponsesHidePassword 覆盖 auth.go 注入的 /tasks 列表与 /strm/task/:id 详情：不得泄露分享提取码。
func TestD1SharedTaskResponsesHidePassword(t *testing.T) {
	client, tasks := useTestTaskService(t)
	store := dao.NewTaskRedisDAO(client)
	if err := store.Create("private-transfer", "share_transfer", "测试任务"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateMetadata("private-transfer", map[string]interface{}{
		"share_transfer_password": "unit-test-password-D1", "share_code": "share-test",
	}); err != nil {
		t.Fatal(err)
	}
	assertPrivate := func(value interface{}, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		payload, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(payload), "unit-test-password-D1") || strings.Contains(string(payload), "share_transfer_password") {
			t.Fatal("任务接口泄露了内部密码")
		}
	}
	assertPrivate(tasks.Get("private-transfer"))
	assertPrivate(sharedTaskService().GetAll())
}
