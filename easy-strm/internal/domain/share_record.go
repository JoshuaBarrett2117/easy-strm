package domain

// ShareRecord 分享主记录；媒体信息通过 Media 建立一对多关联。
type ShareRecord struct {
	FileCount        int          `json:"file_count"`
	UnavailableCount int          `json:"unavailable_count"`
	MediaCount       int          `json:"media_count"`
	IdentifiedCount  int          `json:"identified_count"`
	FailedCount      int          `json:"failed_count"`
	PendingCount     int          `json:"pending_count"`
	ShareCancelled   bool         `json:"share_cancelled"` // 兼容历史字段名：网盘明确返回取消、不存在、无效或过期时标记；任务取消或超时不影响该字段
	MaskedCount      int          `json:"masked_count"`    // 脱敏媒体数，包含在媒体总数中
	ID               int          `json:"id"`
	MediaType        string       `json:"media_type"`
	Name             string       `json:"name"`
	URL              string       `json:"url"`
	Password         string       `json:"password"`
	Note             string       `json:"note"`
	Version          int          `json:"version"`
	Media            []ShareMedia `json:"media"`
	CreatedAt        string       `json:"created_at"`
	UpdatedAt        string       `json:"updated_at"`
}

// ShareMedia 一个分享文件候选及其识别结果；ID 对外始终表示文件候选 ID。
type ShareMedia struct {
	GalleryDuplicate bool                `json:"gallery_duplicate"` // 同一分享内已识别为相同剧集的后续记录，默认海报墙折叠
	ID               int                 `json:"id"`
	MediaID          int                 `json:"media_id,omitempty"`
	FileCount        int                 `json:"file_count,omitempty"`
	RemoteFileID     string              `json:"remote_file_id,omitempty"`
	ShareID          int                 `json:"share_id"`
	MediaType        string              `json:"media_type,omitempty"`
	FileName         string              `json:"file_name"`
	FileSize         int64               `json:"file_size"`
	SHA1             string              `json:"sha1,omitempty"`
	PickCode         string              `json:"pick_code,omitempty"`
	Available        bool                `json:"available"`
	MetadataSource   string              `json:"metadata_source"`
	Status           string              `json:"status"`
	Result           *TmdbIdentifyResult `json:"result,omitempty"`
	Error            string              `json:"error"`
	Version          int                 `json:"version"`
	SeasonNumber     *int                `json:"season_number,omitempty"`
	EpisodeNumber    *int                `json:"episode_number,omitempty"`
	Episodes         []ShareEpisode      `json:"episodes,omitempty"`
	ApplyToSeries    bool                `json:"apply_to_series,omitempty"`
}

// ShareEpisode 表示一个分享文件对应的明确季集。
type ShareEpisode struct {
	SeasonNumber  int `json:"season_number"`
	EpisodeNumber int `json:"episode_number"`
}

// ShareRecordQuery 分享分页搜索条件。
type ShareRecordQuery struct {
	ShareID      int
	Summary      bool
	Keyword      string
	Status       string
	Page         int
	PageSize     int
	Cursor       bool
	AfterID      int
	OnlyUnsynced bool
}

// ShareRecordPage 分享分页结果。
type ShareRecordPage struct {
	Data  []ShareRecord `json:"data"`
	Total int           `json:"total"`
}

// ShareMediaPage 已识别媒体的数据库分页结果，重复数按整个分享计算。
type ShareMediaPage struct {
	Data           []ShareMedia `json:"data"`
	Total          int          `json:"total"`
	DuplicateCount int          `json:"duplicate_count"`
}

// ShareReviewItem 是手动核对中心的一条待处理媒体记录。
type ShareReviewItem struct {
	ParsedTitle    string              `json:"parsed_title"`
	ParsedYear     int                 `json:"parsed_year"`
	ID             int                 `json:"id"`
	ShareID        int                 `json:"share_id"`
	ShareName      string              `json:"share_name"`
	MediaType      string              `json:"media_type,omitempty"`
	FileName       string              `json:"file_name"`
	FileSize       int64               `json:"file_size"`
	Available      bool                `json:"available"`
	MetadataSource string              `json:"metadata_source"`
	Status         string              `json:"status"`
	Result         *TmdbIdentifyResult `json:"result,omitempty"`
	Error          string              `json:"error"`
	Version        int                 `json:"version"`
	Episodes       []ShareEpisode      `json:"episodes,omitempty"`
}

// ShareReviewPage 是手动核对队列的分页结果。
type ShareReviewPage struct {
	Data  []ShareReviewItem `json:"data"`
	Total int               `json:"total"`
}

// ShareHubSummary 分享库各标签的待处理数（一次查询汇总）。
type ShareHubSummary struct {
	// UnsyncedShares 尚未同步出任何文件且未失效的分享（导入标签）。
	UnsyncedShares int `json:"unsynced_shares"`
	// PendingFiles 待识别的有效文件（识别标签）。
	PendingFiles int `json:"pending_files"`
	// FailedFiles 识别失败、需要手动核对的有效文件（核对标签）。
	FailedFiles int `json:"failed_files"`
	// UnappliedSelections 已改选但尚未导出应用的来源选择（STRM 标签）。
	UnappliedSelections int `json:"unapplied_selections"`
}
