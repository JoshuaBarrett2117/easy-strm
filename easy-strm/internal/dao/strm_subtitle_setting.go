package dao

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// strmSubtitleSyncPrefix 与 service.SubtitleSyncKeyPrefix 一致：t_system_config 中单个 STRM 输出的字幕同步开关。
const strmSubtitleSyncPrefix = "strm_subtitle_sync:"

// StrmSubtitleSyncDisabled 返回关闭了字幕同步的 STRM 输出 ID（未配置的输出默认开启）。
func StrmSubtitleSyncDisabled(ctx context.Context) (map[int]bool, error) {
	if DB == nil {
		return map[int]bool{}, fmt.Errorf("数据库未初始化")
	}
	rows, err := DB.QueryContext(ctx, `SELECT config_key, config_val FROM t_system_config WHERE config_key LIKE 'strm\_subtitle\_sync:%'`)
	if err != nil {
		return nil, fmt.Errorf("读取字幕同步开关失败: %w", err)
	}
	defer rows.Close()
	disabled := map[int]bool{}
	for rows.Next() {
		var key, value string
		if err = rows.Scan(&key, &value); err != nil {
			return nil, err
		}
		id, convErr := strconv.Atoi(strings.TrimPrefix(key, strmSubtitleSyncPrefix))
		if convErr != nil {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "false", "0", "off", "no":
			disabled[id] = true
		}
	}
	return disabled, rows.Err()
}

// SetStrmSubtitleSync 保存单个 STRM 输出（-1 为分享 STRM）的字幕同步开关。
func SetStrmSubtitleSync(id int, enabled bool) error {
	if id == 0 || id < -1 { // -1 为分享 STRM
		return fmt.Errorf("STRM 输出 ID 无效")
	}
	return NewSystemConfigDAO().Upsert(strmSubtitleSyncPrefix+strconv.Itoa(id), strconv.FormatBool(enabled))
}
