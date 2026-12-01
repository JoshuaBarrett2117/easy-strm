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
func (s *ShareStrmService) export(ctx context.Context, cfg domain.ShareStrmSettings, q domain.ShareLibraryQuery, id string) (exportErr error) {
	ctx = logger.WithTaskID(ctx, id)
	logEntry := logger.WithContext(ctx, "share_export")
	origin := "scheduled"
	if logger.RequestID(ctx) != "" {
		origin = "http"
	}
	logEntry.Log(logger.INFO, "分享 STRM 导出开始", logger.Fields{"event": "export_start", "origin": origin}, nil)
	defer func() {
		level, message := logger.INFO, "分享 STRM 导出完成"
		if exportErr != nil {
			level, message = logger.ERROR, "分享 STRM 导出未完成"
		}
		logEntry.Log(level, message, logger.Fields{"event": "export_complete"}, exportErr)
	}()
	cfg.DedupeExport = true
	if selections, ok := s.store.(shareSelectionExportStore); ok {
		if checked, _ := ctx.Value(shareSelectionSchemaCheckedContext{}).(bool); !checked {
			if err := s.preparationStage(ctx, "selection-schema", func(ctx context.Context, _ sharePreparationReport) error {
				return selections.CheckSelectionSchema(ctx)
			}); err != nil {
				return err
			}
		}
		ctx = context.WithValue(ctx, shareSelectionSchemaCheckedContext{}, true)
		if len(q.FileIDs) > 0 {
			if err := s.preparationStage(ctx, "selection-work-discovery", func(ctx context.Context, report sharePreparationReport) error {
				prepared := map[string]bool{}
				for index, sourceID := range q.FileIDs {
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
					report(index+1, len(q.FileIDs))
				}
				return nil
			}); err != nil {
				return err
			}
		} else if q.WorkKey != "" {
			if err := s.prepareSelectionWork(ctx, selections, q.WorkKey); err != nil {
				return err
			}
		} else {
			if isFullShareStrmQuery(q) {
				if err := s.prepareSelectionWork(ctx, selections, ""); err != nil {
					return err
				}
			} else if err := s.preparationStage(ctx, "selection-sync", func(ctx context.Context, _ sharePreparationReport) error {
				return selections.SyncSelections(ctx, "")
			}); err != nil {
				return err
			} else if err := s.preparationStage(ctx, "selection-directory-preflight", func(ctx context.Context, _ sharePreparationReport) error {
				return s.preflightStrm115Scope(ctx, q)
			}); err != nil {
				return err
			}
		}
	}
	completion, scheduled := ctx.Value(shareReconciliationCompletionContext{}).(func(context.Context) error)
	var recovery *dao.ShareExportCheckpointDAO
	var recoveryRevision int64
	if s.exportDB != nil {
		candidate := dao.NewShareExportCheckpointDAO(s.exportDB)
		if err := s.preparationStage(ctx, "checkpoint-schema", func(ctx context.Context, _ sharePreparationReport) error {
			return candidate.CheckSchema(ctx)
		}); err == nil {
			revisionErr := s.preparationStage(ctx, "checkpoint-revision", func(ctx context.Context, _ sharePreparationReport) error {
				var readErr error
				recoveryRevision, readErr = candidate.RecoveryRevision(ctx)
				return readErr
			})
			if revisionErr != nil {
				return revisionErr
			}
			recovery = candidate
		} else if scheduled || !errors.Is(err, dao.ErrShareExportSchemaMissing) {
			return err
		}
	}
	if s.tasks != nil {
		if err := s.preparationStage(ctx, "task-metadata", func(ctx context.Context, _ sharePreparationReport) error {
			return s.updateExportMetadata(ctx, id, map[string]interface{}{"share_export": true, "export_query": q, "output_path": cfg.OutputPath})
		}); err != nil {
			return err
		}
	}
	output, _ := ctx.Value(shareExportOutputContext{}).(*StrmOutput)
	if s.exportDB != nil && output == nil {
		if err := s.preparationStage(ctx, "output-lock", func(ctx context.Context, _ sharePreparationReport) error {
			var lockErr error
			output, lockErr = waitStrmOutput(ctx, s.exportDB, cfg.OutputPath, "share:default", id, nil, isFullShareStrmQuery(q))
			return lockErr
		}); err != nil {
			if output != nil && output.Store != nil {
				output.Store.Close()
			}
			return err
		}
		defer output.Store.Close()
		ctx = context.WithValue(ctx, shareExportOutputContext{}, output)
	}
	if recovery != nil && output != nil {
		recovery = recovery.ForOutputConnection(output.Store.Conn)
		ctx = context.WithValue(ctx, shareExportRecoveryContext{}, recovery)
	}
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
	if err != nil {
		return err
	}
	var conflicts map[string]*shareStrmConflict
	var total int
	err = s.preparationStage(ctx, "conflicts", func(ctx context.Context, _ sharePreparationReport) error {
		var collectErr error
		conflicts, total, collectErr = s.collectShareStrmConflicts(ctx, q)
		return collectErr
	})
	if err != nil {
		return err
	}
	after, processed, written, failed, skipped, skippedDedupe := 0, 0, 0, 0, 0, 0
	pending := 0
	sourceErrors := []string{}
	flushProgress := func() error {
		if pending == 0 || s.tasks == nil {
			return nil
		}
		pending = 0
		persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		progressErr := s.tasks.UpdateProgressContext(persistCtx, id, max(total, processed), processed, processed-failed-skipped, failed)
		metadata := map[string]interface{}{"exported_files": written, "written": written, "written_unit": shareStrmWrittenUnit, "skipped_sources": skipped, "skipped_dedupe": skippedDedupe, "skipped_dedupe_unit": shareStrmSkippedDedupeUnit, "output_path": cfg.OutputPath, "errors": sourceErrors, "conflict_policy": shareStrmConflictPolicy, "share_export": true, "export_query": q}
		if output != nil {
			metadata["added"] = output.Added
			metadata["updated"] = output.Updated
			metadata["skipped"] = output.Skipped
			metadata["conflicts"] = output.Conflicts
			metadata["exported_files"] = output.Added + output.Updated
		}
		return errors.Join(progressErr, s.updateExportMetadata(persistCtx, id, metadata))
	}
	defer func() {
		exportErr = errors.Join(exportErr, flushProgress())
	}()
	seen := map[string]bool{}
	for {
		rows, err := s.store.StrmSources(ctx, q, after)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			break
		}
		for _, source := range rows {
			if err = ctx.Err(); err != nil {
				return err
			}
			if s.tasks != nil && s.tasks.IsCancelled(id) {
				return context.Canceled
			}
			after = source.ID
			processed++
			result := s.exportLocalStrm(ctx, cfg, source, cats, seen, conflicts)
			written += result.Written
			skippedDedupe += result.SkippedDedupe
			sourceErr := result.Err
			if errors.Is(sourceErr, ErrShareUnitSkipped) || errors.Is(sourceErr, sql.ErrNoRows) {
				skipped++
			} else if sourceErr != nil {
				failed++
				if len(sourceErrors) < 100 {
					sourceErrors = append(sourceErrors, fmt.Sprintf("来源%d：%v", source.ID, sourceErr))
				}
			}
			pending++
			if pending >= shareStrmProgressBatchSize {
				if err = flushProgress(); err != nil {
					return err
				}
			}
		}
	}
	{
		remaining := s.exportRemainingStrm115(ctx, cfg, q, cats, seen)
		written += remaining.Written
		if remaining.Err != nil {
			return remaining.Err
		}
	}
	if failed > 0 {
		return fmt.Errorf("导出结束：已写入%d个STRM文件，%d个本地记录失败，详情见任务记录", written, failed)
	}
	if err = flushProgress(); err != nil {
		return err
	}
	q.Page = 0
	q.PageSize = 0
	q.Sort = ""
	q.Direction = ""
	q.Available = false
	if output != nil && isFullShareStrmQuery(q) {
		if scheduled {
			if err = ctx.Err(); err != nil {
				return err
			}
			if s.tasks != nil && s.tasks.IsCancelled(id) {
				return context.Canceled
			}
		}
		if _, err = output.Reconcile(ctx); err != nil {
			return err
		}
		if scheduled {
			return completion(ctx)
		}
		if recovery != nil {
			return recovery.MarkLegacyReconciled(ctx, recoveryRevision)
		}
	}
	return nil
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
