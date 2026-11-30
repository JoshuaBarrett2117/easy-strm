package service

import (
	"context"
	"sync"
	"time"

	"easy-strm/internal/dao"
	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
)

// 首页“待处理”区的条目键，前端按键映射标题与跳转。
const (
	PendingFailedTasks     = "failed_tasks"
	PendingReviewMedia     = "review_media"
	PendingCoolingAccounts = "cooling_accounts"
	PendingFailedCronTasks = "failed_cron_tasks"
)

// PendingFailedTaskStatuses 任务中心“失败”分组的有效状态，与前端 TASK_STATUS_GROUPS.failed 一致。
var PendingFailedTaskStatuses = []string{"failed", "partial_failed", "unknown"}

// PendingFailedCronStatuses 视为“失败的定时任务”的最近执行结果。
var PendingFailedCronStatuses = []string{"failed", "interrupted"}

// PendingFailedTaskWindow 失败任务的统计窗口（按创建时间）。
const PendingFailedTaskWindow = 24 * time.Hour

const pendingSampleLimit = 5

// PendingRef 待处理条目下的少量样例（账号、定时任务），便于首页直接显示名称。
type PendingRef struct {
	ID     int    `json:"id"`
	Name   string `json:"name"`
	Detail string `json:"detail,omitempty"`
}

// PendingItem 一类待处理事项。Error 非空表示该来源读取失败（其余条目照常返回）。
type PendingItem struct {
	Key     string       `json:"key"`
	Count   int          `json:"count"`
	Samples []PendingRef `json:"samples,omitempty"`
	Error   string       `json:"error,omitempty"`
}

// DashboardPending GET /dashboard/pending 的返回体。Since/GeneratedAt 为毫秒时间戳，前端用于跳转任务中心的时间筛选。
type DashboardPending struct {
	Items       []PendingItem `json:"items"`
	Since       int64         `json:"since"`
	GeneratedAt int64         `json:"generated_at"`
}

// DashboardPendingSources 各来源的读取函数，便于单测注入；为 nil 的来源返回读取失败。
type DashboardPendingSources struct {
	// FailedTasks 统计 since 之后创建、有效状态属于 statuses 的任务数。
	FailedTasks func(ctx context.Context, since time.Time, statuses []string) (int, error)
	// ReviewMedia 待手动核对（识别失败）的分享文件数。
	ReviewMedia func(ctx context.Context) (int, error)
	// CoolingAccounts 冷却中的 115 账号。
	CoolingAccounts func(ctx context.Context) ([]*domain.Cloud115, error)
	// CronTasks 全部定时任务（在服务内按最近结果筛选）。
	CronTasks func(ctx context.Context) ([]*domain.CronTask, error)
	Now       func() time.Time
}

// DashboardPendingService 汇总首页待处理事项：各来源并行读取、互不影响。
type DashboardPendingService struct{ sources DashboardPendingSources }

func NewDashboardPendingService(sources DashboardPendingSources) *DashboardPendingService {
	if sources.Now == nil {
		sources.Now = time.Now
	}
	return &DashboardPendingService{sources: sources}
}

// NewDashboardPendingSourcesFromServices 用现有服务组装默认来源。
func NewDashboardPendingSourcesFromServices(tasks *TaskService, shares *ShareRecordService, cloud115DAO *dao.Cloud115DAO, cron *CronService) DashboardPendingSources {
	sources := DashboardPendingSources{}
	if tasks != nil {
		sources.FailedTasks = func(ctx context.Context, since time.Time, statuses []string) (int, error) {
			result, err := tasks.ListPage(ctx, dao.TaskListFilter{Statuses: statuses, CreatedFrom: since.In(time.Local).Format(dao.TaskTimeLayout), Page: 1, PageSize: 1})
			if err != nil {
				return 0, err
			}
			return result.Total, nil
		}
	}
	if shares != nil {
		sources.ReviewMedia = func(ctx context.Context) (int, error) {
			summary, err := shares.ShareHubSummary(ctx)
			return summary.FailedFiles, err
		}
	}
	if cloud115DAO != nil {
		sources.CoolingAccounts = func(context.Context) ([]*domain.Cloud115, error) {
			return cloud115DAO.GetByStatus(domain.AccountStatusCooling)
		}
	}
	if cron != nil {
		sources.CronTasks = func(context.Context) ([]*domain.CronTask, error) { return cron.GetAll() }
	}
	return sources
}

// Get 返回四类待处理事项，顺序固定：失败任务、待核对媒体、冷却账号、失败定时任务。
func (s *DashboardPendingService) Get(ctx context.Context) *DashboardPending {
	now := s.sources.Now()
	since := now.Add(-PendingFailedTaskWindow)
	items := []PendingItem{{Key: PendingFailedTasks}, {Key: PendingReviewMedia}, {Key: PendingCoolingAccounts}, {Key: PendingFailedCronTasks}}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	run := func(index int, fill func(item *PendingItem) error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := fill(&items[index]); err != nil {
				logger.Warnf("DashboardPendingService[Get] 读取 %s 失败: %v", items[index].Key, err)
				items[index].Count = 0
				items[index].Samples = nil
				items[index].Error = "读取失败"
			}
		}()
	}
	run(0, func(item *PendingItem) error {
		if s.sources.FailedTasks == nil {
			return errPendingSourceMissing
		}
		count, err := s.sources.FailedTasks(ctx, since, PendingFailedTaskStatuses)
		item.Count = count
		return err
	})
	run(1, func(item *PendingItem) error {
		if s.sources.ReviewMedia == nil {
			return errPendingSourceMissing
		}
		count, err := s.sources.ReviewMedia(ctx)
		item.Count = count
		return err
	})
	run(2, func(item *PendingItem) error {
		if s.sources.CoolingAccounts == nil {
			return errPendingSourceMissing
		}
		accounts, err := s.sources.CoolingAccounts(ctx)
		if err != nil {
			return err
		}
		item.Count = len(accounts)
		for _, account := range accounts {
			if account == nil || len(item.Samples) >= pendingSampleLimit {
				continue
			}
			ref := PendingRef{ID: account.ID, Name: account.Name}
			if account.CoolingStartTime != nil {
				ref.Detail = account.CoolingStartTime.In(time.Local).Format("01-02 15:04") + " 起冷却"
			}
			item.Samples = append(item.Samples, ref)
		}
		return nil
	})
	run(3, func(item *PendingItem) error {
		if s.sources.CronTasks == nil {
			return errPendingSourceMissing
		}
		tasks, err := s.sources.CronTasks(ctx)
		if err != nil {
			return err
		}
		for _, task := range tasks {
			if task == nil || !containsPendingStatus(PendingFailedCronStatuses, task.LastRunStatus) {
				continue
			}
			item.Count++
			if len(item.Samples) < pendingSampleLimit {
				item.Samples = append(item.Samples, PendingRef{ID: task.ID, Name: task.TaskName, Detail: task.LastRunMessage})
			}
		}
		return nil
	})
	wg.Wait()
	return &DashboardPending{Items: items, Since: since.UnixMilli(), GeneratedAt: now.UnixMilli()}
}

type pendingError string

func (e pendingError) Error() string { return string(e) }

const errPendingSourceMissing = pendingError("来源未初始化")

func containsPendingStatus(values []string, value string) bool {
	for _, item := range values {
		if item == value {
			return true
		}
	}
	return false
}
