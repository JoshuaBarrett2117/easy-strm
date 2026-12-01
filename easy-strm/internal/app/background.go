package app

import (
	"easy-strm/internal/dao"
	pkglogger "easy-strm/internal/pkg/logger"
	"easy-strm/internal/service"
	"time"
)

// startBackgroundJobs 启动文件监控与识别缓存每日清理（均异步，不阻塞启动）。
func startBackgroundJobs(watchService *service.WatchService) {
	// 启动文件监控服务（异步，不阻塞主流程）
	go func() {
		pkglogger.Debug("Starting WatchService")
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
					pkglogger.Error("IdentifyCache cleanup failed: %v", err)
				} else {
					pkglogger.Info("IdentifyCache cleanup: deleted %d old records", deleted)
				}
			}
		}
	}()
}
