package dao

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"easy-strm/internal/domain"
)

// ListOutputs 返回 STRM 输出（含所属媒体源名称、关联定时任务、已登记文件数），按媒体源再按 ID 排序。
func (s *StrmConfigDAO) ListOutputs(filter domain.StrmOutputFilter) ([]*domain.StrmOutputView, error) {
	where := []string{}
	args := []interface{}{}
	if filter.MediaSourceID > 0 {
		args = append(args, filter.MediaSourceID)
		where = append(where, fmt.Sprintf("sc.media_source_id = $%d", len(args)))
	} else if filter.Unattached {
		where = append(where, "sc.media_source_id IS NULL")
	}
	query := `SELECT ` + strmConfigColumns + `, COALESCE(ms.name, ''),
		COALESCE((SELECT json_agg(json_build_object('id', t.id, 'task_name', t.task_name, 'handler', t.handler, 'cron_expr', t.cron_expr,
			'status', t.status, 'next_run_time', t.next_run_time, 'last_run_time', t.last_run_time, 'last_run_status', COALESCE(t.last_run_status, ''))
			ORDER BY t.id) FROM t_cron_task t WHERE t.strm_config_id = sc.id), '[]'::json),
		(SELECT count(*) FROM t_strm_file f WHERE f.strm_config_id = sc.id)
		FROM t_strm_config sc LEFT JOIN t_media_source ms ON ms.id = sc.media_source_id`
	if len(where) > 0 {
		query += ` WHERE ` + strings.Join(where, " AND ")
	}
	query += ` ORDER BY sc.media_source_id NULLS LAST, sc.id`
	rows, err := DB.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("StrmConfigDAO[ListOutputs] 查询失败: %w", err)
	}
	defer rows.Close()
	list := []*domain.StrmOutputView{}
	for rows.Next() {
		var name string
		var schedules []byte
		var files int
		cfg, err := scanStrmConfig(rows, &name, &schedules, &files)
		if err != nil {
			return nil, fmt.Errorf("StrmConfigDAO[ListOutputs] 扫描失败: %w", err)
		}
		view := &domain.StrmOutputView{StrmConfig: *cfg, MediaSourceName: name, FileCount: files}
		if view.Schedules, err = decodeOutputSchedules(schedules); err != nil {
			return nil, fmt.Errorf("StrmConfigDAO[ListOutputs] 解析定时任务失败: %w", err)
		}
		list = append(list, view)
	}
	return list, rows.Err()
}

// decodeOutputSchedules 解析 json_agg 的定时任务；timestamp（无时区）列按 lib/pq 的方式解释为 UTC 标记的墙钟时间，
// 与 /cron/tasks 直接 Scan 得到的值一致。
func decodeOutputSchedules(raw []byte) ([]domain.StrmOutputSchedule, error) {
	var rows []struct {
		domain.StrmOutputSchedule
		Next *string `json:"next_run_time"`
		Last *string `json:"last_run_time"`
	}
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, err
	}
	out := make([]domain.StrmOutputSchedule, 0, len(rows))
	for _, row := range rows {
		item := row.StrmOutputSchedule
		var err error
		if item.NextRunTime, err = parsePGTimestamp(row.Next); err != nil {
			return nil, err
		}
		if item.LastRunTime, err = parsePGTimestamp(row.Last); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, nil
}

func parsePGTimestamp(value *string) (*time.Time, error) {
	if value == nil || *value == "" {
		return nil, nil
	}
	parsed, err := time.ParseInLocation("2006-01-02T15:04:05.999999", *value, time.UTC)
	if err != nil {
		return nil, err
	}
	return &parsed, nil
}

// SaveOutput 新接口保存 STRM 输出：不读写 cron（定时以 t_cron_task 为准）；
// 更换 115 账号时同步已关联定时任务的账号参数，保留其周期、启停与名称（与旧接口一致）。
func (s *StrmConfigDAO) SaveOutput(c *domain.StrmConfig) error {
	tx, err := DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var source interface{}
	if c.MediaSourceID != nil {
		source = *c.MediaSourceID
	}
	args := []interface{}{c.Cloud115Id, c.NetDiskPath, c.LocalPath, c.Extension, c.BehaviorSyncEnabled, c.BehaviorSyncInterval, source}
	query := `INSERT INTO t_strm_config(cloud115_id,net_disk_path,local_path,extension,behavior_sync_enabled,behavior_sync_interval,media_source_id,cron,sync_mode,max_concurrency)
		VALUES($1,$2,$3,$4,$5,$6,$7,'','manual',1)`
	if c.ID > 0 {
		query = `UPDATE t_strm_config SET cloud115_id=$1,net_disk_path=$2,local_path=$3,extension=$4,behavior_sync_enabled=$5,behavior_sync_interval=$6,media_source_id=$7 WHERE id=$8`
		args = append(args, c.ID)
	}
	if err = tx.QueryRow(query+` RETURNING id,cron,create_time,update_time`, args...).Scan(&c.ID, &c.Cron, &c.CreateTime, &c.UpdateTime); err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE t_cron_task SET cloud115_id=$1,params=jsonb_set(params,'{cloud115_id}',to_jsonb($1::integer)) WHERE strm_config_id=$2 AND cloud115_id IS DISTINCT FROM $1`, c.Cloud115Id, c.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// SetOutputMediaSource 只修改 STRM 输出的所属媒体源（nil 表示解除关联）。
func (s *StrmConfigDAO) SetOutputMediaSource(id int, mediaSourceID *int) error {
	var source interface{}
	if mediaSourceID != nil {
		source = *mediaSourceID
	}
	result, err := DB.Exec(`UPDATE t_strm_config SET media_source_id=$2 WHERE id=$1`, id, source)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}
