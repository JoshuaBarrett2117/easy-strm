package dao

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"easy-strm/internal/domain"

	"github.com/lib/pq"
)

// TaskTimeLayout 任务记录里时间字段的格式（本地时间，与 Redis 任务 JSON 一致）。
const TaskTimeLayout = "2006-01-02 15:04:05"

// taskHistorySensitiveKeys 落库前从 metadata 删除的字段：只在 Redis（24h）里保留重试所需原值，PG 历史不存明文凭据。
var taskHistorySensitiveKeys = []string{"share_transfer_password", "password", "cookie", "access_token", "refresh_token", "api_key", "token"}

// TaskCredentialsRedactedKey 归档时删除过凭据字段的标记。
const TaskCredentialsRedactedKey = "credentials_redacted"

// TaskHasSensitiveMetadata 任务 metadata 是否带有落库时会被脱敏的字段。
func TaskHasSensitiveMetadata(task map[string]interface{}) bool {
	metadata, _ := task["metadata"].(map[string]interface{})
	for _, key := range taskHistorySensitiveKeys {
		if value, ok := metadata[key]; ok && value != nil && value != "" {
			return true
		}
	}
	return false
}

// TaskListFilter 任务中心列表筛选；Statuses 为有效状态（domain.TaskEffectiveStatus）。
type TaskListFilter struct {
	Types       []string
	Statuses    []string
	Keyword     string
	CreatedFrom string // TaskTimeLayout，空表示不限
	CreatedTo   string
	ServerID    string
	Origin      string
	Page        int
	PageSize    int
}

// Normalize 补齐分页默认值并限制单页大小。
func (f TaskListFilter) Normalize() TaskListFilter {
	if f.Page < 1 {
		f.Page = 1
	}
	if f.PageSize < 1 {
		f.PageSize = 20
	}
	if f.PageSize > 200 {
		f.PageSize = 200
	}
	f.Keyword = strings.TrimSpace(f.Keyword)
	return f
}

// TaskListResult 一页任务 + 筛选范围内的状态计数。
type TaskListResult struct {
	Tasks        []map[string]interface{} `json:"data"`
	Total        int                      `json:"total"`
	ActiveCount  int                      `json:"active_count"`
	StatusCounts map[string]int           `json:"status_counts"`
	Page         int                      `json:"page"`
	PageSize     int                      `json:"page_size"`
}

// TaskTrendPoint 某天某类任务的数量。
type TaskTrendPoint struct {
	Day     string
	Total   int
	Success int
	Failed  int
}

// TaskHistoryDAO 已结束任务的 PostgreSQL 存储（t_task_history）。
type TaskHistoryDAO struct {
	db *sql.DB
}

// NewTaskHistoryDAO 创建任务历史 DAO。
func NewTaskHistoryDAO(db *sql.DB) *TaskHistoryDAO {
	return &TaskHistoryDAO{db: db}
}

var defaultTaskHistory *TaskHistoryDAO

// InitTaskHistory 设置全局任务历史存储；NewTaskRedisDAOWithGlobal 创建的 DAO 都会挂上它。
func InitTaskHistory(db *sql.DB) {
	if db == nil {
		defaultTaskHistory = nil
		return
	}
	defaultTaskHistory = NewTaskHistoryDAO(db)
}

// DefaultTaskHistory 返回全局任务历史存储（未初始化时为 nil）。
func DefaultTaskHistory() *TaskHistoryDAO { return defaultTaskHistory }

func parseTaskTime(value interface{}) (string, bool) {
	text := strings.TrimSpace(fmt.Sprint(value))
	if text == "" || text == "<nil>" {
		return "", false
	}
	parsed, err := time.ParseInLocation(TaskTimeLayout, text, time.Local)
	if err != nil {
		return "", false
	}
	return parsed.Format(TaskTimeLayout), true
}

func nullTaskTime(value interface{}) sql.NullString {
	text, ok := parseTaskTime(value)
	return sql.NullString{String: text, Valid: ok}
}

// splitTaskMetadata 拆出 failed_items 并删除敏感字段；返回落库用的 metadata、失败项与被删除的字段名。
func splitTaskMetadata(task map[string]interface{}) (map[string]interface{}, []interface{}, []string) {
	source, _ := task["metadata"].(map[string]interface{})
	metadata := make(map[string]interface{}, len(source))
	var failedItems []interface{}
	var redacted []string
	for key, value := range source {
		if key == "failed_items" {
			if items, ok := value.([]interface{}); ok {
				failedItems = items
			} else if value != nil {
				// 非 []interface{}（如尚未 JSON 往返的强类型切片）先统一成 JSON 数组
				raw, _ := json.Marshal(value)
				_ = json.Unmarshal(raw, &failedItems)
			}
			continue
		}
		metadata[key] = value
	}
	for _, key := range taskHistorySensitiveKeys {
		if value, ok := metadata[key]; ok {
			delete(metadata, key)
			if value != nil && value != "" {
				redacted = append(redacted, key)
			}
		}
	}
	if len(redacted) > 0 {
		// 只记标记不记字段名/值；分享转存重试据此提示“提取码未保存”
		metadata[TaskCredentialsRedactedKey] = true
	}
	if failedItems == nil {
		failedItems = []interface{}{}
	}
	return metadata, failedItems, redacted
}

// Upsert 按 task_id 写入/覆盖一条已结束任务。
func (h *TaskHistoryDAO) Upsert(ctx context.Context, task map[string]interface{}) error {
	taskID := strings.TrimSpace(fmt.Sprint(task["task_id"]))
	if taskID == "" || taskID == "<nil>" {
		return fmt.Errorf("TaskHistoryDAO[Upsert] 缺少 task_id")
	}
	metadata, failedItems, _ := splitTaskMetadata(task)
	metadataJSON, err := json.Marshal(metadata)
	if err != nil {
		return fmt.Errorf("TaskHistoryDAO[Upsert] 序列化 metadata 失败: %w", err)
	}
	failedJSON, err := json.Marshal(failedItems)
	if err != nil {
		return fmt.Errorf("TaskHistoryDAO[Upsert] 序列化失败项失败: %w", err)
	}
	now := time.Now().Format(TaskTimeLayout)
	created := nullTaskTime(task["create_time"])
	updated := nullTaskTime(task["update_time"])
	if !updated.Valid {
		updated = sql.NullString{String: now, Valid: true}
	}
	if !created.Valid {
		created = updated
	}
	priority := 5
	if _, ok := task["priority"]; ok {
		priority = domain.TaskCount(task["priority"])
	}
	_, err = h.db.ExecContext(ctx, `
INSERT INTO t_task_history(id, task_type, task_name, status, display_status, effective_status, priority, progress,
    total_files, processed_files, success_files, failed_files, error_message, metadata, failed_items, failed_item_count,
    created_at, started_at, finished_at, updated_at, archived_at)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14::jsonb,$15::jsonb,$16,$17::timestamp,$18::timestamp,$19::timestamp,$20::timestamp,now())
ON CONFLICT(id) DO UPDATE SET
    task_type=EXCLUDED.task_type, task_name=EXCLUDED.task_name, status=EXCLUDED.status,
    display_status=EXCLUDED.display_status, effective_status=EXCLUDED.effective_status, priority=EXCLUDED.priority,
    progress=EXCLUDED.progress, total_files=EXCLUDED.total_files, processed_files=EXCLUDED.processed_files,
    success_files=EXCLUDED.success_files, failed_files=EXCLUDED.failed_files, error_message=EXCLUDED.error_message,
    metadata=EXCLUDED.metadata, failed_items=EXCLUDED.failed_items, failed_item_count=EXCLUDED.failed_item_count,
    created_at=EXCLUDED.created_at, started_at=EXCLUDED.started_at, finished_at=EXCLUDED.finished_at,
    updated_at=EXCLUDED.updated_at, archived_at=now()`,
		taskID, stringField(task["task_type"]), stringField(task["task_name"]), stringField(task["status"]),
		domain.TaskDisplayStatus(task), domain.TaskEffectiveStatus(task), priority, domain.TaskCount(task["progress"]),
		domain.TaskCount(task["total_files"]), domain.TaskCount(task["processed_files"]), domain.TaskCount(task["success_files"]),
		domain.TaskCount(task["failed_files"]), stringField(task["error_message"]), string(metadataJSON), string(failedJSON), len(failedItems),
		created, nullTaskTime(task["start_time"]), nullTaskTime(task["end_time"]), updated)
	if err != nil {
		return fmt.Errorf("TaskHistoryDAO[Upsert] 写入失败: %w", err)
	}
	return nil
}

func stringField(value interface{}) string {
	if value == nil {
		return ""
	}
	if text, ok := value.(string); ok {
		return text
	}
	return fmt.Sprint(value)
}

const taskHistoryColumns = `id, task_type, task_name, status, display_status, priority, progress, total_files, processed_files,
    success_files, failed_files, error_message, metadata, failed_item_count, created_at, started_at, finished_at, updated_at`

type taskHistoryScanner interface {
	Scan(dest ...interface{}) error
}

// scanTaskHistory 把一行转换为与 Redis 任务 JSON 同形状的 map（数字为 float64）。
func scanTaskHistory(row taskHistoryScanner, failedItems *[]byte) (map[string]interface{}, error) {
	var (
		id, taskType, taskName, status, displayStatus, errorMessage        string
		priority, progress, total, processed, success, failed, failedCount int
		metadataRaw                                                        []byte
		created, updated                                                   time.Time
		started, finished                                                  sql.NullTime
	)
	dest := []interface{}{&id, &taskType, &taskName, &status, &displayStatus, &priority, &progress, &total, &processed,
		&success, &failed, &errorMessage, &metadataRaw, &failedCount, &created, &started, &finished, &updated}
	if failedItems != nil {
		dest = append(dest, failedItems)
	}
	if err := row.Scan(dest...); err != nil {
		return nil, err
	}
	metadata := map[string]interface{}{}
	if len(metadataRaw) > 0 {
		_ = json.Unmarshal(metadataRaw, &metadata)
	}
	task := map[string]interface{}{
		"task_id": id, "task_type": taskType, "task_name": taskName, "status": status, "display_status": displayStatus,
		"priority": priority, "progress": progress, "total_files": total, "processed_files": processed,
		"success_files": success, "failed_files": failed, "error_message": errorMessage, "metadata": metadata,
		"failed_item_count": failedCount, "create_time": created.Format(TaskTimeLayout), "update_time": updated.Format(TaskTimeLayout),
		"archived": true,
	}
	if started.Valid {
		task["start_time"] = started.Time.Format(TaskTimeLayout)
	}
	if finished.Valid {
		task["end_time"] = finished.Time.Format(TaskTimeLayout)
	}
	// JSON 往返让数字与 Redis 读取结果同为 float64，调用方的类型断言保持不变。
	raw, err := json.Marshal(task)
	if err != nil {
		return nil, err
	}
	var normalized map[string]interface{}
	if err := json.Unmarshal(raw, &normalized); err != nil {
		return nil, err
	}
	return normalized, nil
}

// Get 读取一条历史任务的完整数据（含失败项），不存在返回 nil。
func (h *TaskHistoryDAO) Get(ctx context.Context, taskID string) (map[string]interface{}, error) {
	var failedRaw []byte
	row := h.db.QueryRowContext(ctx, `SELECT `+taskHistoryColumns+`, failed_items FROM t_task_history WHERE id=$1`, taskID)
	task, err := scanTaskHistory(row, &failedRaw)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("TaskHistoryDAO[Get] 查询失败: %w", err)
	}
	var failedItems []interface{}
	if len(failedRaw) > 0 {
		_ = json.Unmarshal(failedRaw, &failedItems)
	}
	if len(failedItems) > 0 {
		if metadata, ok := task["metadata"].(map[string]interface{}); ok {
			metadata["failed_items"] = failedItems
		}
	}
	return task, nil
}

// Delete 删除指定任务的历史记录，返回删除行数。
func (h *TaskHistoryDAO) Delete(ctx context.Context, taskIDs ...string) (int64, error) {
	if len(taskIDs) == 0 {
		return 0, nil
	}
	result, err := h.db.ExecContext(ctx, `DELETE FROM t_task_history WHERE id = ANY($1)`, pq.Array(taskIDs))
	if err != nil {
		return 0, fmt.Errorf("TaskHistoryDAO[Delete] 删除失败: %w", err)
	}
	affected, _ := result.RowsAffected()
	return affected, nil
}

// DeleteFinishedBefore 删除结束时间早于 cutoff 的历史（保留天数清理）。
func (h *TaskHistoryDAO) DeleteFinishedBefore(ctx context.Context, cutoff time.Time) (int64, error) {
	result, err := h.db.ExecContext(ctx, `DELETE FROM t_task_history WHERE COALESCE(finished_at, updated_at) < $1::timestamp`, cutoff.Format(TaskTimeLayout))
	if err != nil {
		return 0, fmt.Errorf("TaskHistoryDAO[DeleteFinishedBefore] 清理失败: %w", err)
	}
	affected, _ := result.RowsAffected()
	return affected, nil
}

// DeleteMatching 按 ID 列表 / 结束时间 / 有效状态删除历史（批量清理），excludeIDs 永不删除；条件全空表示全部。
func (h *TaskHistoryDAO) DeleteMatching(ctx context.Context, taskIDs []string, finishedBefore string, statuses []string, excludeIDs []string) ([]string, error) {
	args := []interface{}{pq.Array(nonNilStrings(excludeIDs))}
	conditions := []string{"id <> ALL($1)"}
	if len(taskIDs) > 0 {
		args = append(args, pq.Array(taskIDs))
		conditions = append(conditions, fmt.Sprintf("id = ANY($%d)", len(args)))
	}
	if finishedBefore != "" {
		args = append(args, finishedBefore)
		conditions = append(conditions, fmt.Sprintf("COALESCE(finished_at, updated_at) < $%d::timestamp", len(args)))
	}
	if len(statuses) > 0 {
		args = append(args, pq.Array(statuses))
		conditions = append(conditions, fmt.Sprintf("effective_status = ANY($%d)", len(args)))
	}
	rows, err := h.db.QueryContext(ctx, `DELETE FROM t_task_history WHERE `+strings.Join(conditions, " AND ")+` RETURNING id`, args...)
	if err != nil {
		return nil, fmt.Errorf("TaskHistoryDAO[DeleteMatching] 删除失败: %w", err)
	}
	defer rows.Close()
	var deleted []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		deleted = append(deleted, id)
	}
	return deleted, rows.Err()
}

// Recent 返回 updated_at 不早于 since 的历史任务摘要（不含失败项），按创建时间倒序，最多 limit 条。
func (h *TaskHistoryDAO) Recent(ctx context.Context, since time.Time, excludeIDs []string, limit int) ([]map[string]interface{}, error) {
	if limit <= 0 {
		limit = 2000
	}
	rows, err := h.db.QueryContext(ctx, `SELECT `+taskHistoryColumns+` FROM t_task_history
WHERE updated_at >= $1::timestamp AND id <> ALL($2) ORDER BY created_at DESC, id DESC LIMIT $3`,
		since.Format(TaskTimeLayout), pq.Array(nonNilStrings(excludeIDs)), limit)
	if err != nil {
		return nil, fmt.Errorf("TaskHistoryDAO[Recent] 查询失败: %w", err)
	}
	return collectTaskHistory(rows)
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

func collectTaskHistory(rows *sql.Rows) ([]map[string]interface{}, error) {
	defer rows.Close()
	tasks := make([]map[string]interface{}, 0)
	for rows.Next() {
		task, err := scanTaskHistory(rows, nil)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}
	return tasks, rows.Err()
}

// escapeLike 转义 ILIKE 通配符。
func escapeLike(value string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(value)
}

// whereClause 生成筛选条件；includeStatus=false 用于计算状态计数。
func (f TaskListFilter) whereClause(includeStatus bool, excludeIDs []string, args *[]interface{}) string {
	add := func(value interface{}) string {
		*args = append(*args, value)
		return fmt.Sprintf("$%d", len(*args))
	}
	conditions := []string{"id <> ALL(" + add(pq.Array(nonNilStrings(excludeIDs))) + ")"}
	if len(f.Types) > 0 {
		conditions = append(conditions, "task_type = ANY("+add(pq.Array(f.Types))+")")
	}
	if includeStatus && len(f.Statuses) > 0 {
		conditions = append(conditions, "effective_status = ANY("+add(pq.Array(f.Statuses))+")")
	}
	if f.Keyword != "" {
		pattern := add("%" + escapeLike(f.Keyword) + "%")
		conditions = append(conditions, fmt.Sprintf(`(id ILIKE %[1]s OR task_name ILIKE %[1]s OR (failed_item_count > 0 AND EXISTS (
    SELECT 1 FROM jsonb_array_elements(CASE WHEN jsonb_typeof(failed_items)='array' THEN failed_items ELSE '[]'::jsonb END) item
    WHERE item->>'file_name' ILIKE %[1]s OR item->>'fileName' ILIKE %[1]s)))`, pattern))
	}
	if f.CreatedFrom != "" {
		conditions = append(conditions, "created_at >= "+add(f.CreatedFrom)+"::timestamp")
	}
	if f.CreatedTo != "" {
		conditions = append(conditions, "created_at <= "+add(f.CreatedTo)+"::timestamp")
	}
	if f.ServerID != "" {
		conditions = append(conditions, "metadata->>'server_id' = "+add(f.ServerID))
	}
	if f.Origin != "" {
		conditions = append(conditions, "metadata->>'origin' = "+add(f.Origin))
	}
	return strings.Join(conditions, " AND ")
}

// StatusCounts 筛选范围内（忽略状态条件）按有效状态计数。
func (h *TaskHistoryDAO) StatusCounts(ctx context.Context, filter TaskListFilter, excludeIDs []string) (map[string]int, error) {
	var args []interface{}
	where := filter.whereClause(false, excludeIDs, &args)
	rows, err := h.db.QueryContext(ctx, `SELECT effective_status, count(*) FROM t_task_history WHERE `+where+` GROUP BY effective_status`, args...)
	if err != nil {
		return nil, fmt.Errorf("TaskHistoryDAO[StatusCounts] 查询失败: %w", err)
	}
	defer rows.Close()
	counts := map[string]int{}
	for rows.Next() {
		var status string
		var count int
		if err := rows.Scan(&status, &count); err != nil {
			return nil, err
		}
		counts[status] = count
	}
	return counts, rows.Err()
}

// Page 筛选后的一页历史摘要（不含失败项），按创建时间倒序。
func (h *TaskHistoryDAO) Page(ctx context.Context, filter TaskListFilter, excludeIDs []string, offset, limit int) ([]map[string]interface{}, error) {
	if limit <= 0 {
		return []map[string]interface{}{}, nil
	}
	var args []interface{}
	where := filter.whereClause(true, excludeIDs, &args)
	args = append(args, limit, offset)
	rows, err := h.db.QueryContext(ctx, fmt.Sprintf(`SELECT %s FROM t_task_history WHERE %s ORDER BY created_at DESC, id DESC LIMIT $%d OFFSET $%d`,
		taskHistoryColumns, where, len(args)-1, len(args)), args...)
	if err != nil {
		return nil, fmt.Errorf("TaskHistoryDAO[Page] 查询失败: %w", err)
	}
	return collectTaskHistory(rows)
}

// DailyCounts 指定类型自 since 起按创建日期统计数量、成功（completed/success）与失败（failed）数。
func (h *TaskHistoryDAO) DailyCounts(ctx context.Context, types []string, since time.Time, excludeIDs []string) (map[string]TaskTrendPoint, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT to_char(created_at, 'YYYY-MM-DD') AS day, count(*),
    count(*) FILTER (WHERE status IN ('completed','success')), count(*) FILTER (WHERE status = 'failed')
FROM t_task_history WHERE task_type = ANY($1) AND created_at >= $2::timestamp AND id <> ALL($3) GROUP BY day`,
		pq.Array(types), since.Format(TaskTimeLayout), pq.Array(nonNilStrings(excludeIDs)))
	if err != nil {
		return nil, fmt.Errorf("TaskHistoryDAO[DailyCounts] 查询失败: %w", err)
	}
	defer rows.Close()
	points := map[string]TaskTrendPoint{}
	for rows.Next() {
		var point TaskTrendPoint
		if err := rows.Scan(&point.Day, &point.Total, &point.Success, &point.Failed); err != nil {
			return nil, err
		}
		points[point.Day] = point
	}
	return points, rows.Err()
}

// sortTaskMapsByCreateTimeDesc 按创建时间倒序，时间相同按 ID 倒序，结果稳定。
func sortTaskMapsByCreateTimeDesc(tasks []map[string]interface{}) {
	sort.SliceStable(tasks, func(i, j int) bool {
		left, right := fmt.Sprint(tasks[i]["create_time"]), fmt.Sprint(tasks[j]["create_time"])
		if left != right {
			return left > right
		}
		return fmt.Sprint(tasks[i]["task_id"]) > fmt.Sprint(tasks[j]["task_id"])
	})
}
