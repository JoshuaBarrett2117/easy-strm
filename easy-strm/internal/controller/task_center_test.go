package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"easy-strm/internal/dao"
	"easy-strm/internal/service"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
)

func taskCenterRouter(t *testing.T) (*service.TaskService, *TaskController, *gin.Engine) {
	t.Helper()
	client := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { client.Close() })
	tasks := service.NewTaskService(dao.NewTaskRedisDAO(client))
	controller := NewTaskController(tasks)
	router := gin.New()
	router.GET("/tasks/unified", controller.GetUnified)
	router.GET("/tasks/:task_id", controller.Get)
	router.POST("/tasks/batch/cancel", controller.BatchCancel)
	router.POST("/tasks/batch/retry", controller.BatchRetry)
	router.POST("/tasks/cleanup", controller.Cleanup)
	return tasks, controller, router
}

func doTaskRequest(t *testing.T, router *gin.Engine, method, path, body string) map[string]interface{} {
	t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	var payload map[string]interface{}
	_ = json.Unmarshal(response.Body.Bytes(), &payload)
	payload["_code"] = float64(response.Code)
	return payload
}

func TestTaskCenterUnifiedPagingSummaryAndRetryable(t *testing.T) {
	tasks, controller, router := taskCenterRouter(t)
	controller.SetRetryStrmTask(func(context.Context, string, map[string]interface{}) error { return nil })
	for index := 0; index < 5; index++ {
		id := fmt.Sprintf("done%d", index)
		if err := tasks.Create(id, "strm_generate", fmt.Sprintf("完成任务 %d", index)); err != nil {
			t.Fatal(err)
		}
		_ = tasks.UpdateStatus(id, "completed")
	}
	if err := tasks.Create("bad", "strm_generate", "失败任务"); err != nil {
		t.Fatal(err)
	}
	_ = tasks.UpdateMetadata("bad", map[string]interface{}{
		"failed_items": []interface{}{map[string]interface{}{"file_name": "a.mkv"}, map[string]interface{}{"file_name": "b.mkv"}},
		"errors":       []interface{}{"x"},
	})
	_ = tasks.SetError("bad", "失败")
	if err := tasks.Create("emby", "emby_refresh", "Emby 失败"); err != nil {
		t.Fatal(err)
	}
	_ = tasks.SetError("emby", "失败")
	if err := tasks.Create("run", "organize", "执行中"); err != nil {
		t.Fatal(err)
	}
	_ = tasks.UpdateStatus("run", "running")

	payload := doTaskRequest(t, router, http.MethodGet, "/tasks/unified?page=1&page_size=3", "")
	data := payload["data"].(map[string]interface{})
	list := data["data"].([]interface{})
	if data["total"].(float64) != 8 || len(list) != 3 || list[0].(map[string]interface{})["task_id"] != "run" || data["active_count"].(float64) != 1 {
		t.Fatalf("分页/置顶错误: %v", data)
	}
	failed := doTaskRequest(t, router, http.MethodGet, "/tasks/unified?status=failed&keyword=b.mkv", "")["data"].(map[string]interface{})
	rows := failed["data"].([]interface{})
	if failed["total"].(float64) != 1 || len(rows) != 1 {
		t.Fatalf("状态+失败文件关键字筛选: %v", failed)
	}
	row := rows[0].(map[string]interface{})
	metadata := row["metadata"].(map[string]interface{})
	if metadata["failed_items"] != nil || metadata["errors"] != nil || row["failed_item_count"].(float64) != 2 || row["retryable"] != true {
		t.Fatalf("列表摘要应去掉明细并带失败数与可重试: %v", row)
	}
	if counts := failed["status_counts"].(map[string]interface{}); len(counts) != 1 || counts["failed"].(float64) != 1 {
		t.Fatalf("状态计数应随关键字等筛选变化: %v", counts)
	}
	counts := doTaskRequest(t, router, http.MethodGet, "/tasks/unified?status=failed", "")["data"].(map[string]interface{})["status_counts"].(map[string]interface{})
	if counts["completed"].(float64) != 5 || counts["failed"].(float64) != 2 || counts["running"].(float64) != 1 {
		t.Fatalf("状态计数应忽略状态筛选: %v", counts)
	}
	emby := doTaskRequest(t, router, http.MethodGet, "/tasks/unified?type=emby_refresh", "")["data"].(map[string]interface{})
	if rows := emby["data"].([]interface{}); len(rows) != 1 || rows[0].(map[string]interface{})["retryable"] != false {
		t.Fatalf("不支持真实重试的类型不得标记可重试: %v", emby)
	}

	detail := doTaskRequest(t, router, http.MethodGet, "/tasks/bad", "")["data"].(map[string]interface{})
	if items := detail["metadata"].(map[string]interface{})["failed_items"].([]interface{}); len(items) != 2 || detail["retryable"] != true {
		t.Fatalf("详情应返回完整失败项: %v", detail)
	}

	retry := doTaskRequest(t, router, http.MethodPost, "/tasks/batch/retry", `{"task_ids":["bad","emby","missing"]}`)["data"].(map[string]interface{})
	if retry["succeeded"].(float64) != 1 || retry["failed"].(float64) != 2 {
		t.Fatalf("批量重试: %v", retry)
	}

	cancel := doTaskRequest(t, router, http.MethodPost, "/tasks/batch/cancel", `{"task_ids":["run","done0"]}`)["data"].(map[string]interface{})
	if cancel["succeeded"].(float64) != 1 || cancel["failed"].(float64) != 1 {
		t.Fatalf("批量取消: %v", cancel)
	}

	if code := doTaskRequest(t, router, http.MethodPost, "/tasks/cleanup", `{}`)["_code"]; code != float64(http.StatusBadRequest) {
		t.Fatalf("无条件清理必须拒绝: %v", code)
	}
	if code := doTaskRequest(t, router, http.MethodPost, "/tasks/cleanup", `{"statuses":["running"]}`)["_code"]; code != float64(http.StatusBadRequest) {
		t.Fatalf("不得按活跃状态清理: %v", code)
	}
	if err := tasks.Create("still", "organize", "等待中"); err != nil {
		t.Fatal(err)
	}
	cleanup := doTaskRequest(t, router, http.MethodPost, "/tasks/cleanup", `{"all":true}`)["data"].(map[string]interface{})
	if cleanup["deleted"].(float64) != 8 { // 5 个完成 + bad、emby 失败 + run 已取消
		remaining := doTaskRequest(t, router, http.MethodGet, "/tasks/unified?page_size=50", "")["data"]
		t.Fatalf("全部清理: %v，剩余 %v", cleanup, remaining)
	}
	remaining := doTaskRequest(t, router, http.MethodGet, "/tasks/unified?page_size=50", "")["data"].(map[string]interface{})
	if remaining["total"].(float64) != 1 || remaining["data"].([]interface{})[0].(map[string]interface{})["task_id"] != "still" {
		t.Fatalf("清理后只应剩等待中的任务: %v", remaining)
	}
}
