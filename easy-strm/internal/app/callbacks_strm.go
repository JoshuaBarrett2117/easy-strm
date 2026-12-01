package app

import (
	"context"
	"easy-strm/internal/controller"
	"easy-strm/internal/scheduler"
	"easy-strm/internal/service"
	"easy-strm/internal/store"
)

// injectStrmCallbacks 注入旧 /strm/config 接口需要的配置读写、任务与全量生成回调。
func injectStrmCallbacks(strmController *controller.StrmController, strmService *service.StrmService, taskService *service.TaskService, sched *scheduler.Scheduler, serverURL string) {
	strmController.SetGetAllStrmConfig(func(sortField, sortOrder string) ([]*controller.StrmConfigDetail, error) {
		list, err := store.GetAllStrmConfig(sortField, sortOrder)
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
		cfg, err := store.GetStrmConfigByID(id)
		if err != nil {
			return nil, err
		}
		return convertStrmConfigToDetail(cfg), nil
	})
	strmController.SetCreateStrmConfig(func(cloud115Id int, netDiskPath, localPath, cron, extension, syncMode string, sourceAccount, targetAccount int, targetDirectory string, autoCleanup bool, cleanupThreshold int, cleanupPolicy string, maxConcurrency int, behaviorSyncEnabled bool, behaviorSyncInterval int) (*controller.StrmConfigDetail, error) {
		cfg, err := strmService.CreateConfigExt(cloud115Id, netDiskPath, localPath, cron, extension, syncMode, sourceAccount, targetAccount, targetDirectory, autoCleanup, cleanupThreshold, cleanupPolicy, maxConcurrency, behaviorSyncEnabled, behaviorSyncInterval)
		if err != nil {
			return nil, err
		}
		return convertStrmConfigToDetail(cfg), nil
	})
	strmController.SetUpdateStrmConfig(func(id, cloud115Id int, netDiskPath, localPath, cron, extension, syncMode string, sourceAccount, targetAccount int, targetDirectory string, autoCleanup bool, cleanupThreshold int, cleanupPolicy string, maxConcurrency int, behaviorSyncEnabled bool, behaviorSyncInterval int) (*controller.StrmConfigDetail, error) {
		cfg, err := strmService.UpdateConfigExt(id, cloud115Id, netDiskPath, localPath, cron, extension, syncMode, sourceAccount, targetAccount, targetDirectory, autoCleanup, cleanupThreshold, cleanupPolicy, maxConcurrency, behaviorSyncEnabled, behaviorSyncInterval)
		if err != nil {
			return nil, err
		}
		return convertStrmConfigToDetail(cfg), nil
	})
	strmController.SetDeleteStrmConfig(func(id int) error {
		return strmService.DeleteConfig(id)
	})
	strmController.SetGetCloud115ByID(func(id int) (*controller.Cloud115AccountBrief, error) {
		cloud115, err := store.GetCloud115ByID(id)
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
		mainCfg := &store.StrmConfig{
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
		mainAcc := &store.Cloud115{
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

		return sched.RunFullStrmGenerate(mainCfg, mainAcc, taskID)
	})
	strmController.SetGetTaskByID(func(ctx context.Context, taskID string) (interface{}, error) {
		task, err := taskService.GetContext(ctx, taskID)
		if err != nil || task == nil {
			// 返回无类型 nil，控制器据此回 404
			return nil, err
		}
		return task, nil
	})
	strmController.SetServerURL(serverURL)
}
