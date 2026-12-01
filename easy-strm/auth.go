package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	driver "github.com/SheltonZhu/115driver/pkg/driver"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"easy-strm/internal/controller"
	"easy-strm/internal/dao"
	"easy-strm/internal/domain"
	pkglogger "easy-strm/internal/pkg/logger"
	"easy-strm/internal/service"
)

var _ service.ShareStrmPlaybackRevisionReader = (*dao.ShareRecordDAO)(nil)

// SetupAuthProtectedRoutes 设置需要认证的路由组
func SetupAuthProtectedRoutes(r *gin.Engine, config *Config, client *Client) *service.EmbyProxyService {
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
	notificationHTTPClient := NewProxyAwareHTTPClient(15 * time.Second)
	notificationService := service.NewNotificationService(notificationConfigDAO, notificationHTTPClient)
	notificationConfigService := service.NewNotificationConfigService(notificationConfigDAO)
	tmdbAPIKey := ""
	if apiKeyConfig, err := GetSystemConfigByKey("tmdb_api_key"); err == nil {
		tmdbAPIKey = apiKeyConfig.ConfigVal
	}
	tmdbService := service.NewTmdbService(tmdbAPIKey, tmdbCacheDAO)
	tmdbService.SetHTTPClient(NewProxyAwareHTTPClient(10 * time.Second))
	metatubeURL, metatubeToken := "", ""
	if cfg, err := GetSystemConfigByKey("metatube_url"); err == nil && cfg != nil {
		metatubeURL = cfg.ConfigVal
	}
	if cfg, err := GetSystemConfigByKey("metatube_token"); err == nil && cfg != nil {
		metatubeToken = cfg.ConfigVal
	}
	adultContentEnabled := false
	if cfg, err := GetSystemConfigByKey("adult_content_enabled"); err == nil && cfg != nil {
		adultContentEnabled = cfg.ConfigVal == "true" || cfg.ConfigVal == "1"
	}
	tmdbService.SetAdultContentEnabled(adultContentEnabled)
	if adultContentEnabled {
		tmdbService.SetMetaTubeConfig(metatubeURL, metatubeToken)
	}
	if cfg, err := GetSystemConfigByKey("metatube_enabled"); err == nil && cfg != nil {
		tmdbService.SetMetaTubeDefaultEnabled(cfg.ConfigVal == "true" || cfg.ConfigVal == "1")
	}
	renameService := service.NewRenameService(mediaSourceService, tmdbService, renamePresetDAO, systemConfigDAO)
	scrapeService := service.NewScrapeService(tmdbCacheDAO, mediaFileCacheDAO, mediaSourceDAO, systemConfigDAO, tmdbService)
	organizeService := service.NewOrganizeService(mediaSourceService, tmdbService, renameService, fileOperationService, mediaCategoryDAO, cloud115DAO, systemConfigDAO, scrapeService, client, dao.GetGlobalRedisClient())
	strmService := service.NewStrmService(strmConfigDAO, strmFileDAO, cronTaskDAO)
	strmService.SetScheduler(scheduler)
	cronService := scheduler
	taskService := sharedTaskService()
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
	authService := service.NewAuthService(dao.NewUserDAO(), config.JWTSecret)
	watchService := service.NewWatchService(mediaSourceService, organizeService, cloud115DAO, client, taskService)
	embyService := service.NewEmbyService(systemConfigDAO, NewProxyAwareHTTPClient(15*time.Second))
	embyServerDAO := dao.NewEmbyServerDAO(dao.DB)
	embyProxyService, proxyConfigErr := service.NewEmbyProxyServiceWithConfig(embyServerDAO, NewProxyAwareHTTPClient(30*time.Second), config.EmbyProxy, 80, 8082)
	if proxyConfigErr != nil {
		panic(proxyConfigErr.Error())
	}
	if err := embyProxyService.Start(); err != nil {
		Error("Emby 反代启动异常: %v", err)
	}
	embyManagementService := service.NewEmbyManagementService(embyServerDAO, taskService, systemConfigDAO, NewProxyAwareHTTPClient(60*time.Second), embyProxyService)
	embyMonitorDAO := dao.NewEmbyMonitorDAO(dao.DB)
	embyMonitorService := service.NewEmbyMonitorService(embyServerDAO, embyMonitorDAO, NewProxyAwareHTTPClient(30*time.Second), dao.GetGlobalRedisClient())
	embyMonitorCollector := service.NewEmbyMonitorCollector(embyMonitorService)
	cacheAdminService := service.NewCacheAdminService(dao.DB, dao.GetGlobalRedisClient())
	mediaCategoryService := service.NewMediaCategoryService(mediaCategoryDAO)
	systemConfigService := service.NewSystemConfigService(systemConfigDAO)
	aiRecognitionService := service.NewAIRecognitionService(systemConfigDAO, NewProxyAwareHTTPClient(45*time.Second))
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
	shareStrmService.SetStrm115ServerURL(func() string { return GetConfig().ServerURL })
	shareStrmService.SetPlaybackClient(func(ctx context.Context) service.Cloud115Client { return client.WithPlaybackContext(ctx) })
	shareStrmService.SetPlaybackAccountReader(cloud115DAO.GetByIDContext)
	shareStrmService.SetPlaybackRevisionReader(shareStrmStore)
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
	shareRecordService.SetAutoStrmExportContext(shareStrmService.StartAutoExportContext)
	shareRecordService.SetStrmDeleteGuard(shareStrmService)
	if err := shareRecordService.RecoverOperations(context.Background()); err != nil {
		panic(fmt.Errorf("恢复分享操作队列失败: %w", err))
	}
	playbackRecordService := service.NewPlaybackRecordService(dao.NewPlaybackRecordDAO(redisClient))
	playbackRecordService.SetPosterResolver(tmdbService.ResolvePlaybackMoviePoster)
	shareStrmController.SetRecordPlayback(playbackRecordService.RecordShare)
	shareStrmService.SetCategoryContextReader(mediaCategoryDAO.GetAllContext)
	shareStrmService.SetExportDatabase(dao.DB)
	registerShareStrmCronHandlers(shareStrmService)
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
	taskController.SetRetryStrmTask(func(parent context.Context, id string, task map[string]interface{}) error {
		metadata, _ := task["metadata"].(map[string]interface{})
		configID := service.CronInt(metadata, "strm_config_id")
		share, _ := metadata["share_export"].(bool)
		if !share && configID == 0 {
			return fmt.Errorf("旧任务缺少执行配置，请从配置页面重新生成")
		}
		var cfg *StrmConfig
		var account *Cloud115
		var e error
		if !share {
			cfg, e = GetStrmConfigByID(configID)
			if e != nil {
				return e
			}
			if cfg == nil {
				return fmt.Errorf("配置不存在")
			}
			account, e = GetCloud115ByID(cfg.Cloud115Id)
			if e != nil {
				return e
			}
			if account == nil {
				return fmt.Errorf("账号不存在")
			}
		}
		if e = taskService.ResumeContext(parent, id); e != nil {
			return e
		}
		go func() {
			ctx, cancel := context.WithCancel(pkglogger.WithTaskID(context.WithoutCancel(parent), id))
			defer cancel()
			taskService.RegisterCancel(id, cancel)
			defer taskService.RemoveCancel(id)
			if e := taskService.UpdateStatusContext(ctx, id, "running"); e != nil {
				return
			}
			var runErr error
			if share {
				raw, _ := json.Marshal(metadata["export_query"])
				var q domain.ShareLibraryQuery
				runErr = json.Unmarshal(raw, &q)
				if runErr == nil {
					runErr = shareStrmService.RunExportQuery(ctx, id, q)
				}
			} else {
				_, runErr = RunFullStrmGenerate(cfg, account, id)
			}
			if taskService.IsCancelledContext(ctx, id) {
				return
			}
			if runErr != nil {
				taskService.SetErrorContext(ctx, id, runErr.Error())
			} else {
				taskService.UpdateStatusContext(ctx, id, "completed")
			}
		}()
		return nil
	})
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

	// --- 注入 StrmController 回调依赖 ---
	strmController.SetGetAllStrmConfig(func(sortField, sortOrder string) ([]*controller.StrmConfigDetail, error) {
		list, err := GetAllStrmConfig(sortField, sortOrder)
		if err != nil {
			return nil, err
		}
		result := make([]*controller.StrmConfigDetail, len(list))
		for i, cfg := range list {
			result[i] = convertStrmConfigToDetail(cfg)
		}
		return result, nil
	})
	strmController.SetGetStrmConfigByID(func(id int) (*controller.StrmConfigDetail, error) {
		cfg, err := GetStrmConfigByID(id)
		if err != nil {
			return nil, err
		}
		return convertStrmConfigToDetail(cfg), nil
	})
	strmController.SetCreateStrmConfig(func(cloud115Id int, netDiskPath, localPath, cron, extension, syncMode string, sourceAccount, targetAccount int, targetDirectory string, autoCleanup bool, cleanupThreshold int, cleanupPolicy string, maxConcurrency int, behaviorSyncEnabled bool, behaviorSyncInterval int) (*controller.StrmConfigDetail, error) {
		cfg, err := CreateStrmConfig(cloud115Id, netDiskPath, localPath, cron, extension, syncMode, sourceAccount, targetAccount, targetDirectory, autoCleanup, cleanupThreshold, cleanupPolicy, maxConcurrency, behaviorSyncEnabled, behaviorSyncInterval)
		if err != nil {
			return nil, err
		}
		return convertStrmConfigToDetail(cfg), nil
	})
	strmController.SetUpdateStrmConfig(func(id, cloud115Id int, netDiskPath, localPath, cron, extension, syncMode string, sourceAccount, targetAccount int, targetDirectory string, autoCleanup bool, cleanupThreshold int, cleanupPolicy string, maxConcurrency int, behaviorSyncEnabled bool, behaviorSyncInterval int) (*controller.StrmConfigDetail, error) {
		cfg, err := UpdateStrmConfig(id, cloud115Id, netDiskPath, localPath, cron, extension, syncMode, sourceAccount, targetAccount, targetDirectory, autoCleanup, cleanupThreshold, cleanupPolicy, maxConcurrency, behaviorSyncEnabled, behaviorSyncInterval)
		if err != nil {
			return nil, err
		}
		return convertStrmConfigToDetail(cfg), nil
	})
	strmController.SetDeleteStrmConfig(func(id int) error {
		return DeleteStrmConfig(id)
	})
	strmController.SetGetCloud115ByID(func(id int) (*controller.Cloud115AccountBrief, error) {
		cloud115, err := GetCloud115ByID(id)
		if err != nil {
			return nil, err
		}
		return convertCloud115ToBrief(cloud115), nil
	})
	strmController.SetCreateTask(func(taskID, taskType, taskName string) error {
		return taskService.Create(taskID, taskType, taskName)
	})
	strmController.SetUpdateTaskStatus(func(taskID, status string) error {
		taskService.UpdateStatus(taskID, status)
		return nil
	})
	strmController.SetSetTaskError(func(taskID, errMsg string) error {
		taskService.SetError(taskID, errMsg)
		return nil
	})
	strmController.SetRunFullStrmGenerate(func(strmConfig interface{}, cloud115 interface{}, taskID string) (interface{}, error) {
		// 类型断言：controller 类型 -> main 类型
		cfg := strmConfig.(*controller.StrmConfigDetail)
		acc := cloud115.(*controller.Cloud115AccountBrief)

		// 转换为 main 包类型以调用 RunFullStrmGenerate
		mainCfg := &StrmConfig{
			ClearBeforeGenerate: cfg.ClearBeforeGenerate,
			ID:                  cfg.ID,
			Cloud115Id:          cfg.Cloud115Id,
			NetDiskPath:         cfg.NetDiskPath,
			LocalPath:           cfg.LocalPath,
			Cron:                cfg.Cron,
			Extension:           cfg.Extension,
			SyncMode:            cfg.SyncMode,
			SourceAccount:       cfg.SourceAccount,
			TargetAccount:       cfg.TargetAccount,
			TargetDirectory:     cfg.TargetDirectory,
			AutoCleanup:         cfg.AutoCleanup,
			CleanupThreshold:    cfg.CleanupThreshold,
			CleanupPolicy:       cfg.CleanupPolicy,
			MaxConcurrency:      cfg.MaxConcurrency,
			CreateTime:          cfg.CreateTime,
			UpdateTime:          cfg.UpdateTime,
		}
		mainAcc := &Cloud115{
			ID:                acc.ID,
			Name:              acc.Name,
			Cookie:            acc.Cookie,
			RefreshToken:      acc.RefreshToken,
			AccessToken:       acc.AccessToken,
			ExpiresIn:         acc.ExpiresIn,
			TransferAccountID: acc.TransferAccountID,
			TransferDirectory: acc.TransferDirectory,
			AccountType:       acc.AccountType,
			Priority:          acc.Priority,
			Status:            acc.Status,
			TransferMethod:    acc.TransferMethod,
			AlistUrl:          acc.AlistUrl,
			AlistToken:        acc.AlistToken,
			CreateTime:        acc.CreateTime,
			UpdateTime:        acc.UpdateTime,
		}

		return RunFullStrmGenerate(mainCfg, mainAcc, taskID)
	})
	strmController.SetGetTaskByID(func(ctx context.Context, taskID string) (interface{}, error) {
		task, err := taskService.GetContext(ctx, taskID)
		if err != nil || task == nil {
			// 返回无类型 nil，控制器据此回 404
			return nil, err
		}
		return task, nil
	})
	strmController.SetServerURL(config.ServerURL)

	// --- 注入 Cloud115Controller 回调依赖 ---
	cloud115Controller.SetGetAllCloud115(func(sortField, sortOrder string) ([]*controller.Cloud115AccountBrief, error) {
		list, err := GetAllCloud115(sortField, sortOrder)
		if err != nil {
			return nil, err
		}
		result := make([]*controller.Cloud115AccountBrief, len(list))
		for i, acc := range list {
			result[i] = convertCloud115ToBrief(acc)
		}
		return result, nil
	})
	cloud115Controller.SetGetCloud115ByID(func(id int) (*controller.Cloud115AccountBrief, error) {
		cloud115, err := GetCloud115ByID(id)
		if err != nil {
			return nil, err
		}
		return convertCloud115ToBrief(cloud115), nil
	})
	cloud115Controller.SetCreateCloud115(func(name, cookie, cookieSource, refreshToken, accessToken string, expiresIn, transferAccountID int, transferDirectory string, accountType string, priority int, transferMethod string, alistUrl string, alistToken string) (*controller.Cloud115AccountBrief, error) {
		acc, err := CreateCloud115(name, cookie, cookieSource, refreshToken, accessToken, expiresIn, transferAccountID, transferDirectory, accountType, priority, transferMethod, alistUrl, alistToken)
		if err != nil {
			return nil, err
		}
		return convertCloud115ToBrief(acc), nil
	})
	cloud115Controller.SetUpdateCloud115(func(id int, name, cookie, cookieSource, refreshToken, accessToken string, expiresIn, transferAccountID int, transferDirectory string, accountType string, priority int, status string, transferMethod string, alistUrl string, alistToken string) (*controller.Cloud115AccountBrief, error) {
		acc, err := UpdateCloud115(id, name, cookie, cookieSource, refreshToken, accessToken, expiresIn, transferAccountID, transferDirectory, accountType, priority, status, transferMethod, alistUrl, alistToken)
		if err != nil {
			return nil, err
		}
		return convertCloud115ToBrief(acc), nil
	})
	cloud115Controller.SetDeleteCloud115(func(id int) error {
		return DeleteCloud115(id)
	})
	cloud115Controller.SetGetQRCode(func() (interface{}, error) {
		qrCodeResp, err := client.GetQRCode()
		if err != nil {
			return nil, err
		}
		// 返回与原 auth.go 内联处理器一致的格式
		return gin.H{
			"state":   true,
			"code":    0,
			"message": "success",
			"data": gin.H{
				"uid":    qrCodeResp.UID,
				"time":   qrCodeResp.Time,
				"qrcode": qrCodeResp.QrcodeContent,
				"sign":   qrCodeResp.Sign,
			},
			"error": "",
			"errno": 0,
		}, nil
	})
	cloud115Controller.SetCheckLoginStatus(func(session interface{}) (interface{}, error) {
		s := session.(map[string]string)
		timeVal := int64(0)
		fmt.Sscanf(s["time"], "%d", &timeVal)
		qrSession := &driver.QRCodeSession{
			UID:           s["uid"],
			Time:          timeVal,
			Sign:          s["sign"],
			QrcodeContent: "",
		}
		statusResp, err := client.CheckLoginStatus(qrSession)
		if err != nil {
			return nil, err
		}
		return gin.H{
			"state":   true,
			"code":    0,
			"message": "success",
			"data": gin.H{
				"status":  statusResp.Status,
				"msg":     statusResp.Msg,
				"version": statusResp.Version,
			},
		}, nil
	})
	cloud115Controller.SetQRCodeLogin(func(session interface{}, name string, cloudID int) (interface{}, error) {
		s := session.(map[string]interface{})
		qrSession := &driver.QRCodeSession{
			UID:           s["uid"].(string),
			Time:          s["time"].(int64),
			Sign:          s["sign"].(string),
			QrcodeContent: "",
		}
		cred, err := client.QRCodeLogin(qrSession)
		if err != nil {
			return nil, err
		}
		cookie := cred.Cookie()
		_, err = saveCloud115CookieLogin(name, cloudID, cookie, cloud115CookieSourceLabel("web"))
		if err != nil {
			return nil, err
		}
		return gin.H{
			"message": "115 account created successfully",
			"cookie":  cookie,
		}, nil
	})
	cloud115Controller.SetQRCodeLoginWithApp(func(session interface{}, app, name string, cloudID int) (interface{}, error) {
		s := session.(map[string]interface{})
		qrSession := &driver.QRCodeSession{
			UID:           s["uid"].(string),
			Time:          s["time"].(int64),
			Sign:          s["sign"].(string),
			QrcodeContent: "",
		}
		cred, err := client.QRCodeLoginWithApp(qrSession, driver.LoginApp(app))
		if err != nil {
			return nil, err
		}
		cookie := cred.Cookie()
		_, err = saveCloud115CookieLogin(name, cloudID, cookie, cloud115CookieSourceLabel(app))
		if err != nil {
			return nil, err
		}
		return gin.H{
			"message": "115 account created successfully",
			"cookie":  cookie,
		}, nil
	})
	cloud115Controller.SetGetOpenAPIQRCode(func() (interface{}, error) {
		session, err := client.GetOpenAPIQRCode()
		if err != nil {
			return nil, err
		}
		return gin.H{
			"state":   true,
			"code":    0,
			"message": "success",
			"data": gin.H{
				"qrcode_url": session.QRCodeUrl,
				"state":      session.State,
			},
		}, nil
	})
	cloud115Controller.SetCheckOpenAPILoginStatus(func(state string) (interface{}, error) {
		status, err := client.CheckOpenAPILoginStatus(state)
		if err != nil {
			return nil, err
		}
		return gin.H{
			"state":   true,
			"code":    0,
			"message": "success",
			"data":    gin.H{"status": status},
		}, nil
	})
	cloud115Controller.SetConfirmOpenAPILogin(func(state string) (interface{}, error) {
		token, err := client.ConfirmOpenAPILogin(state)
		if err != nil {
			return nil, err
		}
		name := "115账号"
		_, err = CreateCloud115(name, "", "", token.RefreshToken, token.AccessToken, token.ExpiresIn, 0, "", "resource", 5, "115driver", "", "")
		if err != nil {
			return nil, err
		}
		return gin.H{
			"message":       "115 account created successfully",
			"access_token":  token.AccessToken,
			"refresh_token": token.RefreshToken,
		}, nil
	})
	cloud115Controller.SetGetFileList(func(cid, showDir, offset, limit int, cloud115ID int, cookie string) (interface{}, error) {
		return client.GetFileList(cid, showDir, offset, limit, cloud115ID, cookie)
	})
	cloud115Controller.SetGetFileDirectLink(func(uid int, pickCode string, cloud115ID int, cookie string, userAgent string) (interface{}, error) {
		directLink, err := client.GetFileDirectLink(uid, pickCode, cloud115ID, cookie, userAgent)
		if err != nil {
			return nil, err
		}
		headers := make(map[string]string)
		for key, values := range directLink.Header {
			if len(values) > 0 {
				headers[key] = values[0]
			}
		}
		return gin.H{
			"state":   true,
			"code":    0,
			"message": "success",
			"data": gin.H{
				"url":      directLink.Url.Url,
				"size":     directLink.FileSize,
				"name":     directLink.FileName,
				"pickcode": directLink.PickCode,
				"headers":  headers,
			},
		}, nil
	})
	cloud115Controller.SetExportDirectoryTree(func(fileIds, target, cookie string) (interface{}, error) {
		return client.ExportDirectoryTree115(fileIds, target, cookie)
	})
	cloud115Controller.SetGetExportDirectoryTreeStatus(func(exportId, cookie string) (interface{}, error) {
		return client.GetExportDirectoryTreeStatus(exportId, cookie)
	})
	cloud115Controller.SetTestAccountCookie(func(cloud115ID int, cookie string) (interface{}, error) {
		// 获取账号信息
		account, err := cloud115DAO.GetByID(cloud115ID)
		if err != nil {
			return nil, fmt.Errorf("获取账号信息失败: %v", err)
		}
		fileList, err := client.GetFileList(0, 1, 0, 20, cloud115ID, cookie)
		if err != nil {
			return nil, err
		}
		return gin.H{
			"state": true,
			"data": gin.H{
				"id":         cloud115ID,
				"name":       account.Name,
				"file_count": fileList.Count,
			},
			"message": "账号测试成功",
		}, nil
	})

	// --- 注入 TaskController 回调依赖 ---
	taskController.SetGetAllTasks(func() (interface{}, error) {
		return taskService.GetAll()
	})

	// --- 注入 NetworkController 回调依赖 ---
	networkController.SetRunNetworkProbe(func(sites interface{}, timeout time.Duration) interface{} {
		probeSites := []NetworkProbeSite{
			{Name: "Telegram API", URL: "https://api.telegram.org"},
			{Name: "Telegram Web", URL: "https://t.me"},
			{Name: "GitHub", URL: "https://github.com"},
			{Name: "GitHub API", URL: "https://api.github.com"},
			{Name: "TMDB API", URL: "https://api.themoviedb.org/3/configuration"},
		}
		if sites != nil {
			raw, err := json.Marshal(sites)
			if err == nil {
				var customSites []NetworkProbeSite
				if unmarshalErr := json.Unmarshal(raw, &customSites); unmarshalErr == nil && len(customSites) > 0 {
					probeSites = customSites
				}
			}
		}
		return RunNetworkProbe(probeSites, timeout)
	})

	// --- 注入 CronController 回调依赖 ---
	if scheduler != nil {
		cronController.SetScheduler(scheduler)
	}
	runCronTask := func(task *domain.CronTask) {
		mainTask := &CronTask{
			ID:             task.ID,
			TaskName:       task.TaskName,
			TaskType:       task.TaskType,
			Cloud115ID:     task.Cloud115ID,
			StrmConfigID:   task.StrmConfigID,
			CronExpr:       task.CronExpr,
			Status:         task.Status,
			LastRunTime:    task.LastRunTime,
			NextRunTime:    task.NextRunTime,
			LastRunStatus:  task.LastRunStatus,
			LastRunMessage: task.LastRunMessage,
			CreateTime:     task.CreateTime,
			UpdateTime:     task.UpdateTime,
		}
		ExecuteCronTask(mainTask)
	}
	cronController.SetExecuteCronTaskFn(runCronTask)
	telegramBotService.SetRunCronTask(runCronTask)
	if err := telegramBotService.Reload(); err != nil {
		Warn("Telegram bot is not running: %v", err)
	}
	notificationEventMonitor.Start()
	embyMonitorCollector.Start()

	// --- 注入 LogController 回调依赖 ---
	if logger != nil {
		logController.SetLogDir(logger.logDir)
		logController.SetKeepDaysUpdater(func(days int) {
			if logger != nil {
				logger.keepDays.Store(int64(days))
			}
		})
	}
	logController.SetIsAdminChecker(func(ctx *gin.Context) (string, bool) {
		userID, exists := ctx.Get("userID")
		if !exists {
			return "", false
		}
		id, ok := userID.(int)
		if !ok {
			return "", false
		}
		user, err := GetUserByID(id)
		if err != nil {
			return "", false
		}
		return user.Name, user.Role == domain.RoleAdmin
	})

	// --- 初始化 AuthController（用于 JWT 中间件和用户信息）---
	authController := controller.NewAuthController(authService)
	authController.SetGlobalAPIService(globalAPIService)
	authController.SetJWTSecret(config.JWTSecret)
	authController.SetVerifyTokenAndReturnUserID(func(tokenString string, secret string) (int, error) {
		claims, err := VerifyToken(tokenString, secret)
		if err != nil {
			return 0, err
		}
		return claims.UserID, nil
	})
	authController.SetGetUserByName(func(name string) (*controller.UserInfo, error) {
		user, err := GetUserByName(name)
		if err != nil || user == nil {
			return nil, err
		}
		return &controller.UserInfo{ID: user.ID, Name: user.Name, Password: user.Password, Role: user.Role, CreateTime: user.CreateTime, UpdateTime: user.UpdateTime}, nil
	})
	authController.SetGetAPIKeyUser(func() (*controller.UserInfo, error) {
		user, err := GetFirstAdminUser()
		if err != nil {
			return nil, err
		}
		return &controller.UserInfo{ID: user.ID, Name: user.Name, Role: user.Role}, nil
	})
	authController.SetGetToken(func(userID int) (string, error) {
		return GetToken(userID)
	})
	authController.SetGetUserByID(func(id int) (*controller.UserInfo, error) {
		user, err := GetUserByID(id)
		if err != nil {
			return nil, err
		}
		return &controller.UserInfo{
			ID:         user.ID,
			Name:       user.Name,
			Password:   user.Password,
			Role:       user.Role,
			CreateTime: user.CreateTime,
			UpdateTime: user.UpdateTime,
		}, nil
	})
	adminOnly := controller.RequireRole(GetUserRole, domain.RoleAdmin, "仅管理员可以执行该操作")

	// 企业微信回调由平台签名校验，不能经过用户 JWT 中间件。
	r.POST("/mcp", mcpController.HandleMCP)
	r.GET("/notify/wecom/callback", notificationController.VerifyWeComCallback)
	r.POST("/notify/wecom/callback", notificationController.ReceiveWeComCallback)

	// 需要验证token的路由组
	auth := r.Group("/")
	auth.Use(authController.JWTMiddleware())
	configSecretController := controller.NewConfigSecretController(service.NewConfigSecretService(systemConfigDAO, notificationConfigService, embyServerDAO, tmdbService.GetAPIKey, aiRecognitionService))
	{
		auth.GET("/settings/secrets/:key", adminOnly, configSecretController.Get)
		// ========== Dashboard 数据概览 ==========
		auth.GET("/dashboard/stats", dashboardController.GetStats)
		auth.GET("/dashboard/overview", dashboardController.GetOverview)
		auth.GET("/dashboard/resource-monitor", dashboardController.GetResourceMonitor)
		auth.GET("/dashboard/trends/:kind", dashboardController.GetTrend)
		auth.GET("/dashboard/pending", dashboardController.GetPending)
		auth.GET("/cache/overview", cacheAdminController.GetOverview)
		auth.GET("/cache/details", cacheAdminController.GetDetails)
		auth.POST("/cache/clear", adminOnly, cacheAdminController.Clear)

		// ========== 用户信息 ==========
		auth.GET("/user/info", authController.GetUserInfo)

		// ========== 媒体分类管理 ==========
		auth.GET("/media/categories", mediaCategoryController.GetAll)
		auth.POST("/media/categories", mediaCategoryController.Create)
		auth.PUT("/media/categories/:id", mediaCategoryController.Update)
		auth.DELETE("/media/categories/:id", mediaCategoryController.Delete)

		// ========== 115 扫码登录 ==========
		auth.GET("/115/login/channels", cloud115Controller.GetLoginChannels)
		auth.GET("/115/qrcode", cloud115Controller.GetQRCode)
		auth.GET("/115/login/status", cloud115Controller.CheckLoginStatus)
		auth.POST("/115/login/confirm", cloud115Controller.ConfirmLogin)

		// ========== 115 Open API 扫码登录 ==========
		auth.GET("/115/open/qrcode", cloud115Controller.GetOpenAPIQRCode)
		auth.GET("/115/open/login/status", cloud115Controller.CheckOpenAPILoginStatus)
		auth.POST("/115/open/login/confirm", cloud115Controller.ConfirmOpenAPILogin)

		// ========== 115 云账号管理 ==========
		auth.GET("/cloud115", cloud115Controller.GetList)
		auth.GET("/cloud115/:id", cloud115Controller.GetByID)
		auth.POST("/cloud115", cloud115Controller.Create)
		auth.PUT("/cloud115/:id", cloud115Controller.Update)
		auth.DELETE("/cloud115/:id", cloud115Controller.Delete)
		auth.GET("/auth/cloud115/:id", cloud115Controller.TestAccountCookie)

		// ========== 115 文件操作 ==========
		auth.GET("/115/files", cloud115Controller.GetFileList)
		auth.GET("/115/direct-link", cloud115Controller.GetDirectLink)
		auth.POST("/115/export-dir", cloud115Controller.ExportDirectoryTree)
		auth.GET("/115/export-dir/status", cloud115Controller.GetExportDirectoryTreeStatus)

		// ========== 通知配置 ==========
		auth.GET("/notify/config", notificationController.GetAll)
		auth.GET("/notify/task-scope", notificationController.GetTaskScope)
		auth.PUT("/notify/task-scope", notificationController.UpdateTaskScope)
		auth.PUT("/notify/config", notificationController.Update)
		auth.DELETE("/notify/config/:channel", notificationController.Delete)
		auth.POST("/notify/test", notificationController.Test)
		auth.GET("/notify/telegram/config", notificationController.GetTelegramConfig)
		auth.PUT("/notify/telegram/config", notificationController.UpdateTelegramConfig)
		auth.GET("/notify/telegram/status", notificationController.GetTelegramStatus)
		auth.POST("/notify/telegram/test", notificationController.TestTelegram)
		auth.GET("/notify/wecom/config", notificationController.GetWeComConfig)
		auth.PUT("/notify/wecom/config", notificationController.UpdateWeComConfig)
		auth.POST("/notify/wecom/test", notificationController.TestWeCom)

		// ========== 系统配置 ==========
		auth.GET("/settings", settingsController.GetAll)
		auth.GET("/system-api/config", adminOnly, globalAPIController.GetConfig)
		auth.PUT("/system-api/config", adminOnly, globalAPIController.Update)
		auth.POST("/system-api/key/regenerate", adminOnly, globalAPIController.Regenerate)
		auth.GET("/settings/:key", settingsController.GetByKey)
		auth.PUT("/settings/:key", adminOnly, settingsController.UpdateByKey)
		auth.PUT("/settings", adminOnly, settingsController.BatchUpdate)
		auth.POST("/settings/mdc/test", settingsController.TestMDCConnection)
		auth.GET("/settings/ai-recognition", aiRecognitionController.Get)
		auth.PUT("/settings/ai-recognition", aiRecognitionController.Save)
		auth.POST("/settings/ai-recognition/models", aiRecognitionController.Models)
		auth.POST("/settings/ai-recognition/test", aiRecognitionController.Test)
		auth.POST("/settings/ai-recognition/assist", aiRecognitionController.Assist)

		// ========== 网络测试 ==========
		auth.GET("/network/test", networkController.NetworkTest)

		// ========== STRM 配置管理 ==========
		auth.GET("/strm/config", strmController.GetConfigList)
		auth.GET("/strm/config/:id", strmController.GetConfigByID)
		auth.POST("/strm/config", strmController.CreateConfig)
		auth.PUT("/strm/config/:id", strmController.UpdateConfig)
		auth.DELETE("/strm/config/:id", strmController.DeleteConfig)
		auth.POST("/strm/config/:id/generate/full", strmController.GenerateFull)
		auth.POST("/strm/config/:id/generate/incremental", strmController.GenerateIncremental)
		auth.GET("/strm/task/:task_id", strmController.GetTaskStatus)
		// 第 5 阶段：媒体源下的 STRM 输出（定时只在定时任务中配置）；生成沿用 /strm/config/:id/generate/full。
		strmOutputController := controller.NewStrmOutputController(strmService)
		auth.GET("/strm/outputs", strmOutputController.List)
		auth.POST("/strm/outputs", strmOutputController.Create)
		auth.PUT("/strm/outputs/:id", strmOutputController.Update)
		auth.PUT("/strm/outputs/:id/media-source", strmOutputController.SetMediaSource)
		auth.DELETE("/strm/outputs/:id", strmOutputController.Delete)
		auth.POST("/strm/outputs/:id/generate/full", strmController.GenerateFull)

		// ========== 任务管理 ==========
		auth.GET("/tasks", taskController.GetAll)
		auth.GET("/tasks/:task_id", taskController.Get)
		auth.GET("/tasks/unified", taskController.GetUnified)
		auth.GET("/tasks/types", taskController.GetTypes)
		auth.POST("/tasks/:task_id/cancel", taskController.Cancel)
		auth.POST("/tasks/:task_id/resume", taskController.Resume)
		auth.POST("/tasks/batch/cancel", taskController.BatchCancel)
		auth.POST("/tasks/batch/retry", taskController.BatchRetry)
		auth.POST("/tasks/cleanup", taskController.Cleanup)
		auth.GET("/scheduled-tasks", cronController.GetScheduledTasks)

		// ========== Cron 任务管理 ==========
		auth.GET("/cron/tasks", cronController.GetAll)
		auth.GET("/cron/handlers", cronController.Handlers)
		auth.GET("/cron/task/:id/runs", cronController.Runs)
		auth.POST("/cron/task", cronController.Create)
		auth.PUT("/cron/task/:id", cronController.Update)
		auth.DELETE("/cron/task/:id", cronController.Delete)
		auth.POST("/cron/task/:id/run", cronController.RunImmediately)
		auth.GET("/cron/task/:id/status", cronController.GetStatus)

		// ========== 媒体源管理 ==========
		auth.GET("/media/sources", mediaSourceController.GetList)
		auth.GET("/media/sources/:id", mediaSourceController.GetByID)
		auth.POST("/media/sources", mediaSourceController.Create)
		auth.PUT("/media/sources/:id", mediaSourceController.Update)
		auth.DELETE("/media/sources/:id", mediaSourceController.Delete)
		auth.GET("/media/files", mediaSourceController.GetFiles)
		auth.GET("/media/files/search", mediaSourceController.SearchFiles)

		// ========== 统一文件管理 ==========
		auth.GET("/file-manager/locations", fileManagerController.ListLocations)
		auth.GET("/file-manager/files", fileManagerController.Browse)
		auth.POST("/file-manager/transfers", fileManagerController.Transfer)
		auth.POST("/file-manager/delete", fileManagerController.Delete)

		// ========== 文件操作 ==========
		auth.POST("/media/files/move", fileOperationController.MoveFile)
		auth.POST("/media/files/copy", fileOperationController.CopyFile)
		auth.POST("/media/files/delete", fileOperationController.DeleteFile)
		auth.POST("/media/files/rename", fileOperationController.RenameFile)
		auth.POST("/media/files/batch", fileOperationController.BatchOperation)
		auth.GET("/media/files/preview", fileOperationController.GetFilePreview)

		// ========== 自动整理 ==========
		auth.POST("/media/organize/candidates", organizeController.ListOrganizeCandidates)
		auth.POST("/media/organize/candidates/async", organizeController.StartCandidateTaskAsync)
		auth.GET("/media/organize/candidates/status", organizeController.GetCandidateTaskStatus)
		auth.POST("/media/organize/preview", organizeController.PreviewOrganize)
		auth.POST("/media/organize/preview/async", organizeController.StartPreviewTaskAsync)
		auth.GET("/media/organize/preview/status", organizeController.GetPreviewTaskStatus)
		auth.POST("/media/organize/preview/check", organizeController.CheckRestorableTask)
		auth.POST("/media/organize/execute", organizeController.ExecuteOrganize)
		auth.POST("/media/organize/execute/async", organizeController.ExecuteOrganizeAsync)
		auth.POST("/media/organize/batch-identify", organizeController.BatchIdentify)
		auth.POST("/media/organize/batch-identify-directory", organizeController.BatchIdentifyDirectory)
		auth.POST("/media/organize/batch-rename-preview", organizeController.BatchRenamePreview)
		auth.POST("/media/organize/batch-rename-execute", organizeController.BatchRenameExecute)
		auth.POST("/media/organize/identify", organizeController.IdentifyFile)
		auth.POST("/media/organize/rename-preview", organizeController.PreviewRename)
		auth.POST("/media/organize/rename-execute", organizeController.ExecuteRename)
		auth.GET("/media/organize/presets", organizeController.GetRenamePresets)

		// ========== STRM 联动整理 ==========
		auth.POST("/strm/config/generate/from-organize", func(c *gin.Context) {
			Debug("Generate STRM from organize API called from %s", c.ClientIP())

			var req struct {
				SourceID     int      `json:"source_id" binding:"required"`
				TargetPaths  []string `json:"target_paths" binding:"required"`
				StrmConfigID int      `json:"strm_config_id"`
			}

			if err := c.ShouldBindJSON(&req); err != nil {
				Warn("Invalid generate STRM from organize request body from %s: %v", c.ClientIP(), err)
				JSON(c, http.StatusBadRequest, gin.H{"error": "无效的请求体"})
				return
			}

			if len(req.TargetPaths) == 0 {
				JSON(c, http.StatusBadRequest, gin.H{"error": "目标路径列表不能为空"})
				return
			}

			source, err := mediaSourceService.GetByID(req.SourceID)
			if err != nil {
				Error("Failed to get media source by ID %d: %v", req.SourceID, err)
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
					Error("Failed to find matching STRM config: %v", err)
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
				Info("Auto-matched STRM config ID %d for source %d", configID, req.SourceID)
			}

			strmConfig, err := GetStrmConfigByID(configID)
			if err != nil || strmConfig == nil {
				Error("STRM config not found: ID %d, err: %v", configID, err)
				JSON(c, http.StatusNotFound, gin.H{"error": "STRM配置不存在"})
				return
			}

			organizeTargetPath := source.OrganizeTargetPath
			if organizeTargetPath != "" {
				if err := strmController.UpdateNetDiskPath(configID, organizeTargetPath); err != nil {
					Warn("Failed to update STRM config net_disk_path: %v", err)
				}
			}

			cloud115, err := GetCloud115ByID(strmConfig.Cloud115Id)
			if err != nil || cloud115 == nil {
				Error("Cloud115 account not found: ID %d", strmConfig.Cloud115Id)
				JSON(c, http.StatusNotFound, gin.H{"error": "115账号不存在"})
				return
			}

			taskID := uuid.New().String()
			taskName := fmt.Sprintf("STRM生成(整理后) - %s", strmConfig.NetDiskPath)
			err = taskService.Create(taskID, string(domain.TaskTypeStrmGenerate), taskName)
			if err != nil {
				Error("Failed to create STRM generation task: %v", err)
				JSON(c, http.StatusInternalServerError, gin.H{"error": "创建任务失败"})
				return
			}

			capturedConfigID := configID
			capturedTaskID := taskID

			go func() {
				defer func() {
					if r := recover(); r != nil {
						Error("Panic in STRM generation from organize task: %v", r)
						taskService.SetError(capturedTaskID, fmt.Sprintf("Internal error: %v", r))
					}
				}()

				Info("Starting STRM generation from organize task %s for config ID %d", capturedTaskID, capturedConfigID)
				taskService.UpdateStatus(capturedTaskID, domain.TaskStatusRunning)

				result, err := RunOrganizeStrmGenerate(strmConfig, cloud115, capturedTaskID)
				if err != nil {
					Error("STRM generation from organize failed: %v", err)
					taskService.SetError(capturedTaskID, err.Error())
					return
				}

				taskService.UpdateStatus(capturedTaskID, domain.TaskStatusCompleted)
				Info("STRM generation from organize completed: task %s, %d files", capturedTaskID, result.Total)
			}()

			JSON(c, 200, gin.H{
				"message":        "STRM生成任务已创建",
				"task_id":        taskID,
				"strm_config_id": configID,
				"target_paths":   req.TargetPaths,
			})
		})

		// ========== TMDB API ==========
		auth.GET("/media/tmdb/search", tmdbController.Search)
		auth.POST("/media/tmdb/identify", tmdbController.Identify)
		auth.POST("/media/tmdb/auto-identify", tmdbController.AutoIdentify)
		auth.POST("/media/tmdb/assist-identify", tmdbController.AssistIdentify)
		auth.POST("/media/tmdb/parse-filename", tmdbController.ParseFilename)
		auth.GET("/media/tmdb/filename-rules", tmdbController.GetFilenameRecognitionRules)
		auth.PUT("/media/tmdb/filename-rules", tmdbController.UpdateFilenameRecognitionRules)
		auth.POST("/media/tmdb/filename-rules/reset", tmdbController.ResetFilenameRecognitionRules)
		auth.POST("/media/tmdb/batch-identify", tmdbController.BatchIdentify)
		auth.GET("/media/share-records", shareRecordController.List)
		auth.GET("/media/share-task-settings", shareRecordController.GetTaskSettings)
		auth.PUT("/media/share-task-settings", shareRecordController.SaveTaskSettings)
		auth.GET("/media/share-library", shareRecordController.Library)
		auth.GET("/media/share-library/options", shareRecordController.LibraryOptions)
		auth.GET("/media/share-library/sources", shareRecordController.LibrarySources)
		auth.GET("/media/share-library/tv-detail", shareRecordController.LibraryTVDetail)
		auth.GET("/media/share-library/tv-seasons", shareRecordController.LibraryTVSeason)
		auth.GET("/emby/playback-links", embyManagementController.PlaybackLinks)
		auth.POST("/media/share-library/enrich", shareRecordController.EnrichLibrary)
		auth.GET("/media/share-library/strm/settings", shareStrmController.Settings)
		selectionService := service.NewShareSelectionService(dao.NewShareRecordDAO(dao.DB))
		selectionService.SetImmediateExport(shareStrmService.StartWorkExportContext)
		selectionController := controller.NewShareSelectionController(selectionService)
		auth.GET("/media/share-library/strm/selections", selectionController.List)
		auth.GET("/media/share-library/strm/selections/detail", selectionController.Detail)
		auth.PUT("/media/share-library/strm/selections", selectionController.Change)
		auth.POST("/media/share-library/strm/selections/refresh", selectionController.Refresh)
		auth.POST("/media/share-library/strm/selections/apply", selectionController.Apply)
		auth.PUT("/media/share-library/strm/settings", shareStrmController.SaveSettings)
		auth.POST("/media/share-library/strm/export", shareStrmController.Export)
		auth.POST("/media/share-library/strm/baseline/adopt", shareStrmController.AdoptBaseline)
		auth.POST("/media/share-records", shareRecordController.Create)
		auth.POST("/media/share-records/parse", shareRecordController.ParseImport)
		auth.DELETE("/media/share-records/media", shareRecordController.ClearAllMedia)
		auth.POST("/media/share-records/batch-clear", shareRecordController.ClearSelectedMedia)
		auth.POST("/media/share-records/batch-delete", shareRecordController.BatchDelete)
		auth.PUT("/media/share-records/:id", shareRecordController.Update)
		auth.DELETE("/media/share-records/:id", shareRecordController.Delete)
		auth.GET("/media/share-records/:id/media", shareRecordController.ListMedia)
		auth.GET("/media/share-records/:id/files", shareRecordController.ListFiles)
		auth.GET("/media/share-review", shareRecordController.ListReviewItems)
		auth.GET("/media/share-summary", shareRecordController.Summary)
		auth.DELETE("/media/share-records/:id/media", shareRecordController.ClearMedia)
		auth.POST("/media/share-records/:id/media", shareRecordController.AddMedia)
		auth.POST("/media/share-records/:id/identify", shareRecordController.IdentifyRecord)
		auth.POST("/media/share-records/:id/sync", shareRecordController.SyncRecord)
		auth.DELETE("/media/share-records/:id/media/:mediaId", shareRecordController.DeleteMedia)
		auth.POST("/media/share-records/media/:mediaId/identify", shareRecordController.Identify)
		auth.POST("/media/share-records/media/:mediaId/manual-identify", shareRecordController.ManualIdentify)
		auth.POST("/media/share-records/batch-identify", shareRecordController.Batch)
		auth.POST("/media/share-records/batch-sync", shareRecordController.BatchSync)
		auth.GET("/media/tmdb/movie/:id", tmdbController.GetMovieDetail)
		auth.GET("/media/tmdb/tv/:id", tmdbController.GetTVDetail)
		auth.GET("/media/tmdb/config", tmdbController.GetConfig)
		auth.POST("/media/tmdb/config", func(c *gin.Context) {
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
				_, err := UpsertSystemConfig("tmdb_api_key", req.APIKey)
				if err != nil {
					Error("Failed to save tmdb_api_key to database: %v", err)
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

			Info("TMDB API Key updated successfully")
			JSON(c, 200, gin.H{"message": "API Key 更新成功"})
		})

		// ========== NFO 刮削 ==========
		auth.POST("/media/scrape/file", scrapeController.ScrapeFile)
		auth.POST("/media/scrape/files", scrapeController.ScrapeFiles)
		auth.POST("/media/scrape/directory", scrapeController.ScrapeDirectory)

		// ========== Emby 集成 ==========
		auth.GET("/emby/status", embyController.GetStatus)
		auth.GET("/emby/libraries", embyController.GetLibraries)
		auth.POST("/emby/refresh", embyController.Refresh)

		// ========== Emby 多实例管理 ==========
		embyAdmin := auth.Group("/emby")
		embyAdmin.Use(controller.RequireRole(GetUserRole, domain.RoleAdmin, "仅管理员可以访问 Emby 管理"))
		embyAdmin.GET("/secrets/:key", configSecretController.GetEmby)
		embyAdmin.GET("/servers", embyManagementController.ListServers)
		embyAdmin.POST("/servers", embyManagementController.CreateServer)
		embyAdmin.PUT("/servers/:server_id", embyManagementController.UpdateServer)
		embyAdmin.DELETE("/servers/:server_id", embyManagementController.DeleteServer)
		embyAdmin.POST("/servers/:server_id/test", embyManagementController.CheckServer)
		embyAdmin.GET("/servers/:server_id/users", embyManagementController.ListUsers)
		embyAdmin.GET("/servers/:server_id/user-libraries", embyManagementController.ListUserLibraries)
		embyAdmin.POST("/servers/:server_id/users", embyManagementController.CreateUser)
		embyAdmin.PUT("/servers/:server_id/users/:user_id", embyManagementController.UpdateUser)
		embyAdmin.PUT("/servers/:server_id/users/:user_id/password", embyManagementController.SetUserPassword)
		embyAdmin.GET("/servers/:server_id/users/:user_id/avatar", embyManagementController.GetUserAvatar)
		embyAdmin.POST("/servers/:server_id/users/:user_id/avatar", embyManagementController.UploadUserAvatar)
		embyAdmin.DELETE("/servers/:server_id/users/:user_id", embyManagementController.DeleteUser)
		embyAdmin.GET("/servers/:server_id/libraries", embyManagementController.ListLibraries)
		embyAdmin.GET("/servers/:server_id/scheduled-tasks", embyManagementController.ListScheduledTasks)
		embyAdmin.PUT("/servers/:server_id/scheduled-tasks/:task_id/triggers", embyManagementController.UpdateScheduledTaskTriggers)
		embyAdmin.POST("/servers/:server_id/scheduled-tasks/:task_id/run", embyManagementController.StartScheduledTask)
		embyAdmin.GET("/servers/:server_id/libraries/:library_id/cover", embyManagementController.GetLibraryCover)
		embyAdmin.POST("/servers/:server_id/libraries", embyManagementController.CreateLibrary)
		embyAdmin.PUT("/servers/:server_id/libraries/:library_id", embyManagementController.UpdateLibrary)
		embyAdmin.DELETE("/servers/:server_id/libraries/:library_id", embyManagementController.DeleteLibrary)
		embyAdmin.POST("/servers/:server_id/libraries/refresh-all", embyManagementController.RefreshAllLibraries)
		embyAdmin.POST("/servers/:server_id/libraries/:library_id/refresh", embyManagementController.RefreshLibrary)
		embyAdmin.POST("/servers/:server_id/libraries/:library_id/cover", embyManagementController.UploadLibraryCover)
		embyAdmin.POST("/servers/:server_id/libraries/:library_id/cover/generate", embyManagementController.GenerateLibraryCover)
		embyAdmin.POST("/servers/:server_id/libraries/:library_id/cover/apply", embyManagementController.ApplyLibraryCover)
		embyAdmin.GET("/cover-previews/:task_id", embyManagementController.GetCoverPreview)
		embyAdmin.GET("/servers/:server_id/plugin/strm-assistant", embyManagementController.GetPluginStatus)
		embyAdmin.POST("/servers/:server_id/plugin/strm-assistant/tasks", embyManagementController.RunPluginTask)
		embyAdmin.GET("/cover-ai/config", embyManagementController.GetAIConfig)
		embyAdmin.PUT("/cover-ai/config", embyManagementController.SaveAIConfig)
		embyAdmin.PUT("/servers/:server_id/media-sources/:source_id", embyManagementController.BindMediaSource)
		embyAdmin.GET("/servers/:server_id/monitor/overview", embyMonitorController.GetOverview)
		embyAdmin.GET("/servers/:server_id/monitor/rankings/:dimension", embyMonitorController.GetRankings)
		embyAdmin.GET("/servers/:server_id/monitor/heatmap", embyMonitorController.GetHeatmap)
		embyAdmin.GET("/servers/:server_id/monitor/recent-items", embyMonitorController.GetRecentItems)
		embyAdmin.GET("/servers/:server_id/monitor/items/:item_id/image", embyMonitorController.GetItemImage)

		// ========== 日志查看 ==========
		auth.GET("/logs", adminOnly, logController.GetFileList)
		auth.GET("/playback-records", controller.NewPlaybackRecordController(playbackRecordService).List)
		auth.GET("/logs/:filename", adminOnly, logController.GetFileContent)
		auth.GET("/logs/config", adminOnly, logController.GetConfig)
		auth.PUT("/logs/config", adminOnly, logController.UpdateConfig)

		// ========== 115分享转存 ==========
		auth.POST("/v1/resource/115-share/parse", resourceController.Parse)
		auth.GET("/v1/resource/115-share/files", resourceController.GetFiles)
		auth.POST("/v1/resource/115-share/transfer", resourceController.SubmitTransfer)
		auth.GET("/v1/resource/115-share/transfer/:taskId", resourceController.GetProgress)
		auth.POST("/v1/resource/115-share/transfer/:taskId/cancel", resourceController.CancelTransfer)
		auth.POST("/v1/resource/115-share/transfer/:taskId/retry", resourceController.RetryTransfer)

		// ========== 115云下载（离线下载） ==========
		auth.POST("/v1/resource/115-offline/submit", offlineDownloadController.Submit)
		auth.GET("/v1/resource/115-offline/tasks", offlineDownloadController.List)
		auth.DELETE("/v1/resource/115-offline/tasks/:id", offlineDownloadController.Delete)
	}

	// 启动文件监控服务（异步，不阻塞主流程）
	go func() {
		Debug("Starting WatchService")
		watchService.StartAll()
	}()

	// 启动识别缓存清理任务（每天凌晨3点执行）
	go func() {
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		for {
			now := time.Now()
			nextRun := time.Date(now.Year(), now.Month(), now.Day(), 3, 0, 0, 0, now.Location())
			if nextRun.Before(now) {
				nextRun = nextRun.Add(24 * time.Hour)
			}
			select {
			case <-ticker.C:
				// 执行清理
				deleted, err := dao.NewIdentifyCacheDAO().DeleteOlderThan(30)
				if err != nil {
					Error("IdentifyCache cleanup failed: %v", err)
				} else {
					Info("IdentifyCache cleanup: deleted %d old records", deleted)
				}
			}
		}
	}()

	// 将正式注册的业务路由同步暴露为 MCP 工具，调用时仍经过原路由鉴权、参数校验和 Service。
	mcpController.RegisterBusinessRoutes(r, nil)
	return embyProxyService
}
