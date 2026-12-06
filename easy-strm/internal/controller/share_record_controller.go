package controller

import (
	"database/sql"
	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
	"easy-strm/internal/service"
	"errors"
	"github.com/gin-gonic/gin"
	"net/http"
	"strconv"
)

type ShareRecordController struct{ s *service.ShareRecordService }

// GetTaskSettings 返回分享任务的总时限配置。
func (c *ShareRecordController) GetTaskSettings(x *gin.Context) {
	value, err := c.s.GetTaskSettings()
	if err != nil {
		ErrorResp(x, 500, err.Error())
		return
	}
	SuccessResp(x, value)
}

// SaveTaskSettings 保存总时限，使用指针区分无限制0与缺少字段。
func (c *ShareRecordController) SaveTaskSettings(x *gin.Context) {
	var input struct {
		TimeoutMinutes *int `json:"timeout_minutes"`
	}
	if x.ShouldBindJSON(&input) != nil || input.TimeoutMinutes == nil {
		ErrorResp(x, 400, "请输入总时限，0表示无限制")
		return
	}
	value := service.ShareTaskSettings{TimeoutMinutes: *input.TimeoutMinutes}
	if err := c.s.SaveTaskSettings(value); err != nil {
		ErrorResp(x, 400, err.Error())
		return
	}
	SuccessResp(x, value)
}

// ClearMedia 提交指定分享清空任务，完成数量在任务结果中返回。
func (c *ShareRecordController) ClearMedia(x *gin.Context) {
	id, err := strconv.Atoi(x.Param("id"))
	if err != nil || id <= 0 {
		ErrorResp(x, 400, "分享ID无效")
		return
	}
	taskID, err := c.s.StartClearMedia(x, []int{id})
	if errors.Is(err, sql.ErrNoRows) {
		ErrorResp(x, 404, "分享不存在")
		return
	}
	if err != nil {
		ErrorResp(x, 409, err.Error())
		return
	}
	SuccessResp(x, domain.ShareOperationAccepted{TaskID: taskID})
}

// ClearAllMedia 提交当前全部分享的清空任务，不包含后来新增的分享。
func (c *ShareRecordController) ClearAllMedia(x *gin.Context) {
	taskID, err := c.s.StartClearAllMedia(x)
	if err != nil {
		ErrorResp(x, 409, err.Error())
		return
	}
	SuccessResp(x, domain.ShareOperationAccepted{TaskID: taskID})
}

// ClearSelectedMedia 清空选中分享下的媒体内容。
func (c *ShareRecordController) ClearSelectedMedia(x *gin.Context) {
	var input struct {
		IDs []int `json:"share_ids"`
	}
	if x.ShouldBindJSON(&input) != nil || len(input.IDs) == 0 {
		ErrorResp(x, 400, "请至少选择一个分享")
		return
	}
	taskID, err := c.s.StartClearMedia(x, input.IDs)
	if err != nil {
		ErrorResp(x, 409, err.Error())
		return
	}
	SuccessResp(x, domain.ShareOperationAccepted{TaskID: taskID})
}

// ParseImport 返回批量分享预览，不创建分享或执行网盘操作。
func (c *ShareRecordController) ParseImport(x *gin.Context) {
	var input struct {
		Text string `json:"text" binding:"required"`
	}
	if x.ShouldBindJSON(&input) != nil {
		ErrorResp(x, 400, "请输入有效的分享内容")
		return
	}
	result, err := c.s.ParseImport(input.Text)
	if err != nil {
		ErrorResp(x, 400, err.Error())
		return
	}
	SuccessResp(x, result)
}

// ManualIdentify 保存用户选定的媒体信息。
func (c *ShareRecordController) ManualIdentify(x *gin.Context) {
	var m domain.ShareMedia
	id, err := strconv.Atoi(x.Param("mediaId"))
	if err != nil || id <= 0 || x.ShouldBindJSON(&m) != nil {
		ErrorResp(x, 400, "请求格式无效")
		return
	}
	m.ID = id
	count, err := c.s.ManualIdentifyWithCount(x, m)
	if err != nil {
		ErrorResp(x, 409, err.Error())
		return
	}
	SuccessResp(x, gin.H{"identified_count": count})
}

func NewShareRecordController(s *service.ShareRecordService) *ShareRecordController {
	return &ShareRecordController{s}
}
func (c *ShareRecordController) List(x *gin.Context) {
	p, _ := strconv.Atoi(x.DefaultQuery("page", "1"))
	z, _ := strconv.Atoi(x.DefaultQuery("page_size", "20"))
	shareID, _ := strconv.Atoi(x.Query("share_id"))
	cursor, cursorErr := strconv.ParseBool(x.DefaultQuery("cursor", "false"))
	after, afterErr := strconv.Atoi(x.DefaultQuery("after_id", "0"))
	unsynced, unsyncedErr := strconv.ParseBool(x.DefaultQuery("only_unsynced", "false"))
	if cursorErr != nil || afterErr != nil || after < 0 || unsyncedErr != nil || (!cursor && after != 0) {
		ErrorResp(x, 400, "分享游标参数无效")
		return
	}
	v, e := c.s.List(x, domain.ShareRecordQuery{ShareID: shareID, Summary: true, Keyword: x.Query("keyword"), Page: p, PageSize: z, Cursor: cursor, AfterID: after, OnlyUnsynced: unsynced})
	if e != nil {
		ErrorResp(x, 500, e.Error())
		return
	}
	SuccessResp(x, v)
}
func (c *ShareRecordController) Create(x *gin.Context) {
	var r domain.ShareRecord
	if e := x.ShouldBindJSON(&r); e != nil {
		ErrorResp(x, 400, "请求格式无效")
		return
	}
	if e := c.s.Create(x, &r); e != nil {
		ErrorResp(x, 400, e.Error())
		return
	}
	SuccessResp(x, r)
}
func (c *ShareRecordController) Update(x *gin.Context) {
	var r domain.ShareRecord
	if x.ShouldBindJSON(&r) != nil {
		ErrorResp(x, 400, "请求无效")
		return
	}
	r.ID, _ = strconv.Atoi(x.Param("id"))
	if e := c.s.Update(x, &r); e != nil {
		ErrorResp(x, 409, e.Error())
		return
	}
	SuccessResp(x, r)
}
func (c *ShareRecordController) Delete(x *gin.Context) {
	id, err := strconv.Atoi(x.Param("id"))
	if err != nil || id <= 0 {
		ErrorResp(x, 400, "分享ID无效")
		return
	}
	taskID, e := c.s.StartDelete(x, id)
	if errors.Is(e, sql.ErrNoRows) {
		ErrorResp(x, 404, "分享不存在")
		return
	}
	if e != nil {
		ErrorResp(x, 500, e.Error())
		return
	}
	SuccessResp(x, domain.ShareOperationAccepted{TaskID: taskID})
}

// BatchDelete 校验所选分享ID并提交持久化删除任务，提交时不存在的分享返回404。
func (c *ShareRecordController) BatchDelete(x *gin.Context) {
	var request struct {
		ShareIDs []int `json:"share_ids"`
	}
	if x.ShouldBindJSON(&request) != nil || len(request.ShareIDs) == 0 {
		ErrorResp(x, 400, "请至少选择一个分享")
		return
	}
	for _, id := range request.ShareIDs {
		if id <= 0 {
			ErrorResp(x, 400, "请至少选择一个分享")
			return
		}
	}
	taskID, err := c.s.StartBatchDelete(x, request.ShareIDs)
	if errors.Is(err, sql.ErrNoRows) {
		ErrorResp(x, 404, "分享不存在")
		return
	}
	if err != nil {
		ErrorResp(x, 500, err.Error())
		return
	}
	SuccessResp(x, domain.ShareOperationAccepted{TaskID: taskID})
}

func (c *ShareRecordController) AddMedia(x *gin.Context) {
	var m domain.ShareMedia
	_ = x.ShouldBindJSON(&m)
	m.ShareID, _ = strconv.Atoi(x.Param("id"))
	if e := c.s.AddMedia(x, &m); e != nil {
		ErrorResp(x, 400, e.Error())
		return
	}
	SuccessResp(x, m)
}
func (c *ShareRecordController) DeleteMedia(x *gin.Context) {
	id, e := strconv.Atoi(x.Param("mediaId"))
	shareID, err := strconv.Atoi(x.Param("id"))
	if e != nil || err != nil || id <= 0 || shareID <= 0 {
		ErrorResp(x, 400, "分享或文件ID无效")
		return
	}
	taskID, e := c.s.StartDeleteMedia(x, shareID, id)
	if errors.Is(e, sql.ErrNoRows) {
		ErrorResp(x, 404, "文件或分享不存在")
		return
	}
	if e != nil {
		ErrorResp(x, 409, e.Error())
		return
	}
	SuccessResp(x, domain.ShareOperationAccepted{TaskID: taskID})
}
func (c *ShareRecordController) Identify(x *gin.Context) {
	id, _ := strconv.Atoi(x.Param("mediaId"))
	var m domain.ShareMedia
	_ = x.ShouldBindJSON(&m)
	m.ID = id
	if e := c.s.Identify(x, m, true); e != nil {
		ErrorResp(x, http.StatusBadRequest, e.Error())
		return
	}
	SuccessResp(x, nil)
}
func (c *ShareRecordController) Batch(x *gin.Context) {
	var r struct {
		IDs          []int `json:"ids"` // 兼容历史按媒体ID筛选的调用。
		ShareIDs     []int `json:"share_ids"`
		Retry        bool  `json:"retry_failed"`
		PendingOnly  bool  `json:"pending_only"`
		ForceRefresh bool  `json:"force_refresh"`
	}
	if x.ShouldBindJSON(&r) != nil || (r.Retry && r.PendingOnly) || (r.ForceRefresh && (r.Retry || r.PendingOnly)) {
		ErrorResp(x, 400, "识别任务参数无效")
		return
	}
	taskID, e := c.s.StartBatchIdentify(x, r.IDs, r.Retry, r.ShareIDs, r.PendingOnly, false, r.ForceRefresh)
	if e != nil {
		ErrorResp(x, 500, e.Error())
		return
	}
	SuccessResp(x, gin.H{"task_id": taskID, "message": "批量识别任务已创建"})
}

// AIIdentify 为手动核对中心创建“AI 核对”任务：选中项优先，否则按当前筛选（状态/关键字/分享）取全部待核对媒体。
// POST /api/media/share-records/ai-identify
func (c *ShareRecordController) AIIdentify(x *gin.Context) {
	var r service.ShareAIIdentifyRequest
	if x.ShouldBindJSON(&r) != nil {
		ErrorResp(x, 400, "AI 核对参数无效")
		return
	}
	if ok, reason := c.s.AIIdentifyReady(); !ok {
		ErrorResp(x, 400, reason)
		return
	}
	started, err := c.s.StartAIIdentify(x, r)
	if err != nil {
		ErrorResp(x, 400, err.Error())
		return
	}
	SuccessResp(x, gin.H{"task_id": started.TaskID, "total": started.Total, "truncated": started.Truncated, "message": "AI 核对任务已创建"})
}

// BatchSync 为选中分享创建批量文件同步任务。
func (c *ShareRecordController) BatchSync(x *gin.Context) {
	var input struct {
		IDs []int `json:"share_ids"`
	}
	if x.ShouldBindJSON(&input) != nil || len(input.IDs) == 0 {
		ErrorResp(x, 400, "请至少选择一个分享")
		return
	}
	taskID, err := c.s.StartBatchSync(x, input.IDs)
	if err != nil {
		ErrorResp(x, 500, err.Error())
		return
	}
	SuccessResp(x, gin.H{"task_id": taskID, "message": "批量同步分享文件任务已创建"})
}

// IdentifyRecord 为单条分享创建后台识别任务。
func (c *ShareRecordController) IdentifyRecord(x *gin.Context) {
	id, err := strconv.Atoi(x.Param("id"))
	pendingOnly, parseErr := strconv.ParseBool(x.DefaultQuery("pending_only", "false"))
	failedOnly, failedErr := strconv.ParseBool(x.DefaultQuery("failed_only", "false"))
	forceRefresh, forceErr := strconv.ParseBool(x.DefaultQuery("force_refresh", "false"))
	if err != nil || id < 1 || parseErr != nil || failedErr != nil || (pendingOnly && failedOnly) || forceErr != nil || (forceRefresh && (pendingOnly || failedOnly)) {
		ErrorResp(x, 400, "分享ID或识别参数无效")
		return
	}
	taskID, e := c.s.StartRecordIdentify(x, id, pendingOnly, failedOnly, forceRefresh)
	if e != nil {
		ErrorResp(x, 500, e.Error())
		return
	}
	SuccessResp(x, gin.H{"task_id": taskID, "message": "单条分享识别任务已创建"})
}

// SyncRecord 为单条分享创建文件同步任务。
func (c *ShareRecordController) SyncRecord(x *gin.Context) {
	id, err := strconv.Atoi(x.Param("id"))
	if err != nil || id < 1 {
		ErrorResp(x, 400, "分享ID无效")
		return
	}
	taskID, err := c.s.StartRecordSync(x, id)
	if err != nil {
		ErrorResp(x, 500, err.Error())
		return
	}
	SuccessResp(x, gin.H{"task_id": taskID, "message": "分享文件同步任务已创建"})
}

// ListFiles 按页读取分享中的真实文件及识别状态。
func (c *ShareRecordController) ListFiles(x *gin.Context) {
	id, e1 := strconv.Atoi(x.Param("id"))
	page, e2 := strconv.Atoi(x.DefaultQuery("page", "1"))
	size, e3 := strconv.Atoi(x.DefaultQuery("page_size", "20"))
	if e1 != nil || e2 != nil || e3 != nil || id < 1 || page < 1 || size < 1 || size > 200 {
		ErrorResp(x, 400, "分页参数无效")
		return
	}
	result, err := c.s.ListFiles(x, id, page, size)
	if err != nil {
		ErrorResp(x, 500, err.Error())
		return
	}
	SuccessResp(x, result)
}

// ListReviewItems 返回手动核对中心的跨分享待处理媒体。
func (c *ShareRecordController) ListReviewItems(x *gin.Context) {
	page, e1 := strconv.Atoi(x.DefaultQuery("page", "1"))
	size, e2 := strconv.Atoi(x.DefaultQuery("page_size", "20"))
	shareID, e3 := strconv.Atoi(x.DefaultQuery("share_id", "0"))
	mediaID, e4 := strconv.Atoi(x.DefaultQuery("media_id", "0"))
	status := x.DefaultQuery("status", "failed,pending")
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil || page < 1 || page > 10000000 || size < 1 || size > 100 || shareID < 0 || mediaID < 0 || (status != "failed,pending" && status != "failed" && status != "pending") {
		ErrorResp(x, 400, "核对筛选或分页参数无效")
		return
	}
	result, err := c.s.ListReviewItems(x, status, x.Query("keyword"), shareID, mediaID, page, size)
	if err != nil {
		ErrorResp(x, 500, "加载核对队列失败")
		return
	}
	SuccessResp(x, result)
}

// ListMedia 按页读取已识别海报，默认每页十条。
func (c *ShareRecordController) ListMedia(x *gin.Context) {
	id, e1 := strconv.Atoi(x.Param("id"))
	page, e2 := strconv.Atoi(x.DefaultQuery("page", "1"))
	size, e3 := strconv.Atoi(x.DefaultQuery("page_size", "10"))
	duplicates, e4 := strconv.ParseBool(x.DefaultQuery("show_duplicates", "false"))
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil || id < 1 || page < 1 || size < 1 || size > 100 || page > 10000000 {
		ErrorResp(x, 400, "分页参数无效")
		return
	}
	result, err := c.s.ListMedia(x, id, page, size, duplicates)
	if err != nil {
		ErrorResp(x, 500, err.Error())
		return
	}
	SuccessResp(x, result)
}

// Summary 分享库标签上的待处理数。
// Route: GET /media/share-summary
func (c *ShareRecordController) Summary(x *gin.Context) {
	result, err := c.s.ShareHubSummary(x.Request.Context())
	if err != nil {
		logger.Errorf("ShareRecordController[Summary] 读取分享库待处理数失败: %v", err)
		ErrorResp(x, 500, "读取分享库待处理数失败")
		return
	}
	SuccessResp(x, result)
}
