package app

import (
	"context"
	"easy-strm/internal/domain"
	pkglogger "easy-strm/internal/pkg/logger"
	"easy-strm/internal/scheduler"
	"easy-strm/internal/service"
	"easy-strm/internal/store"
	"encoding/json"
	"fmt"
)

// retryStrmTask 返回任务中心“重试”STRM 生成任务的执行函数：普通 STRM 按 strm_config_id 重新全量生成，分享 STRM 按保存的导出查询重跑。
func retryStrmTask(taskService *service.TaskService, sched *scheduler.Scheduler, shareStrmService *service.ShareStrmService) func(parent context.Context, id string, task map[string]interface{}) error {
	return func(parent context.Context, id string, task map[string]interface{}) error {
		metadata, _ := task["metadata"].(map[string]interface{})
		configID := service.CronInt(metadata, "strm_config_id")
		share, _ := metadata["share_export"].(bool)
		if !share && configID == 0 {
			return fmt.Errorf("旧任务缺少执行配置，请从配置页面重新生成")
		}
		var cfg *store.StrmConfig
		var account *store.Cloud115
		var e error
		if !share {
			cfg, e = store.GetStrmConfigByID(configID)
			if e != nil {
				return e
			}
			if cfg == nil {
				return fmt.Errorf("配置不存在")
			}
			account, e = store.GetCloud115ByID(cfg.Cloud115Id)
			if e != nil {
				return e
			}
			if account == nil {
				return fmt.Errorf("账号不存在")
			}
		}
		if e = taskService.ResumeContext(parent, id); e != nil {
			return e
		}
		go func() {
			ctx, cancel := context.WithCancel(pkglogger.WithTaskID(context.WithoutCancel(parent), id))
			defer cancel()
			taskService.RegisterCancel(id, cancel)
			defer taskService.RemoveCancel(id)
			if e := taskService.UpdateStatusContext(ctx, id, "running"); e != nil {
				return
			}
			var runErr error
			if share {
				raw, _ := json.Marshal(metadata["export_query"])
				var q domain.ShareLibraryQuery
				runErr = json.Unmarshal(raw, &q)
				if runErr == nil {
					runErr = shareStrmService.RunExportQuery(ctx, id, q)
				}
			} else {
				_, runErr = sched.RunFullStrmGenerate(cfg, account, id)
			}
			if taskService.IsCancelledContext(ctx, id) {
				return
			}
			if runErr != nil {
				taskService.SetErrorContext(ctx, id, runErr.Error())
			} else {
				taskService.UpdateStatusContext(ctx, id, "completed")
			}
		}()
		return nil
	}
}
