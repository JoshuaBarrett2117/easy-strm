package app

import (
	"easy-strm/internal/controller"
	"easy-strm/internal/domain"
	"easy-strm/internal/store"

	"github.com/gin-gonic/gin"
)

// protectedHandlers 汇总受保护路由用到的控制器与中间件，由 SetupProtectedRoutes 构造。
type protectedHandlers struct {
	aiRecognitionController   *controller.AIRecognitionController
	authController            *controller.AuthController
	cacheAdminController      *controller.CacheAdminController
	cloud115Controller        *controller.Cloud115Controller
	configSecretController    *controller.ConfigSecretController
	cronController            *controller.CronController
	dashboardController       *controller.DashboardController
	embyController            *controller.EmbyController
	embyManagementController  *controller.EmbyManagementController
	embyMonitorController     *controller.EmbyMonitorController
	fileManagerController     *controller.FileManagerController
	fileOperationController   *controller.FileOperationController
	globalAPIController       *controller.GlobalAPIController
	logController             *controller.LogController
	maintenanceController     *controller.MaintenanceController
	mcpController             *controller.MCPController
	mediaCategoryController   *controller.MediaCategoryController
	mediaSourceController     *controller.MediaSourceController
	networkController         *controller.NetworkController
	notificationController    *controller.NotificationController
	offlineDownloadController *controller.OfflineDownloadController
	organizeController        *controller.OrganizeController
	playbackRecordController  *controller.PlaybackRecordController
	resourceController        *controller.ResourceController
	scrapeController          *controller.ScrapeController
	selectionController       *controller.ShareSelectionController
	settingsController        *controller.SettingsController
	shareRecordController     *controller.ShareRecordController
	shareStrmController       *controller.ShareStrmController
	strmController            *controller.StrmController
	strmOutputController      *controller.StrmOutputController
	taskController            *controller.TaskController
	tmdbController            *controller.TmdbController
	adminOnly                 gin.HandlerFunc
	generateFromOrganize      gin.HandlerFunc
	saveTmdbConfig            gin.HandlerFunc
}

// registerProtectedRoutes 注册全部需要登录的业务路由（外加签名校验的企业微信回调与 MCP 入口）。
// TestFrontendAPIRoutes 会解析本包源码里的路由注册，核对前端调用的方法与路径。
func registerProtectedRoutes(r *gin.Engine, h *protectedHandlers) {
	// 企业微信回调由平台签名校验，不能经过用户 JWT 中间件。
	r.POST("/mcp", h.mcpController.HandleMCP)
	r.GET("/notify/wecom/callback", h.notificationController.VerifyWeComCallback)
	r.POST("/notify/wecom/callback", h.notificationController.ReceiveWeComCallback)

	// 需要验证token的路由组
	auth := r.Group("/")
	auth.Use(h.authController.JWTMiddleware())
	{
		auth.GET("/settings/secrets/:key", h.adminOnly, h.configSecretController.Get)
		// ========== Dashboard 数据概览 ==========
		auth.GET("/dashboard/stats", h.dashboardController.GetStats)
		auth.GET("/dashboard/overview", h.dashboardController.GetOverview)
		auth.GET("/dashboard/resource-monitor", h.dashboardController.GetResourceMonitor)
		auth.GET("/dashboard/trends/:kind", h.dashboardController.GetTrend)
		auth.GET("/dashboard/pending", h.dashboardController.GetPending)
		auth.GET("/cache/overview", h.cacheAdminController.GetOverview)
		auth.GET("/cache/details", h.cacheAdminController.GetDetails)
		auth.POST("/cache/clear", h.adminOnly, h.cacheAdminController.Clear)

		// ========== 用户信息 ==========
		auth.GET("/user/info", h.authController.GetUserInfo)
		auth.PUT("/user/password", h.authController.ChangePassword)

		// ========== 系统状态与运维（M1） ==========
		auth.GET("/system/status", h.maintenanceController.SystemStatus)
		auth.GET("/strm/sign/status", h.adminOnly, h.maintenanceController.SignStatus)
		auth.PUT("/strm/sign/enforce", h.adminOnly, h.maintenanceController.SetSignEnforce)
		auth.POST("/strm/sign/resign", h.adminOnly, h.maintenanceController.StartResign)
		auth.GET("/strm/behavior-index/rebuild", h.adminOnly, h.maintenanceController.IndexRebuildStatus)
		auth.POST("/strm/behavior-index/rebuild", h.adminOnly, h.maintenanceController.StartIndexRebuild)

		// ========== 媒体分类管理 ==========
		auth.GET("/media/categories", h.mediaCategoryController.GetAll)
		auth.POST("/media/categories", h.mediaCategoryController.Create)
		auth.PUT("/media/categories/:id", h.mediaCategoryController.Update)
		auth.DELETE("/media/categories/:id", h.mediaCategoryController.Delete)

		// ========== 115 扫码登录 ==========
		auth.GET("/115/login/channels", h.cloud115Controller.GetLoginChannels)
		auth.GET("/115/qrcode", h.cloud115Controller.GetQRCode)
		auth.GET("/115/login/status", h.cloud115Controller.CheckLoginStatus)
		auth.POST("/115/login/confirm", h.cloud115Controller.ConfirmLogin)

		// ========== 115 Open API 扫码登录 ==========
		auth.GET("/115/open/qrcode", h.cloud115Controller.GetOpenAPIQRCode)
		auth.GET("/115/open/login/status", h.cloud115Controller.CheckOpenAPILoginStatus)
		auth.POST("/115/open/login/confirm", h.cloud115Controller.ConfirmOpenAPILogin)

		// ========== 115 云账号管理 ==========
		auth.GET("/cloud115", h.cloud115Controller.GetList)
		auth.GET("/cloud115/:id", h.cloud115Controller.GetByID)
		auth.POST("/cloud115", h.cloud115Controller.Create)
		auth.PUT("/cloud115/:id", h.cloud115Controller.Update)
		auth.DELETE("/cloud115/:id", h.cloud115Controller.Delete)
		auth.GET("/auth/cloud115/:id", h.cloud115Controller.TestAccountCookie)

		// ========== 115 文件操作 ==========
		auth.GET("/115/files", h.cloud115Controller.GetFileList)
		auth.GET("/115/direct-link", h.cloud115Controller.GetDirectLink)
		auth.POST("/115/export-dir", h.cloud115Controller.ExportDirectoryTree)
		auth.GET("/115/export-dir/status", h.cloud115Controller.GetExportDirectoryTreeStatus)

		// ========== 通知配置 ==========
		auth.GET("/notify/config", h.notificationController.GetAll)
		auth.GET("/notify/task-scope", h.notificationController.GetTaskScope)
		auth.PUT("/notify/task-scope", h.notificationController.UpdateTaskScope)
		auth.PUT("/notify/config", h.notificationController.Update)
		auth.DELETE("/notify/config/:channel", h.notificationController.Delete)
		auth.POST("/notify/test", h.notificationController.Test)
		auth.GET("/notify/telegram/config", h.notificationController.GetTelegramConfig)
		auth.PUT("/notify/telegram/config", h.notificationController.UpdateTelegramConfig)
		auth.GET("/notify/telegram/status", h.notificationController.GetTelegramStatus)
		auth.POST("/notify/telegram/test", h.notificationController.TestTelegram)
		auth.GET("/notify/wecom/config", h.notificationController.GetWeComConfig)
		auth.PUT("/notify/wecom/config", h.notificationController.UpdateWeComConfig)
		auth.POST("/notify/wecom/test", h.notificationController.TestWeCom)

		// ========== 系统配置 ==========
		auth.GET("/settings", h.settingsController.GetAll)
		auth.GET("/system-api/config", h.adminOnly, h.globalAPIController.GetConfig)
		auth.PUT("/system-api/config", h.adminOnly, h.globalAPIController.Update)
		auth.POST("/system-api/key/regenerate", h.adminOnly, h.globalAPIController.Regenerate)
		auth.GET("/settings/:key", h.settingsController.GetByKey)
		auth.PUT("/settings/:key", h.adminOnly, h.settingsController.UpdateByKey)
		auth.PUT("/settings", h.adminOnly, h.settingsController.BatchUpdate)
		auth.POST("/settings/mdc/test", h.settingsController.TestMDCConnection)
		auth.GET("/settings/ai-recognition", h.aiRecognitionController.Get)
		auth.PUT("/settings/ai-recognition", h.aiRecognitionController.Save)
		auth.POST("/settings/ai-recognition/models", h.aiRecognitionController.Models)
		auth.POST("/settings/ai-recognition/test", h.aiRecognitionController.Test)
		auth.POST("/settings/ai-recognition/assist", h.aiRecognitionController.Assist)

		// ========== 网络测试 ==========
		auth.GET("/network/test", h.networkController.NetworkTest)

		// ========== STRM 配置管理 ==========
		auth.GET("/strm/config", h.strmController.GetConfigList)
		auth.GET("/strm/config/:id", h.strmController.GetConfigByID)
		auth.POST("/strm/config", h.strmController.CreateConfig)
		auth.PUT("/strm/config/:id", h.strmController.UpdateConfig)
		auth.DELETE("/strm/config/:id", h.strmController.DeleteConfig)
		auth.POST("/strm/config/:id/generate/full", h.strmController.GenerateFull)
		auth.POST("/strm/config/:id/generate/incremental", h.strmController.GenerateIncremental)
		auth.GET("/strm/task/:task_id", h.strmController.GetTaskStatus)
		// 第 5 阶段：媒体源下的 STRM 输出（定时只在定时任务中配置）；生成沿用 /strm/config/:id/generate/full。
		auth.GET("/strm/outputs", h.strmOutputController.List)
		auth.POST("/strm/outputs", h.strmOutputController.Create)
		auth.PUT("/strm/outputs/:id", h.strmOutputController.Update)
		auth.PUT("/strm/outputs/:id/media-source", h.strmOutputController.SetMediaSource)
		auth.DELETE("/strm/outputs/:id", h.strmOutputController.Delete)
		auth.POST("/strm/outputs/:id/generate/full", h.strmController.GenerateFull)

		// ========== 任务管理 ==========
		auth.GET("/tasks", h.taskController.GetAll)
		auth.GET("/tasks/:task_id", h.taskController.Get)
		auth.GET("/tasks/unified", h.taskController.GetUnified)
		auth.GET("/tasks/types", h.taskController.GetTypes)
		auth.POST("/tasks/:task_id/cancel", h.taskController.Cancel)
		auth.POST("/tasks/:task_id/resume", h.taskController.Resume)
		auth.POST("/tasks/batch/cancel", h.taskController.BatchCancel)
		auth.POST("/tasks/batch/retry", h.taskController.BatchRetry)
		auth.POST("/tasks/cleanup", h.taskController.Cleanup)
		auth.GET("/scheduled-tasks", h.cronController.GetScheduledTasks)

		// ========== Cron 任务管理 ==========
		auth.GET("/cron/tasks", h.cronController.GetAll)
		auth.GET("/cron/handlers", h.cronController.Handlers)
		auth.GET("/cron/task/:id/runs", h.cronController.Runs)
		auth.POST("/cron/task", h.cronController.Create)
		auth.PUT("/cron/task/:id", h.cronController.Update)
		auth.DELETE("/cron/task/:id", h.cronController.Delete)
		auth.POST("/cron/task/:id/run", h.cronController.RunImmediately)
		auth.GET("/cron/task/:id/status", h.cronController.GetStatus)

		// ========== 媒体源管理 ==========
		auth.GET("/media/sources", h.mediaSourceController.GetList)
		auth.GET("/media/sources/:id", h.mediaSourceController.GetByID)
		auth.POST("/media/sources", h.mediaSourceController.Create)
		auth.PUT("/media/sources/:id", h.mediaSourceController.Update)
		auth.DELETE("/media/sources/:id", h.mediaSourceController.Delete)
		auth.GET("/media/files", h.mediaSourceController.GetFiles)
		auth.GET("/media/files/search", h.mediaSourceController.SearchFiles)

		// ========== 统一文件管理 ==========
		auth.GET("/file-manager/locations", h.fileManagerController.ListLocations)
		auth.GET("/file-manager/files", h.fileManagerController.Browse)
		auth.POST("/file-manager/transfers", h.fileManagerController.Transfer)
		auth.POST("/file-manager/delete", h.fileManagerController.Delete)

		// ========== 文件操作 ==========
		auth.POST("/media/files/move", h.fileOperationController.MoveFile)
		auth.POST("/media/files/copy", h.fileOperationController.CopyFile)
		auth.POST("/media/files/delete", h.fileOperationController.DeleteFile)
		auth.POST("/media/files/rename", h.fileOperationController.RenameFile)
		auth.POST("/media/files/batch", h.fileOperationController.BatchOperation)
		auth.GET("/media/files/preview", h.fileOperationController.GetFilePreview)

		// ========== 自动整理 ==========
		auth.POST("/media/organize/candidates", h.organizeController.ListOrganizeCandidates)
		auth.POST("/media/organize/candidates/async", h.organizeController.StartCandidateTaskAsync)
		auth.GET("/media/organize/candidates/status", h.organizeController.GetCandidateTaskStatus)
		auth.POST("/media/organize/preview", h.organizeController.PreviewOrganize)
		auth.POST("/media/organize/preview/async", h.organizeController.StartPreviewTaskAsync)
		auth.GET("/media/organize/preview/status", h.organizeController.GetPreviewTaskStatus)
		auth.POST("/media/organize/preview/check", h.organizeController.CheckRestorableTask)
		auth.POST("/media/organize/execute", h.organizeController.ExecuteOrganize)
		auth.POST("/media/organize/execute/async", h.organizeController.ExecuteOrganizeAsync)
		auth.POST("/media/organize/batch-identify", h.organizeController.BatchIdentify)
		auth.POST("/media/organize/batch-identify-directory", h.organizeController.BatchIdentifyDirectory)
		auth.POST("/media/organize/batch-rename-preview", h.organizeController.BatchRenamePreview)
		auth.POST("/media/organize/batch-rename-execute", h.organizeController.BatchRenameExecute)
		auth.POST("/media/organize/identify", h.organizeController.IdentifyFile)
		auth.POST("/media/organize/rename-preview", h.organizeController.PreviewRename)
		auth.POST("/media/organize/rename-execute", h.organizeController.ExecuteRename)
		auth.GET("/media/organize/presets", h.organizeController.GetRenamePresets)

		// ========== STRM 联动整理 ==========
		auth.POST("/strm/config/generate/from-organize", h.generateFromOrganize)

		// ========== TMDB API ==========
		auth.GET("/media/tmdb/search", h.tmdbController.Search)
		auth.POST("/media/tmdb/identify", h.tmdbController.Identify)
		auth.POST("/media/tmdb/auto-identify", h.tmdbController.AutoIdentify)
		auth.POST("/media/tmdb/assist-identify", h.tmdbController.AssistIdentify)
		auth.POST("/media/tmdb/parse-filename", h.tmdbController.ParseFilename)
		auth.GET("/media/tmdb/filename-rules", h.tmdbController.GetFilenameRecognitionRules)
		auth.PUT("/media/tmdb/filename-rules", h.tmdbController.UpdateFilenameRecognitionRules)
		auth.POST("/media/tmdb/filename-rules/reset", h.tmdbController.ResetFilenameRecognitionRules)
		auth.POST("/media/tmdb/batch-identify", h.tmdbController.BatchIdentify)
		auth.GET("/media/share-records", h.shareRecordController.List)
		auth.GET("/media/share-task-settings", h.shareRecordController.GetTaskSettings)
		auth.PUT("/media/share-task-settings", h.shareRecordController.SaveTaskSettings)
		auth.GET("/media/share-library", h.shareRecordController.Library)
		auth.GET("/media/share-library/options", h.shareRecordController.LibraryOptions)
		auth.GET("/media/share-library/sources", h.shareRecordController.LibrarySources)
		auth.GET("/media/share-library/tv-detail", h.shareRecordController.LibraryTVDetail)
		auth.GET("/media/share-library/tv-seasons", h.shareRecordController.LibraryTVSeason)
		auth.GET("/emby/playback-links", h.embyManagementController.PlaybackLinks)
		auth.POST("/media/share-library/enrich", h.shareRecordController.EnrichLibrary)
		auth.GET("/media/share-library/strm/settings", h.shareStrmController.Settings)
		auth.GET("/media/share-library/strm/selections", h.selectionController.List)
		auth.GET("/media/share-library/strm/selections/detail", h.selectionController.Detail)
		auth.PUT("/media/share-library/strm/selections", h.selectionController.Change)
		auth.POST("/media/share-library/strm/selections/refresh", h.selectionController.Refresh)
		auth.POST("/media/share-library/strm/selections/apply", h.selectionController.Apply)
		auth.PUT("/media/share-library/strm/settings", h.shareStrmController.SaveSettings)
		auth.POST("/media/share-library/strm/export", h.shareStrmController.Export)
		auth.POST("/media/share-library/strm/baseline/adopt", h.shareStrmController.AdoptBaseline)
		auth.POST("/media/share-records", h.shareRecordController.Create)
		auth.POST("/media/share-records/parse", h.shareRecordController.ParseImport)
		auth.DELETE("/media/share-records/media", h.shareRecordController.ClearAllMedia)
		auth.POST("/media/share-records/batch-clear", h.shareRecordController.ClearSelectedMedia)
		auth.POST("/media/share-records/batch-delete", h.shareRecordController.BatchDelete)
		auth.PUT("/media/share-records/:id", h.shareRecordController.Update)
		auth.DELETE("/media/share-records/:id", h.shareRecordController.Delete)
		auth.GET("/media/share-records/:id/media", h.shareRecordController.ListMedia)
		auth.GET("/media/share-records/:id/files", h.shareRecordController.ListFiles)
		auth.GET("/media/share-records/:id/tree", h.shareRecordController.ShareTree)
		auth.GET("/media/share-records/:id/tree/reveal", h.shareRecordController.RevealShareTree)
		auth.GET("/media/share-review", h.shareRecordController.ListReviewItems)
		auth.GET("/media/share-summary", h.shareRecordController.Summary)
		auth.DELETE("/media/share-records/:id/media", h.shareRecordController.ClearMedia)
		auth.POST("/media/share-records/:id/media", h.shareRecordController.AddMedia)
		auth.POST("/media/share-records/:id/identify", h.shareRecordController.IdentifyRecord)
		auth.POST("/media/share-records/:id/sync", h.shareRecordController.SyncRecord)
		auth.DELETE("/media/share-records/:id/media/:mediaId", h.shareRecordController.DeleteMedia)
		auth.POST("/media/share-records/media/:mediaId/identify", h.shareRecordController.Identify)
		auth.POST("/media/share-records/media/:mediaId/manual-identify", h.shareRecordController.ManualIdentify)
		auth.POST("/media/share-records/batch-identify", h.shareRecordController.Batch)
		auth.POST("/media/share-records/ai-identify", h.shareRecordController.AIIdentify)
		auth.POST("/media/share-records/batch-sync", h.shareRecordController.BatchSync)
		auth.GET("/media/tmdb/movie/:id", h.tmdbController.GetMovieDetail)
		auth.GET("/media/tmdb/tv/:id", h.tmdbController.GetTVDetail)
		auth.GET("/media/tmdb/config", h.tmdbController.GetConfig)
		auth.POST("/media/tmdb/config", h.saveTmdbConfig)

		// ========== NFO 刮削 ==========
		auth.POST("/media/scrape/file", h.scrapeController.ScrapeFile)
		auth.POST("/media/scrape/files", h.scrapeController.ScrapeFiles)
		auth.POST("/media/scrape/directory", h.scrapeController.ScrapeDirectory)

		// ========== Emby 集成 ==========
		auth.GET("/emby/status", h.embyController.GetStatus)
		auth.GET("/emby/libraries", h.embyController.GetLibraries)
		auth.POST("/emby/refresh", h.embyController.Refresh)

		// ========== Emby 多实例管理 ==========
		embyAdmin := auth.Group("/emby")
		embyAdmin.Use(controller.RequireRole(store.GetUserRole, domain.RoleAdmin, "仅管理员可以访问 Emby 管理"))
		embyAdmin.GET("/secrets/:key", h.configSecretController.GetEmby)
		embyAdmin.GET("/servers", h.embyManagementController.ListServers)
		embyAdmin.POST("/servers", h.embyManagementController.CreateServer)
		embyAdmin.PUT("/servers/:server_id", h.embyManagementController.UpdateServer)
		embyAdmin.DELETE("/servers/:server_id", h.embyManagementController.DeleteServer)
		embyAdmin.POST("/servers/:server_id/test", h.embyManagementController.CheckServer)
		embyAdmin.GET("/servers/:server_id/users", h.embyManagementController.ListUsers)
		embyAdmin.GET("/servers/:server_id/user-libraries", h.embyManagementController.ListUserLibraries)
		embyAdmin.POST("/servers/:server_id/users", h.embyManagementController.CreateUser)
		embyAdmin.PUT("/servers/:server_id/users/:user_id", h.embyManagementController.UpdateUser)
		embyAdmin.PUT("/servers/:server_id/users/:user_id/password", h.embyManagementController.SetUserPassword)
		embyAdmin.GET("/servers/:server_id/users/:user_id/avatar", h.embyManagementController.GetUserAvatar)
		embyAdmin.POST("/servers/:server_id/users/:user_id/avatar", h.embyManagementController.UploadUserAvatar)
		embyAdmin.DELETE("/servers/:server_id/users/:user_id", h.embyManagementController.DeleteUser)
		embyAdmin.GET("/servers/:server_id/libraries", h.embyManagementController.ListLibraries)
		embyAdmin.GET("/servers/:server_id/scheduled-tasks", h.embyManagementController.ListScheduledTasks)
		embyAdmin.PUT("/servers/:server_id/scheduled-tasks/:task_id/triggers", h.embyManagementController.UpdateScheduledTaskTriggers)
		embyAdmin.POST("/servers/:server_id/scheduled-tasks/:task_id/run", h.embyManagementController.StartScheduledTask)
		embyAdmin.GET("/servers/:server_id/libraries/:library_id/cover", h.embyManagementController.GetLibraryCover)
		embyAdmin.POST("/servers/:server_id/libraries", h.embyManagementController.CreateLibrary)
		embyAdmin.PUT("/servers/:server_id/libraries/:library_id", h.embyManagementController.UpdateLibrary)
		embyAdmin.DELETE("/servers/:server_id/libraries/:library_id", h.embyManagementController.DeleteLibrary)
		embyAdmin.POST("/servers/:server_id/libraries/refresh-all", h.embyManagementController.RefreshAllLibraries)
		embyAdmin.POST("/servers/:server_id/libraries/:library_id/refresh", h.embyManagementController.RefreshLibrary)
		embyAdmin.POST("/servers/:server_id/libraries/:library_id/cover", h.embyManagementController.UploadLibraryCover)
		embyAdmin.POST("/servers/:server_id/libraries/:library_id/cover/generate", h.embyManagementController.GenerateLibraryCover)
		embyAdmin.POST("/servers/:server_id/libraries/:library_id/cover/apply", h.embyManagementController.ApplyLibraryCover)
		embyAdmin.GET("/cover-previews/:task_id", h.embyManagementController.GetCoverPreview)
		embyAdmin.GET("/servers/:server_id/plugin/strm-assistant", h.embyManagementController.GetPluginStatus)
		embyAdmin.POST("/servers/:server_id/plugin/strm-assistant/tasks", h.embyManagementController.RunPluginTask)
		embyAdmin.GET("/cover-ai/config", h.embyManagementController.GetAIConfig)
		embyAdmin.PUT("/cover-ai/config", h.embyManagementController.SaveAIConfig)
		embyAdmin.PUT("/servers/:server_id/media-sources/:source_id", h.embyManagementController.BindMediaSource)
		embyAdmin.GET("/servers/:server_id/monitor/overview", h.embyMonitorController.GetOverview)
		embyAdmin.GET("/servers/:server_id/monitor/rankings/:dimension", h.embyMonitorController.GetRankings)
		embyAdmin.GET("/servers/:server_id/monitor/heatmap", h.embyMonitorController.GetHeatmap)
		embyAdmin.GET("/servers/:server_id/monitor/recent-items", h.embyMonitorController.GetRecentItems)
		embyAdmin.GET("/servers/:server_id/monitor/items/:item_id/image", h.embyMonitorController.GetItemImage)

		// ========== 日志查看 ==========
		auth.GET("/logs", h.adminOnly, h.logController.GetFileList)
		auth.GET("/playback-records", h.playbackRecordController.List)
		auth.GET("/logs/:filename", h.adminOnly, h.logController.GetFileContent)
		auth.GET("/logs/config", h.adminOnly, h.logController.GetConfig)
		auth.PUT("/logs/config", h.adminOnly, h.logController.UpdateConfig)

		// ========== 115分享转存 ==========
		auth.POST("/v1/resource/115-share/parse", h.resourceController.Parse)
		auth.GET("/v1/resource/115-share/files", h.resourceController.GetFiles)
		auth.POST("/v1/resource/115-share/transfer", h.resourceController.SubmitTransfer)
		auth.GET("/v1/resource/115-share/transfer/:taskId", h.resourceController.GetProgress)
		auth.POST("/v1/resource/115-share/transfer/:taskId/cancel", h.resourceController.CancelTransfer)
		auth.POST("/v1/resource/115-share/transfer/:taskId/retry", h.resourceController.RetryTransfer)

		// ========== 115云下载（离线下载） ==========
		auth.POST("/v1/resource/115-offline/submit", h.offlineDownloadController.Submit)
		auth.GET("/v1/resource/115-offline/tasks", h.offlineDownloadController.List)
		auth.DELETE("/v1/resource/115-offline/tasks/:id", h.offlineDownloadController.Delete)
	}

}
