package dao

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"easy-strm/internal/domain"
)

// EmbyMonitorDAO 封装 Emby 监控的播放历史、媒体发现和统计查询。
type EmbyMonitorDAO struct{ db *sql.DB }

// NewEmbyMonitorDAO 创建 Emby 监控 DAO。
func NewEmbyMonitorDAO(db *sql.DB) *EmbyMonitorDAO { return &EmbyMonitorDAO{db: db} }

// TouchPlayback 保存一次会话采样，并返回实际累计的秒数。
func (d *EmbyMonitorDAO) TouchPlayback(sample domain.EmbyPlaybackSample, now time.Time, maxDelta time.Duration) (int64, error) {
	tx, err := d.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var id int64
	var itemID string
	var lastSeen time.Time
	var startedAt time.Time
	var previousPaused bool
	var ended sql.NullTime
	err = tx.QueryRow(`SELECT id, item_id, started_at, last_seen_at, is_paused, ended_at FROM t_emby_playback_event
		WHERE server_id=$1 AND session_id=$2 AND ended_at IS NULL FOR UPDATE`, sample.ServerID, sample.SessionID).
		Scan(&id, &itemID, &startedAt, &lastSeen, &previousPaused, &ended)
	if err == sql.ErrNoRows {
		_, err = tx.Exec(`INSERT INTO t_emby_playback_event(
			server_id,session_id,user_id,user_name,item_id,item_type,item_name,series_id,series_name,image_tag,
			client_name,device_name,playback_method,started_at,last_seen_at,is_paused)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$14,$15)`,
			sample.ServerID, sample.SessionID, sample.UserID, sample.UserName, sample.ItemID, sample.ItemType,
			sample.ItemName, sample.SeriesID, sample.SeriesName, sample.ImageTag, sample.ClientName, sample.DeviceName,
			sample.PlaybackMethod, now, sample.Paused)
		if err != nil {
			return 0, fmt.Errorf("新增 Emby 播放记录失败: %w", err)
		}
		return 0, tx.Commit()
	}
	if err != nil {
		return 0, fmt.Errorf("读取 Emby 活跃播放失败: %w", err)
	}
	startHour := startedAt.In(now.Location()).Truncate(time.Hour)
	nowHour := now.Truncate(time.Hour)
	if itemID != sample.ItemID || !startHour.Equal(nowHour) {
		if _, err = tx.Exec(`UPDATE t_emby_playback_event SET ended_at=$2,last_seen_at=$2 WHERE id=$1`, id, now); err != nil {
			return 0, err
		}
		_, err = tx.Exec(`INSERT INTO t_emby_playback_event(
			server_id,session_id,user_id,user_name,item_id,item_type,item_name,series_id,series_name,image_tag,
			client_name,device_name,playback_method,started_at,last_seen_at,is_paused)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$14,$15)`,
			sample.ServerID, sample.SessionID, sample.UserID, sample.UserName, sample.ItemID, sample.ItemType,
			sample.ItemName, sample.SeriesID, sample.SeriesName, sample.ImageTag, sample.ClientName, sample.DeviceName,
			sample.PlaybackMethod, now, sample.Paused)
		if err != nil {
			return 0, err
		}
		return 0, tx.Commit()
	}
	delta := now.Sub(lastSeen)
	if delta < 0 {
		delta = 0
	}
	if delta > maxDelta {
		delta = maxDelta
	}
	seconds := int64(delta / time.Second)
	if sample.Paused || previousPaused {
		seconds = 0
	}
	_, err = tx.Exec(`UPDATE t_emby_playback_event SET user_id=$2,user_name=$3,item_type=$4,item_name=$5,
		series_id=$6,series_name=$7,image_tag=$8,client_name=$9,device_name=$10,playback_method=$11,
		watched_seconds=watched_seconds+$12,last_seen_at=$13,is_paused=$14 WHERE id=$1`, id,
		sample.UserID, sample.UserName, sample.ItemType, sample.ItemName, sample.SeriesID, sample.SeriesName,
		sample.ImageTag, sample.ClientName, sample.DeviceName, sample.PlaybackMethod, seconds, now, sample.Paused)
	if err != nil {
		return 0, fmt.Errorf("更新 Emby 播放记录失败: %w", err)
	}
	return seconds, tx.Commit()
}

// CloseMissingSessions 结束本轮没有出现且超过失联窗口的活跃会话。
func (d *EmbyMonitorDAO) CloseMissingSessions(serverID int, active []string, before, now time.Time) error {
	query := `UPDATE t_emby_playback_event SET ended_at=$3 WHERE server_id=$1 AND ended_at IS NULL AND last_seen_at<$2`
	args := []interface{}{serverID, before, now}
	if len(active) > 0 {
		placeholders := make([]string, len(active))
		for i, value := range active {
			placeholders[i] = fmt.Sprintf("$%d", i+4)
			args = append(args, value)
		}
		query += ` AND session_id NOT IN (` + strings.Join(placeholders, ",") + `)`
	}
	_, err := d.db.Exec(query, args...)
	return err
}

// embyMonitorUpsertSQL 批量 upsert 媒体扫描结果：新条目写入 first_seen_at/is_baseline，
// 已有条目只在展示字段变化时更新（不改 first_seen_at/is_baseline）。
const embyMonitorUpsertSQL = `INSERT INTO t_emby_monitor_item(server_id,item_id,item_type,name,series_name,production_year,image_tag,date_created,first_seen_at,is_baseline)
			SELECT $2,item.item_id,item.item_type,item.name,COALESCE(item.series_name,''),COALESCE(item.year,0),COALESCE(item.image_tag,''),item.date_created,$3,$4
			FROM jsonb_to_recordset($1::jsonb) AS item(item_id text,item_type text,name text,series_name text,year integer,image_tag text,date_created timestamptz)
			ON CONFLICT(server_id,item_id) DO UPDATE SET item_type=EXCLUDED.item_type,name=EXCLUDED.name,
			series_name=EXCLUDED.series_name,production_year=EXCLUDED.production_year,image_tag=EXCLUDED.image_tag,date_created=EXCLUDED.date_created
			WHERE (t_emby_monitor_item.item_type,t_emby_monitor_item.name,t_emby_monitor_item.series_name,t_emby_monitor_item.production_year,t_emby_monitor_item.image_tag,t_emby_monitor_item.date_created)
			IS DISTINCT FROM (EXCLUDED.item_type,EXCLUDED.name,EXCLUDED.series_name,EXCLUDED.production_year,EXCLUDED.image_tag,EXCLUDED.date_created)`

// embyMonitorExistingSQL 一次读出该实例已存条目的比较字段，用于在 Go 侧跳过未变化条目。
// 不用 item_id = ANY($2) 过滤：每轮扫描覆盖整个媒体库，按 server_id 顺序读比逐个探测主键更省（本地 9 万行约 90ms 对 250ms）。
const embyMonitorExistingSQL = `SELECT item_id,item_type,name,series_name,production_year,image_tag,date_created
			FROM t_emby_monitor_item WHERE server_id=$1`

// UpsertItems 保存媒体扫描结果，首次基线不会被视为新入库。
// 每 5 分钟的全量扫描里绝大多数条目没有变化：先在同一事务内一次查询已存字段，
// 只把新条目和字段确有变化的条目交给批量 upsert；upsert 仍保留 ON CONFLICT 与 IS DISTINCT FROM 兜底，
// 因此写入结果与逐条全部 upsert 完全一致，只是省掉了无效语句。
func (d *EmbyMonitorDAO) UpsertItems(serverID int, items []domain.EmbyMonitorItem, baseline bool, now time.Time) error {
	if len(items) == 0 {
		return nil
	}
	latest := make(map[string]domain.EmbyMonitorItem, len(items))
	for _, item := range items {
		latest[item.ItemID] = item
	}
	keys := make([]string, 0, len(latest))
	for key := range latest {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stored, err := loadEmbyMonitorStoredItems(tx, serverID, latest)
	if err != nil {
		return err
	}
	pending := make([]domain.EmbyMonitorItem, 0)
	for _, key := range keys {
		item := latest[key]
		if existing, ok := stored[key]; ok && embyMonitorItemUnchanged(existing, item) {
			continue
		}
		pending = append(pending, item)
	}
	const batchSize = 500
	for start := 0; start < len(pending); start += batchSize {
		batch := pending[start:min(start+batchSize, len(pending))]
		payload, marshalErr := json.Marshal(batch)
		if marshalErr != nil {
			return marshalErr
		}
		if _, err = tx.Exec(embyMonitorUpsertSQL, string(payload), serverID, now, baseline); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// embyMonitorStoredItem 是参与“是否变化”判断的已存字段，与 upsert 的 IS DISTINCT FROM 列一一对应。
type embyMonitorStoredItem struct {
	itemType, name, seriesName, imageTag string
	year                                 int
	dateCreated                          time.Time
}

// loadEmbyMonitorStoredItems 读取实例已存条目，只保留本轮扫描里出现的 item_id（已从 Emby 删除的旧行不参与比较）。
func loadEmbyMonitorStoredItems(tx *sql.Tx, serverID int, wanted map[string]domain.EmbyMonitorItem) (map[string]embyMonitorStoredItem, error) {
	rows, err := tx.Query(embyMonitorExistingSQL, serverID)
	if err != nil {
		return nil, fmt.Errorf("读取已入库 Emby 媒体失败: %w", err)
	}
	defer rows.Close()
	stored := make(map[string]embyMonitorStoredItem, len(wanted))
	for rows.Next() {
		var id string
		var item embyMonitorStoredItem
		if err = rows.Scan(&id, &item.itemType, &item.name, &item.seriesName, &item.year, &item.imageTag, &item.dateCreated); err != nil {
			return nil, err
		}
		if _, ok := wanted[id]; ok {
			stored[id] = item
		}
	}
	return stored, rows.Err()
}

// embyMonitorItemUnchanged 判断扫描结果写入后是否与已存行完全相同（即 upsert 的 WHERE 会过滤掉）。
// 只在能确定相同时返回 true；无法确定时返回 false，交给数据库侧 IS DISTINCT FROM 判断，保证语义不变。
func embyMonitorItemUnchanged(stored embyMonitorStoredItem, item domain.EmbyMonitorItem) bool {
	if stored.itemType != item.ItemType || stored.name != item.Name || stored.seriesName != item.SeriesName ||
		stored.year != item.Year || stored.imageTag != item.ImageTag {
		return false
	}
	dateCreated, ok := postgresMicrosecondTime(item.DateCreated)
	return ok && stored.dateCreated.Equal(dateCreated)
}

// postgresMicrosecondTime 模拟 PostgreSQL timestamptz 把纳秒时间舍入到微秒；
// 恰好落在半微秒（PG 用 rint 银行家舍入，结果依赖浮点解析）时返回 false，表示无法在 Go 侧确定。
func postgresMicrosecondTime(value time.Time) (time.Time, bool) {
	remainder := value.Nanosecond() % int(time.Microsecond)
	if remainder == int(time.Microsecond)/2 {
		return time.Time{}, false
	}
	return value.Round(time.Microsecond), true
}

// GetState 查询实例监控状态。
func (d *EmbyMonitorDAO) GetState(serverID int) (*domain.EmbyMonitorState, error) {
	state := &domain.EmbyMonitorState{ServerID: serverID}
	err := d.db.QueryRow(`SELECT baseline_completed_at,last_session_poll_at,last_item_poll_at,plugin_available,last_error
		FROM t_emby_monitor_state WHERE server_id=$1`, serverID).
		Scan(&state.BaselineCompletedAt, &state.LastSessionPollAt, &state.LastItemPollAt, &state.PluginAvailable, &state.LastError)
	if err == sql.ErrNoRows {
		return state, nil
	}
	return state, err
}

// UpdateState 更新实例监控状态，只覆盖本次提供的采集时间。
func (d *EmbyMonitorDAO) UpdateState(serverID int, sessionAt, itemAt *time.Time, baseline bool, plugin bool, lastError string) error {
	return d.UpdateStateContext(context.Background(), serverID, sessionAt, itemAt, baseline, plugin, lastError)
}

// UpdateStateContext 在请求预算内保存监控状态，其他采集入口可继续使用原接口。
func (d *EmbyMonitorDAO) UpdateStateContext(ctx context.Context, serverID int, sessionAt, itemAt *time.Time, baseline bool, plugin bool, lastError string) error {
	_, err := d.db.ExecContext(ctx, `INSERT INTO t_emby_monitor_state(server_id,baseline_completed_at,last_session_poll_at,last_item_poll_at,plugin_available,last_error)
		VALUES($1,CASE WHEN $4 THEN CURRENT_TIMESTAMP END,$2,$3,$5,$6)
		ON CONFLICT(server_id) DO UPDATE SET
		baseline_completed_at=CASE WHEN $4 THEN COALESCE(t_emby_monitor_state.baseline_completed_at,CURRENT_TIMESTAMP) ELSE t_emby_monitor_state.baseline_completed_at END,
		last_session_poll_at=COALESCE($2,t_emby_monitor_state.last_session_poll_at),last_item_poll_at=COALESCE($3,t_emby_monitor_state.last_item_poll_at),
		plugin_available=$5,last_error=$6,update_time=CURRENT_TIMESTAMP`, serverID, sessionAt, itemAt, baseline, plugin, lastError)
	return err
}

// HistoryStart 返回本地自采历史起点。
func (d *EmbyMonitorDAO) HistoryStart(serverID int) (*time.Time, error) {
	return d.HistoryStartContext(context.Background(), serverID)
}

// HistoryStartContext 在请求预算内读取本地历史起点。
func (d *EmbyMonitorDAO) HistoryStartContext(ctx context.Context, serverID int) (*time.Time, error) {
	var value sql.NullTime
	err := d.db.QueryRowContext(ctx, `SELECT MIN(started_at) FROM t_emby_playback_event WHERE server_id=$1`, serverID).Scan(&value)
	if err != nil || !value.Valid {
		return nil, err
	}
	return &value.Time, nil
}

// Summary 查询自然时间范围内的汇总数据。
func (d *EmbyMonitorDAO) Summary(serverID int, today, week, month time.Time) (domain.EmbyMonitorSummary, error) {
	return d.SummaryContext(context.Background(), serverID, today, week, month)
}

// SummaryContext 在请求预算内计算原有完整统计，不伪造总时长或活跃用户数。
func (d *EmbyMonitorDAO) SummaryContext(ctx context.Context, serverID int, today, week, month time.Time) (domain.EmbyMonitorSummary, error) {
	var result domain.EmbyMonitorSummary
	err := d.db.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(watched_seconds) FILTER(WHERE started_at >= $2),0),
		COALESCE(SUM(watched_seconds) FILTER(WHERE started_at >= $3),0),
		COALESCE(SUM(watched_seconds) FILTER(WHERE started_at >= $4),0),COALESCE(SUM(watched_seconds),0),
		COUNT(DISTINCT user_id) FILTER(WHERE started_at >= $2),COUNT(DISTINCT user_id) FILTER(WHERE started_at >= $3),
		COUNT(DISTINCT user_id) FILTER(WHERE started_at >= $4)
		FROM t_emby_playback_event WHERE server_id=$1`, serverID, today, week, month).Scan(
		&result.TodaySeconds, &result.WeekSeconds, &result.MonthSeconds, &result.TotalSeconds,
		&result.TodayActiveUsers, &result.WeekActiveUsers, &result.MonthActiveUsers)
	return result, err
}

// Trend 查询每小时活跃用户及观看时长。
func (d *EmbyMonitorDAO) Trend(serverID int, start, end time.Time) ([]domain.EmbyMonitorTrendPoint, error) {
	return d.TrendContext(context.Background(), serverID, start, end)
}

// TrendContext 在请求预算内读取趋势，保持时间范围和排序不变。
func (d *EmbyMonitorDAO) TrendContext(ctx context.Context, serverID int, start, end time.Time) ([]domain.EmbyMonitorTrendPoint, error) {
	trendHour := `date_trunc('hour',started_at)`
	rows, err := d.db.QueryContext(ctx, fmt.Sprintf(`SELECT %s,COUNT(DISTINCT user_id),COALESCE(SUM(watched_seconds),0)
		FROM t_emby_playback_event WHERE server_id=$1 AND started_at >= $2 AND started_at < $3
		GROUP BY %s ORDER BY %s`, trendHour, trendHour, trendHour), serverID, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]domain.EmbyMonitorTrendPoint, 0)
	for rows.Next() {
		var p domain.EmbyMonitorTrendPoint
		if err = rows.Scan(&p.Time, &p.ActiveUsers, &p.WatchedSeconds); err != nil {
			return nil, err
		}
		result = append(result, p)
	}
	return result, rows.Err()
}

// Rankings 查询本地自采排行。
func (d *EmbyMonitorDAO) Rankings(serverID int, dimension, mediaType string, start, end time.Time) ([]domain.EmbyMonitorRankingItem, error) {
	label, id, subtitle, image := "user_name", "user_id", `''`, `''`
	switch dimension {
	case "media":
		label, id, subtitle, image = "CASE WHEN item_type='Episode' AND series_name<>'' THEN series_name ELSE item_name END", "CASE WHEN item_type='Episode' AND series_id<>'' THEN series_id ELSE item_id END", "item_type", "MAX(image_tag)"
	case "clients":
		label, id = "client_name", "client_name"
	}
	query := fmt.Sprintf(`SELECT %s,%s,%s,%s,COALESCE(SUM(watched_seconds),0),COUNT(*) FROM t_emby_playback_event
		WHERE server_id=$1 AND started_at >= $2 AND started_at < $3`, id, label, subtitle, image)
	args := []interface{}{serverID, start, end}
	if dimension == "media" && mediaType != "" {
		if mediaType == "movie" {
			query += ` AND item_type='Movie'`
		} else {
			query += ` AND item_type='Episode'`
		}
	}
	// 用户和客户端维度的 subtitle 是展示用空字符串常量，不能参与 GROUP BY；
	// PostgreSQL 会将其解析为非整数位置常量并返回「non-integer constant」错误。
	groupBy := []string{id, label}
	if dimension == "media" {
		groupBy = append(groupBy, subtitle)
	}
	query += fmt.Sprintf(` GROUP BY %s ORDER BY SUM(watched_seconds) DESC`, strings.Join(groupBy, ","))
	rows, err := d.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]domain.EmbyMonitorRankingItem, 0)
	for rows.Next() {
		var item domain.EmbyMonitorRankingItem
		if err = rows.Scan(&item.ID, &item.Name, &item.Subtitle, &item.ImageTag, &item.WatchedSeconds, &item.PlayCount); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

// Heatmap 查询用户在日期小时维度的观看时长。
func (d *EmbyMonitorDAO) Heatmap(serverID int, userID string, start, end time.Time) ([]domain.EmbyMonitorUserHeatmap, error) {
	query := `SELECT user_id,user_name,to_char(started_at AT TIME ZONE CURRENT_SETTING('TIMEZONE'),'YYYY-MM-DD'),EXTRACT(HOUR FROM started_at AT TIME ZONE CURRENT_SETTING('TIMEZONE'))::int,COALESCE(SUM(watched_seconds),0)
		FROM t_emby_playback_event WHERE server_id=$1 AND started_at >= $2 AND started_at < $3`
	args := []interface{}{serverID, start, end}
	if userID != "" {
		query += ` AND user_id=$4`
		args = append(args, userID)
	}
	dateExpr := `to_char(started_at AT TIME ZONE CURRENT_SETTING('TIMEZONE'),'YYYY-MM-DD')`
	hourExpr := `EXTRACT(HOUR FROM started_at AT TIME ZONE CURRENT_SETTING('TIMEZONE'))::int`
	query += fmt.Sprintf(` GROUP BY user_id,user_name,%s,%s ORDER BY user_name,%s,%s`, dateExpr, hourExpr, dateExpr, hourExpr)
	rows, err := d.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byUser := map[string]*domain.EmbyMonitorUserHeatmap{}
	order := []string{}
	for rows.Next() {
		var id, name, date string
		var hour int
		var seconds int64
		if err = rows.Scan(&id, &name, &date, &hour, &seconds); err != nil {
			return nil, err
		}
		u := byUser[id]
		if u == nil {
			u = &domain.EmbyMonitorUserHeatmap{UserID: id, UserName: name, Cells: []domain.EmbyMonitorHeatmapCell{}}
			byUser[id] = u
			order = append(order, id)
		}
		u.TotalSeconds += seconds
		u.Cells = append(u.Cells, domain.EmbyMonitorHeatmapCell{Date: date, Hour: hour, Seconds: seconds})
	}
	result := make([]domain.EmbyMonitorUserHeatmap, 0, len(order))
	for _, id := range order {
		result = append(result, *byUser[id])
	}
	return result, rows.Err()
}

// RecentItems 查询最近入库媒体。
func (d *EmbyMonitorDAO) RecentItems(serverID int, timeBasis, mediaType string, start, end time.Time) ([]domain.EmbyMonitorItem, error) {
	column := "date_created"
	if timeBasis == "first_seen" {
		column = "first_seen_at"
	}
	itemType := "Movie"
	if mediaType == "series" {
		itemType = "Series"
	}
	query := fmt.Sprintf(`SELECT server_id,item_id,item_type,name,series_name,production_year,image_tag,date_created,first_seen_at,is_baseline
		FROM t_emby_monitor_item WHERE server_id=$1 AND item_type=$2 AND %s >= $3 AND %s < $4`, column, column)
	if timeBasis == "first_seen" {
		query += ` AND is_baseline=false`
	}
	query += fmt.Sprintf(` ORDER BY %s DESC LIMIT 200`, column)
	rows, err := d.db.Query(query, serverID, itemType, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []domain.EmbyMonitorItem{}
	for rows.Next() {
		var item domain.EmbyMonitorItem
		if err = rows.Scan(&item.ServerID, &item.ItemID, &item.ItemType, &item.Name, &item.SeriesName, &item.Year, &item.ImageTag, &item.DateCreated, &item.FirstSeenAt, &item.Baseline); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}
