package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"easy-strm/internal/domain"
	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
)

type fakeTelegramConfigReader struct {
	channels []NotificationEventChannel
}

func (f *fakeTelegramConfigReader) GetNotificationEventChannels() ([]NotificationEventChannel, error) {
	return f.channels, nil
}

type fakeNotificationSender struct {
	mu      sync.Mutex
	cards   []NotificationCard
	delay   time.Duration
	sendErr error
}

func (f *fakeNotificationSender) SendCardToChannel(channel, configJSON string, card NotificationCard) error {
	if f.delay > 0 {
		time.Sleep(f.delay)
	}
	if f.sendErr != nil {
		return f.sendErr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cards = append(f.cards, card)
	return nil
}

func (f *fakeNotificationSender) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.cards)
}

type fakeNotificationTaskStore struct {
	tasks  []map[string]interface{}
	sinces []time.Time
}

func (f *fakeNotificationTaskStore) GetUnifiedSince(since time.Time) ([]map[string]interface{}, error) {
	f.sinces = append(f.sinces, since)
	return f.tasks, nil
}

func TestNotificationEventMonitorConcurrentTaskDeduplication(t *testing.T) {
	client := newNotificationTestRedis(t)
	config := NotificationEventChannel{Channel: "telegram", NotifyTaskCompleted: true}
	sender := &fakeNotificationSender{delay: 50 * time.Millisecond}
	monitor := NewNotificationEventMonitor(nil, sender, nil, nil, client, newNotificationTestScope())
	tasks := []map[string]interface{}{{
		"task_id": "same-task", "task_type": "strm", "task_name": "并发任务", "status": "completed",
	}}

	const workers = 8
	start := make(chan struct{})
	errorsCh := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errorsCh <- monitor.processTasks(context.Background(), config, tasks)
		}()
	}
	close(start)
	wg.Wait()
	close(errorsCh)
	for err := range errorsCh {
		if err != nil {
			t.Fatal(err)
		}
	}
	if got := sender.count(); got != 1 {
		t.Fatalf("并发检查同一终态只能发送一次，实际 %d", got)
	}
}

func TestNotificationEventMonitorReleasesClaimAfterSendFailure(t *testing.T) {
	client := newNotificationTestRedis(t)
	sender := &fakeNotificationSender{sendErr: errors.New("发送失败")}
	monitor := NewNotificationEventMonitor(nil, sender, nil, nil, client, newNotificationTestScope())
	tasks := []map[string]interface{}{{"task_id": "retry-task", "status": "completed"}}

	err := monitor.processTasks(context.Background(), NotificationEventChannel{Channel: "telegram", NotifyTaskCompleted: true}, tasks)
	if err == nil {
		t.Fatal("发送失败应返回错误")
	}
	exists, redisErr := client.Exists(context.Background(), taskEventKey("retry-task", "completed")).Result()
	if redisErr != nil {
		t.Fatal(redisErr)
	}
	if exists != 0 {
		t.Fatal("发送失败后应释放事件抢占")
	}
}

type fakeNotificationAccountStore struct{ accounts []*domain.Cloud115 }

func (f *fakeNotificationAccountStore) GetAll(string, string) ([]*domain.Cloud115, error) {
	return f.accounts, nil
}

func TestNotificationEventMonitorBaselineAndDeduplication(t *testing.T) {
	client := newNotificationTestRedis(t)
	config := NotificationEventChannel{Channel: "telegram", NotifyTaskCompleted: true, NotifyTaskFailed: true, NotifyTaskCancelled: true, NotifyAccountStatus: true}
	reader := &fakeTelegramConfigReader{channels: []NotificationEventChannel{config}}
	sender := &fakeNotificationSender{}
	tasks := &fakeNotificationTaskStore{tasks: []map[string]interface{}{{"task_id": "old", "task_type": "organize", "task_name": "旧任务", "status": "completed"}}}
	accounts := &fakeNotificationAccountStore{accounts: []*domain.Cloud115{{ID: 1, Name: "主号", Status: domain.AccountStatusActive}}}
	monitor := NewNotificationEventMonitor(reader, sender, tasks, accounts, client, newNotificationTestScope())

	if err := monitor.runOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sender.cards) != 0 {
		t.Fatal("首次启用不应补发历史通知")
	}

	tasks.tasks = append(tasks.tasks, map[string]interface{}{
		"task_id": "new", "task_type": "offline_download", "task_name": "新任务", "status": "failed",
		"progress": 100, "success_files": 0, "failed_files": 1, "error_message": "下载失败",
	})
	if err := monitor.runOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sender.cards) != 1 {
		t.Fatalf("新终态应发送一次，实际 %d", len(sender.cards))
	}
	if err := monitor.runOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sender.cards) != 1 {
		t.Fatalf("终态不应重复发送，实际 %d", len(sender.cards))
	}

	accounts.accounts[0].Status = domain.AccountStatusCooling
	if err := monitor.runOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sender.cards) != 2 || sender.cards[1].Title != "115 账号状态异常" {
		t.Fatalf("账号状态变化通知异常: %#v", sender.cards)
	}
}

func TestNotificationEventMonitorChannelsHaveIndependentBaselines(t *testing.T) {
	client := newNotificationTestRedis(t)
	reader := &fakeTelegramConfigReader{channels: []NotificationEventChannel{
		{Channel: "telegram", NotifyTaskCompleted: true},
		{Channel: "wecom", NotifyTaskCompleted: true},
	}}
	sender := &fakeNotificationSender{}
	tasks := &fakeNotificationTaskStore{tasks: []map[string]interface{}{{"task_id": "old", "status": "completed"}}}
	accounts := &fakeNotificationAccountStore{}
	monitor := NewNotificationEventMonitor(reader, sender, tasks, accounts, client, newNotificationTestScope())

	if err := monitor.runOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sender.count() != 0 {
		t.Fatal("渠道首次启用只应建立各自基线")
	}
	tasks.tasks = append(tasks.tasks, map[string]interface{}{"task_id": "new", "task_name": "新任务", "status": "completed"})
	if err := monitor.runOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sender.count() != 2 {
		t.Fatalf("两个渠道应各发送一次，实际 %d", sender.count())
	}
}

func TestNotificationEventMonitorSendsStartedAndTerminalOnce(t *testing.T) {
	client := newNotificationTestRedis(t)
	config := NotificationEventChannel{Channel: "telegram", NotifyTaskStarted: true, NotifyTaskCompleted: true}
	sender := &fakeNotificationSender{}
	tasks := &fakeNotificationTaskStore{tasks: []map[string]interface{}{{"task_id": "old", "task_name": "旧任务", "status": "completed"}}}
	monitor := NewNotificationEventMonitor(&fakeTelegramConfigReader{channels: []NotificationEventChannel{config}}, sender, tasks, &fakeNotificationAccountStore{}, client, newNotificationTestScope())
	if err := monitor.runOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sender.count() != 0 {
		t.Fatal("首次启用不应补发历史任务的触发或终态通知")
	}
	newTask := map[string]interface{}{
		"task_id": "new", "task_name": "新任务", "task_type": "offline_download", "status": "pending",
		"create_time": "2026-09-01 10:00:00", "update_time": "2026-09-01 10:00:00",
	}
	tasks.tasks = append(tasks.tasks, newTask)
	if err := monitor.runOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sender.count() != 1 || sender.cards[0].Title != "任务已触发 · 新任务" {
		t.Fatalf("任务创建时应只发送一次触发通知: %#v", sender.cards)
	}
	newTask["status"] = "completed"
	newTask["update_time"] = "2026-09-01 10:00:03"
	if err := monitor.runOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sender.count() != 2 || sender.cards[1].Title != "任务已完成 · 新任务" {
		t.Fatalf("触发/终态通知顺序或标题异常: %#v", sender.cards)
	}
	if err := monitor.runOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sender.count() != 2 {
		t.Fatal("同一任务的触发和终态均不应重复发送")
	}
}

func newNotificationTestRedis(t *testing.T) *redis.Client {
	t.Helper()
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() {
		_ = client.Close()
	})
	return client
}

// 高频轮询只在首轮/新渠道建基线时读取完整 24h 历史，其余轮次按上一轮成功水位增量读取；
// 任务通知发送失败时水位不前进，保证失败事件在下一轮仍能读到并重试。
func TestNotificationEventMonitorReadsHistoryIncrementally(t *testing.T) {
	client := newNotificationTestRedis(t)
	reader := &fakeTelegramConfigReader{channels: []NotificationEventChannel{{Channel: "telegram", NotifyTaskCompleted: true}}}
	sender := &fakeNotificationSender{}
	tasks := &fakeNotificationTaskStore{tasks: []map[string]interface{}{{"task_id": "old", "status": "completed"}}}
	monitor := NewNotificationEventMonitor(reader, sender, tasks, &fakeNotificationAccountStore{}, client, newNotificationTestScope())

	before := time.Now()
	if err := monitor.runOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(tasks.sinces) != 1 || !tasks.sinces[0].IsZero() {
		t.Fatalf("首轮应读取完整窗口（since 为零值）: %v", tasks.sinces)
	}
	if err := monitor.runOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	second := tasks.sinces[1]
	if second.IsZero() || second.Before(before.Add(-notificationHistoryOverlap)) || second.After(time.Now().Add(-notificationHistoryOverlap)) {
		t.Fatalf("第二轮应从上一轮开始时间减去重叠时长增量读取: %v", second)
	}

	// 发送失败：水位保持不变
	sender.sendErr = errors.New("发送失败")
	tasks.tasks = append(tasks.tasks, map[string]interface{}{"task_id": "new", "task_name": "新任务", "status": "completed"})
	if err := monitor.runOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	failedRoundSince := tasks.sinces[2]
	if err := monitor.runOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !tasks.sinces[3].Equal(failedRoundSince) {
		t.Fatalf("任务通知失败后水位不应前进: %v -> %v", failedRoundSince, tasks.sinces[3])
	}
	sender.sendErr = nil
	if err := monitor.runOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sender.count() != 1 {
		t.Fatalf("失败事件应在后续轮次重试并只发送一次，实际 %d", sender.count())
	}

	// 新增渠道需要建立基线：本轮回到完整窗口
	reader.channels = append(reader.channels, NotificationEventChannel{Channel: "wecom", NotifyTaskCompleted: true})
	if err := monitor.runOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if last := tasks.sinces[len(tasks.sinces)-1]; !last.IsZero() {
		t.Fatalf("新渠道建基线时应读取完整窗口: %v", last)
	}
	if sender.count() != 1 {
		t.Fatalf("新渠道建基线不应补发历史通知，实际 %d", sender.count())
	}
}
