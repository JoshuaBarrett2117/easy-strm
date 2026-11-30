package service

import "easy-strm/internal/domain"

// taskDisplayStatus 统一通知和任务中心的展示结果，保留原始状态用于调度、取消和重试。
func taskDisplayStatus(task map[string]interface{}) string {
	return domain.TaskDisplayStatus(task)
}

func numericTaskCount(value interface{}) int {
	return domain.TaskCount(value)
}
