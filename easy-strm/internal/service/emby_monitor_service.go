package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"easy-strm/internal/dao"
	"easy-strm/internal/domain"

	"github.com/go-redis/redis/v8"
)

const (
	embyMonitorSourcePlugin = "playback_reporting"
	embyMonitorSourceLocal  = "local_collector"
)

// EmbyMonitorService 聚合 Emby 实时会话、播放历史和最近入库数据。
type EmbyMonitorService struct {
	servers        *dao.EmbyServerDAO
	monitor        *dao.EmbyMonitorDAO
	http           *http.Client
	redis          *redis.Client
	now            func() time.Time
	requestContext context.Context
	overviewMu     sync.Mutex
	overviews      map[int]*embyOverviewSnapshot
}

// NewEmbyMonitorService 创建 Emby 观影监控服务。
func NewEmbyMonitorService(servers *dao.EmbyServerDAO, monitor *dao.EmbyMonitorDAO, httpClient *http.Client, redisClient *redis.Client) *EmbyMonitorService {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &EmbyMonitorService{servers: servers, monitor: monitor, http: httpClient, redis: redisClient, now: time.Now}
}

type embySessionResponse struct {
	ID             string `json:"Id"`
	UserID         string `json:"UserId"`
	UserName       string `json:"UserName"`
	Client         string `json:"Client"`
	DeviceName     string `json:"DeviceName"`
	NowPlayingItem *struct {
		ID           string            `json:"Id"`
		Name         string            `json:"Name"`
		Type         string            `json:"Type"`
		SeriesID     string            `json:"SeriesId"`
		SeriesName   string            `json:"SeriesName"`
		RunTimeTicks int64             `json:"RunTimeTicks"`
		ImageTags    map[string]string `json:"ImageTags"`
	} `json:"NowPlayingItem"`
	PlayState struct {
		IsPaused      bool   `json:"IsPaused"`
		PositionTicks int64  `json:"PositionTicks"`
		PlayMethod    string `json:"PlayMethod"`
	} `json:"PlayState"`
}

type embyItemsResponse struct {
	Items []struct {
		ID             string            `json:"Id"`
		Name           string            `json:"Name"`
		Type           string            `json:"Type"`
		SeriesName     string            `json:"SeriesName"`
		ProductionYear int               `json:"ProductionYear"`
		DateCreated    time.Time         `json:"DateCreated"`
		ImageTags      map[string]string `json:"ImageTags"`
	} `json:"Items"`
	TotalRecordCount int `json:"TotalRecordCount"`
}

type pluginPlaybackRow struct {
	Date     string `json:"date"`
	Time     string `json:"time"`
	UserID   string `json:"user_id"`
	UserName string `json:"user_name"`
	Name     string `json:"name"`
	// Playback Reporting 不同版本可能返回数字或字符串，使用 interface{} 兼容两种格式。
	ItemID   interface{}   `json:"item_id"`
	Type     string        `json:"type"`
	Duration flexibleInt64 `json:"duration"`
}

// flexibleInt64 兼容插件将时长返回为数字或数字字符串。
type flexibleInt64 int64

func (v *flexibleInt64) UnmarshalJSON(data []byte) error {
	var n int64
	if err := json.Unmarshal(data, &n); err == nil {
		*v = flexibleInt64(n)
		return nil
	}
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return err
	}
	*v = flexibleInt64(n)
	return nil
}

type pluginUsageRow struct {
	UserID    string           `json:"user_id"`
	UserName  string           `json:"user_name"`
	UserUsage map[string]int64 `json:"user_usage"`
}

type pluginOverviewHistory struct {
	Summary domain.EmbyMonitorSummary `json:"summary"`
	StartAt *time.Time                `json:"start_at,omitempty"`
}

func (s *EmbyMonitorService) requireServer(id int) (*domain.EmbyServer, error) {
	server, err := s.servers.GetByID(id)
	if err != nil {
		return nil, err
	}
	if server == nil {
		return nil, fmt.Errorf("Emby 实例不存在")
	}
	if !server.Enabled {
		return nil, fmt.Errorf("Emby 实例已停用")
	}
	return server, nil
}

func (s *EmbyMonitorService) requestJSON(server *domain.EmbyServer, path string, query url.Values, output interface{}) error {
	endpoint := strings.TrimRight(server.BaseURL, "/") + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(s.context(), http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Emby-Token", server.APIKey)
	resp, err := s.http.Do(req)
	if err != nil {
		return fmt.Errorf("连接 Emby 失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("Emby 返回 %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	if err = json.NewDecoder(resp.Body).Decode(output); err != nil {
		return fmt.Errorf("解析 Emby 响应失败: %w", err)
	}
	return nil
}

func (s *EmbyMonitorService) sessions(server *domain.EmbyServer) ([]embySessionResponse, error) {
	var data []embySessionResponse
	err := s.requestJSON(server, "/emby/Sessions", url.Values{"ActiveWithinSeconds": {"120"}}, &data)
	return data, err
}

func normalizeMonitorMediaType(value string) string {
	if strings.EqualFold(value, "Episode") || strings.EqualFold(value, "Series") {
		return "series"
	}
	return "movie"
}

// CollectSessions 执行一次实时会话采集。
func (s *EmbyMonitorService) CollectSessions(serverID int) error {
	server, err := s.requireServer(serverID)
	if err != nil {
		return err
	}
	sessions, err := s.sessions(server)
	now := s.now()
	if err != nil {
		_ = s.monitor.UpdateState(serverID, nil, nil, false, false, err.Error())
		return err
	}
	active := make([]string, 0, len(sessions))
	for _, session := range sessions {
		if session.NowPlayingItem == nil || session.NowPlayingItem.ID == "" {
			continue
		}
		active = append(active, session.ID)
		image := session.NowPlayingItem.ImageTags["Primary"]
		_, touchErr := s.monitor.TouchPlayback(domain.EmbyPlaybackSample{ServerID: serverID, SessionID: session.ID, UserID: session.UserID, UserName: session.UserName, ItemID: session.NowPlayingItem.ID, ItemType: session.NowPlayingItem.Type, ItemName: session.NowPlayingItem.Name, SeriesID: session.NowPlayingItem.SeriesID, SeriesName: session.NowPlayingItem.SeriesName, ImageTag: image, ClientName: session.Client, DeviceName: session.DeviceName, PlaybackMethod: session.PlayState.PlayMethod, Paused: session.PlayState.IsPaused}, now, 45*time.Second)
		if touchErr != nil {
			return touchErr
		}
	}
	if err = s.monitor.CloseMissingSessions(serverID, active, now.Add(-90*time.Second), now); err != nil {
		return err
	}
	return s.monitor.UpdateState(serverID, &now, nil, false, false, "")
}

// CollectItems 执行一次媒体首次发现同步。
func (s *EmbyMonitorService) CollectItems(serverID int) error {
	server, err := s.requireServer(serverID)
	if err != nil {
		return err
	}
	state, err := s.monitor.GetState(serverID)
	if err != nil {
		return err
	}
	baseline := state.BaselineCompletedAt == nil
	start := 0
	now := s.now()
	all := []domain.EmbyMonitorItem{}
	for {
		var page embyItemsResponse
		query := url.Values{"Recursive": {"true"}, "IncludeItemTypes": {"Movie,Series"}, "Fields": {"DateCreated,ProductionYear,ImageTags"}, "SortBy": {"DateCreated"}, "SortOrder": {"Descending"}, "StartIndex": {strconv.Itoa(start)}, "Limit": {"500"}}
		if err = s.requestJSON(server, "/emby/Items", query, &page); err != nil {
			_ = s.monitor.UpdateState(serverID, nil, nil, false, false, err.Error())
			return err
		}
		for _, item := range page.Items {
			all = append(all, domain.EmbyMonitorItem{ServerID: serverID, ItemID: item.ID, ItemType: item.Type, Name: item.Name, SeriesName: item.SeriesName, Year: item.ProductionYear, ImageTag: item.ImageTags["Primary"], DateCreated: item.DateCreated})
		}
		start += len(page.Items)
		if len(page.Items) == 0 || start >= page.TotalRecordCount {
			break
		}
	}
	if err = s.monitor.UpsertItems(serverID, all, baseline, now); err != nil {
		return err
	}
	return s.monitor.UpdateState(serverID, nil, &now, true, false, "")
}

func timeBounds(period string, now time.Time) (time.Time, time.Time, error) {
	loc := now.Location()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	end := now.Add(time.Nanosecond)
	switch period {
	case "day", "today":
		return today, end, nil
	case "yesterday":
		return today.AddDate(0, 0, -1), today, nil
	case "week":
		weekday := (int(today.Weekday()) + 6) % 7
		return today.AddDate(0, 0, -weekday), end, nil
	case "month":
		return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc), end, nil
	case "total":
		return time.Unix(0, 0).In(loc), end, nil
	case "7d":
		return today.AddDate(0, 0, -6), end, nil
	default:
		return time.Time{}, time.Time{}, fmt.Errorf("不支持的时间范围")
	}
}

func (s *EmbyMonitorService) meta(source string, history *time.Time, degraded string) domain.EmbyMonitorMeta {
	return domain.EmbyMonitorMeta{Source: source, GeneratedAt: s.now(), Timezone: s.now().Location().String(), HistoryStartAt: history, DegradedReason: degraded}
}

func (s *EmbyMonitorService) cacheGet(key string, output interface{}) bool {
	if s.redis == nil {
		return false
	}
	data, err := s.redis.Get(s.context(), key).Bytes()
	return err == nil && json.Unmarshal(data, output) == nil
}

func (s *EmbyMonitorService) cacheSet(key string, value interface{}) {
	if s.redis == nil {
		return
	}
	data, err := json.Marshal(value)
	if err == nil {
		_ = s.redis.Set(s.context(), key, data, time.Minute).Err()
	}
}
