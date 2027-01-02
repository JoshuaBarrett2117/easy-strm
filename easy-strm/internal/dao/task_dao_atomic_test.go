package dao

import (
	"fmt"
	"sync"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
)

// TestTaskMutateNoLostUpdates 多个协程并发写同一任务的不同字段（进度/元数据），最终每个写入者的结果都在。
func TestTaskMutateNoLostUpdates(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	defer client.Close()
	d := NewTaskRedisDAO(client)
	if err := d.Create("t1", "test", "并发"); err != nil {
		t.Fatal(err)
	}
	const writers, rounds = 8, 25
	var wg sync.WaitGroup
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < rounds; i++ {
				if err := d.MergeMetadata("t1", map[string]interface{}{fmt.Sprintf("w%d", w): i}); err != nil {
					t.Error(err)
					return
				}
				if w == 0 {
					_ = d.UpdateProgress("t1", 100, i, i, 0)
				}
			}
		}(w)
	}
	wg.Wait()
	task, err := d.Get("t1")
	if err != nil {
		t.Fatal(err)
	}
	metadata, _ := task["metadata"].(map[string]interface{})
	lost := 0
	for w := 0; w < writers; w++ {
		if v, ok := metadata[fmt.Sprintf("w%d", w)]; !ok || fmt.Sprint(v) != fmt.Sprint(rounds-1) {
			lost++
		}
	}
	if lost != 0 || fmt.Sprint(task["processed_files"]) != fmt.Sprint(rounds-1) {
		t.Fatalf("丢失更新: lost_writers=%d processed=%v metadata=%v", lost, task["processed_files"], metadata)
	}
}

// TestTaskCancelNotRevertedByProgress 取消后迟到的进度与“运行中”状态写入不会把任务改回运行中；取消标记同时写入。
func TestTaskCancelNotRevertedByProgress(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	defer client.Close()
	d := NewTaskRedisDAO(client)
	if err := d.Create("t2", "test", "取消"); err != nil {
		t.Fatal(err)
	}
	_ = d.UpdateStatus("t2", "running")
	if err := d.Cancel("t2"); err != nil {
		t.Fatal(err)
	}
	if !d.IsCancelled("t2") {
		t.Fatal("取消应同时写入取消标记")
	}
	_ = d.UpdateProgress("t2", 10, 5, 5, 0)
	_ = d.UpdateStatus("t2", "running")
	task, _ := d.Get("t2")
	if task["status"] != "cancelled" || fmt.Sprint(task["processed_files"]) != "5" {
		t.Fatalf("取消后状态被改回: %v", task)
	}
	if err := d.Resume("t2"); err != nil || d.IsCancelled("t2") {
		t.Fatalf("恢复应清除取消标记: %v", err)
	}
	task, _ = d.Get("t2")
	if task["status"] != "pending" {
		t.Fatalf("恢复后状态: %v", task["status"])
	}
	if err := d.Cancel("missing"); err == nil {
		t.Fatal("不存在的任务取消应报错")
	}
}
