package service

import (
	"context"
	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
	"easy-strm/internal/pkg/strmsign"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// BehaviorBackfillEntry 是全量生成写出（或保留）的一个 STRM：本地路径、网盘相对目录与文件名、按全量规则计划的内容。
type BehaviorBackfillEntry struct {
	Path     string // 本地 .strm 绝对路径
	Dir      string // 相对配置网盘目录的目录（“/”或系统分隔符均可）
	Filename string // 网盘文件名（含扩展名）
	Content  string // 全量生成计划写入的内容
}

// BehaviorBackfillStats 回填结果，写入日志。
type BehaviorBackfillStats struct {
	Expected  int `json:"expected"`
	Indexed   int `json:"already_indexed"`
	Listed    int `json:"listed_dirs"`
	Inserted  int `json:"inserted"`
	Unowned   int `json:"unowned"`
	Missing   int `json:"missing"`
	Truncated bool
}

// behaviorBackfillMaxListings 单次回填最多枚举的 115 目录页数（1 次/秒限流，约 1 小时上限）。
const behaviorBackfillMaxListings = 3600

// Backfill 在全量生成之后为增量同步回填 t_strm_file_index：只为“尚无本账号索引行”的 STRM 枚举其所在 115 目录，
// 取得 file_id / 父目录 CID，登记文件行与途经的目录行；内容与全量计划内容逐字一致的才登记为已归属（可随改名/移动/删除）。
// 已有索引行一律保留（ON CONFLICT DO NOTHING），他账号占用的文件路径也不抢占。
// 115 枚举期间不持有账号锁，只在读取已有索引与批量写入时短暂加锁，不阻塞定时增量同步。
func (service *BehaviorSyncService) Backfill(ctx context.Context, strmConfigID int, entries []BehaviorBackfillEntry) (stats BehaviorBackfillStats, err error) {
	stats.Expected = len(entries)
	if len(entries) == 0 {
		return stats, nil
	}
	session, err := service.store.Lock(ctx, strmConfigID)
	if err != nil {
		return stats, err
	}
	cookie, account, configured, err := session.Configuration(ctx)
	var existing []domain.BehaviorIndex
	if err == nil && len(configured) == 1 {
		configured[0], err = normalizeBehaviorRoot(configured[0])
		if err == nil {
			existing, err = session.Under(ctx, configured[0].LocalPath)
		}
	} else if err == nil {
		err = fmt.Errorf("配置%d不存在或输出目录无效", strmConfigID)
	}
	err = errors.Join(err, session.Close())
	if err != nil {
		return stats, err
	}
	if strings.TrimSpace(cookie) == "" {
		return stats, fmt.Errorf("配置账号未保存Cookie")
	}
	root := configured[0]
	run := &behaviorRun{service: service, account: account, cookie: cookie, stats: &BehaviorStats{}, changed: map[string]bool{}}
	run.roots = []behaviorScope{{BehaviorRoot: root}}

	indexedFiles := map[string]bool{}
	dirIDs := map[string]string{}
	for _, item := range existing {
		if item.IsDir {
			dirIDs[item.Path] = item.FileID
		} else {
			indexedFiles[item.Path] = true
		}
	}
	pending := map[string][]BehaviorBackfillEntry{}
	for _, entry := range entries {
		if indexedFiles[entry.Path] {
			stats.Indexed++
			continue
		}
		if _, _, safeErr := run.safePath(entry.Path, true); safeErr != nil {
			continue
		}
		dir := strings.Trim(filepath.ToSlash(entry.Dir), "/")
		pending[dir] = append(pending[dir], entry)
	}
	if len(pending) == 0 {
		return stats, nil
	}
	rootCID, err := service.remote.Resolve(ctx, cookie, root.CloudPath)
	if err != nil || !validBehaviorID(rootCID) || (rootCID == "0" && root.CloudPath != "/") {
		if ctx.Err() != nil {
			return stats, ctx.Err()
		}
		return stats, fmt.Errorf("配置%d网盘目录解析失败", strmConfigID)
	}
	dirIDs[root.LocalPath] = rootCID

	walker := &behaviorBackfillWalker{run: run, listings: map[string][]BehaviorNode{}, stats: &stats}
	var items []domain.BehaviorIndex
	dirs := make([]string, 0, len(pending))
	for dir := range pending {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)
	for _, dir := range dirs {
		if err = ctx.Err(); err != nil {
			return stats, err
		}
		cid, found, walkErr := walker.resolveDir(ctx, root.LocalPath, dir, dirIDs, &items)
		if walkErr != nil {
			if errors.Is(walkErr, errBackfillBudget) {
				stats.Truncated = true
				break
			}
			if ctx.Err() != nil {
				return stats, ctx.Err()
			}
			// 单个目录读取失败（被删、改名、接口偶发错误）不影响其他目录；下次全量会再补。
			logger.WithContext(ctx, "behavior_backfill").Log(logger.DEBUG, "回填目录解析失败，跳过", logger.Fields{"dir": dir}, walkErr)
			continue
		}
		if !found {
			stats.Missing += len(pending[dir])
			continue
		}
		children, listErr := walker.list(ctx, cid)
		if listErr != nil {
			if errors.Is(listErr, errBackfillBudget) {
				stats.Truncated = true
				break
			}
			if ctx.Err() != nil {
				return stats, ctx.Err()
			}
			continue
		}
		byName := map[string]BehaviorNode{}
		for _, child := range children {
			if !child.IsDir {
				byName[child.Name] = child
			}
		}
		for _, entry := range pending[dir] {
			node, ok := byName[entry.Filename]
			if !ok {
				stats.Missing++
				continue
			}
			content, exists, readErr := run.read(entry.Path)
			if readErr != nil || !exists {
				stats.Missing++
				continue
			}
			sha1 := ""
			if strmsign.Strip(content) != strmsign.Strip(entry.Content) {
				// 增量同步写出的 SHA1 格式同样是本账号内容；其余（他人写入或旧格式）不登记，保持“未索引即不动”的保守语义。
				recognized, ours := run.recognizeContent(content, path.Join(root.CloudPath, dir, entry.Filename), node.SHA1)
				if !ours {
					stats.Unowned++
					continue
				}
				sha1 = recognized
			}
			items = append(items, domain.BehaviorIndex{CloudID: account, FileID: node.ID, ParentID: cid, Path: entry.Path, Size: node.Size, SHA1: sha1, Owned: true, ContentHash: behaviorHash(content)})
		}
	}
	if len(items) == 0 {
		return stats, nil
	}
	session, err = service.store.Lock(ctx, strmConfigID)
	if err != nil {
		return stats, err
	}
	stats.Inserted, err = session.PutBatch(ctx, items)
	return stats, errors.Join(err, session.Close())
}

var errBackfillBudget = errors.New("回填目录枚举超过上限")

type behaviorBackfillWalker struct {
	run      *behaviorRun
	listings map[string][]BehaviorNode
	stats    *BehaviorBackfillStats
}

// list 枚举一个目录的全部子项（分页，结果缓存），超过页数上限返回 errBackfillBudget。
func (walker *behaviorBackfillWalker) list(ctx context.Context, cid string) ([]BehaviorNode, error) {
	if cached, ok := walker.listings[cid]; ok {
		return cached, nil
	}
	var nodes []BehaviorNode
	for offset := 0; ; {
		if walker.stats.Listed >= behaviorBackfillMaxListings {
			return nil, errBackfillBudget
		}
		walker.stats.Listed++
		listing, err := walker.run.service.remote.List(ctx, walker.run.cookie, cid, offset)
		if err != nil {
			return nil, err
		}
		for _, node := range listing.Nodes {
			if node.ParentID != cid {
				return nil, fmt.Errorf("目录枚举父目录不匹配")
			}
		}
		nodes = append(nodes, listing.Nodes...)
		offset += len(listing.Nodes)
		if offset >= listing.Count {
			break
		}
		if len(listing.Nodes) == 0 {
			return nil, fmt.Errorf("目录分页未前进")
		}
	}
	walker.listings[cid] = nodes
	return nodes, nil
}

// resolveDir 从输出根逐级定位相对目录的 CID：已登记的目录行直接使用，否则枚举上级目录按名称查找，
// 途经的新目录追加为目录行。返回 false 表示网盘上已没有该目录。
func (walker *behaviorBackfillWalker) resolveDir(ctx context.Context, rootPath, dir string, dirIDs map[string]string, items *[]domain.BehaviorIndex) (string, bool, error) {
	current, cid := rootPath, dirIDs[rootPath]
	if dir == "" {
		return cid, true, nil
	}
	for _, name := range strings.Split(dir, "/") {
		if !safeBehaviorName(name) {
			return "", false, fmt.Errorf("目录名不安全")
		}
		next := filepath.Join(current, name)
		if id, ok := dirIDs[next]; ok {
			current, cid = next, id
			continue
		}
		children, err := walker.list(ctx, cid)
		if err != nil {
			return "", false, err
		}
		found := ""
		for _, child := range children {
			if child.IsDir && child.Name == name {
				found = child.ID
				break
			}
		}
		if found == "" {
			return "", false, nil
		}
		*items = append(*items, domain.BehaviorIndex{CloudID: walker.run.account, FileID: found, ParentID: cid, Path: next, IsDir: true})
		dirIDs[next] = found
		current, cid = next, found
	}
	return cid, true, nil
}

// BackfillLogged 运行回填并按约定记录 INFO/WARN 结果日志（含耗时），供全量生成后异步调用。
func (service *BehaviorSyncService) BackfillLogged(ctx context.Context, strmConfigID int, entries []BehaviorBackfillEntry) {
	started := time.Now()
	stats, err := service.Backfill(ctx, strmConfigID, entries)
	fields := logger.Fields{"strm_config_id": strmConfigID, "expected": stats.Expected, "already_indexed": stats.Indexed, "listed_dirs": stats.Listed, "inserted": stats.Inserted, "unowned": stats.Unowned, "missing": stats.Missing, "truncated": stats.Truncated, "duration_ms": time.Since(started).Milliseconds()}
	if err != nil {
		logger.WithContext(ctx, "behavior_backfill").Log(logger.WARN, "增量同步索引回填失败", fields, err)
		return
	}
	logger.WithContext(ctx, "behavior_backfill").Log(logger.INFO, "增量同步索引回填完成", fields, nil)
}
