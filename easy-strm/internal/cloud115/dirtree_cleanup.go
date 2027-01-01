package cloud115

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	pkglogger "easy-strm/internal/pkg/logger"

	"github.com/deadblue/elevengo"
)

// dirTreeFileName 115 导出目录树生成的文件名：<目录名><14 位时间戳>_目录树.txt。
var dirTreeFileName = regexp.MustCompile(`\d{14}_目录树\.txt$`)

// IsDirTreeFileName 判断是否为 115 导出目录树生成的文件。
func IsDirTreeFileName(name string) bool {
	return dirTreeFileName.MatchString(name)
}

// DirTreeTarget 一个会生成目录树文件的目录（导出目标目录）。
type DirTreeTarget struct {
	Cookie string
	DirID  string
}

// exportedDirTreeTargets 进程内记录手动/接口导出过目录树的目录，供定期清理（STRM 配置目录由调用方另行提供）。
var exportedDirTreeTargets sync.Map

func rememberDirTreeTarget(target, cookie string) {
	dirID := strings.TrimPrefix(target, "U_1_")
	if dirID == "" || dirID == target || cookie == "" {
		return
	}
	exportedDirTreeTargets.Store(cookie+"\x00"+dirID, DirTreeTarget{Cookie: cookie, DirID: dirID})
}

// ExportedDirTreeTargets 返回本进程内导出过目录树的目录。
func ExportedDirTreeTargets() []DirTreeTarget {
	var targets []DirTreeTarget
	exportedDirTreeTargets.Range(func(_, value any) bool {
		targets = append(targets, value.(DirTreeTarget))
		return true
	})
	return targets
}

// CleanupDirTreeFiles 只列出指定目录（不全盘搜索），删除其中导出目录树生成、且修改时间早于 minAge 的文件。
func (c *Client) CleanupDirTreeFiles(target DirTreeTarget, minAge time.Duration) (int, error) {
	agent := elevengo.New()
	if err := agent.CredentialImport(parseCookieToCredential(target.Cookie)); err != nil {
		return 0, fmt.Errorf("import credential failed: %v", err)
	}
	it, err := agent.FileIterate(target.DirID)
	if err != nil {
		return 0, fmt.Errorf("列出目录失败: %v", err)
	}
	cutoff := time.Now().Add(-minAge)
	var ids []string
	for _, file := range it.Items() {
		if file.IsDirectory || !IsDirTreeFileName(file.Name) {
			continue
		}
		if !file.ModifiedTime.IsZero() && file.ModifiedTime.After(cutoff) {
			continue
		}
		ids = append(ids, file.FileId)
	}
	deleted := 0
	for start := 0; start < len(ids); start += 100 {
		end := min(start+100, len(ids))
		if err := agent.FileDelete(ids[start:end]); err != nil {
			return deleted, fmt.Errorf("删除目录树文件失败: %v", err)
		}
		deleted += end - start
	}
	if deleted > 0 {
		pkglogger.Info("已清理目录树文件 dir=%s count=%d", target.DirID, deleted)
	}
	return deleted, nil
}
