package scheduler

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"easy-strm/internal/config"
	"easy-strm/internal/dao"
	"easy-strm/internal/domain"
	pkglogger "easy-strm/internal/pkg/logger"
	"easy-strm/internal/service"
	"easy-strm/internal/store"

	"github.com/google/uuid"
)

// 整理成功后自动生成 STRM：
//   - 按整理目标的网盘路径找出同账号、网盘目录包含该路径的 STRM 输出；
//   - 每个输出防抖合并（postOrganizeDelay），同一输出短时间内多次整理只跑一轮；
//   - 启用了操作事件增量同步的输出：立即跑一次该输出的增量同步（不受周期节流），之后核对本次整理文件的
//     .strm 是否已生成，没有则稍后重试（115 行为事件可能略有延迟），重试仍缺才回退为一次“整理后生成”（全量保留）；
//   - 未启用增量同步的输出：直接创建“整理后生成”任务（与整理结果弹窗按钮相同的执行语义）。
var (
	postOrganizeDelay    = 45 * time.Second
	postOrganizeRetry    = 2 * time.Minute
	postOrganizeAttempts = 3
)

type postOrganizeJob struct {
	expected map[string]bool // 期望出现的本地 .strm 绝对路径
	attempt  int
	timer    *time.Timer
}

type postOrganizeState struct {
	mu          sync.Mutex
	jobs        map[int]*postOrganizeJob
	backfilling map[int]bool
}

func (s *Scheduler) postOrganize() *postOrganizeState {
	s.postOnce.Do(func() {
		s.post = &postOrganizeState{jobs: map[int]*postOrganizeJob{}, backfilling: map[int]bool{}}
	})
	return s.post
}

// postOrganizeHooks 便于单测替换：读取 STRM 输出、执行增量同步、创建整理后生成任务。
type postOrganizeHooks struct {
	configs    func() ([]*domain.StrmConfig, error)
	behavior   func(ctx context.Context, configID int) (service.BehaviorStats, error)
	organize   func(cfg *domain.StrmConfig) error
	fileExists func(string) bool
}

func (s *Scheduler) defaultPostOrganizeHooks() postOrganizeHooks {
	return postOrganizeHooks{
		configs: func() ([]*domain.StrmConfig, error) { return dao.NewStrmConfigDAO().GetAll("id", "asc") },
		behavior: func(ctx context.Context, configID int) (service.BehaviorStats, error) {
			return newBehaviorSyncService().Run(ctx, configID, 500)
		},
		organize: s.startAutoOrganizeGenerate,
		fileExists: func(target string) bool {
			info, err := os.Stat(target)
			return err == nil && info.Mode().IsRegular()
		},
	}
}

// OrganizeSucceeded 是 OrganizeService 的整理成功回调（手动整理、自动整理、转存后整理都会触发）。
func (s *Scheduler) OrganizeSucceeded(ctx context.Context, source *domain.MediaSource, results []service.OrganizeResult) {
	s.handleOrganizeSucceeded(ctx, source, results, s.defaultPostOrganizeHooks())
}

func (s *Scheduler) handleOrganizeSucceeded(ctx context.Context, source *domain.MediaSource, results []service.OrganizeResult, hooks postOrganizeHooks) {
	if source == nil || source.SourceType != domain.SourceTypeCloud115 || source.Cloud115ID == nil {
		return
	}
	targets := organizedCloudPaths(results)
	if len(targets) == 0 {
		return
	}
	configs, err := hooks.configs()
	if err != nil {
		pkglogger.Warn("[post-organize] 读取STRM输出失败，跳过自动生成: %v", err)
		return
	}
	matched := matchPostOrganizeOutputs(configs, *source.Cloud115ID, targets)
	if len(matched) == 0 {
		pkglogger.Debug("[post-organize] 整理目标不在任何 STRM 输出的网盘目录内: source_id=%d", source.ID)
		return
	}
	state := s.postOrganize()
	state.mu.Lock()
	defer state.mu.Unlock()
	for _, item := range matched {
		job := state.jobs[item.cfg.ID]
		if job == nil {
			job = &postOrganizeJob{expected: map[string]bool{}}
			state.jobs[item.cfg.ID] = job
		}
		for _, target := range item.expected {
			job.expected[target] = true
		}
		job.attempt = 0
		if job.timer != nil {
			job.timer.Stop()
		}
		cfg := item.cfg
		job.timer = time.AfterFunc(postOrganizeDelay, func() { s.runPostOrganize(context.WithoutCancel(ctx), cfg, hooks) })
		pkglogger.Info("[post-organize] 整理成功，已安排 STRM 输出%d 自动生成（%d 个文件，增量同步=%v）", cfg.ID, len(item.expected), cfg.BehaviorSyncEnabled)
	}
}

// runPostOrganize 执行一轮：增量同步 → 核对 → 重试或回退。job 在执行期间从表中摘下，期间新的整理会建新 job。
func (s *Scheduler) runPostOrganize(ctx context.Context, cfg *domain.StrmConfig, hooks postOrganizeHooks) {
	state := s.postOrganize()
	state.mu.Lock()
	job := state.jobs[cfg.ID]
	delete(state.jobs, cfg.ID)
	state.mu.Unlock()
	if job == nil {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			pkglogger.Error("[post-organize] STRM 输出%d 自动生成异常: %v", cfg.ID, r)
		}
	}()
	if !cfg.BehaviorSyncEnabled {
		if err := hooks.organize(cfg); err != nil {
			pkglogger.Warn("[post-organize] STRM 输出%d 创建整理后生成任务失败: %v", cfg.ID, err)
		}
		return
	}
	stats, err := hooks.behavior(ctx, cfg.ID)
	if err != nil {
		pkglogger.Warn("[post-organize] STRM 输出%d 增量同步失败: %v", cfg.ID, err)
	} else {
		pkglogger.Info("[post-organize] STRM 输出%d 增量同步完成：拉取%d 命中%d 生成%d 跳过%d", cfg.ID, stats.Fetched, stats.Matched, stats.Generated, stats.Skipped)
	}
	missing := map[string]bool{}
	for target := range job.expected {
		if !hooks.fileExists(target) {
			missing[target] = true
		}
	}
	if len(missing) == 0 {
		return
	}
	job.attempt++
	if job.attempt >= postOrganizeAttempts {
		pkglogger.Warn("[post-organize] STRM 输出%d 增量同步后仍缺 %d 个 STRM，回退为整理后生成", cfg.ID, len(missing))
		if err := hooks.organize(cfg); err != nil {
			pkglogger.Warn("[post-organize] STRM 输出%d 创建整理后生成任务失败: %v", cfg.ID, err)
		}
		return
	}
	pkglogger.Info("[post-organize] STRM 输出%d 仍缺 %d 个 STRM（行为事件可能尚未出现），%s 后重试", cfg.ID, len(missing), postOrganizeRetry)
	state.mu.Lock()
	defer state.mu.Unlock()
	if pending := state.jobs[cfg.ID]; pending != nil {
		// 期间又有新的整理：并入它的期望集合，由它的定时器负责下一轮。
		for target := range missing {
			pending.expected[target] = true
		}
		return
	}
	job.expected = missing
	state.jobs[cfg.ID] = job
	job.timer = time.AfterFunc(postOrganizeRetry, func() { s.runPostOrganize(ctx, cfg, hooks) })
}

// startAutoOrganizeGenerate 创建与整理结果弹窗“生成 STRM”相同语义的任务（全量保留），任务列表可见。
// 与手动按钮不同，这里不改写 STRM 输出的网盘目录。
func (s *Scheduler) startAutoOrganizeGenerate(cfg *domain.StrmConfig) error {
	strmConfig, err := store.GetStrmConfigByID(cfg.ID)
	if err != nil || strmConfig == nil {
		return fmt.Errorf("STRM输出%d不存在: %v", cfg.ID, err)
	}
	account, err := store.GetCloud115ByID(strmConfig.Cloud115Id)
	if err != nil || account == nil {
		return fmt.Errorf("115账号%d不存在: %v", strmConfig.Cloud115Id, err)
	}
	taskID := uuid.New().String()
	if err = s.tasks.Create(taskID, string(domain.TaskTypeStrmGenerate), fmt.Sprintf("STRM生成(整理后·自动) - %s", strmConfig.NetDiskPath)); err != nil {
		return err
	}
	go func() {
		defer func() {
			if r := recover(); r != nil {
				s.tasks.SetError(taskID, fmt.Sprintf("Internal error: %v", r))
			}
		}()
		s.tasks.UpdateStatus(taskID, domain.TaskStatusRunning)
		result, runErr := s.RunOrganizeStrmGenerate(strmConfig, account, taskID)
		if runErr != nil {
			s.tasks.SetError(taskID, runErr.Error())
			return
		}
		s.tasks.UpdateStatus(taskID, domain.TaskStatusCompleted)
		pkglogger.Info("[post-organize] 整理后自动生成完成: task=%s config=%d total=%d", taskID, strmConfig.ID, result.Total)
	}()
	return nil
}

// organizedCloudPaths 取出本次整理成功（非跳过）的 115 新路径，规范化为绝对路径。
func organizedCloudPaths(results []service.OrganizeResult) []string {
	seen := map[string]bool{}
	paths := []string{}
	for _, result := range results {
		if !result.Success || result.Skipped {
			continue
		}
		target := strings.ReplaceAll(strings.TrimSpace(result.NewPath), "\\", "/")
		if !strings.HasPrefix(target, "/") {
			continue
		}
		target = path.Clean(target)
		if !seen[target] {
			seen[target] = true
			paths = append(paths, target)
		}
	}
	sort.Strings(paths)
	return paths
}

type postOrganizeMatch struct {
	cfg      *domain.StrmConfig
	expected []string
}

// matchPostOrganizeOutputs 同账号、网盘目录等于或包含整理目标的 STRM 输出；期望 .strm 路径 =
// 本地输出目录 + 相对路径（视频文件扩展名换成 .strm，与增量/全量生成的布局一致）。
func matchPostOrganizeOutputs(configs []*domain.StrmConfig, cloud115ID int, targets []string) []postOrganizeMatch {
	var matched []postOrganizeMatch
	for _, cfg := range configs {
		if cfg == nil || cfg.Cloud115Id != cloud115ID || strings.TrimSpace(cfg.LocalPath) == "" {
			continue
		}
		base := path.Clean("/" + strings.Trim(strings.ReplaceAll(strings.TrimSpace(cfg.NetDiskPath), "\\", "/"), "/"))
		item := postOrganizeMatch{cfg: cfg}
		hit := false
		for _, target := range targets {
			relative := ""
			switch {
			case base == "/":
				relative = strings.TrimPrefix(target, "/")
			case target == base:
				relative = ""
			case strings.HasPrefix(target, base+"/"):
				relative = strings.TrimPrefix(target, base+"/")
			default:
				continue
			}
			hit = true
			if relative == "" || !service.IsBehaviorVideoName(relative) {
				continue
			}
			strm := strings.TrimSuffix(relative, path.Ext(relative)) + ".strm"
			item.expected = append(item.expected, filepath.Join(cfg.LocalPath, filepath.FromSlash(strm)))
		}
		if hit {
			matched = append(matched, item)
		}
	}
	return matched
}

// startBehaviorBackfill 全量/整理后生成完成后，为启用增量同步的输出异步回填身份索引；同一输出同时只跑一个。
func (s *Scheduler) startBehaviorBackfill(strmConfig *store.StrmConfig, files []service.Cloud115StrmFile) {
	if strmConfig == nil || !strmConfig.BehaviorSyncEnabled || len(files) == 0 {
		return
	}
	state := s.postOrganize()
	state.mu.Lock()
	if state.backfilling[strmConfig.ID] {
		state.mu.Unlock()
		pkglogger.Info("[cron] STRM 输出%d 索引回填已在进行，本次跳过", strmConfig.ID)
		return
	}
	state.backfilling[strmConfig.ID] = true
	state.mu.Unlock()
	serverURL := config.Get().ServerURL
	entries := make([]service.BehaviorBackfillEntry, 0, len(files))
	for _, file := range files {
		planned := service.PlanCloud115Strm(strmConfig.LocalPath, serverURL, "", strmConfig.NetDiskPath, file)
		entries = append(entries, service.BehaviorBackfillEntry{Path: planned.Path, Dir: file.Dir, Filename: file.Filename, Content: planned.Content})
	}
	configID := strmConfig.ID
	go func() {
		defer func() {
			if r := recover(); r != nil {
				pkglogger.Error("[cron] STRM 输出%d 索引回填异常: %v", configID, r)
			}
			state.mu.Lock()
			delete(state.backfilling, configID)
			state.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Minute)
		defer cancel()
		newBehaviorSyncService().BackfillLogged(ctx, configID, entries)
	}()
}
