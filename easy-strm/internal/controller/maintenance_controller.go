package controller

import (
	"context"
	"net/http"
	"time"

	"easy-strm/internal/service"

	"github.com/gin-gonic/gin"
)

// MaintenanceController 运维入口：STRM 签名（状态、强制、重签）、重建增量索引、系统状态。
type MaintenanceController struct {
	sign               *service.StrmSignService
	startIndexRebuild  func(configIDs []int) (interface{}, error)
	indexRebuildStatus func() interface{}
	systemStatus       func(ctx context.Context) interface{}
}

// NewMaintenanceController 注入签名服务、索引重建与系统状态回调。
func NewMaintenanceController(sign *service.StrmSignService, startIndexRebuild func([]int) (interface{}, error), indexRebuildStatus func() interface{}, systemStatus func(context.Context) interface{}) *MaintenanceController {
	return &MaintenanceController{sign: sign, startIndexRebuild: startIndexRebuild, indexRebuildStatus: indexRebuildStatus, systemStatus: systemStatus}
}

// SignStatus 签名开关、计数与最近一次重签结果。
// Route: GET /strm/sign/status
func (c *MaintenanceController) SignStatus(ctx *gin.Context) {
	ctx.JSON(http.StatusOK, gin.H{"data": c.sign.Status()})
}

// SetSignEnforce 切换是否拒绝无签名的播放请求。
// Route: PUT /strm/sign/enforce
func (c *MaintenanceController) SetSignEnforce(ctx *gin.Context) {
	var req struct {
		Enforce *bool `json:"enforce"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil || req.Enforce == nil {
		ErrorResp(ctx, http.StatusBadRequest, "请提供 enforce")
		return
	}
	if err := c.sign.SetEnforce(*req.Enforce); err != nil {
		ErrorResp(ctx, http.StatusBadRequest, err.Error())
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"data": c.sign.Status()})
}

// StartResign 后台按当前密钥重写全部已登记 STRM（可先轮换密钥、完成后刷新 Emby）。
// Route: POST /strm/sign/resign
func (c *MaintenanceController) StartResign(ctx *gin.Context) {
	var opts service.StrmResignOptions
	if ctx.Request.ContentLength != 0 {
		if err := ctx.ShouldBindJSON(&opts); err != nil {
			ErrorResp(ctx, http.StatusBadRequest, "请求体无效")
			return
		}
	}
	status, err := c.sign.StartResign(opts)
	if err != nil {
		ctx.JSON(http.StatusConflict, gin.H{"error": err.Error(), "data": status})
		return
	}
	ctx.JSON(http.StatusAccepted, gin.H{"data": status})
}

// StartIndexRebuild 后台重建增量索引；config_ids 为空时处理全部开启增量同步的输出。
// Route: POST /strm/behavior-index/rebuild
func (c *MaintenanceController) StartIndexRebuild(ctx *gin.Context) {
	var req struct {
		ConfigIDs []int `json:"config_ids"`
	}
	if ctx.Request.ContentLength != 0 {
		if err := ctx.ShouldBindJSON(&req); err != nil {
			ErrorResp(ctx, http.StatusBadRequest, "请求体无效")
			return
		}
	}
	status, err := c.startIndexRebuild(req.ConfigIDs)
	if err != nil {
		ctx.JSON(http.StatusConflict, gin.H{"error": err.Error(), "data": status})
		return
	}
	ctx.JSON(http.StatusAccepted, gin.H{"data": status})
}

// IndexRebuildStatus 最近一次重建增量索引的进度。
// Route: GET /strm/behavior-index/rebuild
func (c *MaintenanceController) IndexRebuildStatus(ctx *gin.Context) {
	ctx.JSON(http.StatusOK, gin.H{"data": c.indexRebuildStatus()})
}

// SystemStatus 侧栏状态卡：PostgreSQL、Redis、115 账号的真实状态。
// Route: GET /system/status
func (c *MaintenanceController) SystemStatus(ctx *gin.Context) {
	probe, cancel := context.WithTimeout(ctx.Request.Context(), 3*time.Second)
	defer cancel()
	ctx.Header("Cache-Control", "no-store")
	ctx.JSON(http.StatusOK, gin.H{"data": c.systemStatus(probe)})
}
