package dao

import (
	"fmt"
	"strings"
	"time"

	"easy-strm/internal/domain"
)

// MatchTaskFilter 在内存中按与 PG 查询相同的语义筛选一条任务（Redis 中的活跃任务使用）。
func MatchTaskFilter(task map[string]interface{}, filter TaskListFilter, includeStatus bool) bool {
	if len(filter.Types) > 0 && !containsString(filter.Types, stringField(task["task_type"])) {
		return false
	}
	if includeStatus && len(filter.Statuses) > 0 && !containsString(filter.Statuses, domain.TaskEffectiveStatus(task)) {
		return false
	}
	created := stringField(task["create_time"])
	if filter.CreatedFrom != "" && created < filter.CreatedFrom {
		return false
	}
	if filter.CreatedTo != "" && created > filter.CreatedTo {
		return false
	}
	metadata, _ := task["metadata"].(map[string]interface{})
	if filter.ServerID != "" && metadataText(metadata["server_id"]) != filter.ServerID {
		return false
	}
	if filter.Origin != "" && metadataText(metadata["origin"]) != filter.Origin {
		return false
	}
	if filter.Keyword != "" && !taskMatchesKeyword(task, metadata, strings.ToLower(filter.Keyword)) {
		return false
	}
	return true
}

func metadataText(value interface{}) string {
	switch v := value.(type) {
	case nil:
		return ""
	case float64:
		if v == float64(int64(v)) {
			return fmt.Sprintf("%d", int64(v))
		}
	}
	return fmt.Sprint(value)
}

func taskMatchesKeyword(task, metadata map[string]interface{}, keyword string) bool {
	if strings.Contains(strings.ToLower(stringField(task["task_id"])), keyword) || strings.Contains(strings.ToLower(stringField(task["task_name"])), keyword) {
		return true
	}
	items, _ := metadata["failed_items"].([]interface{})
	for _, raw := range items {
		item, _ := raw.(map[string]interface{})
		for _, key := range []string{"file_name", "fileName"} {
			if strings.Contains(strings.ToLower(stringField(item[key])), keyword) {
				return true
			}
		}
	}
	return false
}

func containsString(values []string, value string) bool {
	for _, item := range values {
		if item == value {
			return true
		}
	}
	return false
}

// ListPage 任务中心分页：Redis 中的活跃任务置顶，其后是 PG 历史分页（按 ID 去重）。
// 未挂 PG 历史时退化为对 Redis 全部任务做内存分页。返回的任务是完整数据，摘要裁剪由服务层负责。
func (t *TaskRedisDAO) ListPage(filter TaskListFilter) (*TaskListResult, error) {
	filter = filter.Normalize()
	all, err := t.GetAll()
	if err != nil {
		return nil, err
	}
	result := &TaskListResult{StatusCounts: map[string]int{}, Page: filter.Page, PageSize: filter.PageSize, Tasks: []map[string]interface{}{}}
	offset := (filter.Page - 1) * filter.PageSize

	var pinned, rest []map[string]interface{}
	var activeIDs []string
	for _, task := range all {
		active := !domain.IsTerminalTaskStatus(stringField(task["status"]))
		if active {
			activeIDs = append(activeIDs, stringField(task["task_id"]))
			result.ActiveCount++
		} else if t.history != nil {
			// 终态任务以 PG 为准（已归档），这里不重复计入
			continue
		}
		if !MatchTaskFilter(task, filter, false) {
			continue
		}
		result.StatusCounts[domain.TaskEffectiveStatus(task)]++
		if !MatchTaskFilter(task, filter, true) {
			continue
		}
		if active {
			pinned = append(pinned, task)
		} else {
			rest = append(rest, task)
		}
	}

	if t.history == nil {
		combined := append(pinned, rest...)
		result.Total = len(combined)
		if offset < len(combined) {
			result.Tasks = combined[offset:min(offset+filter.PageSize, len(combined))]
		}
		return result, nil
	}

	ctx := t.context()
	counts, err := t.history.StatusCounts(ctx, filter, activeIDs)
	if err != nil {
		return nil, fmt.Errorf("TaskRedisDAO[ListPage] %w", err)
	}
	historyTotal := 0
	for status, count := range counts {
		result.StatusCounts[status] += count
		if len(filter.Statuses) == 0 || containsString(filter.Statuses, status) {
			historyTotal += count
		}
	}
	result.Total = len(pinned) + historyTotal

	historyOffset := offset - len(pinned)
	if offset < len(pinned) {
		result.Tasks = append(result.Tasks, pinned[offset:min(offset+filter.PageSize, len(pinned))]...)
		historyOffset = 0
	}
	if remaining := filter.PageSize - len(result.Tasks); remaining > 0 && historyOffset < historyTotal {
		rows, err := t.history.Page(ctx, filter, activeIDs, historyOffset, remaining)
		if err != nil {
			return nil, fmt.Errorf("TaskRedisDAO[ListPage] %w", err)
		}
		result.Tasks = append(result.Tasks, rows...)
	}
	return result, nil
}

// DailyTrend 指定类型自 since 起按天统计：PG 历史 + Redis 中尚未结束的任务。
func (t *TaskRedisDAO) DailyTrend(types []string, since time.Time) (map[string]TaskTrendPoint, error) {
	all, err := t.GetAll()
	if err != nil {
		return nil, err
	}
	points := map[string]TaskTrendPoint{}
	var redisIDs []string
	sinceText := since.Format(TaskTimeLayout)
	for _, task := range all {
		terminal := domain.IsTerminalTaskStatus(stringField(task["status"]))
		if terminal && t.history != nil {
			continue // 已归档，计入 PG 统计
		}
		redisIDs = append(redisIDs, stringField(task["task_id"]))
		created := stringField(task["create_time"])
		if !containsString(types, stringField(task["task_type"])) || len(created) < 10 || created < sinceText {
			continue
		}
		point := points[created[:10]]
		point.Day = created[:10]
		point.Total++
		switch stringField(task["status"]) {
		case "completed", "success":
			point.Success++
		case "failed":
			point.Failed++
		}
		points[point.Day] = point
	}
	if t.history == nil {
		return points, nil
	}
	history, err := t.history.DailyCounts(t.context(), types, since, redisIDs)
	if err != nil {
		return nil, fmt.Errorf("TaskRedisDAO[DailyTrend] %w", err)
	}
	for day, value := range history {
		point := points[day]
		point.Day = day
		point.Total += value.Total
		point.Success += value.Success
		point.Failed += value.Failed
		points[day] = point
	}
	return points, nil
}

// CleanupFinished 删除已结束任务（Redis 与 PG），活跃任务永不删除。
// taskIDs 为空时按 finishedBefore / statuses 条件删除；三者全空表示删除全部已结束任务。返回删除的任务 ID。
func (t *TaskRedisDAO) CleanupFinished(taskIDs []string, finishedBefore string, statuses []string) ([]string, error) {
	ctx := t.context()
	all, err := t.GetAll()
	if err != nil {
		return nil, err
	}
	idFilter := map[string]bool{}
	for _, id := range taskIDs {
		idFilter[id] = true
	}
	deleted := map[string]bool{}
	var activeIDs []string
	for _, task := range all {
		id := stringField(task["task_id"])
		if !domain.IsTerminalTaskStatus(stringField(task["status"])) {
			activeIDs = append(activeIDs, id)
			continue
		}
		if len(idFilter) > 0 && !idFilter[id] {
			continue
		}
		if finishedBefore != "" {
			end := stringField(task["end_time"])
			if end == "" {
				end = stringField(task["update_time"])
			}
			if end >= finishedBefore {
				continue
			}
		}
		if len(statuses) > 0 && !containsString(statuses, domain.TaskEffectiveStatus(task)) {
			continue
		}
		t.client.Del(ctx, taskKeyPrefix+id, taskCancelKeyPrefix+id, taskProgressKeyPrefix+id)
		t.client.LRem(ctx, taskListKey, 0, id)
		t.client.SRem(ctx, taskUnarchivedKey, id)
		deleted[id] = true
	}
	if t.history != nil {
		historyIDs, err := t.history.DeleteMatching(ctx, taskIDs, finishedBefore, statuses, activeIDs)
		if err != nil {
			return mapKeys(deleted), fmt.Errorf("TaskRedisDAO[CleanupFinished] %w", err)
		}
		for _, id := range historyIDs {
			deleted[id] = true
		}
	}
	return mapKeys(deleted), nil
}

func mapKeys(values map[string]bool) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	return keys
}
