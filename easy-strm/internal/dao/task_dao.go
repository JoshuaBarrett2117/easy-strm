package dao

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"sort"
	"strings"
	"sync"
	"time"

	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"

	"github.com/go-redis/redis/v8"
)

const (
	taskKeyPrefix         = "easy_strm:task:"
	taskListKey           = "easy_strm:task:list"
	taskCancelKeyPrefix   = "easy_strm:task:cancel:"    // 取消标记 key
	taskProgressKeyPrefix = "easy_strm:task:progress:"  // 旧版本写入的已处理文件ID集合 key（已不再写入，清理时顺带删除）
	taskUnarchivedKey     = "easy_strm:task_unarchived" // 归档 PG 失败、待重试的任务 ID 集合（不与 task:<id> 冲突）

	// taskActiveTTL 活跃任务（及无法归档的终态任务）在 Redis 中的保留时间，与历史行为一致。
	taskActiveTTL = 24 * time.Hour
	// taskArchivedTTL 已成功归档到 PG 的终态任务在 Redis 中的保留时间，给轮询方留出读取终态的窗口。
	taskArchivedTTL = time.Hour
	// taskArchiveTimeout 单次归档写 PG 的超时，避免拖慢任务协程。
	taskArchiveTimeout = 5 * time.Second
)

// TaskRedisDAO 任务存储：Redis 保存活跃与刚结束的任务，终态任务同步归档到 PostgreSQL（history 非 nil 时）。
// 这是任务状态唯一的读写入口（easy_strm:task:* 只由这里写）。
type TaskRedisDAO struct {
	client  *redis.Client
	ctx     context.Context
	history *TaskHistoryDAO
}

// WithContext 返回共享客户端但上下文独立的 DAO，不修改其他请求的协作者。
func (t *TaskRedisDAO) WithContext(ctx context.Context) *TaskRedisDAO {
	return &TaskRedisDAO{client: t.client, ctx: ctx, history: t.history}
}

// WithHistory 返回挂上 PG 历史存储的副本（nil 表示只用 Redis，测试与无库环境使用）。
func (t *TaskRedisDAO) WithHistory(history *TaskHistoryDAO) *TaskRedisDAO {
	return &TaskRedisDAO{client: t.client, ctx: t.ctx, history: history}
}

// History 返回挂载的历史存储（可能为 nil）。
func (t *TaskRedisDAO) History() *TaskHistoryDAO { return t.history }

func (t *TaskRedisDAO) context() context.Context {
	if t.ctx == nil {
		return context.Background()
	}
	return t.ctx
}

// NewTaskRedisDAO 创建任务Redis DAO实例
func NewTaskRedisDAO(client *redis.Client) *TaskRedisDAO {
	return &TaskRedisDAO{client: client}
}

// NewTaskRedisDAOWithGlobal 使用全局Redis客户端创建实例
func NewTaskRedisDAOWithGlobal() *TaskRedisDAO {
	client := RedisClient
	if client == nil {
		client = redisClient
	}
	// 兼容历史实现：旧代码路径仍通过包级 redisClient 访问
	redisClient = client
	return &TaskRedisDAO{client: client, history: defaultTaskHistory}
}

var redisClient *redis.Client

// InitTaskRedisDAO 初始化全局Redis客户端
func InitTaskRedisDAO(client *redis.Client) {
	redisClient = client
	RedisClient = client
}

// GetGlobalRedisClient 获取全局Redis客户端实例
func GetGlobalRedisClient() *redis.Client {
	if redisClient != nil {
		return redisClient
	}
	return RedisClient
}

// Create 创建新任务
func (t *TaskRedisDAO) Create(taskID string, taskType, taskName string) error {
	return t.CreateWithPriority(taskID, taskType, taskName, 5)
}

// CreateWithPriority 创建带优先级的任务
// priority: 0=最高优先级, 默认5
func (t *TaskRedisDAO) CreateWithPriority(taskID string, taskType, taskName string, priority int) error {
	now := time.Now().Format("2006-01-02 15:04:05")
	task := map[string]interface{}{
		"task_id":         taskID,
		"task_type":       taskType,
		"task_name":       taskName,
		"status":          "pending",
		"priority":        priority,
		"progress":        0,
		"total_files":     0,
		"processed_files": 0,
		"success_files":   0,
		"failed_files":    0,
		"metadata":        map[string]interface{}{},
		"error_message":   "",
		"create_time":     now,
		"update_time":     now,
	}

	taskJSON, err := json.Marshal(task)
	if err != nil {
		return fmt.Errorf("TaskRedisDAO[CreateWithPriority] 序列化失败: %v", err)
	}

	ctx := t.context()
	key := taskKeyPrefix + taskID
	if err := t.client.Set(ctx, key, taskJSON, taskActiveTTL).Err(); err != nil {
		return fmt.Errorf("TaskRedisDAO[CreateWithPriority] 保存失败: %v", err)
	}

	if err := t.client.RPush(ctx, taskListKey, taskID).Err(); err != nil {
		return fmt.Errorf("TaskRedisDAO[CreateWithPriority] 添加到列表失败: %v", err)
	}

	logger.WithContext(logger.WithTaskID(t.context(), taskID), "task_dao").Log(logger.DEBUG, "创建任务记录成功", logger.Fields{"type": taskType, "priority": priority}, nil)
	return nil
}

// Get 获取任务状态
func (t *TaskRedisDAO) Get(taskID string) (map[string]interface{}, error) {
	ctx := t.context()
	key := taskKeyPrefix + taskID

	taskJSON, err := t.client.Get(ctx, key).Result()
	if err == redis.Nil {
		if t.history == nil {
			return nil, nil
		}
		// Redis 只保留活跃与刚结束的任务，更早的从 PG 历史读取。
		task, historyErr := t.history.Get(ctx, taskID)
		if historyErr != nil {
			return nil, fmt.Errorf("TaskRedisDAO[Get] %w", historyErr)
		}
		return task, nil
	}
	if err != nil {
		return nil, fmt.Errorf("TaskRedisDAO[Get] 获取失败: %w", err)
	}

	var task map[string]interface{}
	if err := json.Unmarshal([]byte(taskJSON), &task); err != nil {
		return nil, fmt.Errorf("TaskRedisDAO[Get] 反序列化失败: %v", err)
	}

	return task, nil
}

// UpdateStatus 更新任务状态
// 已取消的任务不会被工作协程迟到的“运行中”等非终态状态改回（恢复请用 Resume）。
func (t *TaskRedisDAO) UpdateStatus(taskID, status string) error {
	return t.mutate(taskID, func(task map[string]interface{}) bool {
		if fmt.Sprint(task["status"]) == "cancelled" && status != "pending" && !domain.IsTerminalTaskStatus(status) {
			return false
		}
		task["status"] = status
		return true
	})
}

// UpdateProgress 更新任务进度
func (t *TaskRedisDAO) UpdateProgress(taskID string, totalFiles, processedFiles, successFiles, failedFiles int) error {
	return t.mutate(taskID, func(task map[string]interface{}) bool {
		task["total_files"] = totalFiles
		task["processed_files"] = processedFiles
		task["success_files"] = successFiles
		task["failed_files"] = failedFiles
		if totalFiles > 0 {
			task["progress"] = int(float64(processedFiles) / float64(totalFiles) * 100)
		}
		return true
	})
}

// UpdateProgressPercent 更新非文件型任务的真实百分比，不伪造文件统计。
func (t *TaskRedisDAO) UpdateProgressPercent(taskID string, progress int) error {
	if progress < 0 {
		progress = 0
	}
	if progress > 100 {
		progress = 100
	}
	return t.mutate(taskID, func(task map[string]interface{}) bool {
		task["progress"] = progress
		return true
	})
}

// SetError 设置任务错误信息
func (t *TaskRedisDAO) SetError(taskID, errMsg string) error {
	return t.mutate(taskID, func(task map[string]interface{}) bool {
		task["status"] = "failed"
		task["error_message"] = errMsg
		return true
	})
}

// UpdateMetadata 更新任务附加元数据
func (t *TaskRedisDAO) UpdateMetadata(taskID string, metadata map[string]interface{}) error {
	if metadata == nil {
		metadata = map[string]interface{}{}
	}
	return t.mutate(taskID, func(task map[string]interface{}) bool {
		task["metadata"] = metadata
		return true
	})
}

// MergeMetadata 原子合并元数据：只覆盖 patch 中的键，其余键保留（并发写入者互不冲掉对方的键）。
func (t *TaskRedisDAO) MergeMetadata(taskID string, patch map[string]interface{}) error {
	return t.mutate(taskID, func(task map[string]interface{}) bool {
		metadata, _ := task["metadata"].(map[string]interface{})
		if metadata == nil {
			metadata = map[string]interface{}{}
		}
		for key, value := range patch {
			metadata[key] = value
		}
		task["metadata"] = metadata
		return true
	})
}

// Cancel 取消任务（设置状态为 cancelled）
// 状态检查与写入在同一个 Redis 事务里完成，并同时写取消标记，进度写入者不会把状态改回去。
func (t *TaskRedisDAO) Cancel(taskID string) error {
	var stateErr error
	found := false
	err := t.mutateWith(taskID, func(task map[string]interface{}) bool {
		found = true
		status, _ := task["status"].(string)
		// 处理器可能在取消函数返回后先写入终态；重复取消保持幂等。
		if status == "cancelled" {
			return false
		}
		if status != "pending" && status != "running" {
			stateErr = fmt.Errorf("TaskRedisDAO[Cancel] 任务状态不允许取消: %s (当前: %s)", taskID, status)
			return false
		}
		task["status"] = "cancelled"
		return true
	}, func(pipe redis.Pipeliner) {
		pipe.Set(t.context(), taskCancelKeyPrefix+taskID, "1", taskActiveTTL)
	})
	if err != nil {
		return fmt.Errorf("TaskRedisDAO[Cancel] %v", err)
	}
	if !found {
		// 只在 PG 历史里（已终态归档且 Redis 过期）或不存在。
		task, getErr := t.Get(taskID)
		if getErr != nil {
			return fmt.Errorf("TaskRedisDAO[Cancel] 获取任务失败: %v", getErr)
		}
		if task == nil {
			return fmt.Errorf("TaskRedisDAO[Cancel] 任务不存在: %s", taskID)
		}
		status, _ := task["status"].(string)
		if status == "cancelled" {
			return nil
		}
		return fmt.Errorf("TaskRedisDAO[Cancel] 任务状态不允许取消: %s (当前: %s)", taskID, status)
	}
	return stateErr
}

// Delete 删除任务
func (t *TaskRedisDAO) Delete(taskID string) error {
	ctx := t.context()
	key := taskKeyPrefix + taskID

	if err := t.client.Del(ctx, key).Err(); err != nil {
		return fmt.Errorf("TaskRedisDAO[Delete] 删除失败: %v", err)
	}

	if err := t.client.LRem(ctx, taskListKey, 0, taskID).Err(); err != nil {
		return fmt.Errorf("TaskRedisDAO[Delete] 从列表移除失败: %v", err)
	}
	t.client.Del(ctx, taskCancelKeyPrefix+taskID, taskProgressKeyPrefix+taskID)
	t.client.SRem(ctx, taskUnarchivedKey, taskID)
	if t.history != nil {
		if _, err := t.history.Delete(ctx, taskID); err != nil {
			return fmt.Errorf("TaskRedisDAO[Delete] %w", err)
		}
	}

	logger.WithContext(logger.WithTaskID(t.context(), taskID), "task_dao").Log(logger.DEBUG, "删除任务记录成功", nil, nil)
	return nil
}

// GetAll 获取所有任务（按创建时间降序）
func (t *TaskRedisDAO) GetAll() ([]map[string]interface{}, error) {
	ctx := t.context()
	taskIDs, err := t.client.LRange(ctx, taskListKey, 0, -1).Result()
	if err != nil && err != redis.Nil {
		return nil, fmt.Errorf("TaskRedisDAO[GetAll] 获取列表失败: %w", err)
	}

	tasks := make([]map[string]interface{}, 0)
	var expired []string
	const batchSize = 500
	for start := 0; start < len(taskIDs); start += batchSize {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		keys := make([]string, 0, min(batchSize, len(taskIDs)-start))
		for _, taskID := range taskIDs[start:min(start+batchSize, len(taskIDs))] {
			keys = append(keys, taskKeyPrefix+taskID)
		}
		values, err := t.client.MGet(ctx, keys...).Result()
		if err != nil {
			return nil, fmt.Errorf("TaskRedisDAO[GetAll] 批量获取失败: %w", err)
		}
		for index, value := range values {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			raw, ok := value.(string)
			if !ok {
				expired = append(expired, taskIDs[start+index])
				continue
			}
			var task map[string]interface{}
			if json.Unmarshal([]byte(raw), &task) == nil && task != nil {
				tasks = append(tasks, task)
			}
		}
	}

	t.pruneExpiredIDs(expired)
	sortTasksByCreateTimeDesc(tasks)

	return tasks, nil
}

// pruneExpiredIDs 从任务 ID 列表移除 key 已过期的 ID，避免列表无限增长。
// Create 先写任务 key 再 RPush，所以 MGET 读不到的 ID 一定已过期或被删除。
func (t *TaskRedisDAO) pruneExpiredIDs(ids []string) {
	if len(ids) == 0 {
		return
	}
	ctx := context.WithoutCancel(t.context())
	pipe := t.client.Pipeline()
	for _, id := range ids {
		pipe.LRem(ctx, taskListKey, 0, id)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		logger.Warnf("TaskRedisDAO[GetAll] 清理过期任务 ID 失败（%d 个）: %v", len(ids), err)
		return
	}
	logger.Debugf("TaskRedisDAO[GetAll] 清理过期任务 ID %d 个", len(ids))
}

// unifiedHistoryWindow GetUnified 返回的已归档任务时间窗，与原 Redis 24h TTL 对齐，调用方看到的范围不变。
const unifiedHistoryWindow = 24 * time.Hour

// GetUnified 获取最近任务（Redis 中全部 + PG 中最近 24 小时更新过的历史，按创建时间降序）。
// 历史部分不含 failed_items（附 failed_item_count），供仪表盘、通知、机器人等“最近任务”调用方使用。
func (t *TaskRedisDAO) GetUnified() ([]map[string]interface{}, error) {
	return t.unified(time.Time{}, 0)
}

// GetUnifiedSince 同 GetUnified，但 PG 历史只取 updated_at 不早于 since 的部分；
// since 为零值或早于 24 小时窗口时按 24 小时截断，保证返回范围永远不超过 GetUnified。
// 供高频轮询方（通知事件监控）按水位增量读取，避免每轮都回传 24 小时内全部历史。
func (t *TaskRedisDAO) GetUnifiedSince(since time.Time) ([]map[string]interface{}, error) {
	return t.unified(since, 0)
}

// GetRecent 返回 GetUnified 排序结果中的前 limit 条（limit<=0 等同 GetUnified）。
// PG 历史部分在 SQL 中按同一排序取前 limit 条，与 Redis 合并后再截断，结果与 GetUnified()[:limit] 一致。
func (t *TaskRedisDAO) GetRecent(limit int) ([]map[string]interface{}, error) {
	tasks, err := t.unified(time.Time{}, limit)
	if err != nil {
		return nil, err
	}
	if limit > 0 && len(tasks) > limit {
		tasks = tasks[:limit]
	}
	return tasks, nil
}

// unified 合并 Redis 全部任务与 PG 历史；since 限定历史 updated_at 下界，historyLimit 限定历史条数（0 表示默认上限）。
func (t *TaskRedisDAO) unified(since time.Time, historyLimit int) ([]map[string]interface{}, error) {
	tasks, err := t.GetAll()
	if err != nil {
		return nil, err
	}
	if tasks == nil {
		tasks = []map[string]interface{}{}
	}
	if t.history != nil {
		windowStart := time.Now().Add(-unifiedHistoryWindow)
		if since.IsZero() || since.Before(windowStart) {
			since = windowStart
		}
		ids := make([]string, 0, len(tasks))
		for _, task := range tasks {
			ids = append(ids, fmt.Sprint(task["task_id"]))
		}
		archived, err := t.history.Recent(t.context(), since, ids, historyLimit)
		if err != nil {
			return nil, fmt.Errorf("TaskRedisDAO[GetUnified] %w", err)
		}
		tasks = append(tasks, archived...)
	}

	sortTasksByCreateTimeDesc(tasks)

	return tasks, nil
}

// sortTasksByCreateTimeDesc 统一保证任务中心按任务创建时间倒序展示。
func sortTasksByCreateTimeDesc(tasks []map[string]interface{}) {
	sort.SliceStable(tasks, func(i, j int) bool {
		return fmt.Sprint(tasks[i]["create_time"]) > fmt.Sprint(tasks[j]["create_time"])
	})
}

// stampTaskTimes 记录真实开始/结束时间：首次进入非 pending 的活跃状态写 start_time，进入终态写 end_time；
// 回到 pending（恢复/重试）时清除两者，耗时按新一轮计算。
func stampTaskTimes(task map[string]interface{}) {
	status := fmt.Sprint(task["status"])
	now := fmt.Sprint(task["update_time"])
	if _, err := time.ParseInLocation(TaskTimeLayout, now, time.Local); err != nil {
		now = time.Now().Format(TaskTimeLayout)
	}
	switch {
	case status == "pending":
		delete(task, "start_time")
		delete(task, "end_time")
	case domain.IsTerminalTaskStatus(status):
		if stringField(task["end_time"]) == "" {
			task["end_time"] = now
		}
	default:
		if stringField(task["start_time"]) == "" {
			task["start_time"] = now
		}
		delete(task, "end_time")
	}
}

// save 保存任务到Redis；终态任务同步归档到 PG，成功后缩短 Redis TTL。
func (t *TaskRedisDAO) save(taskID string, task map[string]interface{}) error {
	_, err := t.saveTracked(taskID, task)
	return err
}

// saveTracked 同 save，额外返回本次是否归档到了 PG。
func (t *TaskRedisDAO) saveTracked(taskID string, task map[string]interface{}) (bool, error) {
	ctx := t.context()
	key := taskKeyPrefix + taskID
	stampTaskTimes(task)

	ttl := taskActiveTTL
	archived := false
	if domain.IsTerminalTaskStatus(fmt.Sprint(task["status"])) && t.history != nil {
		archived = t.archive(taskID, task)
		if archived && !TaskHasSensitiveMetadata(task) {
			// 带提取码等敏感字段的任务（PG 中已脱敏）在 Redis 保留原 24h，保证原有重试窗口。
			ttl = taskArchivedTTL
		}
	}

	taskJSON, err := json.Marshal(task)
	if err != nil {
		return archived, fmt.Errorf("TaskRedisDAO[save] 序列化失败: %v", err)
	}

	if err := t.client.Set(ctx, key, taskJSON, ttl).Err(); err != nil {
		return archived, fmt.Errorf("TaskRedisDAO[save] 保存失败: %v", err)
	}

	return archived, nil
}

// taskArchiveDebounce 同一任务两次归档的最小间隔：取消后协程仍在写进度等场景下，避免每次进度更新都写 PG。
// 间隔内的写入只登记到待归档集合，由定期维护补写最终状态。
const taskArchiveDebounce = 2 * time.Second

var lastTaskArchive sync.Map // taskID -> time.Time

// archive 把终态任务写入 PG；失败时记 WARN 并登记到待重试集合，Redis 保留 24h。
func (t *TaskRedisDAO) archive(taskID string, task map[string]interface{}) bool {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(t.context()), taskArchiveTimeout)
	defer cancel()
	if last, ok := lastTaskArchive.Load(taskID); ok && time.Since(last.(time.Time)) < taskArchiveDebounce {
		t.client.SAdd(ctx, taskUnarchivedKey, taskID)
		return false
	}
	lastTaskArchive.Store(taskID, time.Now())
	if err := t.history.Upsert(ctx, task); err != nil {
		logger.WithContext(logger.WithTaskID(t.context(), taskID), "task_dao").Log(logger.WARN, "任务归档到数据库失败，Redis 保留 24 小时并稍后重试", nil, err)
		t.client.SAdd(ctx, taskUnarchivedKey, taskID)
		return false
	}
	t.client.SRem(ctx, taskUnarchivedKey, taskID)
	return true
}

// ArchiveTerminalTasks 把 Redis 中尚未归档的终态任务补写到 PG：
// all=true 扫描全部任务（启动时补写升级前的旧任务），否则只重试归档失败登记过的任务。返回成功归档数。
func (t *TaskRedisDAO) ArchiveTerminalTasks(all bool) (int, error) {
	if t.history == nil {
		return 0, nil
	}
	pruneArchiveDebounce()
	ctx := t.context()
	var tasks []map[string]interface{}
	if all {
		list, err := t.GetAll()
		if err != nil {
			return 0, err
		}
		tasks = list
	} else {
		ids, err := t.client.SMembers(ctx, taskUnarchivedKey).Result()
		if err != nil && err != redis.Nil {
			return 0, fmt.Errorf("TaskRedisDAO[ArchiveTerminalTasks] 读取待归档集合失败: %w", err)
		}
		for _, id := range ids {
			task, err := t.redisOnlyGet(id)
			if err != nil {
				continue
			}
			if task == nil {
				t.client.SRem(ctx, taskUnarchivedKey, id)
				continue
			}
			tasks = append(tasks, task)
		}
	}
	archived := 0
	var lastErr error
	for _, task := range tasks {
		if !domain.IsTerminalTaskStatus(fmt.Sprint(task["status"])) {
			continue
		}
		taskID := fmt.Sprint(task["task_id"])
		if taskID == "" {
			continue
		}
		if stringField(task["end_time"]) == "" {
			// 升级前的旧任务没有 end_time，用最后更新时间近似
			task["end_time"] = task["update_time"]
		}
		lastTaskArchive.Delete(taskID)
		ok, err := t.saveTracked(taskID, task)
		if err != nil {
			lastErr = err
		}
		if ok {
			archived++
		}
	}
	return archived, lastErr
}

// pruneArchiveDebounce 清理去抖表中过期的条目。
func pruneArchiveDebounce() {
	lastTaskArchive.Range(func(key, value interface{}) bool {
		if time.Since(value.(time.Time)) > time.Minute {
			lastTaskArchive.Delete(key)
		}
		return true
	})
}

// redisOnlyGet 只读 Redis，不回落 PG。
func (t *TaskRedisDAO) redisOnlyGet(taskID string) (map[string]interface{}, error) {
	raw, err := t.client.Get(t.context(), taskKeyPrefix+taskID).Result()
	if err == redis.Nil {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var task map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &task); err != nil {
		return nil, err
	}
	return task, nil
}

// --- 任务取消标记操作 ---

// SetCancelFlag 设置任务取消标记
func (t *TaskRedisDAO) SetCancelFlag(taskID string) error {
	ctx := t.context()
	key := taskCancelKeyPrefix + taskID
	return t.client.Set(ctx, key, "1", taskActiveTTL).Err()
}

// IsCancelled 检查任务是否已被取消
func (t *TaskRedisDAO) IsCancelled(taskID string) bool {
	ctx := t.context()
	key := taskCancelKeyPrefix + taskID
	val, err := t.client.Get(ctx, key).Result()
	if err == redis.Nil {
		return false
	}
	if err != nil {
		cancelCheckWarn.log(logger.WithTaskID(t.context(), taskID), err)
		return false
	}
	return val == "1"
}

// cancelCheckWarnInterval 取消标记会被高频轮询（准备阶段每 200ms 一次）；Redis 抖动时同一窗口只输出一条 WARN，
// 其余记 DEBUG 并在下一条 WARN 里带上折叠次数。检查失败按“未取消”处理，任务继续执行。
const cancelCheckWarnInterval = time.Minute

type foldedWarn struct {
	mu         sync.Mutex
	last       time.Time
	suppressed int
}

var cancelCheckWarn foldedWarn

func (f *foldedWarn) log(ctx context.Context, err error) {
	entry := logger.WithContext(ctx, "task_dao")
	f.mu.Lock()
	now := time.Now()
	if !f.last.IsZero() && now.Sub(f.last) < cancelCheckWarnInterval {
		f.suppressed++
		f.mu.Unlock()
		entry.Log(logger.DEBUG, "检查取消标记失败（已折叠）", nil, err)
		return
	}
	suppressed := f.suppressed
	f.last, f.suppressed = now, 0
	f.mu.Unlock()
	entry.Log(logger.WARN, "检查取消标记失败，按未取消继续", logger.Fields{"folded_before": suppressed}, err)
}

// ClearCancelFlag 清除任务取消标记
func (t *TaskRedisDAO) ClearCancelFlag(taskID string) error {
	ctx := t.context()
	key := taskCancelKeyPrefix + taskID
	return t.client.Del(ctx, key).Err()
}

// Resume 恢复已取消或失败的任务
func (t *TaskRedisDAO) Resume(taskID string) error {
	var stateErr error
	found := false
	err := t.mutateWith(taskID, func(task map[string]interface{}) bool {
		found = true
		status, _ := task["status"].(string)
		if status != "cancelled" && status != "failed" {
			stateErr = fmt.Errorf("TaskRedisDAO[Resume] 任务状态不允许恢复: %s (当前: %s)", taskID, status)
			return false
		}
		// 重置状态为 pending，保留进度信息
		task["status"] = "pending"
		task["error_message"] = ""
		return true
	}, func(pipe redis.Pipeliner) {
		// 清除取消标记与状态写入在同一事务内。
		pipe.Del(t.context(), taskCancelKeyPrefix+taskID)
	})
	if err != nil {
		return fmt.Errorf("TaskRedisDAO[Resume] 获取任务失败: %v", err)
	}
	if !found {
		return fmt.Errorf("TaskRedisDAO[Resume] 任务不存在: %s", taskID)
	}
	return stateErr
}

// taskMutateRetries 乐观事务冲突（WATCH 的键被并发修改）时的重试次数。
const taskMutateRetries = 100

// mutate 原子读改写一个任务：WATCH 任务键 → 读取（Redis 没有时回落 PG 历史）→ fn 修改 → MULTI/EXEC 写回；
// 并发写入冲突时重试，不会丢掉其他写入者的字段。fn 返回 false 表示不写。终态写入后同步归档到 PG（PG 为终态真源）。
func (t *TaskRedisDAO) mutate(taskID string, fn func(task map[string]interface{}) bool) error {
	return t.mutateWith(taskID, fn, nil)
}

// mutateWith 同 mutate，extra 在同一个 MULTI 内追加命令（如取消标记）。
func (t *TaskRedisDAO) mutateWith(taskID string, fn func(task map[string]interface{}) bool, extra func(redis.Pipeliner)) error {
	ctx := t.context()
	key := taskKeyPrefix + taskID
	var task map[string]interface{}
	var changed bool
	apply := func(tx *redis.Tx) error {
		task, changed = nil, false
		raw, err := tx.Get(ctx, key).Result()
		switch {
		case err == redis.Nil:
			if t.history == nil {
				return nil
			}
			// Redis 只保留活跃与刚结束的任务，更早的从 PG 历史读取（写回后重新进入 Redis）。
			if task, err = t.history.Get(ctx, taskID); err != nil {
				return fmt.Errorf("TaskRedisDAO[Get] %w", err)
			}
			if task == nil {
				return nil
			}
		case err != nil:
			return fmt.Errorf("TaskRedisDAO[Get] 获取失败: %w", err)
		default:
			if err = json.Unmarshal([]byte(raw), &task); err != nil {
				return fmt.Errorf("TaskRedisDAO[Get] 反序列化失败: %v", err)
			}
		}
		if task == nil || !fn(task) {
			return nil
		}
		task["update_time"] = time.Now().Format("2006-01-02 15:04:05")
		stampTaskTimes(task)
		taskJSON, err := json.Marshal(task)
		if err != nil {
			return fmt.Errorf("TaskRedisDAO[save] 序列化失败: %v", err)
		}
		_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			pipe.Set(ctx, key, taskJSON, taskActiveTTL)
			if extra != nil {
				extra(pipe)
			}
			return nil
		})
		if err == nil {
			changed = true
		}
		return err
	}
	var err error
	for attempt := 0; attempt < taskMutateRetries; attempt++ {
		if err = t.client.Watch(ctx, apply, key); err != redis.TxFailedErr {
			break
		}
		if attempt >= 2 {
			// 多个写入者激烈竞争时退避，避免空转。
			time.Sleep(time.Duration(rand.Intn(attempt+1)) * time.Millisecond)
		}
	}
	if err == redis.TxFailedErr {
		return fmt.Errorf("TaskRedisDAO[save] 并发写入冲突，重试 %d 次仍失败", taskMutateRetries)
	}
	if err != nil {
		if strings.HasPrefix(err.Error(), "TaskRedisDAO[") {
			return err
		}
		return fmt.Errorf("TaskRedisDAO[save] 保存失败: %v", err)
	}
	if changed && t.history != nil && domain.IsTerminalTaskStatus(fmt.Sprint(task["status"])) {
		if t.archive(taskID, task) && !TaskHasSensitiveMetadata(task) {
			// 带提取码等敏感字段的任务（PG 中已脱敏）在 Redis 保留原 24h，保证原有重试窗口。
			t.client.Expire(ctx, key, taskArchivedTTL)
		}
	}
	return nil
}
