package service

import (
	"context"
	"easy-strm/internal/dao"
	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// BehaviorStats 始终写入cron执行摘要，失败时也保留计数及前后游标。
type BehaviorStats struct {
	Fetched   int   `json:"fetched"`
	Matched   int   `json:"matched"`
	Generated int   `json:"generated"`
	Skipped   int   `json:"skipped"`
	Failed    int   `json:"failed"`
	Before    int64 `json:"checkpoint_before"`
	After     int64 `json:"checkpoint_after"`
}

// BehaviorRefresher 批量接收去重路径，不按每个事件刷新全库。
type BehaviorRefresher interface {
	RefreshBehaviorPaths(context.Context, []string) error
}

// BehaviorSyncService 编排行为增量、目录边界和身份索引，不执行全量校准。
type BehaviorSyncService struct {
	store     dao.BehaviorRepository
	remote    BehaviorRemote
	refresh   BehaviorRefresher
	serverURL func() string
}

// NewBehaviorSyncService 注入只读115客户端、持久仓储和已有Emby服务。
func NewBehaviorSyncService(store dao.BehaviorRepository, remote BehaviorRemote, refresh BehaviorRefresher, serverURL func() string) *BehaviorSyncService {
	return &BehaviorSyncService{store: store, remote: remote, refresh: refresh, serverURL: serverURL}
}

// BehaviorGenerates 仅分类P1事件，P2/P3由独立分派处理。
func BehaviorGenerates(event domain.BehaviorEvent) bool {
	switch event.Type {
	case 14, 17, 18:
		return true
	case 2, 23:
		return behaviorVideo(event.Name)
	default:
		return false
	}
}

// IsBehaviorVideoName 是否为增量同步会生成 STRM 的视频扩展名（整理后自动生成核对期望文件时复用）。
func IsBehaviorVideoName(name string) bool { return behaviorVideo(name) }

func behaviorVideo(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".mp4", ".mkv", ".ts", ".avi", ".mov", ".wmv", ".flv", ".m2ts", ".mts", ".m2t", ".mpg", ".mpeg", ".m4v", ".webm", ".vob", ".iso", ".rm", ".rmvb", ".asf", ".3gp", ".divx":
		return true
	}
	return false
}

// behaviorDebug 逐事件流程日志（DEBUG），不刷屏。
func behaviorDebug(ctx context.Context, reason string, event domain.BehaviorEvent) {
	logger.WithContext(ctx, "behavior_sync").Log(logger.DEBUG, reason, logger.Fields{"event_id": int64(event.ID), "file_id": event.FileID, "type": event.Type}, nil)
}

func behaviorLog(ctx context.Context, reason string, event domain.BehaviorEvent) {
	logger.WithContext(ctx, "behavior_sync").Log(logger.WARN, reason, logger.Fields{"event_id": int64(event.ID), "file_id": event.FileID, "type": event.Type}, nil)
}

// selectBehaviorBatch 扫描到检查点或末页，环形缓冲区只保留最老N条。
// 不在降序前N条处截断；因此积压大于N也不会丢失或饿死旧事件。
func selectBehaviorBatch(ctx context.Context, remote BehaviorRemote, cookie string, cursor int64, limit int, stats *BehaviorStats) ([]domain.BehaviorEvent, error) {
	// 115 的事件 ID 并非严格随页降序（实测 2000 条中有 25 处回升），
	// 因此不能按「ID 必须严格递减」判定数据损坏，也不能用「低于历史最低值就丢弃」
	// 的环形缓冲，否则会漏掉 ID 回升的真实事件。这里按 ID 去重收集，最后统一排序取最旧的一批。
	collected := make(map[int64]domain.BehaviorEvent, limit*2)
	for offset := 0; ; {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		page, err := remote.Events(ctx, cookie, offset)
		if err != nil {
			return nil, err
		}
		if !page.State {
			return nil, fmt.Errorf("115行为响应state=false")
		}
		stats.Fetched += len(page.List)
		hasNew := false
		for _, event := range page.List {
			id := int64(event.ID)
			if id <= 0 {
				return nil, fmt.Errorf("行为ID无效")
			}
			if id <= cursor {
				continue
			}
			hasNew = true
			if _, exists := collected[id]; exists {
				continue
			}
			collected[id] = event
		}
		if !page.NextPage {
			break
		}
		if len(page.List) == 0 {
			return nil, fmt.Errorf("行为分页为空但仍声明next_page，保留检查点")
		}
		if !hasNew {
			break
		}
		offset += len(page.List)
		if offset > limit*200 {
			break
		}
	}
	ids := make([]int64, 0, len(collected))
	for id := range collected {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(first, second int) bool { return ids[first] < ids[second] })
	if len(ids) > limit {
		ids = ids[:limit]
	}
	selected := make([]domain.BehaviorEvent, 0, len(ids))
	for _, id := range ids {
		selected = append(selected, collected[id])
	}
	return selected, nil
}

type behaviorScope struct {
	domain.BehaviorRoot
	cid string
}
type behaviorRun struct {
	service *BehaviorSyncService
	store   dao.BehaviorSession
	account int
	cookie  string
	config  int // 本轮处理的 STRM 输出 ID（字幕同步读开关用）
	roots   []behaviorScope
	stats   *BehaviorStats
	changed map[string]bool
	work    int
	skips   map[string]int
	// listings 本轮目录枚举缓存（键 cid@offset），见 list。
	listings map[string]BehaviorListing
}

// Run 在账号锁内按时间顺序处理整个选定批次；任何失败均不推进检查点。
// 入参为 STRM 配置 ID，事件过滤仅作用于该配置的目录子树，检查点独立于账号下其他配置。
func (service *BehaviorSyncService) Run(ctx context.Context, strmConfigID, limit int) (stats BehaviorStats, runErr error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Hour)
	defer cancel()
	defer func() {
		if runErr != nil {
			stats.Failed++
		}
	}()
	if strmConfigID <= 0 || limit <= 0 || limit > 20000 {
		return stats, fmt.Errorf("配置ID或max_events无效（配置ID>0且max_events在1至20000）")
	}
	store, err := service.store.Lock(ctx, strmConfigID)
	if err != nil {
		return stats, err
	}
	defer func() { runErr = errors.Join(runErr, store.Close()) }()
	stats.Before, err = store.Checkpoint(ctx)
	stats.After = stats.Before
	if err != nil {
		return stats, err
	}
	cookie, account, configured, err := store.Configuration(ctx)
	if err != nil || len(configured) == 0 {
		return stats, err
	}
	if strings.TrimSpace(cookie) == "" {
		return stats, fmt.Errorf("配置账号未保存Cookie，不能使用proapi token")
	}
	batch, err := selectBehaviorBatch(ctx, service.remote, cookie, stats.Before, limit, &stats)
	if err != nil {
		return stats, err
	}
	// 没有新事件时检查点不会变化，也无需解析配置目录：直接结束，省掉每个根目录一次限流的 115 getid 请求。
	if len(batch) == 0 {
		return stats, nil
	}
	run := &behaviorRun{service: service, store: store, account: account, cookie: cookie, config: strmConfigID, stats: &stats, changed: map[string]bool{}}
	defer run.logSkipSummary(ctx)
	resolved, err := run.resolveRoots(ctx, configured)
	if err != nil {
		return stats, err
	}
	if resolved {
		err = run.applyBatch(ctx, batch)
	} else {
		stats.Skipped += len(batch)
	}
	if err != nil {
		return stats, err
	}
	cursor := behaviorBatchCursor(stats.Before, batch)
	if err = store.Advance(ctx, cursor); err != nil {
		return stats, err
	}
	stats.After = cursor
	return stats, nil
}

// resolveRoots 校验并解析每个配置目录的网盘 CID；任一目录解析失败时返回 false，整批显式跳过且禁止回退其他目录。
func (run *behaviorRun) resolveRoots(ctx context.Context, configured []domain.BehaviorRoot) (bool, error) {
	resolved := true
	for _, root := range configured {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		root, err := normalizeBehaviorRoot(root)
		if err != nil {
			return false, err
		}
		cid, resolveErr := run.service.remote.Resolve(ctx, run.cookie, root.CloudPath)
		if resolveErr != nil || !validBehaviorID(cid) || (cid == "0" && root.CloudPath != "/") {
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			behaviorLog(ctx, fmt.Sprintf("配置%d路径解析失败，显式跳过本批次，禁止回退其他目录", root.ID), domain.BehaviorEvent{})
			resolved = false
			continue
		}
		run.roots = append(run.roots, behaviorScope{BehaviorRoot: root, cid: cid})
	}
	return resolved, nil
}

// normalizeBehaviorRoot 规范化本地输出路径（拒绝根目录与不安全路径），并校验网盘路径为规范的绝对路径。
func normalizeBehaviorRoot(root domain.BehaviorRoot) (domain.BehaviorRoot, error) {
	local, err := NormalizeStrmOutputPath(root.LocalPath)
	if err != nil || local == string(filepath.Separator) {
		return root, fmt.Errorf("配置%d输出路径不安全", root.ID)
	}
	root.LocalPath = local
	if !strings.HasPrefix(root.CloudPath, "/") || path.Clean(root.CloudPath) != root.CloudPath || strings.Contains(root.CloudPath, "\\") {
		return root, fmt.Errorf("配置%d网盘路径无效", root.ID)
	}
	return root, nil
}

// applyBatch 锁定全部输出目录，先恢复上次未完成的工作，再按顺序处理事件并刷新变化目录。
func (run *behaviorRun) applyBatch(ctx context.Context, batch []domain.BehaviorEvent) error {
	release, err := run.store.LockPaths(ctx, run.rootPaths())
	if err != nil {
		return err
	}
	defer release()
	if err := run.recoverPending(ctx); err != nil {
		return err
	}
	for _, event := range batch {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := run.handle(ctx, event); err != nil {
			// 多个 115 账号映射到同一个本地输出树时，同一路径只能有一个归属；
			// 这不是数据损坏，跳过该事件即可，不能让整轮同步失败。
			if errors.Is(err, dao.ErrBehaviorPathConflict) {
				run.skip(ctx, event, "STRM路径已被其他115账号占用")
				continue
			}
			return fmt.Errorf("事件%d: %w", event.ID, err)
		}
	}
	// 只有本批次真正改动了 STRM 才联动 Emby；无改动不读媒体库、不刷新。
	if run.service.refresh == nil || len(run.changed) == 0 {
		return nil
	}
	return run.service.refresh.RefreshBehaviorPaths(ctx, run.changedPaths())
}

func (run *behaviorRun) rootPaths() []string {
	paths := make([]string, 0, len(run.roots))
	for _, root := range run.roots {
		paths = append(paths, root.LocalPath)
	}
	return paths
}

// changedPaths 返回本批次改动过的 STRM 路径，排序去重（不再附带配置根目录，
// 否则每轮都会把整个输出根交给 Emby 映射，产生“未映射”噪声或整库刷新）。
func (run *behaviorRun) changedPaths() []string {
	paths := make([]string, 0, len(run.changed))
	for changed := range run.changed {
		paths = append(paths, changed)
	}
	sort.Strings(paths)
	return paths
}

// behaviorBatchCursor 返回处理完本批次后应推进到的检查点。
func behaviorBatchCursor(before int64, batch []domain.BehaviorEvent) int64 {
	if len(batch) == 0 {
		return before
	}
	return int64(batch[len(batch)-1].ID)
}

func (run *behaviorRun) budget(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	run.work++
	if run.work > 20000 {
		return fmt.Errorf("目录工作超过20000项，保留检查点")
	}
	return nil
}

func (run *behaviorRun) handle(ctx context.Context, event domain.BehaviorEvent) error {
	switch event.Type {
	case 22:
		run.stats.Matched++
		return run.remove(ctx, event.FileID, event)
	case 20, 24, 6:
		run.stats.Matched++
		return run.relocate(ctx, event)
	}
	if !BehaviorGenerates(event) {
		run.stats.Skipped++
		return nil
	}
	run.stats.Matched++
	node := BehaviorNode{ID: event.FileID, ParentID: event.ParentID, Name: event.Name, Size: event.Size, SHA1: event.SHA1, IsDir: event.Type == 17 || event.Type == 18}
	if event.Type == 14 {
		child, found, err := run.findChild(ctx, event.ParentID, event.FileID)
		if err != nil {
			return err
		}
		if !found {
			run.skip(ctx, event, "分享顶层项目已不存在")
			return nil
		}
		node = child
	}
	return run.generate(ctx, node, event, map[string]bool{}, 0)
}

func (run *behaviorRun) skip(ctx context.Context, event domain.BehaviorEvent, reason string) {
	run.stats.Skipped++
	if run.skips == nil {
		run.skips = map[string]int{}
	}
	run.skips[reason]++
	// 单条事件跳过属于预期内的过滤结果，逐条仅记 DEBUG；每轮结束由 logSkipSummary 汇总。
	logger.WithContext(ctx, "behavior_sync").Log(logger.DEBUG, reason, logger.Fields{"event_id": int64(event.ID), "file_id": event.FileID, "type": event.Type}, nil)
}

// logSkipSummary 每轮同步按原因汇总跳过数量，替代逐条 WARN。
func (run *behaviorRun) logSkipSummary(ctx context.Context) {
	if len(run.skips) == 0 {
		return
	}
	fields := logger.Fields{"skipped": run.stats.Skipped}
	for reason, count := range run.skips {
		fields[reason] = count
	}
	logger.WithContext(ctx, "behavior_sync").Log(logger.INFO, "行为同步跳过事件汇总", fields, nil)
}

func safeBehaviorName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\\\x00:") && !strings.ContainsAny(name, "\r\n")
}

func (run *behaviorRun) locate(ctx context.Context, node BehaviorNode) (*behaviorScope, []BehaviorNode, string, error) {
	if !validBehaviorID(node.ID) || !validBehaviorID(node.ParentID) || !safeBehaviorName(node.Name) {
		return nil, nil, "", fmt.Errorf("文件身份或名称不安全")
	}
	listing, err := run.list(ctx, node.ParentID, 0)
	if err != nil {
		return nil, nil, "", err
	}
	chain := listing.Ancestors
	if len(chain) == 0 || len(chain) > 256 || chain[0].ID != "0" || chain[len(chain)-1].ID != node.ParentID {
		return nil, nil, "", fmt.Errorf("115祖先链不完整")
	}
	seen := map[string]bool{}
	for position, ancestor := range chain {
		if !validBehaviorID(ancestor.ID) || seen[ancestor.ID] {
			return nil, nil, "", fmt.Errorf("115祖先链存在环或无效ID")
		}
		seen[ancestor.ID] = true
		if position > 0 && (ancestor.ParentID != chain[position-1].ID || !safeBehaviorName(ancestor.Name)) {
			return nil, nil, "", fmt.Errorf("115祖先链父子关系无效")
		}
	}
	for position := len(chain) - 1; position >= 0; position-- {
		for _, root := range run.roots {
			if chain[position].ID != root.cid {
				continue
			}
			relative := []string{}
			for _, ancestor := range chain[position+1:] {
				relative = append(relative, ancestor.Name)
			}
			relative = append(relative, node.Name)
			return &root, chain[position:], filepath.Join(relative...), nil
		}
	}
	return nil, nil, "", nil
}

func (run *behaviorRun) generate(ctx context.Context, node BehaviorNode, event domain.BehaviorEvent, seen map[string]bool, depth int) error {
	if err := run.budget(ctx); err != nil {
		return err
	}
	if depth > 128 || seen[node.ID] {
		return fmt.Errorf("递归目录过深或存在环")
	}
	seen[node.ID] = true
	root, ancestors, relative, err := run.locate(ctx, node)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		run.skip(ctx, event, "目录边界解析失败，显式跳过，禁止回退")
		return nil
	}
	if root == nil {
		run.skip(ctx, event, "事件不在配置目录子树内")
		return nil
	}
	for position, ancestor := range ancestors {
		components := []string{root.LocalPath}
		for _, child := range ancestors[1 : position+1] {
			components = append(components, child.Name)
		}
		item := domain.BehaviorIndex{CloudID: run.account, FileID: ancestor.ID, ParentID: ancestor.ParentID, Path: filepath.Join(components...), IsDir: true}
		if err = run.rememberDirectory(ctx, item); err != nil {
			return err
		}
	}
	if !node.IsDir {
		if !behaviorVideo(node.Name) {
			run.stats.Skipped++
			return nil
		}
		return run.write(ctx, node, *root, relative)
	}
	if err = run.rememberDirectory(ctx, domain.BehaviorIndex{CloudID: run.account, FileID: node.ID, ParentID: node.ParentID, Path: filepath.Join(root.LocalPath, relative), IsDir: true}); err != nil {
		return err
	}
	for offset := 0; ; {
		if err = run.budget(ctx); err != nil {
			return err
		}
		listing, listErr := run.list(ctx, node.ID, offset)
		if listErr != nil {
			return listErr
		}
		for _, child := range listing.Nodes {
			if child.ParentID != node.ID {
				return fmt.Errorf("递归枚举父目录不匹配")
			}
			if err = run.generate(ctx, child, event, seen, depth+1); err != nil {
				return err
			}
		}
		offset += len(listing.Nodes)
		if offset >= listing.Count {
			break
		}
		if len(listing.Nodes) == 0 {
			return fmt.Errorf("子目录分页未前进")
		}
	}
	return nil
}

func (run *behaviorRun) rememberDirectory(ctx context.Context, item domain.BehaviorIndex) error {
	old, err := run.store.Get(ctx, item.FileID)
	if err != nil {
		return err
	}
	if old != nil {
		if !old.IsDir {
			return fmt.Errorf("目录身份与已有文件冲突")
		}
		return nil
	}
	return run.store.Put(ctx, item)
}
