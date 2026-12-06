package scheduler

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"easy-strm/internal/domain"
	"easy-strm/internal/service"
)

// 周期边界：last_run_at 在运行结束才写（比 cron 准点晚几秒），与周期相同的 cron 不能每隔一轮“未到周期”。
func TestBehaviorScheduleNotDueBoundary(t *testing.T) {
	now := time.Date(2026, 12, 6, 15, 0, 0, 0, time.UTC)
	at := func(ago time.Duration) *time.Time { value := now.Add(-ago); return &value }
	cases := []struct {
		name     string
		interval int
		last     *time.Time
		notDue   bool
	}{
		{"首次运行", 600, nil, false},
		{"未设周期", 0, at(time.Second), false},
		{"上轮结束晚5秒（cron 10 分钟）", 600, at(595 * time.Second), false},
		{"上轮结束晚50秒", 600, at(550 * time.Second), false},
		{"刚好进入容差", 600, at(540 * time.Second), false},
		{"距上轮不足周期-容差", 600, at(539 * time.Second), true},
		{"刚跑完", 600, at(10 * time.Second), true},
		{"短周期按四分之一容差", 120, at(91 * time.Second), false},
		{"短周期未到", 120, at(89 * time.Second), true},
	}
	for _, tc := range cases {
		got := behaviorScheduleNotDueAt(domain.BehaviorSyncSchedule{Interval: tc.interval, LastRunAt: tc.last}, now)
		if got != tc.notDue {
			t.Errorf("%s: notDue=%v，期望 %v", tc.name, got, tc.notDue)
		}
	}
}

func TestMatchPostOrganizeOutputs(t *testing.T) {
	configs := []*domain.StrmConfig{
		{ID: 1, Cloud115Id: 2, NetDiskPath: "/影视资源", LocalPath: "/strm/115/影视资源"},
		{ID: 2, Cloud115Id: 3, NetDiskPath: "/影视资源", LocalPath: "/strm/115/影视资源"},
		{ID: 3, Cloud115Id: 2, NetDiskPath: "/其他/", LocalPath: "/strm/115/其他"},
		{ID: 4, Cloud115Id: 2, NetDiskPath: "/影视", LocalPath: "/strm/115/影视"},
	}
	targets := organizedCloudPaths([]service.OrganizeResult{
		{Success: true, NewPath: "/影视资源/国产剧/某剧 (2026)/Season 1/某剧.S01E01.mkv"},
		{Success: true, Skipped: true, NewPath: "/影视资源/国产剧/跳过.mkv"},
		{Success: false, NewPath: "/影视资源/国产剧/失败.mkv"},
		{Success: true, NewPath: "/影视资源/国产剧/某剧 (2026)/Season 1/某剧.S01E01.nfo"},
		{Success: true, NewPath: "123/相对路径.mkv"},
	})
	matched := matchPostOrganizeOutputs(configs, 2, targets)
	if len(matched) != 1 || matched[0].cfg.ID != 1 {
		t.Fatalf("应只匹配同账号且网盘目录包含目标的配置1（不能前缀误中 /影视），实际 %+v", matched)
	}
	want := filepath.Join("/strm/115/影视资源", "国产剧", "某剧 (2026)", "Season 1", "某剧.S01E01.strm")
	if len(matched[0].expected) != 1 || matched[0].expected[0] != want {
		t.Fatalf("期望 STRM %v，实际 %v", want, matched[0].expected)
	}
}

// 整理成功 → 防抖后跑一次增量同步 → 期望文件缺失则重试 → 仍缺回退整理后生成；未启用增量的输出直接整理后生成。
func TestOrganizeSucceededTriggersBehaviorSyncThenFallback(t *testing.T) {
	previousDelay, previousRetry, previousAttempts := postOrganizeDelay, postOrganizeRetry, postOrganizeAttempts
	postOrganizeDelay, postOrganizeRetry, postOrganizeAttempts = 10*time.Millisecond, 10*time.Millisecond, 2
	t.Cleanup(func() {
		postOrganizeDelay, postOrganizeRetry, postOrganizeAttempts = previousDelay, previousRetry, previousAttempts
	})

	var mu sync.Mutex
	behaviorRuns, organizeRuns := map[int]int{}, map[int]int{}
	exists := map[string]bool{}
	done := make(chan int, 10)
	hooks := postOrganizeHooks{
		configs: func() ([]*domain.StrmConfig, error) {
			return []*domain.StrmConfig{
				{ID: 1, Cloud115Id: 2, NetDiskPath: "/影视资源", LocalPath: "/strm/a", BehaviorSyncEnabled: true},
				{ID: 5, Cloud115Id: 2, NetDiskPath: "/影视资源/国产剧", LocalPath: "/strm/b"},
			}, nil
		},
		behavior: func(_ context.Context, configID int) (service.BehaviorStats, error) {
			mu.Lock()
			defer mu.Unlock()
			behaviorRuns[configID]++
			done <- configID
			return service.BehaviorStats{}, nil
		},
		organize: func(cfg *domain.StrmConfig) error {
			mu.Lock()
			defer mu.Unlock()
			organizeRuns[cfg.ID]++
			done <- -cfg.ID
			return nil
		},
		fileExists: func(target string) bool {
			mu.Lock()
			defer mu.Unlock()
			return exists[target]
		},
	}
	scheduler := &Scheduler{}
	cloud := 2
	source := &domain.MediaSource{ID: 10, SourceType: domain.SourceTypeCloud115, Cloud115ID: &cloud}
	results := []service.OrganizeResult{{Success: true, NewPath: "/影视资源/国产剧/某剧/S01E01.mkv"}, {Success: true, NewPath: "/影视资源/国产剧/某剧/S01E02.mkv"}}
	// 连续两次整理只合并为一轮。
	scheduler.handleOrganizeSucceeded(context.Background(), source, results[:1], hooks)
	scheduler.handleOrganizeSucceeded(context.Background(), source, results[1:], hooks)

	wait := func(want int) {
		t.Helper()
		select {
		case got := <-done:
			if got != want {
				t.Fatalf("事件 %d，期望 %d", got, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("等待 %d 超时", want)
		}
	}
	// 输出5未启用增量：直接整理后生成；输出1：增量同步一次，缺文件重试一次，仍缺回退。
	got := map[int]int{}
	for i := 0; i < 4; i++ {
		select {
		case value := <-done:
			got[value]++
		case <-time.After(2 * time.Second):
			t.Fatalf("超时，已收到 %v", got)
		}
	}
	if got[-5] != 1 || got[1] != 2 || got[-1] != 1 {
		t.Fatalf("执行序列 %v，期望 输出5整理后生成1次、输出1增量2次后回退1次", got)
	}

	// 增量同步生成了期望文件：只跑一次，不回退。
	mu.Lock()
	exists[filepath.Join("/strm/a", "国产剧", "某剧", "S01E01.strm")] = true
	mu.Unlock()
	hooks.configs = func() ([]*domain.StrmConfig, error) {
		return []*domain.StrmConfig{{ID: 1, Cloud115Id: 2, NetDiskPath: "/影视资源", LocalPath: "/strm/a", BehaviorSyncEnabled: true}}, nil
	}
	scheduler.handleOrganizeSucceeded(context.Background(), source, results[:1], hooks)
	wait(1)
	select {
	case value := <-done:
		t.Fatalf("文件已生成不应再执行，收到 %d", value)
	case <-time.After(100 * time.Millisecond):
	}
}
