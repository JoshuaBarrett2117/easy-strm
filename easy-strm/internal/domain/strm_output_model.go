package domain

import "time"

// StrmOutputSchedule 是 STRM 输出关联的统一定时任务摘要（t_cron_task，定时只在定时任务中配置）。
type StrmOutputSchedule struct {
	ID            int        `json:"id"`
	TaskName      string     `json:"task_name"`
	Handler       string     `json:"handler"`
	CronExpr      string     `json:"cron_expr"`
	Status        string     `json:"status"`
	NextRunTime   *time.Time `json:"next_run_time"`
	LastRunTime   *time.Time `json:"last_run_time"`
	LastRunStatus string     `json:"last_run_status"`
}

// StrmOutputView 是媒体源下的一个 STRM 输出（原 STRM 配置）及其所属媒体源与定时任务。
type StrmOutputView struct {
	StrmConfig
	MediaSourceName string               `json:"media_source_name"`
	Schedules       []StrmOutputSchedule `json:"schedules"`
	FileCount       int                  `json:"file_count"`
	// SubtitleSyncEnabled 新生成 STRM 时是否同步拉取同目录字幕（默认开启）。
	SubtitleSyncEnabled bool `json:"subtitle_sync_enabled"`
}

// StrmOutputFilter 列表筛选：MediaSourceID>0 只看该媒体源；Unattached 只看未关联媒体源的输出。
type StrmOutputFilter struct {
	MediaSourceID int
	Unattached    bool
}

// StrmOutputInput 新接口保存 STRM 输出的字段；不含 cron（定时只在统一定时任务中配置）。
type StrmOutputInput struct {
	ID                   int    `json:"id"`
	MediaSourceID        *int   `json:"media_source_id"`
	Cloud115Id           int    `json:"cloud115_id"`
	NetDiskPath          string `json:"net_disk_path"`
	LocalPath            string `json:"local_path"`
	Extension            string `json:"extension"`
	BehaviorSyncEnabled  bool   `json:"behavior_sync_enabled"`
	BehaviorSyncInterval int    `json:"behavior_sync_interval"`
	// SubtitleSyncEnabled 字幕同步开关；nil 表示不修改（新建输出默认开启）。
	SubtitleSyncEnabled *bool `json:"subtitle_sync_enabled"`
}
