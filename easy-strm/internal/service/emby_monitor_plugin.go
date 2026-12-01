package service

import (
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"time"

	"easy-strm/internal/domain"
)

func finalizeRanking(items []domain.EmbyMonitorRankingItem) []domain.EmbyMonitorRankingItem {
	sort.SliceStable(items, func(i, j int) bool { return items[i].WatchedSeconds > items[j].WatchedSeconds })
	var top int64
	if len(items) > 0 {
		top = items[0].WatchedSeconds
	}
	for i := range items {
		items[i].Rank = i + 1
		if top > 0 {
			items[i].Percentage = float64(items[i].WatchedSeconds) * 100 / float64(top)
		}
	}
	return items
}

func (s *EmbyMonitorService) pluginAvailable(server *domain.EmbyServer) error {
	var data interface{}
	err := s.requestJSON(server, "/emby/user_usage_stats/user_list", nil, &data)
	reason := ""
	if err != nil {
		reason = err.Error()
	}
	_ = s.monitor.UpdateStateContext(s.context(), server.ID, nil, nil, false, err == nil, reason)
	return err
}

func daysFor(start, end time.Time) int {
	days := int(end.Sub(start).Hours()/24) + 1
	if days < 1 {
		days = 1
	}
	if days > 36500 {
		days = 36500
	}
	return days
}

func (s *EmbyMonitorService) pluginRows(server *domain.EmbyServer, start, end time.Time) ([]pluginPlaybackRow, error) {
	var rows []pluginPlaybackRow
	q := url.Values{"days": {strconv.Itoa(daysFor(start, end))}, "end_date": {end.Format("2006-01-02")}, "aggregate_data": {"false"}}
	if err := s.requestJSON(server, "/emby/user_usage_stats/UserPlaylist", q, &rows); err != nil {
		return nil, err
	}
	filtered := rows[:0]
	for _, row := range rows {
		at, err := time.ParseInLocation("2006-01-02 15:04:05", row.Date+" "+row.Time, s.now().Location())
		if err == nil && at.Before(end) && !at.Before(start) {
			filtered = append(filtered, row)
		}
	}
	return filtered, nil
}

func (s *EmbyMonitorService) pluginOverview(server *domain.EmbyServer, today, week, month time.Time) (pluginOverviewHistory, error) {
	cacheKey := fmt.Sprintf("easy_strm:emby_monitor:plugin_overview:%d", server.ID)
	cached := pluginOverviewHistory{}
	if s.cacheGet(cacheKey, &cached) {
		return cached, nil
	}
	var rows []pluginUsageRow
	query := url.Values{"days": {"36500"}, "end_date": {s.now().Format("2006-01-02")}, "filter": {"Movie,Episode"}, "data_type": {"time"}}
	if err := s.requestJSON(server, "/emby/user_usage_stats/PlayActivity", query, &rows); err != nil {
		return cached, err
	}
	result := pluginOverviewHistory{}
	todayUsers, weekUsers, monthUsers := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, row := range rows {
		if row.UserID == "labels_user" {
			continue
		}
		for date, seconds := range row.UserUsage {
			at, err := time.ParseInLocation("2006-01-02", date, s.now().Location())
			if err != nil {
				continue
			}
			if result.StartAt == nil || at.Before(*result.StartAt) {
				value := at
				result.StartAt = &value
			}
			result.Summary.TotalSeconds += seconds
			if !at.Before(month) {
				result.Summary.MonthSeconds += seconds
				monthUsers[row.UserID] = true
			}
			if !at.Before(week) {
				result.Summary.WeekSeconds += seconds
				weekUsers[row.UserID] = true
			}
			if !at.Before(today) {
				result.Summary.TodaySeconds += seconds
				todayUsers[row.UserID] = true
			}
		}
	}
	result.Summary.TodayActiveUsers = len(todayUsers)
	result.Summary.WeekActiveUsers = len(weekUsers)
	result.Summary.MonthActiveUsers = len(monthUsers)
	s.cacheSet(cacheKey, result)
	return result, nil
}

func rowsRanking(rows []pluginPlaybackRow, dimension, mediaType string) []domain.EmbyMonitorRankingItem {
	items := map[string]*domain.EmbyMonitorRankingItem{}
	for _, row := range rows {
		if dimension == "media" && normalizeMonitorMediaType(row.Type) != mediaType {
			continue
		}
		key, name, subtitle := row.UserID, row.UserName, ""
		if dimension == "media" {
			key, name, subtitle = fmt.Sprint(row.ItemID), row.Name, row.Type
		}
		item := items[key]
		if item == nil {
			item = &domain.EmbyMonitorRankingItem{ID: key, Name: name, Subtitle: subtitle}
			items[key] = item
		}
		item.WatchedSeconds += int64(row.Duration)
		item.PlayCount++
	}
	result := make([]domain.EmbyMonitorRankingItem, 0, len(items))
	for _, item := range items {
		result = append(result, *item)
	}
	return finalizeRanking(result)
}

func (s *EmbyMonitorService) pluginBreakdown(server *domain.EmbyServer, dimension string, start, end time.Time) ([]domain.EmbyMonitorRankingItem, error) {
	kind := "ClientName"
	if dimension == "users" {
		kind = "UserId"
	}
	var rows []struct {
		Label string `json:"label"`
		Count int    `json:"count"`
		Time  int64  `json:"time"`
	}
	q := url.Values{"days": {strconv.Itoa(daysFor(start, end))}, "end_date": {end.Format("2006-01-02")}}
	if err := s.requestJSON(server, "/emby/user_usage_stats/"+kind+"/BreakdownReport", q, &rows); err != nil {
		return nil, err
	}
	result := make([]domain.EmbyMonitorRankingItem, 0, len(rows))
	for _, row := range rows {
		result = append(result, domain.EmbyMonitorRankingItem{ID: row.Label, Name: row.Label, WatchedSeconds: row.Time, PlayCount: row.Count})
	}
	return finalizeRanking(result), nil
}

func (s *EmbyMonitorService) pluginMediaReport(server *domain.EmbyServer, mediaType string, start, end time.Time) ([]domain.EmbyMonitorRankingItem, error) {
	path := "/emby/user_usage_stats/MoviesReport"
	if mediaType == "series" {
		path = "/emby/user_usage_stats/TvShowsReport"
	}
	var rows []struct {
		Label string `json:"label"`
		Count int    `json:"count"`
		Time  int64  `json:"time"`
	}
	query := url.Values{"days": {strconv.Itoa(daysFor(start, end))}, "end_date": {end.Format("2006-01-02")}}
	if err := s.requestJSON(server, path, query, &rows); err != nil {
		return nil, err
	}
	result := make([]domain.EmbyMonitorRankingItem, 0, len(rows))
	subtitle := "电影"
	if mediaType == "series" {
		subtitle = "剧集"
	}
	for _, row := range rows {
		result = append(result, domain.EmbyMonitorRankingItem{Name: row.Label, Subtitle: subtitle, WatchedSeconds: row.Time, PlayCount: row.Count})
	}
	return finalizeRanking(result), nil
}
