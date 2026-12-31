package cloud115

import (
	"fmt"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/deadblue/elevengo"
)

// sourceDirIDTTL 源账号目录 ID 的进程内缓存时长；目录被移动时列目录失败会清掉重查。
const sourceDirIDTTL = 24 * time.Hour

type sourceDirIDEntry struct {
	id    string
	until time.Time
}

var sourceDirIDs sync.Map

// ListSourceDir 按路径一次定位目录（115 目录定位接口，不再逐层列目录），列出其中的文件及秒传元数据。
// 目录 ID 进程内缓存；缓存的 ID 列目录失败时重新定位一次。
func (c *Client) ListSourceDir(dirPath string, cloud115ID int, cookie string) ([]*SourceFileMeta, error) {
	dirPath = "/" + strings.Trim(path.Clean("/"+strings.ReplaceAll(dirPath, "\\", "/")), "/")
	agent := elevengo.New()
	if err := agent.CredentialImport(parseCookieToCredential(cookie)); err != nil {
		return nil, fmt.Errorf("import source credential failed: %v", err)
	}
	key := fmt.Sprintf("%d\x00%s", cloud115ID, dirPath)
	for attempt := 0; attempt < 2; attempt++ {
		dirID, cached, err := sourceDirID(agent, key, dirPath)
		if err != nil {
			return nil, err
		}
		files, err := listDirFiles(agent, dirID)
		if err == nil {
			return files, nil
		}
		sourceDirIDs.Delete(key)
		if !cached {
			return nil, err
		}
	}
	return nil, fmt.Errorf("列出源目录失败: %s", dirPath)
}

func sourceDirID(agent *elevengo.Agent, key, dirPath string) (string, bool, error) {
	if value, ok := sourceDirIDs.Load(key); ok {
		if entry := value.(sourceDirIDEntry); time.Now().Before(entry.until) {
			return entry.id, true, nil
		}
	}
	if dirPath == "/" {
		return "0", false, nil
	}
	id, err := agent.DirGetId(dirPath)
	if err != nil {
		return "", false, fmt.Errorf("定位源目录失败 %s: %v", dirPath, err)
	}
	sourceDirIDs.Store(key, sourceDirIDEntry{id: id, until: time.Now().Add(sourceDirIDTTL)})
	return id, false, nil
}

func listDirFiles(agent *elevengo.Agent, dirID string) ([]*SourceFileMeta, error) {
	it, err := agent.FileIterate(dirID)
	if err != nil {
		return nil, err
	}
	var files []*SourceFileMeta
	for _, file := range it.Items() {
		if file.IsDirectory {
			continue
		}
		files = append(files, &SourceFileMeta{FileID: file.FileId, PickCode: file.PickCode, Sha1: file.Sha1, Size: file.Size, Name: file.Name})
	}
	return files, nil
}
