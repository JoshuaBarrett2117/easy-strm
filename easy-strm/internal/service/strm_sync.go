package service

import (
	"context"
	"easy-strm/internal/pkg/strmsign"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// 公共 STRM 模块：“写 STRM + 清单（t_strm_export_state）对账”。
//
//   - StrmOutput（strm_output.go）负责输出目录边界、目录/路径锁、文件归属（owner）与写入登记；
//   - 本文件在其上提供统一的三个动作：Publish（写入并登记）、RemoveOwned（归属校验后删除）、
//     Reconcile（全量运行结束时把本次未见的清单行标记为 stale，不删文件）；
//   - 普通 STRM（owner = cloud115:<配置ID>）的四种生成模式统一走 SyncCloud115Strm；
//     分享 STRM（owner = share:default）的全量/增量/调度/选择导出直接用 Publish / Reconcile。

// StrmEntry 是一个期望存在的 STRM 文件。Key 在同一 owner 内唯一（普通 STRM 为网盘相对路径，分享 STRM 为导出键）。
type StrmEntry struct {
	Key      string
	Path     string
	Content  string // 含末尾换行
	Mapping  string // 映射指纹原文（分享 STRM 为播放映射 JSON，普通 STRM 为空）
	Playback string // 分享 STRM 的播放映射 ID，普通 STRM 为空
}

// Publish 写入一个 STRM：只修改本 owner 的文件，内容不变时只刷新清单，返回是否改动了磁盘文件。
func (s *StrmOutput) Publish(ctx context.Context, entry StrmEntry) (bool, error) {
	return s.Write(ctx, entry.Key, entry.Path, entry.Content, entry.Mapping, entry.Playback)
}

// RemoveOwned 删除一个本 owner 的 STRM 文件：路径锁内校验归属，归属不符或无记录时保留文件并返回 false；
// 文件删除（不存在视为已删除）后调用 forget 清理调用方自己的记录（如 t_strm_file）。
func (s *StrmOutput) RemoveOwned(ctx context.Context, key, path string, forget func() error) (bool, error) {
	normalized, err := NormalizeStrmOutputPath(path)
	if err != nil {
		return false, err
	}
	unlock, err := s.Store.LockPath(ctx, normalized)
	if err != nil {
		return false, err
	}
	defer unlock()
	own, err := s.Store.CheckPath(ctx, normalized, s.Owner, key)
	if err != nil || !own {
		return false, err
	}
	if err = os.Remove(path); err != nil && !os.IsNotExist(err) {
		return false, err
	}
	RemoveStrmSubtitles(path)
	if forget != nil {
		if err = forget(); err != nil {
			return false, err
		}
	}
	return true, nil
}

// Unseen 返回清单快照中本次运行未写到的键数量（只有带快照的全量输出才有意义）。
func (s *StrmOutput) Unseen() int {
	n := 0
	for key := range s.Snapshot {
		if !s.Seen[key] {
			n++
		}
	}
	return n
}

// Reconcile 全量运行结束：把快照中本次未见且未被其他任务刷新过的清单行标记为 stale（文件保留），返回未见数量。
func (s *StrmOutput) Reconcile(ctx context.Context) (int, error) {
	if err := s.Store.FinishSnapshot(ctx, s.Owner, s.Snapshot, s.Seen); err != nil {
		return 0, err
	}
	return s.Unseen(), nil
}

// Cloud115StrmFile 是普通 STRM 的一个网盘视频（115 目录树导出的一项）。
type Cloud115StrmFile struct {
	Key      string // 相对网盘目录的路径（t_strm_file.file_path）
	Dir      string // 相对目录，决定输出子目录
	Filename string
	Name     string
	Sha1     string // 优先作为播放定位（与旧生成器一致）
	PickCode string
	Size     int64
	Account  int // 115 账号 ID，>0 时写入 cloud115_id 参数
}

// PlanCloud115Strm 计算普通 STRM 的输出路径和内容，与旧 StrmGenerator.GenerateSingleStrmFile 逐字节一致：
// 路径 = root/Dir/<文件名去扩展名>+extension；内容 = serverURL/direct-link?path=<SHA1 或 网盘全路径>[&cloud115_id=N][&sig=签名]。
func PlanCloud115Strm(root, serverURL, extension, cloudBase string, file Cloud115StrmFile) StrmEntry {
	if extension == "" {
		extension = ".strm"
	}
	name := file.Filename
	if ext := filepath.Ext(name); ext != "" {
		name = strings.TrimSuffix(name, ext)
	}
	location := file.Sha1
	if location == "" {
		location = filepath.Join(cloudBase, file.Dir, file.Filename)
	}
	location = strings.ReplaceAll(location, "\\", "/")
	content := fmt.Sprintf("%s/direct-link?path=%s", serverURL, url.QueryEscape(location))
	accountParam := ""
	if file.Account > 0 {
		accountParam = strconv.Itoa(file.Account)
		content += "&cloud115_id=" + accountParam
	}
	content = strmsign.AppendDirectLinkSig(content, "", location, accountParam)
	return StrmEntry{Key: file.Key, Path: filepath.Join(root, file.Dir, name+extension), Content: content + "\n"}
}

// Cloud115StrmSyncMode 普通 STRM 的四种生成模式。
type Cloud115StrmSyncMode string

const (
	// StrmModeFull 全量生成（保留目录内容）：写入网盘里的全部视频，不删除任何文件。
	StrmModeFull Cloud115StrmSyncMode = "full"
	// StrmModeFullClear 全量生成并先清空目标目录（clear_before_generate）。
	StrmModeFullClear Cloud115StrmSyncMode = "full_clear"
	// StrmModeIncremental 目录树增量同步（incremental_sync）：删除网盘已不存在的本配置文件，再写入全部视频。
	StrmModeIncremental Cloud115StrmSyncMode = "incremental"
	// StrmModeOrganize 整理后生成（from-organize）：执行语义同全量保留，来源为整理目标所在的 STRM 输出。
	StrmModeOrganize Cloud115StrmSyncMode = "organize"
)

// StrmRecord 是调用方已登记的一个普通 STRM 文件（t_strm_file）。
type StrmRecord struct {
	Key       string
	LocalPath string
}

// Cloud115StrmSyncRequest 一次普通 STRM 生成的输入与回调。
type Cloud115StrmSyncRequest struct {
	Mode      Cloud115StrmSyncMode
	Root      string
	ServerURL string
	CloudBase string
	Extension string
	Files     []Cloud115StrmFile
	Existing  []StrmRecord // 增量模式：本配置已登记的文件
	Record    func(file Cloud115StrmFile, localPath string) error
	// RecordBatch 非空时替代 Record，按批登记（每批一次 PG 往返）；files 与 localPaths 一一对应。
	RecordBatch func(files []Cloud115StrmFile, localPaths []string) error
	Forget      func(record StrmRecord) error
	Cancelled   func() bool
	Progress    func(total, processed, success, failed int)
	Processed   func(file Cloud115StrmFile)
	Warn        func(format string, args ...interface{})
	// Created 在本次新建（之前不存在）的 STRM 写入并登记后调用，用于排队同步字幕等伴生文件；不得阻塞。
	Created func(file Cloud115StrmFile, strmPath string)
}

// Cloud115StrmSyncResult 一次普通 STRM 生成的结果。Written 是成功写入（含内容未变）的文件数。
type Cloud115StrmSyncResult struct {
	Total, Written, Failed, Removed int
	Cancelled                       bool
}

// ErrStrmSyncCancelled 在开始写入前就被取消。
var ErrStrmSyncCancelled = errors.New("任务已取消")

// SyncCloud115Strm 执行普通 STRM 的四种生成模式，行为与第 5 阶段前 cron.go 中的实现保持一致：
//   - 全量（含整理后）：先报告总数；写入前被取消返回“任务已取消”；逐个写入，单个失败计入失败并继续，
//     登记失败立即返回；中途取消返回已完成部分且不报错；有失败时返回“生成结束：成功N，失败M”。
//   - 全量先清空：写入前在目录独占下清空目标目录全部内容（同一任务重试不重复清空）。
//   - 增量：先删除网盘已不存在、且归属本配置的已登记文件（归属不符的跳过），再写入全部视频；
//     单个写入失败只告警不计失败（与旧实现一致）。
func SyncCloud115Strm(ctx context.Context, output *StrmOutput, req Cloud115StrmSyncRequest) (Cloud115StrmSyncResult, error) {
	result := Cloud115StrmSyncResult{Total: len(req.Files)}
	cancelled := func() bool { return req.Cancelled != nil && req.Cancelled() }
	warn := func(format string, args ...interface{}) {
		if req.Warn != nil {
			req.Warn(format, args...)
		}
	}
	progress := func(processed, success, failed int) {
		if req.Progress != nil {
			req.Progress(result.Total, processed, success, failed)
		}
	}
	if req.Mode == StrmModeFullClear {
		// 先清空再全量重建属于重建历史数据，不触发字幕补拉。
		req.Created = nil
	}
	switch req.Mode {
	case StrmModeFull, StrmModeFullClear, StrmModeOrganize, StrmModeIncremental:
	default:
		return result, fmt.Errorf("未知的 STRM 生成模式: %s", req.Mode)
	}

	// flush 批量写入一批并按原有逐个语义汇总：strict=true（全量）时写入失败计入失败，否则（增量）只告警。
	processed := 0
	flush := func(batch []Cloud115StrmFile, strict bool) error {
		if len(batch) == 0 {
			return nil
		}
		entries := make([]StrmEntry, len(batch))
		for i, file := range batch {
			entries[i] = PlanCloud115Strm(req.Root, req.ServerURL, req.Extension, req.CloudBase, file)
		}
		outcomes := output.PublishBatch(ctx, entries)
		okFiles := make([]Cloud115StrmFile, 0, len(batch))
		okPaths := make([]string, 0, len(batch))
		okAdded := make([]bool, 0, len(batch))
		for i, outcome := range outcomes {
			if outcome.Err != nil {
				if strict {
					result.Failed++
				}
				warn("生成STRM文件失败 %s: %v", batch[i].Name, outcome.Err)
				continue
			}
			okFiles = append(okFiles, batch[i])
			okPaths = append(okPaths, entries[i].Path)
			okAdded = append(okAdded, outcome.Added)
		}
		if req.RecordBatch != nil {
			if err := req.RecordBatch(okFiles, okPaths); err != nil {
				return err
			}
		} else if req.Record != nil {
			for i, file := range okFiles {
				if err := req.Record(file, okPaths[i]); err != nil {
					return err
				}
			}
		}
		for i, file := range okFiles {
			if req.Created != nil && okAdded[i] {
				req.Created(file, okPaths[i])
			}
			result.Written++
			if strict && req.Processed != nil {
				req.Processed(file)
			}
		}
		if strict {
			processed += len(batch)
			progress(processed, result.Written, result.Failed)
		}
		return nil
	}
	// publishAll 逐个检查取消（调用方自行节流取消检查），攒满一批再写；取消时先写完已攒的部分。
	publishAll := func(strict bool) error {
		batch := make([]Cloud115StrmFile, 0, strmPublishBatchSize)
		for _, file := range req.Files {
			if cancelled() {
				result.Cancelled = true
				return flush(batch, strict)
			}
			batch = append(batch, file)
			if len(batch) >= strmPublishBatchSize {
				if err := flush(batch, strict); err != nil {
					return err
				}
				batch = batch[:0]
			}
		}
		return flush(batch, strict)
	}

	if req.Mode == StrmModeIncremental {
		present := make(map[string]bool, len(req.Files))
		for _, file := range req.Files {
			present[file.Key] = true
		}
		for _, record := range req.Existing {
			if cancelled() {
				result.Cancelled = true
				return result, nil
			}
			if present[record.Key] {
				continue
			}
			record := record
			removed, err := output.RemoveOwned(ctx, record.Key, record.LocalPath, func() error {
				if req.Forget == nil {
					return nil
				}
				return req.Forget(record)
			})
			if err != nil {
				return result, err
			}
			if removed {
				result.Removed++
			}
		}
		if err := publishAll(false); err != nil {
			return result, err
		}
		return result, nil
	}

	progress(0, 0, 0)
	if cancelled() {
		return result, ErrStrmSyncCancelled
	}
	if req.Mode == StrmModeFullClear {
		if err := output.Clear(ctx); err != nil {
			return result, fmt.Errorf("清空STRM目标目录失败: %w", err)
		}
	}
	if err := publishAll(true); err != nil {
		return result, err
	}
	if result.Cancelled {
		return result, nil
	}
	if result.Failed > 0 {
		return result, fmt.Errorf("生成结束：成功%d，失败%d", result.Written, result.Failed)
	}
	return result, nil
}
