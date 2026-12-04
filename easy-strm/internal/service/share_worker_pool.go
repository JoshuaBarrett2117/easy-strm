package service

import (
	"context"
	"sync"
)

// runBoundedWorkers 以 workers 个协程并发处理 items，结果通道在全部协程退出后关闭。
// 上下文取消后不再派发新任务；skip 返回 true 时跳过已派发但尚未开始的任务（例如任务被用户取消）。
// 结果通道容量为 len(items)，消费者提前返回也不会阻塞工作协程。
func runBoundedWorkers[T, R any](ctx context.Context, items []T, workers int, skip func() bool, work func(T) R) <-chan R {
	jobs := make(chan T)
	results := make(chan R, len(items))
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for item := range jobs {
				if ctx.Err() != nil || skip() {
					continue
				}
				results <- work(item)
			}
		}()
	}
	go func() {
		defer close(results)
		defer wg.Wait()
		defer close(jobs)
		for _, item := range items {
			select {
			case jobs <- item:
			case <-ctx.Done():
				return
			}
		}
	}()
	return results
}

// boundedWorkerCount 把配置的并发数限制在 [1, items] 之间。
func boundedWorkerCount(configured, items int) int {
	return max(1, min(configured, items))
}
