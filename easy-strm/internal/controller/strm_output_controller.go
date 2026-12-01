package controller

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
	"easy-strm/internal/service"

	"github.com/gin-gonic/gin"
)

// StrmOutputService 是 STRM 输出接口依赖的业务方法（StrmService 实现）。
type StrmOutputService interface {
	ListOutputs(filter domain.StrmOutputFilter) ([]*domain.StrmOutputView, error)
	SaveOutput(input domain.StrmOutputInput) (*domain.StrmConfig, error)
	SetOutputMediaSource(id int, mediaSourceID *int) error
	DeleteConfig(id int) error
}

var _ StrmOutputService = (*service.StrmService)(nil)

// StrmOutputController 第 5 阶段新接口：媒体源下的 STRM 输出（原 STRM 配置），不含定时字段。
// 旧接口 /strm/config 保留一个版本供外部脚本兼容。
type StrmOutputController struct{ service StrmOutputService }

// NewStrmOutputController 创建控制器。
func NewStrmOutputController(s StrmOutputService) *StrmOutputController {
	return &StrmOutputController{service: s}
}

// List GET /strm/outputs?media_source_id=&unattached=1
func (c *StrmOutputController) List(ctx *gin.Context) {
	filter := domain.StrmOutputFilter{}
	if raw := strings.TrimSpace(ctx.Query("media_source_id")); raw != "" {
		id, err := strconv.Atoi(raw)
		if err != nil || id <= 0 {
			ErrorResp(ctx, http.StatusBadRequest, "media_source_id 必须是正整数")
			return
		}
		filter.MediaSourceID = id
	}
	filter.Unattached = ctx.Query("unattached") == "1" || ctx.Query("unattached") == "true"
	list, err := c.service.ListOutputs(filter)
	if err != nil {
		logger.WithContext(ctx.Request.Context(), "strm").Log(logger.ERROR, "读取 STRM 输出失败", nil, err)
		ErrorResp(ctx, http.StatusInternalServerError, "读取 STRM 输出失败")
		return
	}
	SuccessResp(ctx, list)
}

func (c *StrmOutputController) save(ctx *gin.Context, id int) {
	var input domain.StrmOutputInput
	if err := ctx.ShouldBindJSON(&input); err != nil {
		ErrorResp(ctx, http.StatusBadRequest, "请求体无效")
		return
	}
	input.ID = id
	cfg, err := c.service.SaveOutput(input)
	if err != nil {
		logger.WithContext(ctx.Request.Context(), "strm").Log(logger.WARN, "保存 STRM 输出失败", logger.Fields{"id": id}, err)
		ErrorResp(ctx, http.StatusBadRequest, err.Error())
		return
	}
	SuccessResp(ctx, cfg)
}

// Create POST /strm/outputs
func (c *StrmOutputController) Create(ctx *gin.Context) { c.save(ctx, 0) }

// Update PUT /strm/outputs/:id
func (c *StrmOutputController) Update(ctx *gin.Context) {
	id, ok := outputID(ctx)
	if ok {
		c.save(ctx, id)
	}
}

// SetMediaSource PUT /strm/outputs/:id/media-source {"media_source_id": 3 | null}
func (c *StrmOutputController) SetMediaSource(ctx *gin.Context) {
	id, ok := outputID(ctx)
	if !ok {
		return
	}
	var body struct {
		MediaSourceID *int `json:"media_source_id"`
	}
	if err := ctx.ShouldBindJSON(&body); err != nil {
		ErrorResp(ctx, http.StatusBadRequest, "请求体无效")
		return
	}
	if err := c.service.SetOutputMediaSource(id, body.MediaSourceID); err != nil {
		logger.WithContext(ctx.Request.Context(), "strm").Log(logger.WARN, "修改 STRM 输出所属媒体源失败", logger.Fields{"id": id}, err)
		ErrorResp(ctx, http.StatusBadRequest, err.Error())
		return
	}
	SuccessResp(ctx, gin.H{"id": id, "media_source_id": body.MediaSourceID})
}

// Delete DELETE /strm/outputs/:id（同时删除其定时任务与文件记录，已生成文件保留）。
func (c *StrmOutputController) Delete(ctx *gin.Context) {
	id, ok := outputID(ctx)
	if !ok {
		return
	}
	if err := c.service.DeleteConfig(id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			ErrorResp(ctx, http.StatusNotFound, "STRM 输出不存在")
			return
		}
		logger.WithContext(ctx.Request.Context(), "strm").Log(logger.ERROR, "删除 STRM 输出失败", logger.Fields{"id": id}, err)
		ErrorResp(ctx, http.StatusInternalServerError, err.Error())
		return
	}
	logger.WithContext(ctx.Request.Context(), "strm").Log(logger.INFO, "STRM 输出已删除", logger.Fields{"id": id}, nil)
	SuccessResp(ctx, gin.H{"id": id})
}

func outputID(ctx *gin.Context) (int, bool) {
	id, err := strconv.Atoi(ctx.Param("id"))
	if err != nil || id <= 0 {
		ErrorResp(ctx, http.StatusBadRequest, "无效的 STRM 输出 ID")
		return 0, false
	}
	return id, true
}
