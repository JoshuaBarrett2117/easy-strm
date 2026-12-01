package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"

	"github.com/google/uuid"
	_ "golang.org/x/image/webp"
)

func (s *EmbyManagementService) runShortTask(taskType domain.TaskType, taskName string, metadata map[string]interface{}, action func() error) (string, error) {
	taskID := "emby-" + uuid.NewString()
	if err := s.tasks.Create(taskID, string(taskType), taskName); err != nil {
		return "", err
	}
	_ = s.tasks.UpdateStatus(taskID, domain.TaskStatusRunning)
	metadata["current_step"] = "正在执行"
	_ = s.tasks.UpdateMetadata(taskID, metadata)
	if err := action(); err != nil {
		metadata["conclusion"] = "执行失败"
		_ = s.tasks.UpdateMetadata(taskID, metadata)
		_ = s.tasks.SetError(taskID, err.Error())
		return taskID, err
	}
	metadata["current_step"] = "执行完成"
	metadata["conclusion"] = "执行成功"
	_ = s.tasks.UpdateMetadata(taskID, metadata)
	_ = s.tasks.UpdateProgressPercent(taskID, 100)
	_ = s.tasks.UpdateStatus(taskID, domain.TaskStatusSuccess)
	return taskID, nil
}

func (s *EmbyManagementService) failEmbyTask(taskID string, metadata map[string]interface{}, step int, err error) {
	s.failEmbyTaskContext(context.Background(), taskID, metadata, step, err)
}

func (s *EmbyManagementService) failEmbyTaskContext(ctx context.Context, taskID string, metadata map[string]interface{}, step int, err error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	logger.WithContext(logger.WithTaskID(ctx, taskID), "emby_task").Log(logger.ERROR, "Emby 后台任务失败", logger.Fields{"step": step}, err)
	metadata["conclusion"] = "执行失败"
	metadata["current_step"] = err.Error()
	steps, _ := metadata["steps"].([]map[string]interface{})
	if step >= 0 && step < len(steps) {
		steps[step]["status"] = "failed"
		steps[step]["message"] = err.Error()
	}
	_ = s.tasks.UpdateMetadataContext(ctx, taskID, metadata)
	_ = s.tasks.SetErrorContext(ctx, taskID, err.Error())
}

func (s *EmbyManagementService) requireServer(id int) (*domain.EmbyServer, error) {
	server, err := s.servers.GetByID(id)
	if err != nil {
		return nil, err
	}
	if server == nil {
		return nil, fmt.Errorf("Emby 实例不存在")
	}
	if !server.Enabled {
		return nil, fmt.Errorf("Emby 实例已停用")
	}
	return server, nil
}

func (s *EmbyManagementService) requestJSON(server *domain.EmbyServer, method, path string, query url.Values, body interface{}, output interface{}) error {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	resp, err := s.doServerRequest(server, method, path, query, reader, "application/json")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if output == nil || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	if err = json.NewDecoder(resp.Body).Decode(output); err != nil {
		return fmt.Errorf("解析 Emby 响应失败: %w", err)
	}
	return nil
}

func (s *EmbyManagementService) doServerRequest(server *domain.EmbyServer, method, path string, query url.Values, body io.Reader, contentType string) (*http.Response, error) {
	endpoint := strings.TrimRight(server.BaseURL, "/") + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	req, err := http.NewRequest(method, endpoint, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Emby-Token", server.APIKey)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("连接 Emby 失败: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		return nil, fmt.Errorf("Emby 返回 %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	return resp, nil
}

func taskMetadata(server *domain.EmbyServer, action, target string) map[string]interface{} {
	return map[string]interface{}{"server_id": server.ID, "server_name": server.Name, "operation": action, "target": target, "origin": embyTaskOriginManual}
}

func buildEmbySteps(names ...string) []map[string]interface{} {
	steps := make([]map[string]interface{}, 0, len(names))
	for _, name := range names {
		steps = append(steps, map[string]interface{}{"name": name, "status": "pending", "message": ""})
	}
	return steps
}

func updateEmbyTaskStep(tasks *TaskService, taskID string, metadata map[string]interface{}, index int, status, message string, progress int) {
	updateEmbyTaskStepContext(context.Background(), tasks, taskID, metadata, index, status, message, progress)
}

func updateEmbyTaskStepContext(ctx context.Context, tasks *TaskService, taskID string, metadata map[string]interface{}, index int, status, message string, progress int) {
	steps, _ := metadata["steps"].([]map[string]interface{})
	if index >= 0 && index < len(steps) {
		steps[index]["status"] = status
		steps[index]["message"] = message
	}
	metadata["current_step"] = message
	_ = tasks.UpdateMetadataContext(ctx, taskID, metadata)
	_ = tasks.UpdateProgressPercentContext(ctx, taskID, progress)
}

func numberToInt(value interface{}) int {
	switch v := value.(type) {
	case float64:
		return int(v)
	case int:
		return v
	case json.Number:
		n, _ := strconv.Atoi(v.String())
		return n
	}
	return 0
}

func nullableString(value interface{}) string {
	if value == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(value))
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
func maskSecret(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if len(value) <= 8 {
		return "********"
	}
	return value[:4] + "********" + value[len(value)-4:]
}
func isSupportedImage(contentType string) bool {
	contentType = strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	return contentType == "image/jpeg" || contentType == "image/png" || contentType == "image/webp"
}
