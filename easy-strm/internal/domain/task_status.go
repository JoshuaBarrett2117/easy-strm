package domain

import (
	"fmt"
	"strconv"
	"strings"
)

// 任务终态：进入任一终态后任务从 Redis 归档到 PostgreSQL（t_task_history）。
// 其余状态（pending、queued、running、transferring 等业务自定义的进行中状态）都视为活跃。
var terminalTaskStatuses = map[string]bool{
	"completed":       true,
	"success":         true,
	"failed":          true,
	"cancelled":       true,
	"partial_success": true,
	"partial_failed":  true,
	"skipped":         true,
	"unknown":         true,
}

// TerminalTaskStatuses 返回全部终态（顺序固定，供 SQL 参数与测试使用）。
func TerminalTaskStatuses() []string {
	return []string{"completed", "success", "failed", "cancelled", "partial_success", "partial_failed", "skipped", "unknown"}
}

// IsTerminalTaskStatus 判断原始状态是否为终态。
func IsTerminalTaskStatus(status string) bool {
	return terminalTaskStatuses[strings.TrimSpace(status)]
}

// TaskDisplayStatus 统一通知和任务中心的展示结果，保留原始状态用于调度、取消和重试。
func TaskDisplayStatus(task map[string]interface{}) string {
	status := fmt.Sprint(task["status"])
	if status == "partial_failed" || status == "partial_success" {
		return "partial_success"
	}
	if (status == "failed" || status == "completed" || status == "success") && TaskCount(task["success_files"]) > 0 && TaskCount(task["failed_files"]) > 0 {
		return "partial_success"
	}
	return status
}

// TaskEffectiveStatus 任务中心筛选/统计所用状态：跳过的任务记为 skipped，其余同展示状态。
// 与前端 utils/tasks.js effectiveTaskStatus 保持一致。
func TaskEffectiveStatus(task map[string]interface{}) string {
	if metadata, ok := task["metadata"].(map[string]interface{}); ok && fmt.Sprint(metadata["outcome"]) == "skipped" {
		return "skipped"
	}
	return TaskDisplayStatus(task)
}

// TaskCount 把 JSON 解码后的数字（float64）或内存中的 int 统一为 int。
func TaskCount(value interface{}) int {
	switch v := value.(type) {
	case nil:
		return 0
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	default:
		n, _ := strconv.Atoi(fmt.Sprint(value))
		return n
	}
}
