package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"easy-strm/internal/pkg/logger"
)

// forcedAIAssistKey 标记“AI 核对”任务：规则识别失败时无视 AI 调用场景开关，强制调用一次 AI。
// AI 仍须已启用且配置完整，AI 建议仍要经过全部数据源核验与保护规则。
type forcedAIAssistKey struct{}

// aiThrottleKey 保存一次 AI 核对任务共享的限流冷却与失败折叠状态。
type aiThrottleKey struct{}

// aiRateLimitCooldown 端点返回 429（重试后仍失败）后，本任务后续 AI 请求统一暂停的时长。
const aiRateLimitCooldown = 15 * time.Second

// aiTaskThrottle 在一次 AI 核对任务内共享：429 冷却，以及按原因折叠的失败日志。
type aiTaskThrottle struct {
	mu            sync.Mutex
	cooldownUntil time.Time
	failures      map[string]int
	order         []string
}

// WithForcedAIAssist 返回强制 AI 辅助的上下文，并挂上任务级限流与失败折叠状态。
func WithForcedAIAssist(ctx context.Context) context.Context {
	ctx = context.WithValue(ctx, forcedAIAssistKey{}, true)
	if _, ok := ctx.Value(aiThrottleKey{}).(*aiTaskThrottle); !ok {
		ctx = context.WithValue(ctx, aiThrottleKey{}, &aiTaskThrottle{failures: map[string]int{}})
	}
	return ctx
}

func aiAssistForced(ctx context.Context) bool {
	forced, _ := ctx.Value(forcedAIAssistKey{}).(bool)
	return forced
}

func aiThrottleFrom(ctx context.Context) *aiTaskThrottle {
	throttle, _ := ctx.Value(aiThrottleKey{}).(*aiTaskThrottle)
	return throttle
}

// waitAIThrottle 若本任务正处于 429 冷却期，则等待冷却结束或上下文取消。
func waitAIThrottle(ctx context.Context) error {
	throttle := aiThrottleFrom(ctx)
	if throttle == nil {
		return nil
	}
	throttle.mu.Lock()
	wait := time.Until(throttle.cooldownUntil)
	throttle.mu.Unlock()
	if wait <= 0 {
		return nil
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func isAIRateLimited(err error) bool {
	var transient *aiTransientError
	return errors.As(err, &transient) && strings.Contains(transient.message, "HTTP 429")
}

// noteAIRateLimited 进入任务级冷却，后续请求退避，避免持续打满限流。
func noteAIRateLimited(ctx context.Context) {
	throttle := aiThrottleFrom(ctx)
	if throttle == nil {
		return
	}
	throttle.mu.Lock()
	throttle.cooldownUntil = time.Now().Add(aiRateLimitCooldown)
	throttle.mu.Unlock()
}

// recordAIFailure 按原因折叠记录 AI 请求失败：每种原因首次记 WARN，重复只计数，任务结束时汇总。
func recordAIFailure(ctx context.Context, filename string, err error) {
	throttle := aiThrottleFrom(ctx)
	reason := err.Error()
	if throttle == nil {
		logger.WithContext(ctx, "share_identify").Log(logger.WARN, "AI辅助请求失败", logger.Fields{"file": filename}, err)
		return
	}
	throttle.mu.Lock()
	count := throttle.failures[reason] + 1
	throttle.failures[reason] = count
	if count == 1 {
		throttle.order = append(throttle.order, reason)
	}
	throttle.mu.Unlock()
	if count == 1 {
		logger.WithContext(ctx, "share_identify").Log(logger.WARN, "AI辅助请求失败（同类失败后续只计数）", logger.Fields{"file": filename}, err)
		return
	}
	logger.WithContext(ctx, "share_identify").Log(logger.DEBUG, "AI辅助请求失败（重复）", logger.Fields{"file": filename, "reason": reason, "count": count}, nil)
}

// aiFailureSummary 返回按首次出现顺序折叠后的失败原因与次数，供任务结束时汇总。
func aiFailureSummary(ctx context.Context) []string {
	throttle := aiThrottleFrom(ctx)
	if throttle == nil {
		return nil
	}
	throttle.mu.Lock()
	defer throttle.mu.Unlock()
	out := make([]string, 0, len(throttle.order))
	for _, reason := range throttle.order {
		out = append(out, fmt.Sprintf("%s ×%d", reason, throttle.failures[reason]))
	}
	return out
}

// Ready 报告 AI 辅助识别是否已启用且配置完整（模型、接口地址）。
func (s *AIRecognitionService) Ready() (bool, string) {
	if s == nil {
		return false, "AI辅助识别服务未初始化"
	}
	cfg, err := s.config()
	if err != nil {
		return false, err.Error()
	}
	if !cfg.Enabled {
		return false, "AI辅助识别未启用，请先在设置中开启"
	}
	if strings.TrimSpace(cfg.Model) == "" || strings.TrimSpace(cfg.BaseURL) == "" {
		return false, "AI辅助识别配置不完整（缺少接口地址或模型）"
	}
	return true, ""
}
