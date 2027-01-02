package scheduler

import (
	"context"
	"fmt"
	"path"
	"strings"
	"sync"
	"time"

	"easy-strm/internal/config"
	"easy-strm/internal/domain"
	pkglogger "easy-strm/internal/pkg/logger"
	"easy-strm/internal/service"
	"easy-strm/internal/store"
)

// behaviorIndexRebuildMaxRounds 单个输出最多续跑的回填轮数（每轮最多枚举 3600 页目录，约 1 小时）。
const behaviorIndexRebuildMaxRounds = 12

// BehaviorIndexRebuildConfig 一个 STRM 输出的重建结果。
type BehaviorIndexRebuildConfig struct {
	StrmConfigID int    `json:"strm_config_id"`
	Status       string `json:"status"` // pending / running / done / failed / skipped
	Expected     int    `json:"expected"`
	Indexed      int    `json:"already_indexed"`
	Inserted     int    `json:"inserted"`
	Unowned      int    `json:"unowned"`
	Missing      int    `json:"missing"`
	ListedDirs   int    `json:"listed_dirs"`
	Rounds       int    `json:"rounds"`
	Truncated    bool   `json:"truncated"`
	Error        string `json:"error,omitempty"`
	DurationMS   int64  `json:"duration_ms"`
}

// BehaviorIndexRebuildStatus 重建增量索引的整体进度。
type BehaviorIndexRebuildStatus struct {
	Running    bool                          `json:"running"`
	StartedAt  time.Time                     `json:"started_at"`
	FinishedAt *time.Time                    `json:"finished_at,omitempty"`
	Configs    []*BehaviorIndexRebuildConfig `json:"configs"`
}

type behaviorIndexRebuild struct {
	mu     sync.Mutex
	status *BehaviorIndexRebuildStatus
}

// rebuildHooks 便于单测替换：读取配置、读取已登记 STRM、执行一轮回填。
type rebuildHooks struct {
	config   func(id int) (*domain.StrmConfig, error)
	configs  func() ([]*domain.StrmConfig, error)
	files    func(id int) ([]*store.StrmFile, error)
	backfill func(ctx context.Context, id int, entries []service.BehaviorBackfillEntry) (service.BehaviorBackfillStats, error)
}

func defaultRebuildHooks() rebuildHooks {
	return rebuildHooks{
		config: store.GetStrmConfigByID,
		configs: func() ([]*domain.StrmConfig, error) {
			return store.GetAllStrmConfig("", "")
		},
		files: store.GetStrmFilesByConfigID,
		backfill: func(ctx context.Context, id int, entries []service.BehaviorBackfillEntry) (service.BehaviorBackfillStats, error) {
			return newBehaviorSyncService().Backfill(ctx, id, entries)
		},
	}
}

// BehaviorIndexRebuildStatus 返回最近一次重建的进度快照。
func (s *Scheduler) BehaviorIndexRebuildStatus() *BehaviorIndexRebuildStatus {
	state := &s.indexRebuild
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.status == nil {
		return nil
	}
	copied := *state.status
	copied.Configs = make([]*BehaviorIndexRebuildConfig, len(state.status.Configs))
	for i, c := range state.status.Configs {
		one := *c
		copied.Configs[i] = &one
	}
	return &copied
}

// StartBehaviorIndexRebuild 后台为指定输出（为空则全部启用增量同步的输出）重建增量索引：
// 以 t_strm_file 登记的普通 STRM 为清单，只枚举 115 目录回填 t_strm_file_index，不写任何 STRM；
// 已有索引保留，可重复执行（续跑只处理仍缺索引的文件）。与全量生成后的回填共用互斥，同一输出同时只跑一个。
func (s *Scheduler) StartBehaviorIndexRebuild(configIDs []int) (*BehaviorIndexRebuildStatus, error) {
	return s.startBehaviorIndexRebuild(configIDs, defaultRebuildHooks())
}

func (s *Scheduler) startBehaviorIndexRebuild(configIDs []int, hooks rebuildHooks) (*BehaviorIndexRebuildStatus, error) {
	targets, err := rebuildTargets(configIDs, hooks)
	if err != nil {
		return nil, err
	}
	if len(targets) == 0 {
		return nil, fmt.Errorf("没有可重建索引的 STRM 输出（需开启增量同步）")
	}
	state := &s.indexRebuild
	state.mu.Lock()
	if state.status != nil && state.status.Running {
		state.mu.Unlock()
		return s.BehaviorIndexRebuildStatus(), fmt.Errorf("重建增量索引正在运行")
	}
	status := &BehaviorIndexRebuildStatus{Running: true, StartedAt: time.Now()}
	for _, cfg := range targets {
		status.Configs = append(status.Configs, &BehaviorIndexRebuildConfig{StrmConfigID: cfg.ID, Status: "pending"})
	}
	state.status = status
	state.mu.Unlock()
	go s.runBehaviorIndexRebuild(targets, hooks)
	return s.BehaviorIndexRebuildStatus(), nil
}

func rebuildTargets(configIDs []int, hooks rebuildHooks) ([]*domain.StrmConfig, error) {
	if len(configIDs) == 0 {
		all, err := hooks.configs()
		if err != nil {
			return nil, err
		}
		var out []*domain.StrmConfig
		for _, cfg := range all {
			if cfg != nil && cfg.BehaviorSyncEnabled {
				out = append(out, cfg)
			}
		}
		return out, nil
	}
	var out []*domain.StrmConfig
	for _, id := range configIDs {
		cfg, err := hooks.config(id)
		if err != nil {
			return nil, err
		}
		if cfg == nil {
			return nil, fmt.Errorf("STRM 输出 %d 不存在", id)
		}
		out = append(out, cfg)
	}
	return out, nil
}

func (s *Scheduler) updateRebuild(id int, fn func(*BehaviorIndexRebuildConfig)) {
	state := &s.indexRebuild
	state.mu.Lock()
	defer state.mu.Unlock()
	for _, c := range state.status.Configs {
		if c.StrmConfigID == id {
			fn(c)
		}
	}
}

func (s *Scheduler) runBehaviorIndexRebuild(targets []*domain.StrmConfig, hooks rebuildHooks) {
	defer func() {
		if r := recover(); r != nil {
			pkglogger.Error("[index] 重建增量索引异常: %v", r)
		}
		state := &s.indexRebuild
		state.mu.Lock()
		now := time.Now()
		state.status.Running, state.status.FinishedAt = false, &now
		state.mu.Unlock()
	}()
	for _, cfg := range targets {
		s.rebuildOneConfig(cfg, hooks)
	}
}

// rebuildEntries 把 t_strm_file 登记转成回填清单：内容按全量生成规则计划（sha1 列保存的是定位用的网盘全路径）。
func rebuildEntries(cfg *domain.StrmConfig, files []*store.StrmFile, serverURL string) []service.BehaviorBackfillEntry {
	entries := make([]service.BehaviorBackfillEntry, 0, len(files))
	for _, file := range files {
		if file == nil || file.LocalStrmPath == "" || file.FileName == "" {
			continue
		}
		dir := path.Dir(strings.ReplaceAll(file.FilePath, "\\", "/"))
		if dir == "." || dir == "/" {
			dir = ""
		}
		planned := service.PlanCloud115Strm(cfg.LocalPath, serverURL, "", cfg.NetDiskPath, service.Cloud115StrmFile{Dir: dir, Filename: file.FileName, Sha1: file.Sha1, Account: cfg.Cloud115Id})
		entries = append(entries, service.BehaviorBackfillEntry{Path: file.LocalStrmPath, Dir: dir, Filename: file.FileName, Content: planned.Content})
	}
	return entries
}

func (s *Scheduler) rebuildOneConfig(cfg *domain.StrmConfig, hooks rebuildHooks) {
	started := time.Now()
	post := s.postOrganize()
	post.mu.Lock()
	if post.backfilling[cfg.ID] {
		post.mu.Unlock()
		s.updateRebuild(cfg.ID, func(c *BehaviorIndexRebuildConfig) {
			c.Status, c.Error = "skipped", "该输出的索引回填正在进行"
		})
		return
	}
	post.backfilling[cfg.ID] = true
	post.mu.Unlock()
	defer func() {
		post.mu.Lock()
		delete(post.backfilling, cfg.ID)
		post.mu.Unlock()
	}()
	s.updateRebuild(cfg.ID, func(c *BehaviorIndexRebuildConfig) { c.Status = "running" })
	files, err := hooks.files(cfg.ID)
	if err != nil {
		s.updateRebuild(cfg.ID, func(c *BehaviorIndexRebuildConfig) { c.Status, c.Error = "failed", err.Error() })
		return
	}
	entries := rebuildEntries(cfg, files, config.Get().ServerURL)
	log := pkglogger.WithContext(nil, "behavior_index_rebuild")
	var last service.BehaviorBackfillStats
	for round := 1; round <= behaviorIndexRebuildMaxRounds; round++ {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Minute)
		stats, runErr := hooks.backfill(ctx, cfg.ID, entries)
		cancel()
		s.updateRebuild(cfg.ID, func(c *BehaviorIndexRebuildConfig) {
			c.Rounds, c.Expected, c.Truncated = round, stats.Expected, stats.Truncated
			if round == 1 {
				c.Indexed = stats.Indexed
			}
			c.Inserted += stats.Inserted
			c.Unowned, c.Missing = stats.Unowned, stats.Missing
			c.ListedDirs += stats.Listed
			c.DurationMS = time.Since(started).Milliseconds()
		})
		last = stats
		if runErr != nil {
			s.updateRebuild(cfg.ID, func(c *BehaviorIndexRebuildConfig) { c.Status, c.Error = "failed", runErr.Error() })
			log.Log(pkglogger.WARN, "重建增量索引失败", pkglogger.Fields{"strm_config_id": cfg.ID, "round": round}, runErr)
			return
		}
		// 没截断说明已全部处理；截断但本轮一条没补上则不再空转。
		if !stats.Truncated || stats.Inserted == 0 {
			break
		}
	}
	s.updateRebuild(cfg.ID, func(c *BehaviorIndexRebuildConfig) { c.Status = "done" })
	snapshot := s.BehaviorIndexRebuildStatus()
	fields := pkglogger.Fields{"strm_config_id": cfg.ID, "duration_ms": time.Since(started).Milliseconds(), "truncated": last.Truncated}
	for _, c := range snapshot.Configs {
		if c.StrmConfigID == cfg.ID {
			fields["expected"], fields["already_indexed"], fields["inserted"], fields["unowned"], fields["missing"], fields["rounds"] = c.Expected, c.Indexed, c.Inserted, c.Unowned, c.Missing, c.Rounds
		}
	}
	log.Log(pkglogger.INFO, "重建增量索引完成", fields, nil)
}
