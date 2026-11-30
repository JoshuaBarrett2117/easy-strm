package controller

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"easy-strm/internal/dao"
	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
	"easy-strm/internal/service"

	"github.com/gin-gonic/gin"
)

type TaskController struct {
	retryStrmTask         func(context.Context, string, map[string]interface{}) error
	taskService           *service.TaskService
	getAllTasks           func() (interface{}, error)
	retryAutoOrganizeTask func(taskID string) error
	retryShareSyncTask    func(context.Context, string, map[string]interface{}) (string, error)
	// retryShareTransferTask 分享转存失败文件重试（与 /v1/resource/115-share/transfer/:taskId/retry 同一入口）
	retryShareTransferTask func(context.Context, string) (interface{}, error)
}

// SetRetryShareTransferTask 注入分享转存失败文件重试入口。
func (c *TaskController) SetRetryShareTransferTask(fn func(context.Context, string) (interface{}, error)) {
	c.retryShareTransferTask = fn
}

// SetRetryStrmTask 注入可恢复的 STRM 执行入口。
func (c *TaskController) SetRetryStrmTask(fn func(context.Context, string, map[string]interface{}) error) {
	c.retryStrmTask = fn
}

func NewTaskController(taskService *service.TaskService) *TaskController {
	return &TaskController{
		taskService: taskService,
	}
}

func (c *TaskController) SetGetAllTasks(fn func() (interface{}, error)) {
	c.getAllTasks = fn
}

func (c *TaskController) SetRetryAutoOrganizeTask(fn func(taskID string) error) {
	c.retryAutoOrganizeTask = fn
}

// SetRetryShareSyncTask 注入分享同步任务的重新派发入口。
func (c *TaskController) SetRetryShareSyncTask(fn func(context.Context, string, map[string]interface{}) (string, error)) {
	c.retryShareSyncTask = fn
}

func (c *TaskController) GetAll(ctx *gin.Context) {
	logger.Debugf("TaskController[GetAll] get all tasks from %s", ctx.ClientIP())

	if c.getAllTasks != nil {
		tasks, err := c.getAllTasks()
		if err != nil {
			logger.Errorf("TaskController[GetAll] failed to get tasks: %v", err)
			ctx.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get tasks"})
			return
		}
		ctx.JSON(http.StatusOK, gin.H{"data": tasks})
		return
	}

	tasks, err := c.taskService.GetAll()
	if err != nil {
		logger.Errorf("TaskController[GetAll] failed to get tasks: %v", err)
		ErrorResp(ctx, http.StatusInternalServerError, "获取任务列表失败")
		return
	}

	taskList := make([]map[string]interface{}, 0, len(tasks))
	for _, task := range tasks {
		taskList = append(taskList, task)
	}

	SuccessResp(ctx, gin.H{
		"data":  taskList,
		"total": len(taskList),
	})
}

// GetTypes 返回任务类型目录（值、中文名、分组），供任务中心筛选与展示。
func (c *TaskController) GetTypes(ctx *gin.Context) {
	SuccessResp(ctx, domain.TaskTypeCatalog)
}

// GetUnified 任务中心分页列表。
// 查询参数：page、page_size（默认 20，最大 200）、type（逗号分隔）、status（有效状态，逗号分隔）、
// keyword（任务名 / ID / 失败文件名）、from、to（"YYYY-MM-DD HH:mm:ss" 或毫秒时间戳）、server_id、origin。
// 返回 {data, total, page, page_size, active_count, status_counts}；列表只含摘要，完整数据走 GET /tasks/:task_id。
func (c *TaskController) GetUnified(ctx *gin.Context) {
	logger.Debugf("TaskController[GetUnified] get unified tasks from %s", ctx.ClientIP())

	filter := dao.TaskListFilter{
		Types:       splitQueryList(ctx.Query("type")),
		Statuses:    splitQueryList(ctx.Query("status")),
		Keyword:     ctx.Query("keyword"),
		CreatedFrom: parseTaskTimeQuery(ctx.Query("from")),
		CreatedTo:   parseTaskTimeQuery(ctx.Query("to")),
		ServerID:    strings.TrimSpace(ctx.Query("server_id")),
		Origin:      strings.TrimSpace(ctx.Query("origin")),
	}
	filter.Page, _ = strconv.Atoi(ctx.DefaultQuery("page", "1"))
	filter.PageSize, _ = strconv.Atoi(ctx.DefaultQuery("page_size", "20"))

	result, err := c.taskService.ListPage(ctx.Request.Context(), filter)
	if err != nil {
		logger.Errorf("TaskController[GetUnified] failed to get unified tasks: %v", err)
		ErrorResp(ctx, http.StatusInternalServerError, "获取任务列表失败")
		return
	}
	for _, task := range result.Tasks {
		task["retryable"] = c.isRetryable(task)
	}

	SuccessResp(ctx, result)
}

func splitQueryList(value string) []string {
	var items []string
	for _, item := range strings.Split(value, ",") {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}
	return items
}

// parseTaskTimeQuery 接受毫秒时间戳或 "YYYY-MM-DD HH:mm:ss"，统一为任务时间格式（本地时间）。
func parseTaskTimeQuery(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if ms, err := strconv.ParseInt(value, 10, 64); err == nil {
		return time.UnixMilli(ms).In(time.Local).Format(dao.TaskTimeLayout)
	}
	for _, layout := range []string{dao.TaskTimeLayout, "2006-01-02T15:04:05", "2006-01-02"} {
		if parsed, err := time.ParseInLocation(layout, value, time.Local); err == nil {
			return parsed.Format(dao.TaskTimeLayout)
		}
	}
	return ""
}

// isRetryable 任务中心“重试”按钮是否可用：只有接入了真实重新执行入口的类型才允许。
// 其余类型的通用恢复只会把状态改回等待执行而没有协程承接，所以不在列表中提供重试。
func (c *TaskController) isRetryable(task map[string]interface{}) bool {
	taskID, _ := task["task_id"].(string)
	taskType, _ := task["task_type"].(string)
	status, _ := task["status"].(string)
	metadata, _ := task["metadata"].(map[string]interface{})
	if metadata["requested_mode"] == "work_reexport" || strings.HasPrefix(taskID, "share_work_reexport_") {
		return false
	}
	if handler, _ := metadata["cron_handler"].(string); domain.IsShareStrmCronHandler(handler) {
		return false
	}
	failedOrCancelled := status == "failed" || status == "cancelled"
	switch taskType {
	case "strm_generate":
		return c.retryStrmTask != nil && failedOrCancelled
	case "watch_auto_organize":
		return c.retryAutoOrganizeTask != nil && failedOrCancelled
	case "share_sync":
		return c.retryShareSyncTask != nil && failedOrCancelled
	case "share_transfer":
		return c.retryShareTransferTask != nil && (failedOrCancelled || status == "partial_failed") && domain.TaskCount(task["failed_item_count"]) > 0
	}
	return false
}

func (c *TaskController) Get(ctx *gin.Context) {
	taskID := ctx.Param("task_id")
	if taskID == "" {
		taskID = ctx.Query("task_id")
	}
	if taskID == "" {
		ErrorResp(ctx, http.StatusBadRequest, "task_id is required")
		return
	}

	task, err := c.taskService.GetContext(ctx.Request.Context(), taskID)
	if err != nil {
		logger.Errorf("TaskController[Get] failed to get task: %v", err)
		ErrorResp(ctx, http.StatusInternalServerError, "获取任务失败")
		return
	}

	if task == nil {
		ErrorResp(ctx, http.StatusNotFound, "任务不存在")
		return
	}
	summary := service.BuildTaskSummary(task)
	for _, key := range []string{"failed_item_count", "effective_status", "active"} {
		task[key] = summary[key]
	}
	task["retryable"] = c.isRetryable(task)

	SuccessResp(ctx, task)
}

func (c *TaskController) Cancel(ctx *gin.Context) {
	taskID := ctx.Param("task_id")
	if taskID == "" {
		ErrorResp(ctx, http.StatusBadRequest, "task_id is required")
		return
	}

	logger.Infof("TaskController[Cancel] cancel task: %s from %s", taskID, ctx.ClientIP())

	if err := c.taskService.Cancel(taskID); err != nil {
		logger.Errorf("TaskController[Cancel] failed to cancel task: %v", err)
		ErrorResp(ctx, http.StatusBadRequest, err.Error())
		return
	}

	SuccessResp(ctx, gin.H{
		"message": "任务已取消",
		"task_id": taskID,
	})
}

func (c *TaskController) Resume(ctx *gin.Context) {
	taskID := ctx.Param("task_id")
	if taskID == "" {
		ErrorResp(ctx, http.StatusBadRequest, "task_id is required")
		return
	}
	data, code, err := c.resumeTask(ctx.Request.Context(), taskID)
	if err != nil {
		ErrorResp(ctx, code, err.Error())
		return
	}
	SuccessResp(ctx, data)
}

// resumeTask 单个任务的重试/恢复，返回响应数据或 (HTTP 状态码, 错误)。
func (c *TaskController) resumeTask(requestCtx context.Context, taskID string) (gin.H, int, error) {
	entry := logger.WithContext(logger.WithTaskID(requestCtx, taskID), "task_controller")
	entry.Log(logger.INFO, "恢复任务", nil, nil)

	task, err := c.taskService.GetContext(requestCtx, taskID)
	if err != nil {
		entry.Log(logger.ERROR, "读取待恢复任务失败", nil, err)
		return nil, http.StatusInternalServerError, errors.New("获取任务失败")
	}
	if task == nil {
		return nil, http.StatusNotFound, errors.New("任务不存在")
	}

	taskType, _ := task["task_type"].(string)
	metadata, _ := task["metadata"].(map[string]interface{})
	handler, _ := metadata["cron_handler"].(string)
	if metadata["requested_mode"] == "work_reexport" || strings.HasPrefix(taskID, "share_work_reexport_") {
		return nil, http.StatusBadRequest, errors.New("显式作品重导不能通用恢复，请重新核验并提交明确作品范围与配置护栏")
	}
	if domain.IsShareStrmCronHandler(handler) {
		return nil, http.StatusBadRequest, errors.New("分享库调度任务请等待下次调度，或在定时任务管理中手动触发；不会重放旧全量")
	}
	if taskType == "strm_generate" && c.retryStrmTask != nil {
		if err := c.retryStrmTask(requestCtx, taskID, task); err != nil {
			return nil, http.StatusBadRequest, err
		}
		return gin.H{"task_id": taskID, "message": "任务已重新派发"}, http.StatusOK, nil
	}
	if taskType == "watch_auto_organize" && c.retryAutoOrganizeTask != nil {
		if err := c.retryAutoOrganizeTask(taskID); err != nil {
			entry.Log(logger.ERROR, "重试自动整理任务失败", nil, err)
			return nil, http.StatusBadRequest, err
		}
		return gin.H{"message": "任务已重试执行", "task_id": taskID}, http.StatusOK, nil
	}
	if taskType == "share_sync" && c.retryShareSyncTask != nil {
		newTaskID, err := c.retryShareSyncTask(requestCtx, taskID, task)
		if err != nil {
			return nil, http.StatusBadRequest, err
		}
		return gin.H{"message": "任务已继续执行", "task_id": newTaskID, "source_task_id": taskID}, http.StatusOK, nil
	}
	if taskType == "share_transfer" && c.retryShareTransferTask != nil {
		result, err := c.retryShareTransferTask(requestCtx, taskID)
		if err != nil {
			entry.Log(logger.WARN, "重试分享转存失败", nil, err)
			return nil, http.StatusBadRequest, err
		}
		return gin.H{"message": "已重新提交失败文件", "task_id": taskID, "result": result}, http.StatusOK, nil
	}

	if err := c.taskService.ResumeContext(requestCtx, taskID); err != nil {
		entry.Log(logger.ERROR, "恢复任务失败", nil, err)
		return nil, http.StatusBadRequest, err
	}
	return gin.H{"message": "任务已恢复", "task_id": taskID}, http.StatusOK, nil
}

// taskBatchRequest 批量操作请求体。
type taskBatchRequest struct {
	TaskIDs []string `json:"task_ids"`
}

type taskBatchItem struct {
	TaskID  string `json:"task_id"`
	Success bool   `json:"success"`
	Message string `json:"message,omitempty"`
}

const maxTaskBatchSize = 200

func bindTaskBatch(ctx *gin.Context) ([]string, bool) {
	var request taskBatchRequest
	if err := ctx.ShouldBindJSON(&request); err != nil {
		ErrorResp(ctx, http.StatusBadRequest, "请求格式错误")
		return nil, false
	}
	seen := map[string]bool{}
	ids := make([]string, 0, len(request.TaskIDs))
	for _, id := range request.TaskIDs {
		if id = strings.TrimSpace(id); id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		ErrorResp(ctx, http.StatusBadRequest, "请选择任务")
		return nil, false
	}
	if len(ids) > maxTaskBatchSize {
		ErrorResp(ctx, http.StatusBadRequest, fmt.Sprintf("单次最多操作 %d 个任务", maxTaskBatchSize))
		return nil, false
	}
	return ids, true
}

func batchSummary(items []taskBatchItem) gin.H {
	succeeded := 0
	for _, item := range items {
		if item.Success {
			succeeded++
		}
	}
	return gin.H{"items": items, "succeeded": succeeded, "failed": len(items) - succeeded}
}

// BatchCancel POST /tasks/batch/cancel {task_ids}
func (c *TaskController) BatchCancel(ctx *gin.Context) {
	ids, ok := bindTaskBatch(ctx)
	if !ok {
		return
	}
	items := make([]taskBatchItem, 0, len(ids))
	for _, id := range ids {
		if err := c.taskService.Cancel(id); err != nil {
			items = append(items, taskBatchItem{TaskID: id, Message: err.Error()})
			continue
		}
		items = append(items, taskBatchItem{TaskID: id, Success: true})
	}
	summary := batchSummary(items)
	logger.WithContext(ctx.Request.Context(), "task_controller").Log(logger.INFO, "批量取消任务", logger.Fields{"selected": len(ids), "succeeded": summary["succeeded"]}, nil)
	SuccessResp(ctx, summary)
}

// BatchRetry POST /tasks/batch/retry {task_ids}；只重试支持真实重试的任务，其余逐条返回原因。
func (c *TaskController) BatchRetry(ctx *gin.Context) {
	ids, ok := bindTaskBatch(ctx)
	if !ok {
		return
	}
	items := make([]taskBatchItem, 0, len(ids))
	for _, id := range ids {
		task, err := c.taskService.GetContext(ctx.Request.Context(), id)
		if err != nil || task == nil {
			items = append(items, taskBatchItem{TaskID: id, Message: "任务不存在或读取失败"})
			continue
		}
		task["failed_item_count"] = BuildTaskSummaryCount(task)
		if !c.isRetryable(task) {
			items = append(items, taskBatchItem{TaskID: id, Message: "该任务类型或状态不支持重试"})
			continue
		}
		if _, _, err := c.resumeTask(ctx.Request.Context(), id); err != nil {
			items = append(items, taskBatchItem{TaskID: id, Message: err.Error()})
			continue
		}
		items = append(items, taskBatchItem{TaskID: id, Success: true})
	}
	summary := batchSummary(items)
	logger.WithContext(ctx.Request.Context(), "task_controller").Log(logger.INFO, "批量重试任务", logger.Fields{"selected": len(ids), "succeeded": summary["succeeded"]}, nil)
	SuccessResp(ctx, summary)
}

// BuildTaskSummaryCount 读取任务失败项数（摘要字段优先，否则数 metadata.failed_items）。
func BuildTaskSummaryCount(task map[string]interface{}) int {
	return domain.TaskCount(service.BuildTaskSummary(task)["failed_item_count"])
}

type taskCleanupRequest struct {
	TaskIDs        []string `json:"task_ids"`
	FinishedBefore string   `json:"finished_before"` // "YYYY-MM-DD HH:mm:ss" 或毫秒时间戳
	Statuses       []string `json:"statuses"`
	All            bool     `json:"all"`
}

// Cleanup POST /tasks/cleanup：删除已结束任务（勾选 / 早于某时间 / 按状态 / 全部），执行中与等待中的任务不会被删除。
func (c *TaskController) Cleanup(ctx *gin.Context) {
	var request taskCleanupRequest
	if err := ctx.ShouldBindJSON(&request); err != nil {
		ErrorResp(ctx, http.StatusBadRequest, "请求格式错误")
		return
	}
	ids := splitQueryList(strings.Join(request.TaskIDs, ","))
	before := parseTaskTimeQuery(request.FinishedBefore)
	if request.FinishedBefore != "" && before == "" {
		ErrorResp(ctx, http.StatusBadRequest, "时间格式错误")
		return
	}
	if len(ids) == 0 && before == "" && len(request.Statuses) == 0 && !request.All {
		ErrorResp(ctx, http.StatusBadRequest, "请指定要清理的任务或条件")
		return
	}
	if len(ids) > maxTaskBatchSize {
		ErrorResp(ctx, http.StatusBadRequest, fmt.Sprintf("单次最多勾选 %d 个任务", maxTaskBatchSize))
		return
	}
	for _, status := range request.Statuses {
		if !domain.IsTerminalTaskStatus(status) {
			ErrorResp(ctx, http.StatusBadRequest, "只能清理已结束的任务")
			return
		}
	}
	deleted, err := c.taskService.CleanupFinished(ctx.Request.Context(), ids, before, request.Statuses)
	if err != nil {
		ErrorResp(ctx, http.StatusInternalServerError, "清理任务失败")
		return
	}
	SuccessResp(ctx, gin.H{"deleted": deleted})
}
