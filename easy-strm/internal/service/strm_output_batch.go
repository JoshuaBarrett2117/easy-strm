package service

import (
	"context"
	"crypto/sha256"
	"easy-strm/internal/dao"
	"fmt"
	"os"
	"strings"
)

// StrmPublishResult 是批量发布中单个条目的结果。Added 表示本次新建了之前不存在的文件。
type StrmPublishResult struct {
	Changed bool
	Added   bool
	Err     error
}

// strmPublishBatchSize 普通 STRM 每批写入的条目数：每批一次加锁、一次归属查询、一次预留、一个登记事务。
const strmPublishBatchSize = 250

// PublishBatch 批量写入多个 STRM，结果与逐个 Publish 一致（同样的归属校验、计数与登记），只是把逐文件的
// 路径锁、归属查询、预留和登记合并成每批一次。上下文带分享选择护栏/回执时退回逐个写入。
// 拿不到路径锁（被其他任务占用）或与本批其他条目同键同路径的条目退回逐个写入（会等待锁）。
func (s *StrmOutput) PublishBatch(ctx context.Context, entries []StrmEntry) []StrmPublishResult {
	results := make([]StrmPublishResult, len(entries))
	if len(entries) == 0 {
		return results
	}
	_, guarded := ctx.Value(selectionPublishGuardContext{}).(func(context.Context) error)
	_, receipt := ctx.Value(shareSelectionReceiptContext{}).(func(context.Context, dao.ExportState) error)
	if guarded || receipt {
		for i, entry := range entries {
			results[i] = s.publishOne(ctx, entry)
		}
		return results
	}

	type item struct {
		index int
		entry StrmEntry
		path  string
	}
	items := make([]item, 0, len(entries))
	var fallback []int
	seenPath, seenKey := map[string]bool{}, map[string]bool{}
	for i, entry := range entries {
		p, err := NormalizeStrmOutputPath(entry.Path)
		if err != nil {
			results[i].Err = err
			continue
		}
		if !s.contains(p) {
			results[i].Err = fmt.Errorf("输出路径超出配置目录")
			continue
		}
		if seenPath[p] || seenKey[entry.Key] {
			fallback = append(fallback, i)
			continue
		}
		seenPath[p], seenKey[entry.Key] = true, true
		items = append(items, item{index: i, entry: entry, path: p})
	}
	failAll := func(err error) {
		for _, it := range items {
			results[it.index].Err = err
		}
	}

	paths := make([]string, len(items))
	for i, it := range items {
		paths[i] = it.path
	}
	locked, err := s.Store.TryLockPaths(ctx, paths)
	if err != nil {
		s.Store.UnlockPaths(locked)
		failAll(err)
		for _, index := range fallback {
			results[index].Err = err
		}
		return results
	}
	lockedSet := make(map[string]bool, len(locked))
	for _, p := range locked {
		lockedSet[p] = true
	}
	kept := items[:0]
	for _, it := range items {
		if lockedSet[it.path] {
			kept = append(kept, it)
		} else {
			fallback = append(fallback, it.index)
		}
	}
	items = kept
	paths = paths[:0]
	for _, it := range items {
		paths = append(paths, it.path)
	}

	owners, err := s.Store.CheckPaths(ctx, paths)
	if err != nil {
		s.Conflicts += len(items)
		failAll(err)
		items = nil
	}
	type pending struct {
		item
		changed, added bool
	}
	writes := make([]pending, 0, len(items))
	for _, it := range items {
		own := false
		var conflict error
		for _, o := range owners[it.path] {
			if o.Owner != s.Owner || (o.Key != "" && o.Key != it.entry.Key) {
				conflict = fmt.Errorf("输出路径归属冲突：%s", it.path)
				break
			}
			own = true
		}
		if conflict != nil {
			s.Conflicts++
			results[it.index].Err = conflict
			continue
		}
		old, readErr := os.ReadFile(it.path)
		if readErr != nil && !os.IsNotExist(readErr) {
			results[it.index].Err = readErr
			continue
		}
		if readErr == nil && !own {
			s.Conflicts++
			results[it.index].Err = fmt.Errorf("目标文件未登记归属，保留原文件：%s", it.path)
			continue
		}
		writes = append(writes, pending{item: it, changed: readErr != nil || string(old) != it.entry.Content, added: os.IsNotExist(readErr)})
	}

	reserve := make([]string, len(writes))
	for i, w := range writes {
		reserve[i] = w.path
	}
	if err = s.Store.ReserveMany(ctx, s.Owner, reserve); err != nil {
		for _, w := range writes {
			results[w.index].Err = err
		}
		writes = nil
	}
	states := make([]dao.ExportState, 0, len(writes))
	saved := make([]pending, 0, len(writes))
	for _, w := range writes {
		if w.changed {
			if err := writeShareStrm(w.path, strings.TrimSuffix(w.entry.Content, "\n")); err != nil {
				results[w.index].Err = err
				continue
			}
			if w.added {
				s.Added++
			} else {
				s.Updated++
			}
		} else {
			s.Skipped++
		}
		results[w.index].Changed = w.changed
		results[w.index].Added = w.changed && w.added
		states = append(states, dao.ExportState{Owner: s.Owner, Key: w.entry.Key, Path: w.path,
			Content:  fmt.Sprintf("%x", sha256.Sum256([]byte(w.path+"\x00"+w.entry.Content))),
			Mapping:  fmt.Sprintf("%x", sha256.Sum256([]byte(w.entry.Mapping))),
			Playback: w.entry.Playback, Run: s.Run})
		saved = append(saved, w)
	}
	if err = s.Store.SaveMany(ctx, s.Owner, s.Run, states); err != nil {
		for _, w := range saved {
			results[w.index].Err = fmt.Errorf("文件已处理但登记失败：%w", err)
		}
	} else {
		if s.Seen == nil {
			s.Seen = map[string]bool{}
		}
		for _, w := range saved {
			s.Paths[w.path] = true
			s.Seen[w.entry.Key] = true
		}
	}
	// 先释放本批路径锁，再逐个处理退回的条目（逐个写入会等待被其他任务占用的路径锁，不能边持有边等待）。
	s.Store.UnlockPaths(locked)
	for _, index := range fallback {
		results[index] = s.publishOne(ctx, entries[index])
	}
	return results
}

// publishOne 逐个写入并换算成批量结果。
func (s *StrmOutput) publishOne(ctx context.Context, entry StrmEntry) StrmPublishResult {
	added := s.Added
	changed, err := s.Write(ctx, entry.Key, entry.Path, entry.Content, entry.Mapping, entry.Playback)
	return StrmPublishResult{Changed: changed, Added: s.Added > added, Err: err}
}
