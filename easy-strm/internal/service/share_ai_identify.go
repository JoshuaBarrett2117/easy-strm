package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
)

const (
	// shareAIIdentifyMaxItems 单次 AI 核对任务最多处理的媒体数，避免一次误操作调用上万次 AI。
	shareAIIdentifyMaxItems = 1000
	// shareAIIdentifyWorkers AI 核对任务的识别并发上限（AI 请求另受每轮 3 个并发槽限制）。
	shareAIIdentifyWorkers = 3
)

// ShareAIIdentifyRequest 描述“AI 核对”的范围：给出 IDs 时只处理这些媒体，否则按核对中心当前筛选取全部。
type ShareAIIdentifyRequest struct {
	IDs      []int  `json:"ids"`
	Statuses string `json:"status"`
	Keyword  string `json:"keyword"`
	ShareID  int    `json:"share_id"`
}

// ShareAIIdentifyStart 是创建 AI 核对任务的结果。
type ShareAIIdentifyStart struct {
	TaskID    string `json:"task_id"`
	Total     int    `json:"total"`
	Truncated bool   `json:"truncated"`
}

// AIIdentifyReady 报告 AI 核对是否可用；不可用时给出原因。
func (s *ShareRecordService) AIIdentifyReady() (bool, string) {
	if s.tmdb == nil || s.tmdb.aiRecognition == nil {
		return false, "AI辅助识别服务未初始化"
	}
	return s.tmdb.aiRecognition.Ready()
}

// StartAIIdentify 创建“AI 核对”后台任务：常规规则识别失败时强制调用一次 AI，AI 建议仍须通过全部数据源核验；
// 失败项保持待核对并记录原因。任务在任务中心可见，支持进度、取消与失败项导出。
func (s *ShareRecordService) StartAIIdentify(ctx context.Context, req ShareAIIdentifyRequest) (ShareAIIdentifyStart, error) {
	if ok, reason := s.AIIdentifyReady(); !ok {
		return ShareAIIdentifyStart{}, fmt.Errorf("%s", reason)
	}
	ids, truncated, err := s.resolveAIIdentifyIDs(ctx, req)
	if err != nil {
		return ShareAIIdentifyStart{}, err
	}
	if len(ids) == 0 {
		return ShareAIIdentifyStart{}, fmt.Errorf("没有需要 AI 核对的媒体")
	}
	taskID, err := s.startAIIdentifyTask(ctx, ids)
	if err != nil {
		return ShareAIIdentifyStart{}, err
	}
	return ShareAIIdentifyStart{TaskID: taskID, Total: len(ids), Truncated: truncated}, nil
}

// resolveAIIdentifyIDs 选中项优先；未选中时按核对中心的状态/关键字/分享筛选取媒体 ID（与列表同序，最多 1000 条）。
func (s *ShareRecordService) resolveAIIdentifyIDs(ctx context.Context, req ShareAIIdentifyRequest) ([]int, bool, error) {
	if len(req.IDs) > 0 {
		ids := sortedShareIDs(req.IDs)
		if len(ids) == 0 || ids[0] <= 0 {
			return nil, false, fmt.Errorf("媒体ID无效")
		}
		if len(ids) > shareAIIdentifyMaxItems {
			return nil, false, fmt.Errorf("单次最多 AI 核对 %d 项", shareAIIdentifyMaxItems)
		}
		return ids, false, nil
	}
	if req.ShareID < 0 {
		return nil, false, fmt.Errorf("分享ID无效")
	}
	statuses, err := reviewStatuses(req.Statuses)
	if err != nil {
		return nil, false, err
	}
	ids, err := s.dao.ListReviewItemIDs(ctx, statuses, strings.TrimSpace(req.Keyword), req.ShareID, shareAIIdentifyMaxItems+1)
	if err != nil {
		return nil, false, err
	}
	if len(ids) > shareAIIdentifyMaxItems {
		return ids[:shareAIIdentifyMaxItems], true, nil
	}
	return ids, false, nil
}

// reviewStatuses 校验核对中心的状态筛选，只允许 failed/pending，空值表示两者。
func reviewStatuses(statuses string) ([]string, error) {
	selected := make([]string, 0, 2)
	seen := map[string]bool{}
	for _, part := range strings.Split(statuses, ",") {
		part = strings.TrimSpace(part)
		if part == "" || seen[part] {
			continue
		}
		if part != "failed" && part != "pending" {
			return nil, fmt.Errorf("核对状态无效")
		}
		seen[part] = true
		selected = append(selected, part)
	}
	if len(selected) == 0 {
		selected = []string{"failed", "pending"}
	}
	return selected, nil
}

// startAIIdentifyTask 复用分享批量识别任务（任务类型 share_identify），在上下文中强制 AI 辅助。
func (s *ShareRecordService) startAIIdentifyTask(ctx context.Context, ids []int) (string, error) {
	if s.tasks == nil {
		return "", fmt.Errorf("任务服务未初始化")
	}
	settings, err := s.GetTaskSettings()
	if err != nil {
		return "", err
	}
	key := fmt.Sprintf("ai_identify:%v", ids)
	taskID := fmt.Sprintf("share_identify_%d", time.Now().UnixNano())
	name := fmt.Sprintf("AI 核对（%d 项）", len(ids))
	id, created, err := s.Coordinator().registerRequest(ctx, key, taskID, func() error { return s.tasks.CreateContext(ctx, taskID, "share_identify", name) })
	if err != nil {
		return "", err
	}
	if !created {
		return id, nil
	}
	base := WithForcedAIAssist(logger.WithTaskID(context.WithoutCancel(ctx), taskID))
	batchCtx := context.WithValue(s.Coordinator().batchContext(base, taskID), shareTaskSettingsContext{}, settings)
	_ = s.tasks.UpdateMetadataContext(ctx, taskID, map[string]interface{}{"ai_forced": true, "media_count": len(ids), "phase": "准备媒体列表", "current_file": "", "retry_failed": false, "steps": []map[string]interface{}{{"name": "准备媒体列表", "status": "running"}, {"name": "识别媒体", "status": "pending"}, {"name": "汇总结果", "status": "pending"}}})
	logger.WithContext(batchCtx, "share_identify").Log(logger.INFO, "AI 核对任务开始", logger.Fields{"event": "ai_identify_start", "media_count": len(ids)}, nil)
	go func() {
		defer s.Coordinator().finishRequest(key, taskID)
		s.runBatchIdentify(batchCtx, taskID, ids, false, nil)
	}()
	return taskID, nil
}

// logAIIdentifyResult 记录 AI 核对结果（INFO），并把折叠后的 AI 请求失败原因写入任务元数据与 WARN 日志。
func (s *ShareRecordService) logAIIdentifyResult(ctx context.Context, taskID string, progress *batchIdentifyProgress) {
	failures := aiFailureSummary(ctx)
	fields := logger.Fields{"event": "ai_identify_result", "total": progress.total, "success": progress.success, "failed": progress.failed, "skipped": progress.skipped}
	logger.WithContext(ctx, "share_identify").Log(logger.INFO, "AI 核对任务结果", fields, nil)
	if len(failures) > 0 {
		logger.WithContext(ctx, "share_identify").Log(logger.WARN, "AI 核对期间 AI 请求失败汇总", logger.Fields{"reasons": strings.Join(failures, "；")}, nil)
		_ = s.tasks.UpdateMetadataContext(ctx, taskID, map[string]interface{}{"ai_failures": failures})
	}
}

// forcedAIHintNote AI 核对任务中识别仍失败时，把 AI 建议附在原因后，便于人工核对。
func forcedAIHintNote(ctx context.Context, hint *domain.AIRecognitionHint) string {
	if !aiAssistForced(ctx) || hint == nil {
		return ""
	}
	title := hint.Title
	if title == "" {
		title = hint.OriginalTitle
	} else if hint.OriginalTitle != "" && hint.OriginalTitle != title {
		title += " / " + hint.OriginalTitle
	}
	if hint.Year > 0 {
		return fmt.Sprintf("；AI 建议：%s（%d）", title, hint.Year)
	}
	return fmt.Sprintf("；AI 建议：%s", title)
}
