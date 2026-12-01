package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"easy-strm/internal/domain"
)

// GetOverview 返回汇总、趋势和实时会话。
func (s *EmbyMonitorService) GetOverview(serverID int) (*domain.EmbyMonitorOverview, error) {
	return s.GetOverviewContext(context.Background(), serverID)
}

func (s *EmbyMonitorService) loadOverview(server *domain.EmbyServer) (*domain.EmbyMonitorOverview, error) {
	serverID := server.ID
	now := s.now()
	today, _, _ := timeBounds("day", now)
	week, _, _ := timeBounds("week", now)
	month, _, _ := timeBounds("month", now)
	trendStart, trendEnd, _ := timeBounds("7d", now)
	var history *time.Time
	source := embyMonitorSourceLocal
	degraded := ""
	var summary domain.EmbyMonitorSummary
	var trend []domain.EmbyMonitorTrendPoint
	if pluginErr := s.pluginAvailable(server); pluginErr == nil {
		source = embyMonitorSourcePlugin
		pluginHistory, historyErr := s.pluginOverview(server, today, week, month)
		rows, rowErr := s.pluginRows(server, trendStart, trendEnd)
		if historyErr == nil && rowErr == nil {
			summary = pluginHistory.Summary
			history = pluginHistory.StartAt
			trend = trendFromRows(rows, trendStart, trendEnd, now.Location())
		} else {
			source = embyMonitorSourceLocal
			if historyErr != nil {
				degraded = historyErr.Error()
			} else {
				degraded = rowErr.Error()
			}
		}
	} else {
		degraded = pluginErr.Error()
	}
	if err := s.context().Err(); err != nil {
		return nil, err
	}
	if source == embyMonitorSourceLocal {
		var err error
		history, err = s.monitor.HistoryStartContext(s.context(), serverID)
		if err != nil {
			return nil, err
		}
		summary, err = s.monitor.SummaryContext(s.context(), serverID, today, week, month)
		if err != nil {
			return nil, err
		}
		trend, err = s.monitor.TrendContext(s.context(), serverID, trendStart, trendEnd)
		if err != nil {
			return nil, err
		}
	}
	sessionsRaw, sessionErr := s.sessions(server)
	if err := s.context().Err(); err != nil {
		return nil, err
	}
	sessions := []domain.EmbyMonitorSession{}
	if sessionErr == nil {
		for _, session := range sessionsRaw {
			if session.NowPlayingItem == nil {
				continue
			}
			progress := float64(0)
			if session.NowPlayingItem.RunTimeTicks > 0 {
				progress = float64(session.PlayState.PositionTicks) * 100 / float64(session.NowPlayingItem.RunTimeTicks)
			}
			sessions = append(sessions, domain.EmbyMonitorSession{SessionID: session.ID, UserID: session.UserID, UserName: session.UserName, ItemID: session.NowPlayingItem.ID, ItemName: session.NowPlayingItem.Name, SeriesName: session.NowPlayingItem.SeriesName, ImageTag: session.NowPlayingItem.ImageTags["Primary"], ClientName: session.Client, DeviceName: session.DeviceName, PlaybackMethod: session.PlayState.PlayMethod, Paused: session.PlayState.IsPaused, Progress: progress})
		}
	}
	peak := 0
	for _, p := range trend {
		if p.ActiveUsers > peak {
			peak = p.ActiveUsers
		}
	}
	summary.PeakUsers = peak
	return &domain.EmbyMonitorOverview{Meta: s.meta(source, history, degraded), Summary: summary, Trend: trend, Sessions: sessions}, nil
}

func summaryFromRows(rows []pluginPlaybackRow, today, week, month time.Time) domain.EmbyMonitorSummary {
	r := domain.EmbyMonitorSummary{}
	tu, wu, mu := map[string]bool{}, map[string]bool{}, map[string]bool{}
	loc := today.Location()
	for _, row := range rows {
		at, e := time.ParseInLocation("2006-01-02 15:04:05", row.Date+" "+row.Time, loc)
		if e != nil {
			continue
		}
		r.TotalSeconds += int64(row.Duration)
		if !at.Before(month) {
			r.MonthSeconds += int64(row.Duration)
			mu[row.UserID] = true
		}
		if !at.Before(week) {
			r.WeekSeconds += int64(row.Duration)
			wu[row.UserID] = true
		}
		if !at.Before(today) {
			r.TodaySeconds += int64(row.Duration)
			tu[row.UserID] = true
		}
	}
	r.TodayActiveUsers = len(tu)
	r.WeekActiveUsers = len(wu)
	r.MonthActiveUsers = len(mu)
	return r
}

func trendFromRows(rows []pluginPlaybackRow, start, end time.Time, loc *time.Location) []domain.EmbyMonitorTrendPoint {
	type bucket struct {
		users   map[string]bool
		seconds int64
	}
	data := map[time.Time]*bucket{}
	for _, row := range rows {
		at, e := time.ParseInLocation("2006-01-02 15:04:05", row.Date+" "+row.Time, loc)
		if e != nil || at.Before(start) || !at.Before(end) {
			continue
		}
		splitPlaybackHours(at, int64(row.Duration), func(hour time.Time, seconds int64) {
			if hour.Before(start) || !hour.Before(end) {
				return
			}
			b := data[hour]
			if b == nil {
				b = &bucket{users: map[string]bool{}}
				data[hour] = b
			}
			b.users[row.UserID] = true
			b.seconds += seconds
		})
	}
	result := []domain.EmbyMonitorTrendPoint{}
	for at, b := range data {
		result = append(result, domain.EmbyMonitorTrendPoint{Time: at, ActiveUsers: len(b.users), WatchedSeconds: b.seconds})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Time.Before(result[j].Time) })
	return result
}

func splitPlaybackHours(at time.Time, duration int64, add func(time.Time, int64)) {
	remaining := duration
	for remaining > 0 {
		hour := at.Truncate(time.Hour)
		seconds := int64(hour.Add(time.Hour).Sub(at) / time.Second)
		if seconds <= 0 || seconds > remaining {
			seconds = remaining
		}
		add(hour, seconds)
		remaining -= seconds
		at = at.Add(time.Duration(seconds) * time.Second)
	}
}

// GetRankings 返回用户、媒体或客户端排行。
func (s *EmbyMonitorService) GetRankings(serverID int, dimension, period, mediaType string) (*domain.EmbyMonitorRankingResponse, error) {
	if dimension != "users" && dimension != "media" && dimension != "clients" {
		return nil, fmt.Errorf("不支持的排行维度")
	}
	if dimension == "media" && mediaType != "movie" && mediaType != "series" {
		return nil, fmt.Errorf("不支持的媒体类型")
	}
	if dimension != "media" {
		mediaType = "movie"
	}
	start, end, err := timeBounds(period, s.now())
	if err != nil {
		return nil, err
	}
	server, err := s.requireServer(serverID)
	if err != nil {
		return nil, err
	}
	cacheKey := fmt.Sprintf("easy_strm:emby_monitor:ranking:%d:%s:%s:%s", serverID, dimension, period, mediaType)
	cached := &domain.EmbyMonitorRankingResponse{}
	if s.cacheGet(cacheKey, cached) {
		return cached, nil
	}
	history, _ := s.monitor.HistoryStart(serverID)
	source := embyMonitorSourceLocal
	degraded := ""
	var data []domain.EmbyMonitorRankingItem
	if pluginErr := s.pluginAvailable(server); pluginErr == nil {
		if dimension == "users" {
			rows, rowErr := s.pluginRows(server, start, end)
			if rowErr == nil {
				data = rowsRanking(rows, dimension, mediaType)
			} else {
				degraded = rowErr.Error()
			}
		} else if dimension == "media" {
			data, err = s.pluginMediaReport(server, mediaType, start, end)
			if err != nil {
				degraded = err.Error()
			}
		} else {
			data, err = s.pluginBreakdown(server, dimension, start, end)
			if err != nil {
				degraded = err.Error()
			}
		}
		if degraded == "" {
			source = embyMonitorSourcePlugin
		}
	} else {
		degraded = pluginErr.Error()
	}
	if source == embyMonitorSourceLocal {
		data, err = s.monitor.Rankings(serverID, dimension, mediaType, start, end)
		if err != nil {
			return nil, err
		}
		data = finalizeRanking(data)
	}
	result := &domain.EmbyMonitorRankingResponse{Meta: s.meta(source, history, degraded), Data: data, Total: len(data)}
	s.cacheSet(cacheKey, result)
	return result, nil
}

// GetHeatmap 返回用户小时热力图。
func (s *EmbyMonitorService) GetHeatmap(serverID int, rangeName, userID string) (*domain.EmbyMonitorHeatmapResponse, error) {
	start, end, err := timeBounds(rangeName, s.now())
	if err != nil {
		return nil, err
	}
	server, err := s.requireServer(serverID)
	if err != nil {
		return nil, err
	}
	cacheKey := fmt.Sprintf("easy_strm:emby_monitor:heatmap:%d:%s:%s", serverID, rangeName, userID)
	cached := &domain.EmbyMonitorHeatmapResponse{}
	if s.cacheGet(cacheKey, cached) {
		return cached, nil
	}
	history, _ := s.monitor.HistoryStart(serverID)
	source := embyMonitorSourceLocal
	degraded := ""
	var users []domain.EmbyMonitorUserHeatmap
	if pluginErr := s.pluginAvailable(server); pluginErr == nil {
		rows, rowErr := s.pluginRows(server, start, end)
		if rowErr == nil {
			users = heatmapFromRows(rows, userID, s.now().Location())
			source = embyMonitorSourcePlugin
		} else {
			degraded = rowErr.Error()
		}
	} else {
		degraded = pluginErr.Error()
	}
	if source == embyMonitorSourceLocal {
		users, err = s.monitor.Heatmap(serverID, userID, start, end)
		if err != nil {
			return nil, err
		}
	}
	result := &domain.EmbyMonitorHeatmapResponse{Meta: s.meta(source, history, degraded), Users: users}
	s.cacheSet(cacheKey, result)
	return result, nil
}

func heatmapFromRows(rows []pluginPlaybackRow, userID string, loc *time.Location) []domain.EmbyMonitorUserHeatmap {
	by := map[string]*domain.EmbyMonitorUserHeatmap{}
	cells := map[string]map[string]int64{}
	for _, row := range rows {
		if userID != "" && row.UserID != userID {
			continue
		}
		at, e := time.ParseInLocation("2006-01-02 15:04:05", row.Date+" "+row.Time, loc)
		if e != nil {
			continue
		}
		u := by[row.UserID]
		if u == nil {
			u = &domain.EmbyMonitorUserHeatmap{UserID: row.UserID, UserName: row.UserName}
			by[row.UserID] = u
			cells[row.UserID] = map[string]int64{}
		}
		u.TotalSeconds += int64(row.Duration)
		splitPlaybackHours(at, int64(row.Duration), func(hour time.Time, seconds int64) {
			key := fmt.Sprintf("%s|%02d", hour.Format("2006-01-02"), hour.Hour())
			cells[row.UserID][key] += seconds
		})
	}
	result := []domain.EmbyMonitorUserHeatmap{}
	for id, u := range by {
		for key, seconds := range cells[id] {
			parts := strings.Split(key, "|")
			hour, _ := strconv.Atoi(parts[1])
			u.Cells = append(u.Cells, domain.EmbyMonitorHeatmapCell{Date: parts[0], Hour: hour, Seconds: seconds})
		}
		sort.Slice(u.Cells, func(i, j int) bool {
			if u.Cells[i].Date == u.Cells[j].Date {
				return u.Cells[i].Hour < u.Cells[j].Hour
			}
			return u.Cells[i].Date < u.Cells[j].Date
		})
		result = append(result, *u)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].TotalSeconds > result[j].TotalSeconds })
	return result
}

// GetRecentItems 返回最近入库媒体。
func (s *EmbyMonitorService) GetRecentItems(serverID int, timeBasis, rangeName, mediaType string) (*domain.EmbyMonitorRecentResponse, error) {
	if timeBasis != "emby" && timeBasis != "first_seen" {
		return nil, fmt.Errorf("不支持的时间依据")
	}
	if mediaType != "movie" && mediaType != "series" {
		return nil, fmt.Errorf("不支持的媒体类型")
	}
	start, end, err := timeBounds(rangeName, s.now())
	if err != nil {
		return nil, err
	}
	if _, err = s.requireServer(serverID); err != nil {
		return nil, err
	}
	cacheKey := fmt.Sprintf("easy_strm:emby_monitor:recent:%d:%s:%s:%s", serverID, timeBasis, rangeName, mediaType)
	cached := &domain.EmbyMonitorRecentResponse{}
	if s.cacheGet(cacheKey, cached) {
		return cached, nil
	}
	data, err := s.monitor.RecentItems(serverID, timeBasis, mediaType, start, end)
	if err != nil {
		return nil, err
	}
	history, _ := s.monitor.HistoryStart(serverID)
	result := &domain.EmbyMonitorRecentResponse{Meta: s.meta(embyMonitorSourceLocal, history, ""), Data: data, Total: len(data)}
	s.cacheSet(cacheKey, result)
	return result, nil
}

// GetItemImage 代理读取媒体主图。
func (s *EmbyMonitorService) GetItemImage(serverID int, itemID string) ([]byte, string, error) {
	server, err := s.requireServer(serverID)
	if err != nil {
		return nil, "", err
	}
	path := "/emby/Items/" + url.PathEscape(itemID) + "/Images/Primary"
	endpoint := strings.TrimRight(server.BaseURL, "/") + path + "?maxWidth=500"
	req, _ := http.NewRequest(http.MethodGet, endpoint, nil)
	req.Header.Set("X-Emby-Token", server.APIKey)
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("媒体图片不存在")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
	return data, resp.Header.Get("Content-Type"), err
}
