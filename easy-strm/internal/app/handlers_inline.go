package app

import (
	"easy-strm/internal/controller"
	"easy-strm/internal/domain"
	pkglogger "easy-strm/internal/pkg/logger"
	"easy-strm/internal/scheduler"
	"easy-strm/internal/service"
	"easy-strm/internal/store"
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// generateStrmFromOrganize 整理完成后按媒体源的 STRM 输出生成 STRM（POST /strm/config/generate/from-organize）。
func generateStrmFromOrganize(mediaSourceService *service.MediaSourceService, strmService *service.StrmService, strmController *controller.StrmController, taskService *service.TaskService, sched *scheduler.Scheduler) gin.HandlerFunc {
	return func(c *gin.Context) {
		pkglogger.Debug("Generate STRM from organize API called from %s", c.ClientIP())

		var req struct {
			SourceID     int      `json:"source_id" binding:"required"`
			TargetPaths  []string `json:"target_paths" binding:"required"`
			StrmConfigID int      `json:"strm_config_id"`
		}

		if err := c.ShouldBindJSON(&req); err != nil {
			pkglogger.Warn("Invalid generate STRM from organize request body from %s: %v", c.ClientIP(), err)
			JSON(c, http.StatusBadRequest, gin.H{"error": "无效的请求体"})
			return
		}

		if len(req.TargetPaths) == 0 {
			JSON(c, http.StatusBadRequest, gin.H{"error": "目标路径列表不能为空"})
			return
		}

		source, err := mediaSourceService.GetByID(req.SourceID)
		if err != nil {
			pkglogger.Error("Failed to get media source by ID %d: %v", req.SourceID, err)
			JSON(c, http.StatusNotFound, gin.H{"error": "媒体源不存在"})
			return
		}

		if source.SourceType != "cloud115" {
			JSON(c, http.StatusBadRequest, gin.H{"error": "仅115云盘类型的媒体源支持STRM生成"})
			return
		}

		if source.Cloud115ID == nil {
			JSON(c, http.StatusBadRequest, gin.H{"error": "媒体源未关联115账号"})
			return
		}

		cloud115ID := *source.Cloud115ID
		configID := req.StrmConfigID
		if configID <= 0 {
			matchPath := req.TargetPaths[0]
			// 第 5 阶段：优先用该媒体源自己的 STRM 输出，媒体源没有输出时回退到同账号全部配置。
			matched, err := strmService.FindOutputForOrganize(req.SourceID, cloud115ID, matchPath)
			if err != nil {
				pkglogger.Error("Failed to find matching STRM config: %v", err)
				JSON(c, http.StatusInternalServerError, gin.H{"error": "查找匹配STRM配置失败"})
				return
			}
			matchedID := 0
			if matched != nil {
				matchedID = matched.ID
			}
			if matchedID <= 0 {
				JSON(c, http.StatusNotFound, gin.H{"error": "未找到匹配的 STRM 输出，请先在媒体源下添加 STRM 输出"})
				return
			}
			configID = matchedID
			pkglogger.Info("Auto-matched STRM config ID %d for source %d", configID, req.SourceID)
		}

		strmConfig, err := store.GetStrmConfigByID(configID)
		if err != nil || strmConfig == nil {
			pkglogger.Error("STRM config not found: ID %d, err: %v", configID, err)
			JSON(c, http.StatusNotFound, gin.H{"error": "STRM配置不存在"})
			return
		}

		organizeTargetPath := source.OrganizeTargetPath
		if organizeTargetPath != "" {
			if err := strmController.UpdateNetDiskPath(configID, organizeTargetPath); err != nil {
				pkglogger.Warn("Failed to update STRM config net_disk_path: %v", err)
			}
		}

		cloud115, err := store.GetCloud115ByID(strmConfig.Cloud115Id)
		if err != nil || cloud115 == nil {
			pkglogger.Error("Cloud115 account not found: ID %d", strmConfig.Cloud115Id)
			JSON(c, http.StatusNotFound, gin.H{"error": "115账号不存在"})
			return
		}

		taskID := uuid.New().String()
		taskName := fmt.Sprintf("STRM生成(整理后) - %s", strmConfig.NetDiskPath)
		err = taskService.Create(taskID, string(domain.TaskTypeStrmGenerate), taskName)
		if err != nil {
			pkglogger.Error("Failed to create STRM generation task: %v", err)
			JSON(c, http.StatusInternalServerError, gin.H{"error": "创建任务失败"})
			return
		}

		capturedConfigID := configID
		capturedTaskID := taskID

		go func() {
			defer func() {
				if r := recover(); r != nil {
					pkglogger.Error("Panic in STRM generation from organize task: %v", r)
					taskService.SetError(capturedTaskID, fmt.Sprintf("Internal error: %v", r))
				}
			}()

			pkglogger.Info("Starting STRM generation from organize task %s for config ID %d", capturedTaskID, capturedConfigID)
			taskService.UpdateStatus(capturedTaskID, domain.TaskStatusRunning)

			result, err := sched.RunOrganizeStrmGenerate(strmConfig, cloud115, capturedTaskID)
			if err != nil {
				pkglogger.Error("STRM generation from organize failed: %v", err)
				taskService.SetError(capturedTaskID, err.Error())
				return
			}

			taskService.UpdateStatus(capturedTaskID, domain.TaskStatusCompleted)
			pkglogger.Info("STRM generation from organize completed: task %s, %d files", capturedTaskID, result.Total)
		}()

		JSON(c, 200, gin.H{
			"message":        "STRM生成任务已创建",
			"task_id":        taskID,
			"strm_config_id": configID,
			"target_paths":   req.TargetPaths,
		})
	}
}

// saveTmdbConfig 保存 TMDB API Key 与语言（POST /media/tmdb/config），拒绝提交脱敏显示值。
func saveTmdbConfig(tmdbService *service.TmdbService) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			APIKey   string `json:"api_key"`
			Language string `json:"language"`
		}

		if err := c.ShouldBindJSON(&req); err != nil {
			JSON(c, 400, gin.H{"error": "无效的请求体"})
			return
		}

		req.APIKey = strings.TrimSpace(req.APIKey)
		if strings.Contains(req.APIKey, "****") {
			JSON(c, 400, gin.H{"error": "请填写真实的 TMDB API Key，不能提交脱敏后的显示值"})
			return
		}

		if req.APIKey != "" {
			_, err := store.UpsertSystemConfig("tmdb_api_key", req.APIKey)
			if err != nil {
				pkglogger.Error("Failed to save tmdb_api_key to database: %v", err)
				JSON(c, 500, gin.H{"error": "保存配置失败"})
				return
			}

			tmdbService.SetAPIKey(req.APIKey)
		} else if !tmdbService.HasUsableAPIKey() {
			JSON(c, 400, gin.H{"error": "当前未配置可用的 TMDB API Key，请输入真实的 API Key"})
			return
		}
		if req.Language != "" {
			tmdbService.SetLanguage(req.Language)
		}

		pkglogger.Info("TMDB API Key updated successfully")
		JSON(c, 200, gin.H{"message": "API Key 更新成功"})
	}
}
