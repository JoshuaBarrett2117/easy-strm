package service

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// SetStrmDeleteGuard 让导出和分享操作共用资源协调器，不持有全局导出锁。
func (s *ShareRecordService) SetStrmDeleteGuard(exporter *ShareStrmService) {
	exporter.coordinator = s.Coordinator()
}

// Delete 删除分享及其同步记录、播放映射和已生成STRM；磁盘清理失败时保留数据库以便重试。
func (s *ShareRecordService) Delete(ctx context.Context, id int) error {
	if id <= 0 {
		return fmt.Errorf("分享ID无效")
	}
	release, err := s.Coordinator().try(shareResource{key: shareKey(id), exclusive: true})
	if err != nil {
		return err
	}
	defer release()
	if err = s.deleteShare(ctx, id); err == nil {
		s.Coordinator().invalidate([]int{id})
	}
	return err
}

// deleteShare 删除分享记录；同分享码已无其他记录时，同时删除仍指向本分享播放 ID 的 STRM 文件。
func (s *ShareRecordService) deleteShare(ctx context.Context, id int) error {
	rawURL, err := s.dao.ShareDeleteURL(ctx, id)
	if err != nil {
		return err
	}
	matches := shareCodeRe.FindStringSubmatch(rawURL)
	if len(matches) < 2 {
		return fmt.Errorf("分享链接无效，无法确定STRM归属")
	}
	code := matches[1]
	release, err := s.Coordinator().acquire(ctx, nil, shareResource{key: "mapping-code:" + code, exclusive: true})
	if err != nil {
		return err
	}
	defer release()
	shared, err := s.dao.HasOtherShareCode(ctx, id, code)
	if err != nil {
		return err
	}
	if shared {
		return s.dao.DeleteWithStrm(ctx, id, nil, nil)
	}
	entries, err := s.dao.ShareDeleteEntries(ctx, code)
	if err != nil {
		return err
	}
	paths := []string{}
	if len(entries) > 0 {
		// 路径锁须持有到分享记录删除完成，防止其他导出在记录删除前重新写入同一路径。
		var unlock func()
		paths, unlock, err = s.deleteOwnedStrmFiles(ctx, id, entries)
		defer unlock()
		if err != nil {
			return err
		}
	}
	return s.dao.DeleteWithStrm(ctx, id, entries, paths)
}

// shareDeletePathBatch 单次持有的路径锁上限。每个路径（含父目录）占用一个 PostgreSQL 咨询锁，
// 数万文件的大分享一次性加锁会耗尽共享锁表（pq: out of shared memory），超过上限时改为分批删除。
var shareDeletePathBatch = 2000

// deleteOwnedStrmBatches 大分享先标记失效，再逐批“加锁→登记→删文件→清登记→释放”，
// 失败时已完成批次保留，重试只处理剩余文件；全部完成后由调用方删除分享记录。
func (s *ShareRecordService) deleteOwnedStrmBatches(ctx context.Context, id int, entry string, paths []string, ids map[string]bool) error {
	if err := s.dao.FreezeShareForDelete(ctx, id); err != nil {
		return err
	}
	for start := 0; start < len(paths); start += shareDeletePathBatch {
		chunk := paths[start:min(start+shareDeletePathBatch, len(paths))]
		if err := s.deleteOwnedStrmChunk(ctx, entry, chunk, ids); err != nil {
			return err
		}
	}
	return nil
}

func (s *ShareRecordService) deleteOwnedStrmChunk(ctx context.Context, entry string, chunk []string, ids map[string]bool) error {
	unlock, err := s.lockStrmDeletePaths(ctx, chunk)
	if err != nil {
		return err
	}
	defer unlock()
	if err = s.dao.RememberShareDeletePaths(ctx, entry, chunk); err != nil {
		return err
	}
	for _, p := range chunk {
		if err = ctx.Err(); err != nil {
			return err
		}
		if err = removeOwnedStrm(p, ids); err != nil {
			return err
		}
	}
	return s.dao.DeleteShareStrmPaths(ctx, chunk)
}

// deleteOwnedStrmFiles 先验证全部候选，再在路径锁内删除仍指向本分享的 STRM 文件。
// 返回登记删除的路径与路径锁的释放函数；释放函数总是可调用，由调用方在删除记录后释放。
func (s *ShareRecordService) deleteOwnedStrmFiles(ctx context.Context, id int, entries []string) ([]string, func(), error) {
	noop := func() {}
	ids := make(map[string]bool, len(entries))
	for _, entry := range entries {
		ids[entry] = true
	}
	paths, err := s.ownedStrmPaths(ctx, entries, ids)
	if err != nil {
		return nil, noop, err
	}
	if len(paths) > shareDeletePathBatch {
		// 分批路径的登记已逐批清理，返回空路径让最终事务只删除分享记录与映射。
		return nil, noop, s.deleteOwnedStrmBatches(ctx, id, entries[0], paths, ids)
	}
	unlock, err := s.lockStrmDeletePaths(ctx, paths)
	if err != nil {
		return nil, noop, err
	}
	if err := s.dao.RememberShareDeletePaths(ctx, entries[0], paths); err != nil {
		return nil, unlock, err
	}
	for _, p := range paths {
		if err := ctx.Err(); err != nil {
			return nil, unlock, err
		}
		if err := removeOwnedStrm(p, ids); err != nil {
			return nil, unlock, err
		}
	}
	return paths, unlock, nil
}

// ownedStrmPaths 返回排序后的待删除路径。归属优先按数据库导出状态判定，只有数据库没有归属信息的路径才读取文件内容：
//   - Linked（导出状态/删除登记确定属于本分享）：直接列入，删除前仍在路径锁内复核文件内容（removeOwnedStrm）；
//   - Claimed（其他映射或 owner 仍有效持有）：跳过且不读取文件，绝不删除；
//   - 两者皆无（历史改名路径、旧清单）：读取文件内容，播放 ID 属于本分享才列入。
//
// 这样大分享删除不再逐个读取整个分享库输出目录中其他分享的 STRM。
func (s *ShareRecordService) ownedStrmPaths(ctx context.Context, entries []string, ids map[string]bool) ([]string, error) {
	candidates, err := s.dao.ShareDeletePaths(ctx, entries)
	if err != nil {
		return nil, err
	}
	paths := []string{}
	for _, candidate := range candidates {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		switch {
		case candidate.Linked:
			if err := validateShareDeletePath(candidate.Path); err != nil {
				return nil, fmt.Errorf("检查STRM失败，分享尚未删除：%w", err)
			}
			paths = append(paths, candidate.Path)
		case candidate.Claimed:
			continue
		default:
			matched, err := shareDeleteFileMatches(candidate.Path, ids)
			if err != nil {
				return nil, fmt.Errorf("检查STRM失败，分享尚未删除：%w", err)
			}
			if matched {
				paths = append(paths, candidate.Path)
			}
		}
	}
	sort.Strings(paths)
	return paths, nil
}

// lockStrmDeletePaths 获取进程内与数据库两级路径锁，返回统一释放函数。
func (s *ShareRecordService) lockStrmDeletePaths(ctx context.Context, paths []string) (func(), error) {
	resources := make([]shareResource, 0, len(paths))
	for _, p := range paths {
		normalized, err := NormalizeStrmOutputPath(p)
		if err != nil {
			return nil, err
		}
		resources = append(resources, shareResource{key: "path:" + normalized, exclusive: true})
	}
	unlock, err := s.Coordinator().acquire(ctx, nil, resources...)
	if err != nil {
		return nil, err
	}
	unlockPaths, err := s.dao.LockStrmDeletePaths(ctx, paths)
	if err != nil {
		unlock()
		return nil, err
	}
	return func() {
		unlockPaths()
		unlock()
	}, nil
}

// removeOwnedStrm 加锁后复核：仍属本分享则删除；文件仍在但已不属于本分享时拒绝继续。
func removeOwnedStrm(p string, ids map[string]bool) error {
	matched, err := shareDeleteFileMatches(p, ids)
	if err != nil {
		return err
	}
	if matched {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("删除STRM失败，保留分享记录供重试：%w", err)
		}
		RemoveStrmSubtitles(p)
		return nil
	}
	if _, statErr := os.Stat(p); statErr == nil {
		return fmt.Errorf("STRM归属已变化，保留文件和记录：%s", p)
	}
	return nil
}

// validateShareDeletePath 只做路径格式校验（绝对路径、.strm 后缀、输出路径规范），不访问磁盘。
func validateShareDeletePath(p string) error {
	if !filepath.IsAbs(p) || !strings.EqualFold(filepath.Ext(p), ".strm") {
		return fmt.Errorf("STRM清单路径无效：%s", p)
	}
	_, err := NormalizeStrmOutputPath(p)
	return err
}

// shareDeleteFileMatches 读取 STRM 内容，判断其播放地址是否指向 ids 中的映射；文件不存在返回 false。
func shareDeleteFileMatches(p string, ids map[string]bool) (bool, error) {
	if err := validateShareDeletePath(p); err != nil {
		return false, err
	}
	info, err := os.Stat(p)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || info.Size() > 64*1024 {
		return false, fmt.Errorf("STRM清单对应的不是有效播放文件：%s", p)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return false, err
	}
	u, err := url.Parse(strings.TrimSpace(string(data)))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false, nil
	}
	index := strings.LastIndex(u.Path, "/share-strm/")
	return index >= 0 && ids[u.Path[index+len("/share-strm/"):]], nil
}
