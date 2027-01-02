package app

import (
	"context"
	"easy-strm/internal/applog"
	"easy-strm/internal/config"
	"easy-strm/internal/netproxy"
	"easy-strm/internal/store"
	"fmt"
	"time"

	"github.com/gin-gonic/gin"

	"easy-strm/internal/controller"
	"easy-strm/internal/dao"
	"easy-strm/internal/domain"
	pkglogger "easy-strm/internal/pkg/logger"
	"easy-strm/internal/service"
)

var _ service.ShareStrmPlaybackRevisionReader = (*dao.ShareRecordDAO)(nil)

// SetupProtectedRoutes 装配业务服务并注册需要认证的路由组；返回需要在退出时关闭的 Emby 反代服务。
func SetupProtectedRoutes(r *gin.Engine, deps Deps) *service.EmbyProxyService {
	cfg, client, sched := deps.Config, deps.Client, deps.Scheduler
	// 初始化 DAO（DAO层已在main.go中初始化）

	mediaSourceDAO := dao.NewMediaSourceDAO()
	cloud115DAO := dao.NewCloud115DAO()
	notificationConfigDAO := dao.NewNotificationConfigDAO()
	tmdbCacheDAO := dao.NewTmdbCacheDAO()
	renamePresetDAO := dao.NewRenamePresetDAO()
	mediaCategoryDAO := dao.NewMediaCategoryDAO()
	systemConfigDAO := dao.NewSystemConfigDAO()
	mediaFileCacheDAO := dao.NewMediaFileCacheDAO()
	strmConfigDAO := dao.NewStrmConfigDAO()
	strmFileDAO := dao.NewStrmFileDAO()
	cronTaskDAO := dao.NewCronTaskDAO()

	// 初始化 Service
	mediaSourceService := service.NewMediaSourceService(mediaSourceDAO, cloud115DAO)
	cloud115Service := service.NewCloud115Service(cloud115DAO)
	fileOperationService := service.NewFileOperationService(mediaSourceService, cloud115DAO, client)
	notificationHTTPClient := netproxy.NewHTTPClient(15 * time.Second)
	notificationService := service.NewNotificationService(notificationConfigDAO, notificationHTTPClient)
	notificationConfigService := service.NewNotificationConfigService(notificationConfigDAO)
	tmdbAPIKey := ""
	if apiKeyConfig, err := store.GetSystemConfigByKey("tmdb_api_key"); err == nil {
		tmdbAPIKey = apiKeyConfig.ConfigVal
	}
	tmdbService := service.NewTmdbService(tmdbAPIKey, tmdbCacheDAO)
	service.SetTmdbRateLimit(config.Get().TMDB.RateLimit)
	tmdbService.SetHTTPClient(netproxy.NewHTTPClient(10 * time.Second))
	metatubeURL, metatubeToken := "", ""
	if cfg, err := store.GetSystemConfigByKey("metatube_url"); err == nil && cfg != nil {
		metatubeURL = cfg.ConfigVal
	}
	if cfg, err := store.GetSystemConfigByKey("metatube_token"); err == nil && cfg != nil {
		metatubeToken = cfg.ConfigVal
	}
	adultContentEnabled := false
	if cfg, err := store.GetSystemConfigByKey("adult_content_enabled"); err == nil && cfg != nil {
		adultContentEnabled = cfg.ConfigVal == "true" || cfg.ConfigVal == "1"
	}
	tmdbService.SetAdultContentEnabled(adultContentEnabled)
	if adultContentEnabled {
		tmdbService.SetMetaTubeConfig(metatubeURL, metatubeToken)
	}
	if cfg, err := store.GetSystemConfigByKey("metatube_enabled"); err == nil && cfg != nil {
		tmdbService.SetMetaTubeDefaultEnabled(cfg.ConfigVal == "true" || cfg.ConfigVal == "1")
	}
	renameService := service.NewRenameService(mediaSourceService, tmdbService, renamePresetDAO, systemConfigDAO)
	scrapeService := service.NewScrapeService(tmdbCacheDAO, mediaFileCacheDAO, mediaSourceDAO, systemConfigDAO, tmdbService)
	organizeService := service.NewOrganizeService(mediaSourceService, tmdbService, renameService, fileOperationService, mediaCategoryDAO, cloud115DAO, systemConfigDAO, scrapeService, client, dao.GetGlobalRedisClient())
	strmService := service.NewStrmService(strmConfigDAO, strmFileDAO, cronTaskDAO)
	strmService.SetScheduler(sched.Cron())
	// 整理成功（手动/自动/转存后整理）后自动为目标所在的 STRM 输出生成 STRM，不依赖整理结果弹窗按钮。
	organizeService.SetPostOrganizeSuccessHook(sched.OrganizeSucceeded)
	cronService := sched.Cron()
	taskService := deps.Tasks
	taskService.RecoverInterruptedTasks()
	fileManagerService := service.NewFileManagerService(mediaSourceDAO, cloud115DAO, client, taskService)
	dashboardService := service.NewDashboardService(
		cloud115DAO,
		mediaSourceDAO,
		strmFileDAO,
		dao.NewTaskRedisDAOWithGlobal(),
		client,
		dao.NewAccountQuotaCache(dao.GetGlobalRedisClient()),
	)
	authService := service.NewAuthService(dao.NewUserDAO(), cfg.JWTSecret)
	watchService := service.NewWatchService(mediaSourceService, organizeService, cloud115DAO, client, taskService)
	embyServerDAO := dao.NewEmbyServerDAO(dao.DB)
	embyService := service.NewEmbyService(systemConfigDAO, embyServerDAO, netproxy.NewHTTPClient(15*time.Second))
	embyProxyService, proxyConfigErr := service.NewEmbyProxyServiceWithConfig(embyServerDAO, netproxy.NewHTTPClient(30*time.Second), cfg.EmbyProxy, 80, 8082)
	if proxyConfigErr != nil {
		panic(proxyConfigErr.Error())
	}
	// STRM 指向本服务公网地址时，代理在本机回环取链后直接 302 到 115，省掉客户端经 CDN 的第二跳。
	if err := embyProxyService.SetLocalPlaybackOrigin(func() string { return config.Get().ServerURL }, "http://127.0.0.1"+ListenAddr); err != nil {
		panic(err.Error())
	}
	if err := embyProxyService.Start(); err != nil {
		pkglogger.Error("Emby 反代启动异常: %v", err)
	}
	embyManagementService := service.NewEmbyManagementService(embyServerDAO, taskService, systemConfigDAO, netproxy.NewHTTPClient(60*time.Second), embyProxyService)
	embyMonitorDAO := dao.NewEmbyMonitorDAO(dao.DB)
	embyMonitorService := service.NewEmbyMonitorService(embyServerDAO, embyMonitorDAO, netproxy.NewHTTPClient(30*time.Second), dao.GetGlobalRedisClient())
	embyMonitorCollector := service.NewEmbyMonitorCollector(embyMonitorService)
	cacheAdminService := service.NewCacheAdminService(dao.DB, dao.GetGlobalRedisClient())
	mediaCategoryService := service.NewMediaCategoryService(mediaCategoryDAO)
	systemConfigService := service.NewSystemConfigService(systemConfigDAO)
	aiRecognitionService := service.NewAIRecognitionService(systemConfigDAO, netproxy.NewHTTPClient(45*time.Second))
	tmdbService.SetAIRecognitionService(aiRecognitionService)
	globalAPIService := service.NewGlobalAPIService(systemConfigDAO)
	tmdbService.SetFilenameRecognitionRuleStore(systemConfigDAO)
	telegramBotService := service.NewTelegramBotService(notificationConfigService, dashboardService, taskService, cronService, embyService, notificationHTTPClient)
	notificationTaskScopeService := service.NewNotificationTaskScopeService(systemConfigDAO, cronTaskDAO)
	notificationEventMonitor := service.NewNotificationEventMonitor(notificationConfigService, notificationService, dao.NewTaskRedisDAOWithGlobal(), cloud115DAO, dao.GetGlobalRedisClient(), notificationTaskScopeService)

	// --- 分享转存服务初始化 ---
	shareTransferTaskDAO := dao.NewTaskRedisDAOWithGlobal()
	shareTransferLogDAO := dao.NewShareTransferLogDAO(dao.DB)
	// 注入自动整理（OrganizeService 满足 PostTransferOrganizer）、刮削适配器（本地真实 / 115 降级）与媒体源服务
	shareTransferService := service.NewShareTransferService(
		client,
		shareTransferTaskDAO,
		shareTransferLogDAO,
		cloud115DAO,
		organizeService,
		service.NewLocalScraper(scrapeService),
		service.NewCloud115Scraper(scrapeService, client),
		mediaSourceService,
	)
	resourceController := controller.NewResourceController(shareTransferService)

	// --- 115云下载（离线下载）服务初始化 ---
	offlineDownloadDAO := dao.NewOfflineDownloadTaskDAO(dao.DB)
	offlineDownloadService := service.NewOfflineDownloadService(client, dao.NewTaskRedisDAOWithGlobal(), offlineDownloadDAO, cloud115DAO)
	offlineDownloadController := controller.NewOfflineDownloadController(offlineDownloadService)
	resourceMessageService := service.NewTelegramResourceService(shareTransferService, offlineDownloadService, cloud115DAO)
	telegramBotService.SetResourceService(resourceMessageService)

	// --- 初始化 Controller ---
	mediaSourceController := controller.NewMediaSourceController(mediaSourceService, cloud115Service, watchService, client)
	fileOperationController := controller.NewFileOperationController(fileOperationService, mediaSourceService)
	fileManagerController := controller.NewFileManagerController(fileManagerService)
	organizeController := controller.NewOrganizeController(organizeService)
	organizeController.SetTaskService(taskService)
	tmdbController := controller.NewTmdbController(tmdbService)
	shareRecordService := service.NewShareRecordService(dao.NewShareRecordDAO(dao.DB), tmdbService, taskService, shareTransferService)
	shareRecordService.SetTaskSettingsStore(systemConfigDAO)
	shareRecordService.SetOperationStore(dao.NewShareOperationDAO(dao.DB))
	mcpController := controller.NewMCPControllerWithDependencies(controller.MCPDependencies{API: globalAPIService, Tasks: taskService, Dashboard: dashboardService, MediaSources: mediaSourceService, FileManager: fileManagerService, TMDB: tmdbService, Rename: renameService, Organize: organizeService, STRM: strmService, Cloud115: cloud115Service, Cron: cronService, Emby: embyService, Categories: mediaCategoryService, Settings: systemConfigService, ShareRecordService: shareRecordService})
	shareRecordController := controller.NewShareRecordController(shareRecordService)
	shareStrmStore := dao.NewShareRecordDAO(dao.DB)
	shareStrmService := service.NewShareStrmService(shareStrmStore, systemConfigDAO, client, tmdbService, organizeService, taskService, mediaCategoryDAO.GetAll, cloud115DAO.GetByID, func(pick string, accountID int, cookie, ua string) (string, error) {
		link, err := client.GetFileDirectLink(0, pick, accountID, cookie, ua)
		if err != nil {
			return "", err
		}
		if link == nil {
			return "", fmt.Errorf("115返回空直链")
		}
		return link.Url.Url, nil
	})
	shareStrmService.SetStrm115ServerURL(func() string { return config.Get().ServerURL })
	shareStrmService.SetPlaybackClient(func(ctx context.Context) service.Cloud115Client { return client.WithPlaybackContext(ctx) })
	shareStrmService.SetPlaybackAccountReader(cloud115DAO.GetByIDContext)
	shareStrmService.SetPlaybackRevisionReader(shareStrmStore)
	shareStrmService.SetPlaybackLinks(sharedPlaybackLinks)
	shareStrmService.SetNextPlaybackEntries(shareStrmStore.NextStrmEntryCandidates)
	shareStrmService.SetPlaybackDirectLink(func(ctx context.Context, pick string, _ int, cookie, ua string) (string, error) {
		link, err := client.GetFileDirectLinkContext(ctx, pick, cookie, ua)
		if err != nil {
			return "", err
		}
		if link == nil {
			return "", fmt.Errorf("115返回空直链")
		}
		return link.Url.Url, nil
	})
	shareStrmController := controller.NewShareStrmController(shareStrmService)
	configureSubtitleSync(client, cloud115DAO, systemConfigDAO)
	shareRecordService.SetAutoStrmExportContext(shareStrmService.StartAutoExportContext)
	shareRecordService.SetStrmDeleteGuard(shareStrmService)
	if err := shareRecordService.RecoverOperations(context.Background()); err != nil {
		panic(fmt.Errorf("恢复分享操作队列失败: %w", err))
	}
	playbackRecordService := service.NewPlaybackRecordService(dao.NewPlaybackRecordDAO(store.Redis()))
	playbackRecordService.SetPosterResolver(tmdbService.ResolvePlaybackMoviePoster)
	shareStrmController.SetRecordPlayback(playbackRecordService.RecordShare)
	shareStrmService.SetCategoryContextReader(mediaCategoryDAO.GetAllContext)
	shareStrmService.SetExportDatabase(dao.DB)
	sched.RegisterShareStrmHandlers(shareStrmService)
	r.GET("/share-strm/:id", shareStrmController.Playback)
	r.HEAD("/share-strm/:id", shareStrmController.Playback)
	mediaCategoryController := controller.NewMediaCategoryController(mediaCategoryService)
	scrapeController := controller.NewScrapeController(scrapeService, organizeService)
	strmController := controller.NewStrmController(strmService)
	cloud115Controller := controller.NewCloud115Controller(cloud115Service)
	settingsController := controller.NewSettingsController(systemConfigService)
	settingsController.SetTmdbService(tmdbService)
	aiRecognitionController := controller.NewAIRecognitionController(aiRecognitionService)
	globalAPIController := controller.NewGlobalAPIController(globalAPIService)
	cronController := controller.NewCronController(cronService, strmService, cloud115Service)
	logController := controller.NewLogController(systemConfigService)
	taskController := controller.NewTaskController(taskService)
	taskController.SetRetryStrmTask(retryStrmTask(taskService, sched, shareStrmService))
	networkController := controller.NewNetworkController()
	embyController := controller.NewEmbyController(embyService)
	embyManagementController := controller.NewEmbyManagementController(embyManagementService)
	embyMonitorController := controller.NewEmbyMonitorController(embyMonitorService)
	dashboardController := controller.NewDashboardController(dashboardService)
	dashboardController.SetPendingService(service.NewDashboardPendingService(service.NewDashboardPendingSourcesFromServices(taskService, shareRecordService, cloud115DAO, cronService)))
	cacheAdminController := controller.NewCacheAdminController(cacheAdminService)
	notificationController := controller.NewNotificationController(notificationConfigService, notificationService, telegramBotService)
	notificationController.SetTaskScopeService(notificationTaskScopeService)
	weComCallbackService := service.NewWeComCallbackService(
		notificationConfigService,
		notificationService,
		dashboardService,
		taskService,
		dao.GetGlobalRedisClient(),
	)
	weComCallbackService.SetResourceService(resourceMessageService)
	notificationController.SetWeComCallbackService(weComCallbackService)
	taskController.SetRetryAutoOrganizeTask(func(taskID string) error {
		return watchService.RetryAutoOrganizeTask(taskID)
	})
	taskController.SetRetryShareTransferTask(func(ctx context.Context, taskID string) (interface{}, error) {
		return shareTransferService.RetryTransfer(ctx, taskID)
	})
	taskController.SetRetryShareSyncTask(func(ctx context.Context, taskID string, task map[string]interface{}) (string, error) {
		return shareRecordService.RetryBatchSyncTaskContext(ctx, taskID, task)
	})
	telegramBotService.SetRetryTask(func(taskID string) error {
		return watchService.RetryAutoOrganizeTask(taskID)
	})

	// --- 注入 OrganizeController 的 Emby 刷新回调 ---
	organizeController.SetEmbyRefreshCallback(func(sourceID int) *service.EmbyLibraryRefreshResult {
		taskID, libraryID, err := embyManagementService.StartRefreshBySourceID(sourceID)
		if err != nil {
			return &service.EmbyLibraryRefreshResult{Success: false, Message: err.Error(), LibraryID: libraryID}
		}
		if taskID == "" {
			return nil
		}
		return &service.EmbyLibraryRefreshResult{Success: true, Message: "Emby 刷新任务已提交到任务中心", LibraryID: libraryID, TaskID: taskID}
	})

	injectStrmCallbacks(strmController, strmService, taskService, sched, cfg.ServerURL)

	injectCloud115Callbacks(cloud115Controller, client, cloud115DAO)

	// --- 注入 TaskController 回调依赖 ---
	taskController.SetGetAllTasks(func() (interface{}, error) {
		return taskService.GetAll()
	})

	networkController.SetRunNetworkProbe(runNetworkProbe)

	// --- 注入 CronController 回调依赖 ---
	cronController.SetScheduler(sched.Cron())
	runCronTask := sched.Execute
	cronController.SetExecuteCronTaskFn(runCronTask)
	telegramBotService.SetRunCronTask(runCronTask)
	if err := telegramBotService.Reload(); err != nil {
		pkglogger.Warn("Telegram bot is not running: %v", err)
	}
	notificationEventMonitor.Start()
	embyMonitorCollector.Start()

	// --- 注入 LogController 回调依赖 ---
	if applog.Initialized() {
		logController.SetLogDir(applog.Dir())
		logController.SetKeepDaysUpdater(applog.SetKeepDays)
	}
	logController.SetIsAdminChecker(currentUserIsAdmin)

	// --- 初始化 AuthController（用于 JWT 中间件和用户信息）---
	strmSignService := service.NewStrmSignService(systemConfigDAO, dao.NewStrmResignDAO(dao.DB), embyService)
	maintenanceController := controller.NewMaintenanceController(strmSignService, func(ids []int) (interface{}, error) {
		status, err := sched.StartBehaviorIndexRebuild(ids)
		return status, err
	}, func() interface{} { return sched.BehaviorIndexRebuildStatus() }, collectSystemStatus)
	authController := controller.NewAuthController(authService)
	authController.SetGlobalAPIService(globalAPIService)
	authController.SetJWTSecret(cfg.JWTSecret)
	injectAuthCallbacks(authController)
	authController.SetUpdatePassword(store.UpdateUserPassword)
	authController.SetPasswordSession(func(userID int) (string, error) {
		token, err := GenerateToken(userID, cfg.JWTSecret)
		if err != nil {
			return "", err
		}
		return token, store.SetToken(userID, token)
	}, store.GetPasswordEpoch, store.SetPasswordEpoch)
	adminOnly := controller.RequireRole(store.GetUserRole, domain.RoleAdmin, "仅管理员可以执行该操作")

	configSecretController := controller.NewConfigSecretController(service.NewConfigSecretService(systemConfigDAO, notificationConfigService, embyServerDAO, tmdbService.GetAPIKey, aiRecognitionService))
	strmOutputController := controller.NewStrmOutputController(strmService)
	selectionService := service.NewShareSelectionService(dao.NewShareRecordDAO(dao.DB))
	selectionService.SetImmediateExport(shareStrmService.StartWorkExportContext)
	selectionController := controller.NewShareSelectionController(selectionService)
	registerProtectedRoutes(r, &protectedHandlers{
		aiRecognitionController:   aiRecognitionController,
		authController:            authController,
		maintenanceController:     maintenanceController,
		cacheAdminController:      cacheAdminController,
		cloud115Controller:        cloud115Controller,
		configSecretController:    configSecretController,
		cronController:            cronController,
		dashboardController:       dashboardController,
		embyController:            embyController,
		embyManagementController:  embyManagementController,
		embyMonitorController:     embyMonitorController,
		fileManagerController:     fileManagerController,
		fileOperationController:   fileOperationController,
		globalAPIController:       globalAPIController,
		logController:             logController,
		mcpController:             mcpController,
		mediaCategoryController:   mediaCategoryController,
		mediaSourceController:     mediaSourceController,
		networkController:         networkController,
		notificationController:    notificationController,
		offlineDownloadController: offlineDownloadController,
		organizeController:        organizeController,
		playbackRecordController:  controller.NewPlaybackRecordController(playbackRecordService),
		resourceController:        resourceController,
		scrapeController:          scrapeController,
		selectionController:       selectionController,
		settingsController:        settingsController,
		shareRecordController:     shareRecordController,
		shareStrmController:       shareStrmController,
		strmController:            strmController,
		strmOutputController:      strmOutputController,
		taskController:            taskController,
		tmdbController:            tmdbController,
		adminOnly:                 adminOnly,
		generateFromOrganize:      generateStrmFromOrganize(mediaSourceService, strmService, strmController, taskService, sched),
		saveTmdbConfig:            saveTmdbConfig(tmdbService),
	})

	startBackgroundJobs(watchService)

	// 将正式注册的业务路由同步暴露为 MCP 工具，调用时仍经过原路由鉴权、参数校验和 Service。
	mcpController.RegisterBusinessRoutes(r, nil)
	return embyProxyService
}
