package service

import (
	"context"
	"crypto/sha256"
	"easy-strm/internal/dao"
	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"
)

type shareIncrementalAttemptContext struct{}
type shareExplicitFullContext struct{}
type shareSelectionPreparedContext struct{}

const shareIncrementalMaxRounds = 1000
const shareIncrementalPendingProbeLimit = 100
const shareIncrementalProgressBatchSize = 10

type shareIncrementalAttempt struct {
	record     func(context.Context, string) error
	keys       map[int][]string
	mappedKeys map[string]string
}

// ShareExportCheckpointStore 定义增量消费实际需要的持久协议，测试可替换文件外的数据库步骤。
type ShareExportCheckpointStore interface {
	CheckSchema(context.Context) error
	ReadInput(context.Context) (domain.ShareExportInput, error)
	Prepare(context.Context, domain.ShareExportInput, string) error
	RequireBaseline(context.Context) error
	DirtyBatch(context.Context, string) ([]domain.ShareExportDirty, error)
	ObserveWork(context.Context, string) ([]domain.ShareExportSourceState, error)
	WorkKeys(context.Context, string) ([]string, error)
	TargetSnapshot(context.Context, []string) (dao.ExportSnapshot, error)
	RecordPlannedKeys(context.Context, string, int64, []string) error
	CompleteWork(context.Context, domain.ShareExportDirty, int64, string, []domain.ShareExportSourceState, dao.ExportSnapshot) (int, error)
	FinishBaseline(context.Context, int64) (bool, error)
}

// ShareStrmIncrementalService 全局消费作品待办；不接受筛选条件、不执行旧全量或 FinishSnapshot。
type ShareStrmIncrementalService struct {
	exporter    *ShareStrmService
	checkpoints ShareExportCheckpointStore
}

// NewShareStrmIncrementalService 复用原导出器及安全输出；构造不自动运行或迁移。
func NewShareStrmIncrementalService(exporter *ShareStrmService, checkpoints ShareExportCheckpointStore) *ShareStrmIncrementalService {
	return &ShareStrmIncrementalService{exporter: exporter, checkpoints: checkpoints}
}

func shareExportFingerprint(input domain.ShareExportInput) (string, error) {
	input.Settings.DedupeExport = true
	raw, err := json.Marshal(struct {
		Protocol   int
		Naming     string
		Settings   domain.ShareStrmSettings
		Templates  map[string]string
		Categories []*domain.MediaCategory
	}{1, "share-item-selection-v2", input.Settings, input.Templates, input.Categories})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(raw)), nil
}

// Rebuild 重建可信历史下的作品检查点；building 续跑不重复种子，未知历史必须由独立对账入口处理。
func (s *ShareStrmIncrementalService) Rebuild(ctx context.Context, id string) error {
	if s == nil || s.checkpoints == nil || s.exporter == nil {
		return fmt.Errorf("分享增量导出未初始化")
	}
	store, ok := s.checkpoints.(ShareReconciliationCheckpointStore)
	if !ok {
		return dao.ErrShareExportBaselineRequired
	}
	return NewShareStrmScheduledService(s.exporter, store).Run(ctx, "reconciliation", id)
}

func (s *ShareStrmIncrementalService) cancelled(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.exporter.tasks != nil && s.exporter.tasks.IsCancelled(id) {
		return context.Canceled
	}
	return nil
}

// Run 执行可信基线或有界待办消费；每作品失败保留 pending，不按 seq/时间跳过变更。
func (s *ShareStrmIncrementalService) Run(ctx context.Context, id string) (runErr error) {
	ctx = logger.WithTaskID(ctx, id)
	entry := logger.WithContext(ctx, "share_incremental")
	origin := "scheduled"
	if logger.RequestID(ctx) != "" {
		origin = "http"
	}
	entry.Log(logger.INFO, "分享 STRM 增量导出开始", logger.Fields{"event": "export_start", "origin": origin}, nil)
	defer func() {
		level, message := logger.INFO, "分享 STRM 增量导出完成"
		if runErr != nil {
			level, message = logger.ERROR, "分享 STRM 增量导出未完成"
		}
		entry.Log(level, message, logger.Fields{"event": "export_complete"}, runErr)
	}()
	if s == nil || id == "" || s.exporter == nil || s.checkpoints == nil || s.exporter.exportDB == nil {
		return fmt.Errorf("分享增量导出未初始化或任务ID为空")
	}
	if err := s.checkpoints.CheckSchema(ctx); err != nil {
		return err
	}
	if selections, ok := s.exporter.store.(shareSelectionExportStore); ok {
		if err := selections.CheckSelectionSchema(ctx); err != nil {
			return err
		}
		ctx = context.WithValue(ctx, shareSelectionSchemaCheckedContext{}, true)
	}
	if reader, ok := s.checkpoints.(interface {
		ReadWatermark(context.Context) (*domain.ShareIncrementalWatermark, error)
	}); ok {
		if _, err := reader.ReadWatermark(ctx); err != nil {
			return err
		}
	}
	input, err := s.checkpoints.ReadInput(ctx)
	if err != nil {
		return err
	}
	if !input.LegacyOutputsReconciled {
		return dao.ErrShareExportBaselineRequired
	}
	if s.exporter.exportDB.Stats().MaxOpenConnections == 1 {
		return fmt.Errorf("分享增量导出需要至少两个数据库连接")
	}
	if err = validateShareStrmSettings(&input.Settings); err != nil {
		return err
	}
	input.Settings.OutputPath, err = NormalizeStrmOutputPath(input.Settings.OutputPath)
	if err != nil {
		return err
	}
	fingerprint, err := shareExportFingerprint(input)
	if err != nil {
		return err
	}
	if input.BaselineState != "ready" || input.PreparedRevision != input.ConfigRevision || input.ProtocolVersion != 1 || input.Fingerprint != fingerprint {
		return dao.ErrShareExportBaselineRequired
	}
	output, err := waitStrmOutput(ctx, s.exporter.exportDB, input.Settings.OutputPath, "share:default", id, func() bool { return s.cancelled(ctx, id) != nil }, false)
	if err != nil {
		return err
	}
	defer output.Store.Close()
	return s.runPrepared(ctx, id, input, fingerprint, output)
}

// runPrepared 在已持有输出锁的前提下，按轮次消费分享待办作品，直到待办清空并完成基线。
func (s *ShareStrmIncrementalService) runPrepared(ctx context.Context, id string, input domain.ShareExportInput, fingerprint string, output *StrmOutput) (runErr error) {
	ctx = logger.WithTaskID(ctx, id)
	ctx = s.exporter.Coordinator().batchContext(ctx, id)
	ctx = context.WithValue(ctx, shareExportOutputContext{}, output)
	explicitFull, _ := ctx.Value(shareExplicitFullContext{}).(bool)
	if !explicitFull && !baselineMatches(input, fingerprint) {
		return dao.ErrShareExportBaselineRequired
	}
	run := newIncrementalConsumption(ctx, s, id, input, output, explicitFull)
	defer func() {
		run.phase = consumptionPhaseAfter(runErr, run.phase)
		runErr = errors.Join(runErr, run.persist(ctx))
	}()
	if err := s.cancelled(ctx, id); err != nil {
		return err
	}
	if err := s.exporter.preparationStage(ctx, "checkpoint-prepare", func(ctx context.Context, _ sharePreparationReport) error {
		return s.checkpoints.Prepare(ctx, input, fingerprint)
	}); err != nil {
		return err
	}
	if err := run.consumeRounds(ctx); err != nil {
		return err
	}
	return run.finish(ctx)
}

// baselineMatches 判断增量基线是否已就绪且与当前配置、指纹一致。
func baselineMatches(input domain.ShareExportInput, fingerprint string) bool {
	return input.BaselineState == "ready" && input.LegacyOutputsReconciled &&
		input.PreparedRevision == input.ConfigRevision && input.Fingerprint == fingerprint
}

// consumptionPhaseAfter 根据运行错误推导最终阶段：取消、待重试（数据已变化）或失败。
func consumptionPhaseAfter(runErr error, phase string) string {
	switch {
	case runErr == nil:
		return phase
	case errors.Is(runErr, context.Canceled) || errors.Is(runErr, context.DeadlineExceeded):
		return "cancelled"
	case errors.Is(runErr, dao.ErrShareExportChanged):
		return "pending"
	default:
		return "failed"
	}
}

// incrementalConsumption 以命令对象承载一次增量消费的游标、计数与选择准备状态。
type incrementalConsumption struct {
	service *ShareStrmIncrementalService
	id      string
	input   domain.ShareExportInput
	output  *StrmOutput

	cursor                                         string
	processed, sources, stale, written, dedupe     int
	rounds, roundConsumed                          int
	phase                                          string
	failures                                       []error
	preserveFullMetrics                            bool
	selectionPrepared, schemaChecked, synced, full bool
}

func newIncrementalConsumption(ctx context.Context, s *ShareStrmIncrementalService, id string, input domain.ShareExportInput, output *StrmOutput, explicitFull bool) *incrementalConsumption {
	accumulated, _ := ctx.Value(shareScheduledMetadataContext{}).(map[string]interface{})
	selectionPrepared, _ := ctx.Value(shareSelectionPreparedContext{}).(bool)
	schemaChecked, _ := ctx.Value(shareSelectionSchemaCheckedContext{}).(bool)
	return &incrementalConsumption{
		service: s, id: id, input: input, output: output, phase: "consuming",
		preserveFullMetrics: accumulated["full_export_completed"] == true && accumulated["written"] != nil,
		selectionPrepared:   selectionPrepared,
		schemaChecked:       schemaChecked || selectionPrepared,
		synced:              selectionPrepared,
		full:                explicitFull,
	}
}

// consumeRounds 逐页读取待办并消费，每轮结束后确认配置未变化再持久化进度。
func (r *incrementalConsumption) consumeRounds(ctx context.Context) error {
	checkpoints := r.service.checkpoints
	for {
		if err := r.service.cancelled(ctx, r.id); err != nil {
			return err
		}
		batch, err := checkpoints.DirtyBatch(ctx, r.cursor)
		if err != nil {
			return err
		}
		if len(batch) == 0 {
			return nil
		}
		if r.rounds >= shareIncrementalMaxRounds {
			return fmt.Errorf("分享增量已达到 %d 轮消费上限，剩余待办留待下次运行：%w", shareIncrementalMaxRounds, dao.ErrShareExportChanged)
		}
		r.rounds++
		r.roundConsumed = 0
		if err := r.consumeRound(ctx, batch); err != nil {
			return err
		}
		if err := r.ensureRevisionUnchanged(ctx); err != nil {
			return err
		}
		if err := r.persist(ctx); err != nil {
			return err
		}
	}
}

func (r *incrementalConsumption) consumeRound(ctx context.Context, batch []domain.ShareExportDirty) error {
	selections, useSelections := r.selectionStore()
	var roundStates map[string][]domain.ShareExportSourceState
	if useSelections {
		var err error
		if roundStates, err = r.prepareRoundSelections(ctx, selections, batch); err != nil {
			return err
		}
	}
	for _, dirty := range batch {
		if err := r.service.cancelled(ctx, r.id); err != nil {
			return err
		}
		if dirty.WorkKey <= r.cursor {
			return fmt.Errorf("分享待办游标未推进：%q <= %q", dirty.WorkKey, r.cursor)
		}
		previous := r.cursor
		r.cursor = dirty.WorkKey
		var preparedStates []domain.ShareExportSourceState
		if useSelections {
			preparedStates = roundStates[dirty.WorkKey]
			refreshed, found, err := r.service.prepareDirtyWork(ctx, selections, dirty, previous)
			if err != nil {
				return err
			}
			if !found {
				continue
			}
			dirty = refreshed
		}
		if err := r.consumeDirty(ctx, dirty, preparedStates); err != nil {
			return err
		}
	}
	return nil
}

// selectionStore 在本次调用未预先准备选择、且存储支持选择时返回选择存储。
func (r *incrementalConsumption) selectionStore() (shareSelectionExportStore, bool) {
	if r.selectionPrepared {
		return nil, false
	}
	selections, ok := r.service.exporter.store.(shareSelectionExportStore)
	return selections, ok
}

func (r *incrementalConsumption) prepareRoundSelections(ctx context.Context, selections shareSelectionExportStore, batch []domain.ShareExportDirty) (map[string][]domain.ShareExportSourceState, error) {
	if !r.schemaChecked {
		if err := r.service.exporter.preparationStage(ctx, "selection-schema", func(ctx context.Context, _ sharePreparationReport) error {
			return selections.CheckSelectionSchema(ctx)
		}); err != nil {
			return nil, err
		}
		r.schemaChecked = true
	}
	states, err := r.service.prepareSelectionRound(ctx, r.id, selections, batch, !r.full || !r.synced)
	if err != nil {
		return nil, err
	}
	r.synced = true
	return states, nil
}

// consumeDirty 消费一个作品并累计结果；作品失败只记录，取消则立即中止。
func (r *incrementalConsumption) consumeDirty(ctx context.Context, dirty domain.ShareExportDirty, preparedStates []domain.ShareExportSourceState) error {
	count, marked, result := r.service.consumeWork(ctx, r.id, r.input, dirty, preparedStates)
	r.sources += count
	r.stale += marked
	r.written += result.Written
	r.dedupe += result.SkippedDedupe
	r.processed++
	if result.Err != nil {
		r.failures = append(r.failures, fmt.Errorf("作品 %s：%w", dirty.WorkKey, result.Err))
	} else {
		r.roundConsumed++
	}
	if errors.Is(result.Err, context.Canceled) || errors.Is(result.Err, context.DeadlineExceeded) {
		return result.Err
	}
	if r.processed%shareIncrementalProgressBatchSize == 0 {
		return r.persist(ctx)
	}
	return nil
}

func (r *incrementalConsumption) ensureRevisionUnchanged(ctx context.Context) error {
	latest, err := r.service.checkpoints.ReadInput(ctx)
	if err != nil {
		return err
	}
	if latest.ConfigRevision != r.input.ConfigRevision {
		return dao.ErrShareExportChanged
	}
	return nil
}

// finish 汇总作品失败；全部成功时以 CAS 完成基线。
func (r *incrementalConsumption) finish(ctx context.Context) error {
	if len(r.failures) > 0 {
		return errors.Join(r.failures...)
	}
	if err := r.service.cancelled(ctx, r.id); err != nil {
		return err
	}
	ready, err := r.service.checkpoints.FinishBaseline(ctx, r.input.ConfigRevision)
	if err != nil {
		return err
	}
	if !ready {
		return dao.ErrShareExportChanged
	}
	r.phase = "completed"
	return nil
}

// persist 保存进度与元数据；“已完成”阶段任何持久化失败都会降级为“失败”。
func (r *incrementalConsumption) persist(ctx context.Context) error {
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	pending, pendingErr := r.service.checkpoints.DirtyBatch(persistCtx, "")
	pendingExact := len(pending) < shareIncrementalPendingProbeLimit
	defer r.logProgress(ctx, len(pending), pendingExact, pendingErr)
	r.downgradeCompletedOn(pendingErr)
	tasks := r.service.exporter.tasks
	if tasks == nil {
		return pendingErr
	}
	var progressErr error
	if !r.preserveFullMetrics {
		progressErr = tasks.UpdateProgressContext(persistCtx, r.id, r.processed, r.processed, r.consumed(), len(r.failures))
	}
	r.downgradeCompletedOn(errors.Join(pendingErr, progressErr))
	metadataErr := r.service.exporter.updateExportMetadata(persistCtx, r.id, r.metadata(len(pending), pendingExact, pendingErr))
	if metadataErr != nil && r.phase == "completed" {
		r.phase = "failed"
		metadataErr = errors.Join(metadataErr, r.service.exporter.updateExportMetadata(persistCtx, r.id, map[string]interface{}{"phase": r.phase}))
	}
	return errors.Join(pendingErr, progressErr, metadataErr)
}

func (r *incrementalConsumption) consumed() int { return r.processed - len(r.failures) }

func (r *incrementalConsumption) downgradeCompletedOn(err error) {
	if r.phase == "completed" && err != nil {
		r.phase = "failed"
	}
}

func (r *incrementalConsumption) logProgress(ctx context.Context, pendingWorks int, pendingExact bool, pendingErr error) {
	logger.WithContext(ctx, "share_incremental").Log(logger.INFO, "分享 STRM 待办消费进度", logger.Fields{
		"event": "consumption_progress", "phase": r.phase, "rounds": r.rounds, "processed_works": r.processed,
		"consumed_works": r.consumed(), "round_consumed_works": r.roundConsumed, "pending_works": pendingWorks,
		"pending_works_exact": pendingExact && pendingErr == nil, "pending_probe_failed": pendingErr != nil, "cursor": r.cursor,
	}, pendingErr)
}

func (r *incrementalConsumption) metadata(pendingWorks int, pendingExact bool, pendingErr error) map[string]interface{} {
	metadata := map[string]interface{}{
		"share_export": true, "phase": r.phase, "consumption_rounds": r.rounds, "consumption_cursor": r.cursor,
		"processed_works": r.processed, "consumed_works": r.consumed(), "round_consumed_works": r.roundConsumed,
		"failed_works": len(r.failures), "affected_sources": r.sources, "stale_marked": r.stale, "config_revision": r.input.ConfigRevision,
		"added": r.output.Added, "updated": r.output.Updated, "skipped": r.output.Skipped, "conflicts": r.output.Conflicts,
		"consumption_written": r.written, "consumption_skipped_dedupe": r.dedupe, "written_unit": shareStrmWrittenUnit,
		"skipped_dedupe_unit": shareStrmSkippedDedupeUnit, "conflict_policy": shareStrmConflictPolicy, "pending_probe_failed": pendingErr != nil,
	}
	metadata["pending_works_exact"] = false
	if pendingErr == nil {
		metadata["pending_works"], metadata["pending_works_exact"] = pendingWorks, pendingExact
	}
	if r.phase == "completed" {
		metadata["completion_boundary"] = "finish_baseline_cas"
	}
	if !r.preserveFullMetrics {
		metadata["exported_files"], metadata["written"], metadata["skipped_dedupe"] = r.written, r.written, r.dedupe
	}
	return metadata
}

func (s *ShareStrmIncrementalService) prepareSelectionRound(ctx context.Context, id string, selections shareSelectionExportStore, batch []domain.ShareExportDirty, syncNeeded bool) (map[string][]domain.ShareExportSourceState, error) {
	// 同步前观察整页来源，防止后续作品在同步期间变化后被空输出确认；只保留本轮有界观察。
	observed := make(map[string][]domain.ShareExportSourceState, len(batch))
	for _, dirty := range batch {
		if err := s.cancelled(ctx, id); err != nil {
			return nil, err
		}
		states, err := s.checkpoints.ObserveWork(ctx, dirty.WorkKey)
		if err != nil {
			return nil, err
		}
		if states == nil {
			states = []domain.ShareExportSourceState{}
		}
		observed[dirty.WorkKey] = states
	}
	// 显式对账恢复仅在本次调用首次同步，普通增量仍按页同步；来源观察与逐作品手选校验不跳过。
	if syncNeeded {
		if err := s.exporter.syncSelectionWork(ctx, selections, ""); err != nil {
			return nil, err
		}
	}
	return observed, nil
}

func (s *ShareStrmIncrementalService) prepareDirtyWork(ctx context.Context, selections shareSelectionExportStore, dirty domain.ShareExportDirty, previous string) (domain.ShareExportDirty, bool, error) {
	if err := s.exporter.resolveSelectionWork(ctx, selections, dirty.WorkKey); err != nil {
		return dirty, false, err
	}
	refreshed, err := s.checkpoints.DirtyBatch(ctx, previous)
	if err != nil {
		return dirty, false, err
	}
	for _, candidate := range refreshed {
		if candidate.WorkKey == dirty.WorkKey {
			return candidate, true, nil
		}
	}
	return dirty, false, nil
}

func (s *ShareStrmIncrementalService) consumeWork(ctx context.Context, id string, input domain.ShareExportInput, dirty domain.ShareExportDirty, preparedStates []domain.ShareExportSourceState) (int, int, strmExportResult) {
	result := strmExportResult{}
	states, err := s.checkpoints.ObserveWork(ctx, dirty.WorkKey)
	if err != nil {
		return 0, 0, strmExportResult{Err: err}
	}
	if preparedStates != nil && !sameShareExportSourceStates(preparedStates, states) {
		return 0, 0, strmExportResult{Err: dao.ErrShareExportChanged}
	}
	observed := make(map[int]domain.ShareExportSourceState, len(states))
	for _, state := range states {
		observed[state.SourceFileID] = state
	}
	oldKeys, err := s.checkpoints.WorkKeys(ctx, dirty.WorkKey)
	if err != nil {
		return 0, 0, strmExportResult{Err: err}
	}
	if err = s.checkpoints.RecordPlannedKeys(ctx, dirty.WorkKey, dirty.Revision, oldKeys); err != nil {
		return 0, 0, strmExportResult{Err: err}
	}
	snapshot, err := s.checkpoints.TargetSnapshot(ctx, oldKeys)
	if err != nil {
		return 0, 0, strmExportResult{Err: err}
	}
	attempt := &shareIncrementalAttempt{keys: map[int][]string{}, record: func(ctx context.Context, key string) error {
		return s.checkpoints.RecordPlannedKeys(ctx, dirty.WorkKey, dirty.Revision, []string{key})
	}}
	ctx = context.WithValue(ctx, shareIncrementalAttemptContext{}, attempt)
	after, processed := 0, 0
	seen := map[string]bool{}
	var conflicts map[string]*shareStrmConflict
	if _, rereads := s.exporter.store.(shareStrmSourceReader); !rereads {
		conflicts, err = s.exporter.shareStrmConflicts(ctx, domain.ShareLibraryQuery{WorkKey: dirty.WorkKey})
		if err != nil {
			return 0, 0, strmExportResult{Err: err}
		}
	}
	for {
		rows, readErr := s.exporter.store.StrmSources(ctx, domain.ShareLibraryQuery{WorkKey: dirty.WorkKey}, after)
		if readErr != nil {
			result.Err = readErr
			return processed, 0, result
		}
		if len(rows) == 0 {
			break
		}
		for _, source := range rows {
			if err = s.cancelled(ctx, id); err != nil {
				result.Err = err
				return processed, 0, result
			}
			if source.ID <= after || source.WorkKey != dirty.WorkKey {
				result.Err = fmt.Errorf("作品来源分页或归属不一致")
				return processed, 0, result
			}
			after = source.ID
			processed++
			state, exists := observed[source.ID]
			if !exists || state.State != "active" || state.FileVersion != source.FileVersion || state.ShareVersion != source.ShareVersion || state.MediaID != source.MediaID || state.ShareID != source.ShareID || state.EpisodeSignature != shareSourceEpisodeSignature(source) {
				result.Err = dao.ErrShareExportChanged
				return processed, 0, result
			}
			sourceResult := s.exporter.exportLocalStrm(ctx, input.Settings, source, input.Categories, seen, conflicts)
			result.Written += sourceResult.Written
			result.SkippedDedupe += sourceResult.SkippedDedupe
			if sourceResult.Err != nil {
				result.Err = sourceResult.Err
				return processed, 0, result
			}
		}
	}
	remaining := s.exporter.exportRemainingStrm115(ctx, input.Settings, domain.ShareLibraryQuery{WorkKey: dirty.WorkKey}, input.Categories, seen)
	result.Written += remaining.Written
	if remaining.Err != nil {
		result.Err = remaining.Err
		return processed, 0, result
	}
	for index := range states {
		if states[index].State == "active" {
			states[index].ExportKeys = attempt.keys[states[index].SourceFileID]
			if len(states[index].ExportKeys) == 0 {
				result.Err = dao.ErrShareExportChanged
				return processed, 0, result
			}
		}
	}
	if err = s.cancelled(ctx, id); err != nil {
		result.Err = err
		return processed, 0, result
	}
	if _, selected := s.exporter.store.(shareSelectionExportStore); selected {
		latestStates, observeErr := s.checkpoints.ObserveWork(ctx, dirty.WorkKey)
		if observeErr != nil || !sameShareExportSourceStates(states, latestStates) {
			result.Err = errors.Join(observeErr, dao.ErrShareExportChanged)
			return processed, 0, result
		}
	}
	var marked int
	if checkpoints, ok := s.checkpoints.(interface {
		CompleteSelectionWork(context.Context, domain.ShareExportDirty, int64, string, []domain.ShareExportSourceState, dao.ExportSnapshot, []string) (int, error)
	}); ok {
		keys := make([]string, 0, len(seen))
		for key := range seen {
			keys = append(keys, key)
		}
		marked, err = checkpoints.CompleteSelectionWork(ctx, dirty, input.ConfigRevision, id, states, snapshot, keys)
	} else {
		marked, err = s.checkpoints.CompleteWork(ctx, dirty, input.ConfigRevision, id, states, snapshot)
	}
	result.Err = err
	return processed, marked, result
}

func sameShareExportSourceStates(first, second []domain.ShareExportSourceState) bool {
	if len(first) != len(second) {
		return false
	}
	byID := make(map[int]domain.ShareExportSourceState, len(first))
	for _, state := range first {
		state.ExportKeys = nil
		byID[state.SourceFileID] = state
	}
	for _, state := range second {
		state.ExportKeys = nil
		if !reflect.DeepEqual(byID[state.SourceFileID], state) {
			return false
		}
	}
	return true
}
