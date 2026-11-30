package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"easy-strm/internal/domain"
)

func TestDashboardPendingAggregatesSources(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	cooling := now.Add(-3 * time.Minute)
	var gotSince time.Time
	var gotStatuses []string
	service := NewDashboardPendingService(DashboardPendingSources{
		Now: func() time.Time { return now },
		FailedTasks: func(_ context.Context, since time.Time, statuses []string) (int, error) {
			gotSince, gotStatuses = since, statuses
			return 7, nil
		},
		ReviewMedia: func(context.Context) (int, error) { return 12, nil },
		CoolingAccounts: func(context.Context) ([]*domain.Cloud115, error) {
			return []*domain.Cloud115{{ID: 3, Name: "主号", CoolingStartTime: &cooling}, {ID: 4, Name: "副号"}}, nil
		},
		CronTasks: func(context.Context) ([]*domain.CronTask, error) {
			return []*domain.CronTask{
				{ID: 1, TaskName: "STRM 同步", LastRunStatus: "failed", LastRunMessage: "token 失效"},
				{ID: 2, TaskName: "清理", LastRunStatus: "success"},
				{ID: 5, TaskName: "对账", LastRunStatus: "interrupted"},
				{ID: 6, TaskName: "未执行"},
			}, nil
		},
	})
	result := service.Get(context.Background())
	if result.GeneratedAt != now.UnixMilli() || result.Since != now.Add(-24*time.Hour).UnixMilli() {
		t.Fatalf("time window: %+v", result)
	}
	if !gotSince.Equal(now.Add(-24*time.Hour)) || len(gotStatuses) != 3 || gotStatuses[0] != "failed" {
		t.Fatalf("failed task filter: %v %v", gotSince, gotStatuses)
	}
	keys := []string{PendingFailedTasks, PendingReviewMedia, PendingCoolingAccounts, PendingFailedCronTasks}
	counts := []int{7, 12, 2, 2}
	for index, item := range result.Items {
		if item.Key != keys[index] || item.Count != counts[index] || item.Error != "" {
			t.Fatalf("item %d: %+v", index, item)
		}
	}
	accounts := result.Items[2].Samples
	if len(accounts) != 2 || accounts[0].Name != "主号" || accounts[0].Detail == "" || accounts[1].Detail != "" {
		t.Fatalf("cooling samples: %+v", accounts)
	}
	crons := result.Items[3].Samples
	if len(crons) != 2 || crons[0].ID != 1 || crons[0].Detail != "token 失效" || crons[1].ID != 5 {
		t.Fatalf("cron samples: %+v", crons)
	}
}

func TestDashboardPendingIsolatesFailures(t *testing.T) {
	service := NewDashboardPendingService(DashboardPendingSources{
		FailedTasks: func(context.Context, time.Time, []string) (int, error) { return 3, errors.New("redis down") },
		ReviewMedia: func(context.Context) (int, error) { return 4, nil },
		CoolingAccounts: func(context.Context) ([]*domain.Cloud115, error) {
			return nil, errors.New("pg down")
		},
		// CronTasks 未注入
	})
	result := service.Get(context.Background())
	if result.Items[0].Error == "" || result.Items[0].Count != 0 {
		t.Fatalf("failed source should be zeroed with error: %+v", result.Items[0])
	}
	if result.Items[1].Error != "" || result.Items[1].Count != 4 {
		t.Fatalf("healthy source affected: %+v", result.Items[1])
	}
	if result.Items[2].Error == "" || result.Items[3].Error == "" {
		t.Fatalf("missing/failed sources must report error: %+v", result.Items)
	}
}

func TestDashboardPendingSampleLimit(t *testing.T) {
	accounts := []*domain.Cloud115{}
	for i := 1; i <= 8; i++ {
		accounts = append(accounts, &domain.Cloud115{ID: i, Name: "acc"})
	}
	service := NewDashboardPendingService(DashboardPendingSources{
		FailedTasks:     func(context.Context, time.Time, []string) (int, error) { return 0, nil },
		ReviewMedia:     func(context.Context) (int, error) { return 0, nil },
		CoolingAccounts: func(context.Context) ([]*domain.Cloud115, error) { return accounts, nil },
		CronTasks:       func(context.Context) ([]*domain.CronTask, error) { return nil, nil },
	})
	item := service.Get(context.Background()).Items[2]
	if item.Count != 8 || len(item.Samples) != pendingSampleLimit {
		t.Fatalf("%+v", item)
	}
}
