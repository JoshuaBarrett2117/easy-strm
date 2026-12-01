package service

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	driver "github.com/SheltonZhu/115driver/pkg/driver"

	"easy-strm/internal/domain"
)

// offlineUrlPrefixes 115离线下载支持的链接类型前缀
var offlineUrlPrefixes = []string{"ed2k://", "magnet:", "http://", "https://", "ftp://"}

// normalizeOfflineUrls 修剪空白、去空行并去重链接，拆分出有效链接与无效链接
func normalizeOfflineUrls(raw []string) (valid []string, invalid []string) {
	seen := make(map[string]struct{}, len(raw))
	for _, line := range raw {
		u := strings.TrimSpace(line)
		if u == "" {
			continue
		}
		if _, dup := seen[u]; dup {
			continue
		}
		seen[u] = struct{}{}
		if isSupportedOfflineUrl(u) {
			valid = append(valid, u)
		} else {
			invalid = append(invalid, u)
		}
	}
	return valid, invalid
}

// isSupportedOfflineUrl 判断链接是否为115离线下载支持的类型
func isSupportedOfflineUrl(u string) bool {
	lower := strings.ToLower(u)
	for _, prefix := range offlineUrlPrefixes {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

// mapOfflineTaskStatus 将115离线任务状态映射为本地记录状态
func mapOfflineTaskStatus(t *driver.OfflineTask) (status string, errMsg string) {
	switch {
	case t.IsDone():
		return domain.OfflineStatusCompleted, ""
	case t.IsFailed():
		return domain.OfflineStatusFailed, "115离线下载失败"
	case t.IsRunning():
		return domain.OfflineStatusDownloading, ""
	default:
		return domain.OfflineStatusPending, ""
	}
}

// clampPercent 将进度百分比规范到0-100区间
func clampPercent(percent float64) float64 {
	if percent < 0 {
		return 0
	}
	if percent > 100 {
		return 100
	}
	return percent
}

// offlineErrorMsgRegexp 用于从115错误响应体中提取 error_msg 字段
var offlineErrorMsgRegexp = regexp.MustCompile(`"error_msg"\s*:\s*"((?:[^"\\]|\\.)*)"`)

// isOfflineDuplicateErr 判断错误是否为115返回的“任务已存在”（errcode 10008）。
// driver 无法解析该接口的 errcode 字段（仅识别 errno/errNo），会退化为 ErrUnexpected，
// 因此在 errors.Is 之外补充字符串兜底匹配。
func isOfflineDuplicateErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, driver.ErrOfflineTaskExisted) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "任务已存在") || strings.Contains(msg, `"errcode":10008`)
}

// isOfflineInvalidLinkErr 判断错误是否为115返回的“无效链接”（errcode 10004）
func isOfflineInvalidLinkErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, driver.ErrOfflineInvalidLink) {
		return true
	}
	return strings.Contains(err.Error(), `"errcode":10004`)
}

// isOfflineQuotaErr 判断错误是否为115返回的“离线次数用尽”（errcode 10010）
func isOfflineQuotaErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, driver.ErrOfflineNoTimes) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, `"errcode":10010`) || strings.Contains(msg, "quota has been used up")
}

// normalizeOfflineErr 将115离线接口错误归一化为可读的中文错误，避免向前端泄漏加密响应体
func normalizeOfflineErr(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case isOfflineDuplicateErr(err):
		return fmt.Errorf("链接已存在离线任务，请勿重复提交")
	case isOfflineInvalidLinkErr(err):
		return fmt.Errorf("无效的下载链接，请检查链接是否有效")
	case isOfflineQuotaErr(err):
		return fmt.Errorf("115账号离线下载次数已用完")
	case errors.Is(err, driver.ErrNotLogin):
		return fmt.Errorf("115账号未登录或Cookie已失效")
	}
	if msg := extract115ErrorMsg(err.Error()); msg != "" {
		return fmt.Errorf("115返回错误: %s", msg)
	}
	return err
}

// extract115ErrorMsg 从115返回的JSON错误体中提取 error_msg 字段，无法解析时返回空串
func extract115ErrorMsg(raw string) string {
	m := offlineErrorMsgRegexp.FindStringSubmatch(raw)
	if len(m) < 2 {
		return ""
	}
	msg := strings.ReplaceAll(m[1], `\"`, `"`)
	msg = strings.ReplaceAll(msg, `\\`, `\`)
	return strings.TrimSpace(msg)
}
