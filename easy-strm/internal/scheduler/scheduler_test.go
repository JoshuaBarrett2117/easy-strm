package scheduler

import (
	"testing"

	"easy-strm/internal/dao"
	"easy-strm/internal/service"
)

func TestCronBuiltinHandlersRegistered(t *testing.T) {
	scheduler := New(service.NewTaskService(dao.NewTaskRedisDAOWithGlobal()))
	t.Cleanup(scheduler.Stop)
	scheduler.RegisterShareStrmHandlers(&service.ShareStrmService{})
	handlers := map[string]bool{}
	for _, h := range scheduler.Cron().Handlers() {
		handlers[h.Key] = h.Execute != nil
	}
	for _, key := range []string{"full_generate", "incremental_sync", "log_cleanup", "identify_cache_cleanup", "cooling_recovery", "share_strm_incremental_export", "share_strm_full_reconciliation", "behavior_sync"} {
		if !handlers[key] {
			t.Errorf("处理器 %s 未注册", key)
		}
	}
}
