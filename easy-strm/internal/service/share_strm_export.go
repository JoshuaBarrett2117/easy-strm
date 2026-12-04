package service

import (
	"context"
	"database/sql"
	"easy-strm/internal/dao"
	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/google/uuid"
)

type shareStrmConflict struct {
	shareIDs   map[int]bool
	labels     map[string]int
	fileCounts map[int]int
	sources    map[int]domain.ShareStrmSource
	winners    map[string]int
}

type strmExportResult struct {
	// Written 统计实际成功落盘的文件；后续登记失败仍计入，未改写跳过则不计入。
	Written int
	// SkippedDedupe 按每个来源内不重复的作品、季、集统计去重淘汰，不作为错误。
	SkippedDedupe int
	Err           error
}

const (
	shareStrmConflictPolicy    = "每个作品季集一个STRM；首次发现默认、手选粘性、有效自动选择保持；仅自动失效按可用性、大小降序、分享ID及文件ID升序候补"
	shareStrmWrittenUnit       = "个STRM文件（实际落盘；登记失败仍计入，未改写跳过不计入）"
	shareStrmSkippedDedupeUnit = "个来源内不重复的作品、季、集"
)

const shareStrmProgressBatchSize = 100

type shareExportRecoveryContext struct{}

type shareReconciliationCompletionContext struct{}

// export 仅以本地t_share_media及关联分享记录生成STRM，不访问115分享或元数据网络接口。
// 流程：准备选择 → 打开恢复检查点 → 记录任务元数据 → 获取输出锁 → 读取分类与冲突
// → 逐来源导出 → 补写 115 剩余 STRM → 全量导出时对账。
func (s *ShareStrmService) export(ctx context.Context, cfg domain.ShareStrmSettings, q domain.ShareLibraryQuery, id string) (exportErr error) {
	ctx = logger.WithTaskID(ctx, id)
	defer logShareExportLifecycle(ctx)(&exportErr)
	cfg.DedupeExport = true

	ctx, err := s.prepareExportSelections(ctx, q)
	if err != nil {
		return err
	}
	completion, scheduled := ctx.Value(shareReconciliationCompletionContext{}).(func(context.Context) error)
	checkpoint, err := s.openExportCheckpoint(ctx, scheduled)
	if err != nil {
		return err
	}
	if err := s.recordExportStart(ctx, id, cfg, q); err != nil {
		return err
	}
	ctx, output, releaseOutput, err := s.acquireExportOutput(ctx, cfg, q, id)
	if err != nil {
		return err
	}
	defer releaseOutput()
	if checkpoint.dao != nil && output != nil {
		checkpoint.dao = checkpoint.dao.ForOutputConnection(output.Store.Conn)
		ctx = context.WithValue(ctx, shareExportRecoveryContext{}, checkpoint.dao)
	}
	cats, err := s.loadExportCategories(ctx)
	if err != nil {
		return err
	}
	conflicts, total, err := s.loadExportConflicts(ctx, q)
	if err != nil {
		return err
	}

	progress := &shareExportProgress{service: s, taskID: id, cfg: cfg, query: q, output: output, total: total}
	defer func() { exportErr = errors.Join(exportErr, progress.flush(ctx)) }()
	seen := map[string]bool{}
	if err := s.exportLocalSources(ctx, cfg, q, id, cats, seen, conflicts, progress); err != nil {
		return err
	}
	remaining := s.exportRemainingStrm115(ctx, cfg, q, cats, seen)
	progress.written += remaining.Written
	if remaining.Err != nil {
		return remaining.Err
	}
	if progress.failed > 0 {
		return fmt.Errorf("导出结束：已写入%d个STRM文件，%d个本地记录失败，详情见任务记录", progress.written, progress.failed)
	}
	if err := progress.flush(ctx); err != nil {
		return err
	}
	if output == nil || !isFullShareStrmQuery(q) {
		return nil
	}
	return s.reconcileFullExport(ctx, id, output, checkpoint, scheduled, completion)
}

// logShareExportLifecycle 记录导出开始，并返回在结束时按结果记录完成日志的函数。
func logShareExportLifecycle(ctx context.Context) func(*error) {
	logEntry := logger.WithContext(ctx, "share_export")
	origin := "scheduled"
	if logger.RequestID(ctx) != "" {
		origin = "http"
	}
	logEntry.Log(logger.INFO, "分享 STRM 导出开始", logger.Fields{"event": "export_start", "origin": origin}, nil)
	return func(exportErr *error) {
		level, message := logger.INFO, "分享 STRM 导出完成"
		if *exportErr != nil {
			level, message = logger.ERROR, "分享 STRM 导出未完成"
		}
		logEntry.Log(level, message, logger.Fields{"event": "export_complete"}, *exportErr)
	}
}

// prepareExportSelections 在选择存储可用时，按查询范围同步/准备作品选择。
func (s *ShareStrmService) prepareExportSelections(ctx context.Context, q domain.ShareLibraryQuery) (context.Context, error) {
	selections, ok := s.store.(shareSelectionExportStore)
	if !ok {
		return ctx, nil
	}
	if checked, _ := ctx.Value(shareSelectionSchemaCheckedContext{}).(bool); !checked {
		if err := s.preparationStage(ctx, "selection-schema", func(ctx context.Context, _ sharePreparationReport) error {
			return selections.CheckSelectionSchema(ctx)
		}); err != nil {
			return ctx, err
		}
	}
	ctx = context.WithValue(ctx, shareSelectionSchemaCheckedContext{}, true)
	switch {
	case len(q.FileIDs) > 0:
		return ctx, s.preparationStage(ctx, "selection-work-discovery", func(ctx context.Context, report sharePreparationReport) error {
			return s.prepareSelectionWorksForFiles(ctx, selections, q.FileIDs, report)
		})
	case q.WorkKey != "":
		return ctx, s.prepareSelectionWork(ctx, selections, q.WorkKey)
	case isFullShareStrmQuery(q):
		return ctx, s.prepareSelectionWork(ctx, selections, "")
	default:
		return ctx, s.syncSelectionsAndPreflight(ctx, selections, q)
	}
}

// prepareSelectionWorksForFiles 为选中文件涉及的每个作品各准备一次选择。
func (s *ShareStrmService) prepareSelectionWorksForFiles(ctx context.Context, selections shareSelectionExportStore, fileIDs []int, report sharePreparationReport) error {
	prepared := map[string]bool{}
	for index, sourceID := range fileIDs {
		if err := ctx.Err(); err != nil {
			return err
		}
		source, err := selections.GetStrmSource(ctx, sourceID)
		if err != nil {
			return err
		}
		if !prepared[source.WorkKey] {
			if err := s.prepareSelectionWork(ctx, selections, source.WorkKey); err != nil {
				return err
			}
			prepared[source.WorkKey] = true
		}
		report(index+1, len(fileIDs))
	}
	return nil
}

func (s *ShareStrmService) syncSelectionsAndPreflight(ctx context.Context, selections shareSelectionExportStore, q domain.ShareLibraryQuery) error {
	if err := s.preparationStage(ctx, "selection-sync", func(ctx context.Context, _ sharePreparationReport) error {
		return selections.SyncSelections(ctx, "")
	}); err != nil {
		return err
	}
	return s.preparationStage(ctx, "selection-directory-preflight", func(ctx context.Context, _ sharePreparationReport) error {
		return s.preflightStrm115Scope(ctx, q)
	})
}

// shareExportCheckpoint 是导出恢复检查点及其读取时的修订号。
type shareExportCheckpoint struct {
	dao      *dao.ShareExportCheckpointDAO
	revision int64
}

// openExportCheckpoint 打开恢复检查点；手动导出在旧库缺少检查点表时降级为无检查点。
func (s *ShareStrmService) openExportCheckpoint(ctx context.Context, scheduled bool) (shareExportCheckpoint, error) {
	if s.exportDB == nil {
		return shareExportCheckpoint{}, nil
	}
	candidate := dao.NewShareExportCheckpointDAO(s.exportDB)
	schemaErr := s.preparationStage(ctx, "checkpoint-schema", func(ctx context.Context, _ sharePreparationReport) error {
		return candidate.CheckSchema(ctx)
	})
	if schemaErr != nil {
		if scheduled || !errors.Is(schemaErr, dao.ErrShareExportSchemaMissing) {
			return shareExportCheckpoint{}, schemaErr
		}
		return shareExportCheckpoint{}, nil
	}
	checkpoint := shareExportCheckpoint{dao: candidate}
	err := s.preparationStage(ctx, "checkpoint-revision", func(ctx context.Context, _ sharePreparationReport) error {
		var readErr error
		checkpoint.revision, readErr = candidate.RecoveryRevision(ctx)
		return readErr
	})
	if err != nil {
		return shareExportCheckpoint{}, err
	}
	return checkpoint, nil
}

func (s *ShareStrmService) recordExportStart(ctx context.Context, id string, cfg domain.ShareStrmSettings, q domain.ShareLibraryQuery) error {
	if s.tasks == nil {
		return nil
	}
	return s.preparationStage(ctx, "task-metadata", func(ctx context.Context, _ sharePreparationReport) error {
		return s.updateExportMetadata(ctx, id, map[string]interface{}{"share_export": true, "export_query": q, "output_path": cfg.OutputPath})
	})
}

// acquireExportOutput 复用上下文中已有的输出锁，或为本次导出等待并获取新的输出锁。
// 返回的 release 只释放本函数获取的锁。
func (s *ShareStrmService) acquireExportOutput(ctx context.Context, cfg domain.ShareStrmSettings, q domain.ShareLibraryQuery, id string) (context.Context, *StrmOutput, func(), error) {
	noop := func() {}
	output, _ := ctx.Value(shareExportOutputContext{}).(*StrmOutput)
	if s.exportDB == nil || output != nil {
		return ctx, output, noop, nil
	}
	err := s.preparationStage(ctx, "output-lock", func(ctx context.Context, _ sharePreparationReport) error {
		var lockErr error
		output, lockErr = waitStrmOutput(ctx, s.exportDB, cfg.OutputPath, "share:default", id, nil, isFullShareStrmQuery(q))
		return lockErr
	})
	if err != nil {
		if output != nil && output.Store != nil {
			output.Store.Close()
		}
		return ctx, nil, noop, err
	}
	return context.WithValue(ctx, shareExportOutputContext{}, output), output, func() { output.Store.Close() }, nil
}

func (s *ShareStrmService) loadExportCategories(ctx context.Context) ([]*domain.MediaCategory, error) {
	var cats []*domain.MediaCategory
	err := s.preparationStage(ctx, "categories", func(ctx context.Context, _ sharePreparationReport) error {
		var readErr error
		if s.categoriesContext != nil {
			cats, readErr = s.categoriesContext(ctx)
		} else {
			cats, readErr = s.categories()
		}
		return readErr
	})
	return cats, err
}

func (s *ShareStrmService) loadExportConflicts(ctx context.Context, q domain.ShareLibraryQuery) (map[string]*shareStrmConflict, int, error) {
	var conflicts map[string]*shareStrmConflict
	var total int
	err := s.preparationStage(ctx, "conflicts", func(ctx context.Context, _ sharePreparationReport) error {
		var collectErr error
		conflicts, total, collectErr = s.collectShareStrmConflicts(ctx, q)
		return collectErr
	})
	return conflicts, total, err
}

// exportLocalSources 分页遍历本地来源逐个导出，每处理一批持久化一次进度。
func (s *ShareStrmService) exportLocalSources(ctx context.Context, cfg domain.ShareStrmSettings, q domain.ShareLibraryQuery, id string, cats []*domain.MediaCategory, seen map[string]bool, conflicts map[string]*shareStrmConflict, progress *shareExportProgress) error {
	for after := 0; ; {
		rows, err := s.store.StrmSources(ctx, q, after)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		for _, source := range rows {
			if err := s.checkExportCancelled(ctx, id); err != nil {
				return err
			}
			after = source.ID
			progress.record(source.ID, s.exportLocalStrm(ctx, cfg, source, cats, seen, conflicts))
			if progress.pending >= shareStrmProgressBatchSize {
				if err := progress.flush(ctx); err != nil {
					return err
				}
			}
		}
	}
}

// checkExportCancelled 在上下文取消或任务被用户取消时返回错误。
func (s *ShareStrmService) checkExportCancelled(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.tasks != nil && s.tasks.IsCancelled(id) {
		return context.Canceled
	}
	return nil
}

// reconcileFullExport 全量导出后清理输出目录中不再属于本次导出的文件。
func (s *ShareStrmService) reconcileFullExport(ctx context.Context, id string, output *StrmOutput, checkpoint shareExportCheckpoint, scheduled bool, completion func(context.Context) error) error {
	if scheduled {
		if err := s.checkExportCancelled(ctx, id); err != nil {
			return err
		}
	}
	if _, err := output.Reconcile(ctx); err != nil {
		return err
	}
	if scheduled {
		return completion(ctx)
	}
	if checkpoint.dao != nil {
		return checkpoint.dao.MarkLegacyReconciled(ctx, checkpoint.revision)
	}
	return nil
}

// shareExportProgress 汇总导出计数并按批次持久化到任务记录。
type shareExportProgress struct {
	service *ShareStrmService
	taskID  string
	cfg     domain.ShareStrmSettings
	query   domain.ShareLibraryQuery
	output  *StrmOutput

	total, processed, written, failed, skipped, skippedDedupe int
	pending                                                   int
	sourceErrors                                              []string
}

const maxRecordedShareExportErrors = 100

func (p *shareExportProgress) record(sourceID int, result strmExportResult) {
	p.processed++
	p.pending++
	p.written += result.Written
	p.skippedDedupe += result.SkippedDedupe
	switch {
	case errors.Is(result.Err, ErrShareUnitSkipped) || errors.Is(result.Err, sql.ErrNoRows):
		p.skipped++
	case result.Err != nil:
		p.failed++
		if len(p.sourceErrors) < maxRecordedShareExportErrors {
			p.sourceErrors = append(p.sourceErrors, fmt.Sprintf("来源%d：%v", sourceID, result.Err))
		}
	}
}

// flush 持久化尚未保存的进度；即使导出已被取消也在独立超时内完成写入。
func (p *shareExportProgress) flush(ctx context.Context) error {
	if p.pending == 0 || p.service.tasks == nil {
		return nil
	}
	p.pending = 0
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	succeeded := p.processed - p.failed - p.skipped
	progressErr := p.service.tasks.UpdateProgressContext(persistCtx, p.taskID, max(p.total, p.processed), p.processed, succeeded, p.failed)
	return errors.Join(progressErr, p.service.updateExportMetadata(persistCtx, p.taskID, p.metadata()))
}

func (p *shareExportProgress) metadata() map[string]interface{} {
	metadata := map[string]interface{}{
		"exported_files": p.written, "written": p.written, "written_unit": shareStrmWrittenUnit,
		"skipped_sources": p.skipped, "skipped_dedupe": p.skippedDedupe, "skipped_dedupe_unit": shareStrmSkippedDedupeUnit,
		"output_path": p.cfg.OutputPath, "errors": p.sourceErrors, "conflict_policy": shareStrmConflictPolicy,
		"share_export": true, "export_query": p.query,
	}
	if p.output != nil {
		metadata["added"] = p.output.Added
		metadata["updated"] = p.output.Updated
		metadata["skipped"] = p.output.Skipped
		metadata["conflicts"] = p.output.Conflicts
		metadata["exported_files"] = p.output.Added + p.output.Updated
	}
	return metadata
}

func isFullShareStrmQuery(q domain.ShareLibraryQuery) bool {
	return q.WorkKey == "" && q.Keyword == "" && q.TmdbID == 0 && q.MediaType == "" && q.YearMin == 0 && q.YearMax == 0 && q.RatingMin == nil && q.RatingMax == nil && q.Genres == "" && q.Countries == "" && len(q.FileIDs) == 0
}

func shareStrmIdentity(source domain.ShareStrmSource, episode domain.ShareEpisode) string {
	return fmt.Sprintf("%s:%d:%d", source.WorkKey, episode.SeasonNumber, episode.EpisodeNumber)
}

func shareStrmSourceID(source domain.ShareStrmSource) int {
	if source.ShareID > 0 {
		return source.ShareID
	}
	return -source.ID
}

func (s *ShareStrmService) shareStrmSourceLabel(source domain.ShareStrmSource) string {
	label := s.organizer.sanitizeFolderName(strings.NewReplacer("/", " ", "\\", " ").Replace(source.ShareName))
	label = strings.Trim(label, " .-")
	if label == "" {
		label = fmt.Sprintf("分享%d", shareStrmSourceID(source))
	}
	return label
}

// shareStrmConflicts 先统计同作品同季集涉及的不同分享，保证首个来源也能得到稳定后缀。
func (s *ShareStrmService) shareStrmConflicts(ctx context.Context, q domain.ShareLibraryQuery) (map[string]*shareStrmConflict, error) {
	conflicts, _, err := s.collectShareStrmConflicts(ctx, q)
	return conflicts, err
}

func (s *ShareStrmService) collectShareStrmConflicts(ctx context.Context, q domain.ShareLibraryQuery) (map[string]*shareStrmConflict, int, error) {
	result := map[string]*shareStrmConflict{}
	total := 0
	for after := 0; ; {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		rows, err := s.store.StrmSources(ctx, q, after)
		if err != nil {
			return nil, 0, err
		}
		if len(rows) == 0 {
			return result, total, nil
		}
		total += len(rows)
		for _, source := range rows {
			if err := ctx.Err(); err != nil {
				return nil, 0, err
			}
			after = source.ID
			if _, authoritative := s.store.(shareSelectionExportStore); authoritative {
				continue
			}
			episodes := source.Episodes
			if source.Result.MediaType == "movie" {
				episodes = []domain.ShareEpisode{{}}
			}
			for _, episode := range episodes {
				identity := shareStrmIdentity(source, episode)
				conflict := result[identity]
				if conflict == nil {
					conflict = &shareStrmConflict{shareIDs: map[int]bool{}, labels: map[string]int{}, fileCounts: map[int]int{}, sources: map[int]domain.ShareStrmSource{}, winners: map[string]int{}}
					result[identity] = conflict
				}
				shareID := shareStrmSourceID(source)
				conflict.sources[source.ID] = source
				if !conflict.shareIDs[shareID] {
					conflict.shareIDs[shareID] = true
					conflict.labels[s.shareStrmSourceLabel(source)]++
				}
				conflict.fileCounts[shareID]++
				winnerID := conflict.winners[identity]
				if winnerID == 0 || betterShareStrmSource(source, conflict.sources[winnerID]) {
					conflict.winners[identity] = source.ID
				}
			}
		}
		if report, ok := ctx.Value(sharePreparationReportKey{}).(sharePreparationReport); ok {
			report(total, -1)
		}
	}
}

func betterShareStrmSource(candidate, current domain.ShareStrmSource) bool {
	if candidate.Available != current.Available {
		return candidate.Available
	}
	if candidate.FileSize != current.FileSize {
		return candidate.FileSize > current.FileSize
	}
	if shareStrmSourceID(candidate) != shareStrmSourceID(current) {
		return shareStrmSourceID(candidate) < shareStrmSourceID(current)
	}
	return candidate.ID < current.ID
}

func (s *ShareStrmService) exportLocalStrmSource(ctx context.Context, cfg domain.ShareStrmSettings, source domain.ShareStrmSource, cats []*domain.MediaCategory, seen map[string]bool, conflictMaps ...map[string]*shareStrmConflict) (result strmExportResult) {
	cfg.DedupeExport = true
	selected, hasSelection := ctx.Value(shareSelectedItemContext{}).(shareSelectedItem)
	if hasSelection {
		switch selected.selection.SourceKind {
		case "strm115":
			return s.exportSelectionStrm115(ctx, cfg, source, selected, seen)
		case "", "share":
		default:
			return strmExportResult{Err: fmt.Errorf("未知来源类型：%s", selected.selection.SourceKind)}
		}
	}
	logEntry := logger.WithContext(ctx, "share_export")
	defer func() {
		if result.Err != nil && !errors.Is(result.Err, ErrShareUnitSkipped) {
			logEntry.Log(logger.ERROR, "分享 STRM 文件导出失败", logger.Fields{"event": "export_single_error", "source_id": source.ID, "media_id": source.MediaID}, result.Err)
		}
	}()
	resources := []shareResource{{key: shareKey(source.ShareID)}, {key: fmt.Sprintf("share-config:%d", source.ShareID)}, {key: fileKey(source.ID), exclusive: true}}
	matchesForLock := shareCodeRe.FindStringSubmatch(source.URL)
	if len(matchesForLock) > 1 {
		resources = append(resources, shareResource{key: "mapping-code:" + matchesForLock[1]}, shareResource{key: "mapping:" + uuid.NewSHA1(uuid.NameSpaceURL, []byte(matchesForLock[1]+":path:"+shareCandidatePath(source.FileName))).String(), exclusive: true})
	}
	sourceEpisodes := source.Episodes
	if source.Result.MediaType == "movie" {
		sourceEpisodes = []domain.ShareEpisode{{}}
	}
	for _, ep := range sourceEpisodes {
		resources = append(resources, shareResource{key: "identity:" + shareStrmIdentity(source, ep), exclusive: true})
	}
	release, err := s.Coordinator().acquire(ctx, []int{source.ShareID}, resources...)
	if err != nil {
		return strmExportResult{Err: err}
	}
	defer release()
	if reader, ok := s.store.(shareStrmSourceReader); ok {
		fresh, err := reader.GetStrmSource(ctx, source.ID)
		if err != nil {
			return strmExportResult{Err: err}
		}
		if source.FileVersion != fresh.FileVersion || source.ShareVersion != fresh.ShareVersion || source.WorkKey != fresh.WorkKey {
			return strmExportResult{Err: ErrShareUnitSkipped}
		}
		if _, strict := ctx.Value(shareWorkReexportGuardContext{}).(func(context.Context) error); strict && !reflect.DeepEqual(source, fresh) {
			return strmExportResult{Err: dao.ErrShareExportChanged}
		}
		source = fresh
		if !hasSelection {
			conflicts, err := s.shareStrmConflicts(ctx, domain.ShareLibraryQuery{WorkKey: source.WorkKey})
			if err != nil {
				return strmExportResult{Err: err}
			}
			conflictMaps = []map[string]*shareStrmConflict{conflicts}
		}
	}
	output, _ := ctx.Value(shareExportOutputContext{}).(*StrmOutput)

	attempt, _ := ctx.Value(shareIncrementalAttemptContext{}).(*shareIncrementalAttempt)
	if attempt != nil && attempt.mappedKeys == nil {
		attempt.mappedKeys = map[string]string{}
	}

	filePath := shareCandidatePath(source.FileName)
	file := domain.ShareFileInfo{Name: path.Base(filePath), Path: filePath}
	if len(selectShareMediaFiles([]domain.ShareFileInfo{file})) == 0 {
		return strmExportResult{Err: fmt.Errorf("本地记录缺少具体视频文件，无法导出：%s", source.FileName)}
	}
	episodes := source.Episodes
	if source.Result.MediaType == "movie" {
		episodes = []domain.ShareEpisode{{}}
	} else if len(episodes) == 0 {
		return strmExportResult{Err: fmt.Errorf("电视剧文件缺少季集映射：%s", source.FileName)}
	}
	entry, err := domain.BuildShareStrmEntry(source)
	if err != nil {
		return strmExportResult{Err: err}
	}
	if guard, ok := ctx.Value(shareWorkReexportGuardContext{}).(func(context.Context) error); ok {
		if err := guard(ctx); err != nil {
			return strmExportResult{Err: err}
		}
	}
	if err := s.store.SaveStrmEntry(ctx, entry); err != nil {
		return strmExportResult{Err: err}
	}
	visited := map[string]bool{}
	conflicts := map[string]*shareStrmConflict{}
	if len(conflictMaps) > 0 && conflictMaps[0] != nil {
		conflicts = conflictMaps[0]
	}
	for _, episode := range episodes {
		if err := ctx.Err(); err != nil {
			return strmExportResult{Written: result.Written, Err: err}
		}
		if hasSelection && (episode.SeasonNumber != selected.selection.Season || episode.EpisodeNumber != selected.selection.Episode) {
			continue
		}
		current := source
		current.Result.SeasonNumber = episode.SeasonNumber
		current.Result.EpisodeNumber = episode.EpisodeNumber
		identity := shareStrmIdentity(source, episode)
		if visited[identity] {
			continue
		}
		visited[identity] = true
		conflict := conflicts[identity]
		shareID := shareStrmSourceID(source)
		if !hasSelection && cfg.DedupeExport && conflict != nil && conflict.winners[identity] != source.ID {
			result.SkippedDedupe++
			if attempt != nil {
				winner := conflict.sources[conflict.winners[identity]]
				attempt.keys[source.ID] = append(attempt.keys[source.ID], shareStrmExportKey(winner, episode, conflict, true))
			}
			continue
		}
		suffix := ""
		seenIdentity := identity
		if !cfg.DedupeExport && conflict != nil && len(conflict.shareIDs) > 1 {
			suffix = s.shareStrmSourceLabel(source)
			seenIdentity += fmt.Sprintf(":share:%d", shareID)
			if conflict.labels[suffix] > 1 {
				suffix += fmt.Sprintf("-分享%d", shareID)
			}
		}
		if !cfg.DedupeExport && conflict != nil && conflict.fileCounts[shareID] > 1 {
			if suffix != "" {
				suffix += "-"
			}
			suffix += fmt.Sprintf("文件%d", source.ID)
			seenIdentity += fmt.Sprintf(":file:%d", source.ID)
		}
		relative, pathErr := s.strmRelativePath(current, file, cats, suffix)
		if hasSelection {
			relative = selected.relative
		}
		if pathErr != nil {
			result.Err = pathErr
			return result
		}
		exportKey := shareStrmExportKey(source, episode, conflict, cfg.DedupeExport)
		if hasSelection {
			exportKey = selected.selection.ItemKey
		}
		if seen[seenIdentity] {
			if cfg.DedupeExport {
				result.SkippedDedupe++
			}
			if attempt != nil {
				if mappedKey, ok := attempt.mappedKeys[seenIdentity]; ok {
					exportKey = mappedKey
				}
				attempt.mappedKeys[seenIdentity] = exportKey
				attempt.keys[source.ID] = append(attempt.keys[source.ID], exportKey)
			}
			continue
		}
		localPath := filepath.Join(cfg.OutputPath, relative)
		normalized, pathErr := NormalizeStrmOutputPath(localPath)
		if pathErr != nil {
			result.Err = pathErr
			return result
		}
		pathRelease, pathErr := s.Coordinator().acquire(ctx, nil, shareResource{key: "path:" + normalized, exclusive: true})
		if pathErr != nil {
			result.Err = pathErr
			return result
		}
		var unlock func()
		if output != nil {
			unlock, pathErr = output.Store.LockPath(ctx, normalized)
			if pathErr != nil {
				pathRelease()
				result.Err = pathErr
				return result
			}
		}
		finishPath := func() {
			if unlock != nil {
				unlock()
			}
			pathRelease()
		}
		var writeErr error
		changed := false
		if output != nil {
			raw, _ := json.Marshal(entry)
			if attempt != nil {
				if writeErr = attempt.record(ctx, exportKey); writeErr != nil {
					finishPath()
					result.Err = writeErr
					return result
				}
			} else if recovery, ok := ctx.Value(shareExportRecoveryContext{}).(*dao.ShareExportCheckpointDAO); ok {
				if writeErr = recovery.RecordExternalPlannedKeys(ctx, source.WorkKey, []string{exportKey}); writeErr != nil {
					finishPath()
					result.Err = writeErr
					return result
				}
			}
			changed, writeErr = output.Publish(ctx, StrmEntry{Key: exportKey, Path: localPath, Content: cfg.BaseURL + "/share-strm/" + entry.ID + "\n", Mapping: string(raw), Playback: entry.ID})
		} else {
			writeErr = writeShareStrm(localPath, cfg.BaseURL+"/share-strm/"+entry.ID)
			changed = writeErr == nil
		}
		if changed {
			result.Written++
		}
		if err := writeErr; err != nil {
			finishPath()
			result.Err = err
			return result
		}
		if attempt != nil {
			attempt.mappedKeys[seenIdentity] = exportKey
			attempt.keys[source.ID] = append(attempt.keys[source.ID], exportKey)
		}
		// FilePath 保存分享内相对路径；落盘绝对路径保存在 LocalStrmPath。
		// 所有分享共用配置 -1，唯一键 (strm_config_id,file_path) 按相对路径去重；
		// 不同分享的相同相对路径会触发 ON CONFLICT，更新同一行的文件名、落盘路径和更新时间。
		if err := s.store.SaveExportedStrmFile(ctx, domain.StrmFile{StrmConfigID: -1, FileName: file.Name, FilePath: filePath, LocalStrmPath: localPath}); err != nil {
			finishPath()
			result.Err = fmt.Errorf("STRM文件已处理，但登记文件清单失败：%w", err)
			return result
		}
		finishPath()
		seen[seenIdentity] = true
		logEntry.Log(logger.DEBUG, "分享 STRM 文件处理完成", logger.Fields{"event": "export_single", "source_id": source.ID, "media_id": source.MediaID, "season": episode.SeasonNumber, "episode": episode.EpisodeNumber, "written": changed}, nil)
	}
	return result
}

func shareStrmExportKey(source domain.ShareStrmSource, episode domain.ShareEpisode, conflict *shareStrmConflict, dedupe ...bool) string {
	key := fmt.Sprintf("%d:%d:%d", source.MediaID, episode.SeasonNumber, episode.EpisodeNumber)
	shareID := shareStrmSourceID(source)
	if (len(dedupe) == 0 || !dedupe[0]) && conflict != nil && len(conflict.shareIDs) > 1 {
		key += fmt.Sprintf(":share:%d", shareID)
	}
	if (len(dedupe) == 0 || !dedupe[0]) && conflict != nil && conflict.fileCounts[shareID] > 1 {
		key += fmt.Sprintf(":file:%d", source.ID)
	}
	return key
}

// resolveStrmFileID 首次播放只逐级读取目标路径所在目录，不遍历分享中的其他目录。
func (s *ShareStrmService) resolveStrmFileID(ctx context.Context, entry domain.ShareStrmEntry, client Cloud115Client) (string, error) {
	normalized := shareCandidatePath(entry.FilePath)
	if entry.FilePath == "" || normalized == "." || strings.HasPrefix(normalized, "../") {
		return "", fmt.Errorf("播放映射缺少视频路径，请重新导出")
	}
	parts := strings.Split(strings.TrimPrefix(normalized, "/"), "/")
	cid := "0"
	transfer := &ShareTransferService{client: client}
	for i, name := range parts {
		files, _, err := transfer.fetchShareDirectory(ctx, entry.ShareCode, entry.Password, cid)
		if err != nil {
			return "", err
		}
		matches := []domain.ShareFileInfo{}
		for _, f := range files {
			info := convertToShareFileInfo(f)
			if info.Name == name {
				matches = append(matches, info)
			}
		}
		if len(matches) != 1 {
			return "", fmt.Errorf("分享路径不存在或名称不唯一：%s", strings.Join(parts[:i+1], "/"))
		}
		found := matches[0]
		if i == len(parts)-1 {
			if !found.IsDir && found.Fid != "" {
				return found.Fid, nil
			}
			return "", fmt.Errorf("本地路径对应的不是视频文件：%s", entry.FilePath)
		}
		if !found.IsDir || found.DirID == "" {
			return "", fmt.Errorf("分享路径中间项不是目录：%s", name)
		}
		cid = found.DirID
	}
	return "", fmt.Errorf("无法定位分享文件")
}

type shareExportOutputContext struct{}
type shareStrmSourceReader interface {
	GetStrmSource(context.Context, int) (domain.ShareStrmSource, error)
}
