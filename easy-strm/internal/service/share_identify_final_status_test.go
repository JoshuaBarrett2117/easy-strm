package service

import (
	"context"
	"easy-strm/internal/dao"
	"easy-strm/internal/domain"
	"errors"
	"fmt"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
)

func TestIdentifyFinalStatusMatchesDisplay(t *testing.T) {
	cases := []struct {
		success, failed int
		want            string
	}{
		{3, 0, domain.TaskStatusCompleted},
		{0, 0, domain.TaskStatusCompleted},
		{1, 3, domain.TaskStatusPartialSuccess},
		{0, 3, domain.TaskStatusFailed},
	}
	for _, c := range cases {
		got := identifyFinalStatus(c.success, c.failed)
		if got != c.want {
			t.Fatalf("identifyFinalStatus(%d,%d)=%s want %s", c.success, c.failed, got, c.want)
		}
		task := map[string]interface{}{"status": got, "success_files": c.success, "failed_files": c.failed}
		if display := domain.TaskDisplayStatus(task); display != got {
			t.Fatalf("raw status %s displayed as %s", got, display)
		}
	}
}

func newProgressFixture(t *testing.T, metadata map[string]interface{}) (*TaskService, *batchIdentifyProgress) {
	t.Helper()
	mini := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mini.Addr()})
	t.Cleanup(func() { client.Close() })
	tasks := NewTaskService(dao.NewTaskRedisDAO(client))
	if err := tasks.Create("p", "share_identify", "AI 核对（4 项）"); err != nil {
		t.Fatal(err)
	}
	if metadata != nil {
		_ = tasks.UpdateMetadata("p", metadata)
	}
	return tasks, &batchIdentifyProgress{tasks: tasks, taskID: "p", total: 4}
}

// 部分成功：失败项带原因写入，AI 核对等初始元数据在多次覆盖写后仍保留。
func TestBatchIdentifyProgressPartialFailedItems(t *testing.T) {
	ctx := WithForcedAIAssist(context.Background())
	tasks, p := newProgressFixture(t, map[string]interface{}{"ai_forced": true, "media_count": 4, "phase": "准备媒体列表"})
	p.start(ctx, 0)
	p.record(ctx, shareIdentifyOutcome{media: domain.ShareMedia{ID: 1, ShareID: 9, FileName: "A.mkv"}, ok: true}, 2)
	p.record(ctx, shareIdentifyOutcome{media: domain.ShareMedia{ID: 2, ShareID: 9, FileName: "B.mkv"}, reason: "TMDB 无匹配；AI 建议：B（2020）"}, 2)
	p.record(ctx, shareIdentifyOutcome{media: domain.ShareMedia{ID: 3, ShareID: 9, FileName: "C.mkv"}, err: errors.New("媒体已更新或删除，请刷新后重试")}, 2)
	p.record(ctx, shareIdentifyOutcome{media: domain.ShareMedia{ID: 4, ShareID: 9, FileName: "D.mkv"}, err: ErrShareUnitSkipped}, 2)
	p.sticky["ai_failures"] = []string{"超时 ×1"}
	p.summarize(ctx, "completed")
	_ = tasks.UpdateStatus("p", identifyFinalStatus(p.success, p.failed))
	task, _ := tasks.Get("p")
	if task["status"] != domain.TaskStatusPartialSuccess || domain.TaskEffectiveStatus(task) != domain.TaskStatusPartialSuccess {
		t.Fatalf("status=%v", task["status"])
	}
	metadata := task["metadata"].(map[string]interface{})
	if metadata["ai_forced"] != true || metadata["ai_failures"] == nil || fmt.Sprint(metadata["failed"]) != "2" || fmt.Sprint(metadata["skipped"]) != "1" {
		t.Fatalf("metadata=%v", metadata)
	}
	items := metadata["failed_items"].([]interface{})
	if len(items) != 2 || BuildTaskSummary(task)["failed_item_count"] != 2 {
		t.Fatalf("items=%v", items)
	}
	first, second := items[0].(map[string]interface{}), items[1].(map[string]interface{})
	if first["file_id"] != "2" || first["reason"] != "TMDB 无匹配；AI 建议：B（2020）" || first["ai_used"] != true || fmt.Sprint(first["share_id"]) != "9" {
		t.Fatalf("first=%v", first)
	}
	if second["file_name"] != "C.mkv" || second["reason"] != "媒体已更新或删除，请刷新后重试" {
		t.Fatalf("second=%v", second)
	}
}

func TestBatchIdentifyProgressFailedItemsCapped(t *testing.T) {
	ctx := context.Background()
	_, p := newProgressFixture(t, nil)
	p.start(ctx, 0)
	for i := 0; i < shareIdentifyFailedItemLimit+5; i++ {
		p.addFailedItem(ctx, shareIdentifyOutcome{media: domain.ShareMedia{ID: i + 1}})
		p.failed++
	}
	if len(p.failedItems) != shareIdentifyFailedItemLimit || p.failedItems[0]["reason"] != "识别失败" {
		t.Fatalf("len=%d first=%v", len(p.failedItems), p.failedItems[0])
	}
	p.summarize(ctx, "failed")
	task, _ := p.tasks.Get("p")
	if task["metadata"].(map[string]interface{})["failed_items_truncated"] != true {
		t.Fatal("truncated flag missing")
	}
}
