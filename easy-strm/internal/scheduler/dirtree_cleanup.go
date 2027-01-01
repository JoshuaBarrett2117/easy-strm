package scheduler

import (
	"time"

	"easy-strm/internal/cloud115"
	"easy-strm/internal/config"
	pkglogger "easy-strm/internal/pkg/logger"
	"easy-strm/internal/store"
)

const (
	// dirTreeCleanupInterval 定期清理导出目录树文件的周期；启动后稍等再跑第一次。
	dirTreeCleanupInterval = 6 * time.Hour
	dirTreeCleanupDelay    = 2 * time.Minute
	// dirTreeCleanupMinAge 只清理一小时前生成的，正在导出或待下载的不动。
	dirTreeCleanupMinAge = time.Hour
)

// startDirTreeCleanup 定期清理会生成目录树的目录：各 STRM 配置的网盘目录（导出目标即该目录），
// 以及本进程内经接口手动导出过的目录。只列这些目录，不全盘搜索，降低风控风险。
func (s *Scheduler) startDirTreeCleanup() {
	if s.dirTreeStop != nil {
		return
	}
	s.dirTreeStop = make(chan struct{})
	go func(stop <-chan struct{}) {
		timer := time.NewTimer(dirTreeCleanupDelay)
		defer timer.Stop()
		for {
			select {
			case <-stop:
				return
			case <-timer.C:
			}
			cleanupConfiguredDirTrees()
			timer.Reset(dirTreeCleanupInterval)
		}
	}(s.dirTreeStop)
}

func cleanupConfiguredDirTrees() {
	client := cloud115.NewClient(&config.Config{ServerURL: "http://localhost:8082"})
	seen := map[string]bool{}
	targets := []cloud115.DirTreeTarget{}
	add := func(target cloud115.DirTreeTarget) {
		key := target.Cookie + "\x00" + target.DirID
		if target.Cookie != "" && target.DirID != "" && !seen[key] {
			seen[key] = true
			targets = append(targets, target)
		}
	}
	configs, err := store.GetAllStrmConfig("", "")
	if err != nil {
		pkglogger.Warn("目录树文件清理读取STRM配置失败: %v", err)
	}
	for _, strmConfig := range configs {
		if strmConfig == nil || strmConfig.NetDiskPath == "" {
			continue
		}
		account, err := store.GetCloud115ByID(strmConfig.Cloud115Id)
		if err != nil || account == nil || account.Cookie == "" {
			continue
		}
		cid, err := client.GetCIDByPath(strmConfig.NetDiskPath, account.ID, account.Cookie)
		if err != nil || cid == "" {
			continue
		}
		add(cloud115.DirTreeTarget{Cookie: account.Cookie, DirID: cid})
	}
	for _, target := range cloud115.ExportedDirTreeTargets() {
		add(target)
	}
	for _, target := range targets {
		if _, err := client.CleanupDirTreeFiles(target, dirTreeCleanupMinAge); err != nil {
			pkglogger.Warn("目录树文件清理失败 dir=%s: %v", target.DirID, err)
		}
		time.Sleep(2 * time.Second)
	}
}
