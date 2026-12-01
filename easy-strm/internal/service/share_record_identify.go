package service

import (
	"context"
	"easy-strm/internal/dao"
	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
	"fmt"
	"path"
	"regexp"
	"strings"
)

func (s *ShareRecordService) Identify(ctx context.Context, m domain.ShareMedia, retry bool) error {
	ctx = withShareWorkRound(ctx, retry)
	mediaType, err := s.dao.MediaType(ctx, m.ID)
	if err != nil {
		return err
	}
	m.MediaType = mediaType
	_, err = s.identifyOne(ctx, m, retry)
	return err
}

// ManualIdentify 将用户选择的搜索结果保存为分享媒体的识别结果。
func (s *ShareRecordService) ManualIdentify(ctx context.Context, m domain.ShareMedia) error {
	_, err := s.ManualIdentifyWithCount(ctx, m)
	return err
}

// ManualIdentifyWithCount 保存用户选择；勾选“同步核对同剧”时，把同一分享链接下同剧其他季、集的待核对文件一并关联。
func (s *ShareRecordService) ManualIdentifyWithCount(ctx context.Context, m domain.ShareMedia) (int, error) {
	if isMaskedSharePath(m.FileName) {
		return 0, fmt.Errorf("目录名称已脱敏，已跳过识别")
	}
	if m.ID <= 0 || m.Version <= 0 || m.Result == nil || (m.Result.MediaType != "movie" && m.Result.MediaType != "tv") || strings.TrimSpace(m.Result.Title) == "" || (m.Result.TmdbID == 0 && m.Result.MetadataID == "") {
		return 0, fmt.Errorf("请选择有效的媒体搜索结果")
	}
	if m.Result.MediaType == "tv" && len(m.Episodes) == 0 && m.Result.EpisodeNumber <= 0 {
		fresh, err := s.dao.FileCandidate(ctx, m.ID)
		if err != nil {
			return 0, err
		}
		if fresh.Version != m.Version || (m.ShareID > 0 && fresh.ShareID != m.ShareID) {
			return 0, fmt.Errorf("媒体已更新或删除，请刷新后重试")
		}
		parser := s.tmdb
		if parser == nil {
			parser = &TmdbService{}
		}
		input := shareEpisodeInput(ctx, fresh.FileName, "tv")
		if hasShareZeroEpisode(parser.parseFilenameForMediaType(input, "tv")) {
			return 0, fmt.Errorf("%s", shareSpecialEpisodeSkipReason)
		}
	}
	episodes, err := normalizeShareEpisodes(m.Result.MediaType, m.Episodes, m.Result.SeasonNumber, m.Result.EpisodeNumber)
	if err != nil {
		return 0, err
	}
	m.Result.Success = true
	m.Result.Message = "手动识别"
	m.Result.Filename = m.FileName
	if s.tmdb != nil {
		s.tmdb.EnsureIdentifyMetadata(m.Result)
	}
	// 手动核对表单填的季/集必须落到 result 上，否则列表与导出会显示成 0/0。
	if m.Result.MediaType == "tv" && len(episodes) > 0 {
		m.Result.SeasonNumber, m.Result.EpisodeNumber = episodes[0].SeasonNumber, episodes[0].EpisodeNumber
	}
	if !m.ApplyToSeries || m.Result.MediaType != "tv" {
		if m.ShareID <= 0 {
			parent, err := s.dao.FileShareID(ctx, m.ID)
			if err != nil {
				return 0, err
			}
			m.ShareID = parent
		}
		release, err := s.Coordinator().acquire(ctx, nil, shareResource{key: shareKey(m.ShareID)}, shareResource{key: fileKey(m.ID), exclusive: true})
		if err != nil {
			return 0, err
		}
		defer release()
		fresh, err := s.dao.FileCandidate(ctx, m.ID)
		if err != nil {
			return 0, err
		}
		if fresh.ShareID != m.ShareID || fresh.Version != m.Version {
			return 0, fmt.Errorf("媒体已更新或删除，请刷新后重试")
		}
		m.FileName = fresh.FileName
		m.Result.Filename = fresh.FileName
		if err := s.dao.Identify(ctx, m, "identified", m.Result, "", episodes...); err != nil {
			return 0, err
		}
	} else {
		if s.tmdb == nil || m.ShareID <= 0 {
			return 0, fmt.Errorf("缺少剧集批量核对信息")
		}
		records, err := s.dao.ListManualBatchContext(ctx, m.ShareID)
		if err != nil {
			return 0, err
		}
		batch, err := s.buildManualSeriesBatch(m, episodes, records)
		if err != nil {
			return 0, err
		}
		resources := []shareResource{{key: shareKey(m.ShareID)}}
		for _, item := range batch {
			resources = append(resources, shareResource{key: fileKey(item.ID), exclusive: true})
		}
		release, err := s.Coordinator().acquire(ctx, nil, resources...)
		if err != nil {
			return 0, err
		}
		defer release()
		// 固定初次确认的候选集合，等待后读取版本；新出现的文件留给下一次核对。
		records, err = s.dao.ListManualBatchContext(ctx, m.ShareID)
		if err != nil {
			return 0, err
		}
		current := map[int]domain.ShareMedia{}
		for _, record := range records {
			for _, item := range record.Media {
				current[item.ID] = item
			}
		}
		for i := range batch {
			fresh, ok := current[batch[i].ID]
			if !ok || fresh.Version != batch[i].Version {
				return 0, fmt.Errorf("媒体已更新或删除，请刷新后重试")
			}
			batch[i].FileName = fresh.FileName
		}
		if err := s.dao.IdentifyBatch(ctx, batch); err != nil {
			return 0, err
		}
		entry := logger.WithContext(ctx, "share_identify")
		seasons := map[int]bool{}
		for _, item := range batch[1:] {
			seasons[item.Episodes[0].SeasonNumber] = true
			entry.Log(logger.DEBUG, "同剧同步核对", logger.Fields{"media_id": item.ID, "file": item.FileName, "season": item.Episodes[0].SeasonNumber, "episode": item.Episodes[0].EpisodeNumber}, nil)
		}
		entry.Log(logger.INFO, "手动核对已同步到同一分享下同剧的其他季集", logger.Fields{"share_id": m.ShareID, "media_id": m.ID, "tmdb_id": m.Result.TmdbID, "title": m.Result.Title, "propagated": len(batch) - 1, "seasons": len(seasons)}, nil)
		if s.tmdb != nil {
			for _, item := range batch {
				s.tmdb.invalidateShareWork(ctx, item)
			}
		}
		return len(batch), nil
	}
	if s.tmdb != nil {
		s.tmdb.invalidateShareWork(ctx, m)
	}
	return 1, nil
}

// shareSeasonDirRE 识别季目录（Season 1 / S01 / 第一季 / Specials），用于把同剧根目录上提一级。
var shareSeasonDirRE = regexp.MustCompile(`(?i)^(season[ ._-]*\d{1,3}|s\d{1,3}|第[0-9一二三四五六七八九十百零]+季|specials?)$`)

// manualSeriesRoot 返回手动核对目标所在剧集的根目录：目标在季目录里时取上一级，否则取所在目录。
func manualSeriesRoot(fileName string) string {
	parent := path.Dir(strings.ReplaceAll(fileName, "\\", "/"))
	if shareSeasonDirRE.MatchString(strings.TrimSpace(path.Base(parent))) {
		return path.Dir(parent)
	}
	return parent
}

func withinManualSeriesRoot(root, fileName string) bool {
	parent := path.Dir(strings.ReplaceAll(fileName, "\\", "/"))
	if root == "." || root == "/" || root == "" {
		return true
	}
	return parent == root || strings.HasPrefix(parent, root+"/")
}

// buildManualSeriesBatch 以用户确认的作品为准，把同一分享链接下同剧的其他季、集一并核对。
// 保守条件：只看该分享中仍待核对（failed/pending）的可用文件，已识别（自动或手动）的不覆盖；
// 文件须位于目标剧集根目录（目标所在目录，或其季目录的上一级）之内；片名须与确认作品的标题或原名一致；
// 季号≥1、集号≥1 可解析（特别篇/第 0 集不推断，留给手动核对）。
func (s *ShareRecordService) buildManualSeriesBatch(target domain.ShareMedia, episodes []domain.ShareEpisode, records []domain.ShareRecord) ([]domain.ShareMedia, error) {
	root := manualSeriesRoot(target.FileName)
	batch := []domain.ShareMedia{}
	found := false
	for _, record := range records {
		if record.ID != target.ShareID {
			continue
		}
		for _, item := range record.Media {
			if item.ID == target.ID {
				if item.Version != target.Version || item.FileName != target.FileName {
					return nil, fmt.Errorf("媒体已更新，请刷新后重试")
				}
				found = true
				item.Result = target.Result
				item.Episodes = episodes
				batch = append(batch, item)
				continue
			}
			if item.Status != "" && item.Status != "failed" && item.Status != "pending" {
				continue
			}
			if !withinManualSeriesRoot(root, item.FileName) || isMaskedSharePath(item.FileName) {
				continue
			}
			input := shareEpisodeInput(context.Background(), item.FileName, "tv")
			parsed := s.tmdb.parseFilenameForMediaType(input, "tv")
			// 用户已手动确认作品身份，这里只按「同剧根目录 + 片名一致 + 可解析季集」判断，
			// 不再用文件名里的年份去否决：发布组写错年份（如 1883 标成 2018）会让整批静默跳过。
			if parsed.Season <= 0 || parsed.Episode <= 0 || (canonicalShareTitle(parsed.Title) != canonicalShareTitle(target.Result.Title) && canonicalShareTitle(parsed.Title) != canonicalShareTitle(target.Result.OriginalTitle)) {
				continue
			}
			item.Result = cloneShareWorkResult(target.Result)
			item.Result.Filename = item.FileName
			item.Result.SeasonNumber, item.Result.EpisodeNumber = parsed.Season, parsed.Episode
			item.Result.Message = "同剧手动批量核对"
			item.Episodes = []domain.ShareEpisode{{SeasonNumber: parsed.Season, EpisodeNumber: parsed.Episode}}
			batch = append(batch, item)
		}
	}
	if !found {
		return nil, fmt.Errorf("目标文件已更新或不在待核对队列，请刷新后重试")
	}
	return batch, nil
}

func (s *ShareRecordService) identifyOne(ctx context.Context, m domain.ShareMedia, retry bool) (bool, error) {
	if isMaskedSharePath(m.FileName) {
		return false, fmt.Errorf("目录名称已脱敏，已跳过识别")
	}
	if m.ID <= 0 {
		return false, fmt.Errorf("文件ID无效")
	}

	if m.ShareID <= 0 {
		parent, err := s.dao.FileShareID(ctx, m.ID)
		if err != nil {
			return false, err
		}
		m.ShareID = parent
	}
	settings, err := s.unitSettings(ctx)
	if err != nil {
		return false, err
	}
	release, err := s.Coordinator().acquire(ctx, []int{m.ShareID}, shareResource{key: shareKey(m.ShareID)}, shareResource{key: fileKey(m.ID), exclusive: true}, shareResource{key: "budget:identify", limit: settings.WorkerCount})
	if err != nil {
		return false, err
	}
	defer release()
	if _, background := ctx.Value(shareEpochContext{}).(map[int]uint64); background {
		records, err := s.dao.ListIdentifyMedia(ctx, dao.ShareIdentifyFilter{RecordIDs: []int{m.ShareID}, MediaIDs: []int{m.ID}, ForceRefresh: true})
		if err != nil {
			return false, err
		}
		if len(records) == 0 || len(records[0].Media) == 0 {
			return false, ErrShareUnitSkipped
		}
		m = records[0].Media[0]
		m.ShareID = records[0].ID
		m.MediaType = records[0].MediaType
	} else {
		fresh, err := s.dao.FileCandidate(ctx, m.ID)
		if err != nil {
			return false, err
		}
		if fresh.ShareID != m.ShareID || m.Version > 0 && fresh.Version != m.Version {
			return false, fmt.Errorf("媒体已更新或删除，请刷新后重试")
		}
		source := m.MetadataSource
		m = fresh
		if source != "" {
			m.MetadataSource = source
		}
	}

	if isMaskedSharePath(m.FileName) {
		return false, fmt.Errorf("目录名称已脱敏，已跳过识别")
	}
	if !retry && m.Status == "identified" && (m.MediaType == "" || m.MediaType == "auto" || (m.Result != nil && m.Result.MediaType == m.MediaType)) {
		return true, nil
	}
	if s.tmdb == nil {
		return false, fmt.Errorf("元数据识别服务未初始化")
	}
	ctx = context.WithValue(ctx, shareWorkScopeKey{}, m.ShareID)
	r, e := s.tmdb.IdentifyShareFile(ctx, m.FileName, m.MetadataSource, m.MediaType)
	if e != nil {
		logger.WithContext(ctx, "share_identify").Log(logger.ERROR, "元数据识别异常", logger.Fields{"file": m.FileName, "metadata_source": m.MetadataSource}, e)
		return false, s.dao.RecordIdentifyError(ctx, m, e.Error())
	}
	// 作品识别内部按作品补全详情；失败结果不能进入详情补全。
	if !r.Success {
		return false, s.dao.Identify(ctx, m, "failed", r, r.Message)
	}
	parsed := s.tmdb.ParseFilename(m.FileName)
	if r.EpisodeNumber > 0 {
		parsed.Season, parsed.Episode = r.SeasonNumber, r.EpisodeNumber
	}
	episodes, episodeErr := normalizeShareEpisodes(r.MediaType, nil, parsed.Season, parsed.Episode, parsed.Episodes...)
	if episodeErr != nil {
		return false, s.dao.Identify(ctx, m, "failed", r, episodeErr.Error())
	}
	if len(episodes) > 0 {
		r.SeasonNumber = episodes[0].SeasonNumber
		r.EpisodeNumber = episodes[0].EpisodeNumber
	}
	logger.WithContext(ctx, "share_identify").Log(logger.DEBUG, "元数据识别结果", logger.Fields{"file": m.FileName, "success": r.Success, "media_type": r.MediaType, "tmdb_id": r.TmdbID, "title": r.Title, "year": r.Year, "episodes": len(episodes)}, nil)
	return true, s.dao.Identify(ctx, m, "identified", r, "", episodes...)
}

func normalizeShareEpisodes(mediaType string, explicit []domain.ShareEpisode, season, episode int, more ...int) ([]domain.ShareEpisode, error) {
	if mediaType == "movie" {
		return nil, nil
	}
	if mediaType != "tv" {
		return nil, fmt.Errorf("媒体类型无效")
	}
	items := append([]domain.ShareEpisode(nil), explicit...)
	if len(items) == 0 {
		numbers := more
		if len(numbers) == 0 && episode > 0 {
			numbers = []int{episode}
		}
		for _, number := range numbers {
			items = append(items, domain.ShareEpisode{SeasonNumber: season, EpisodeNumber: number})
		}
	}
	seen := make(map[domain.ShareEpisode]bool, len(items))
	result := make([]domain.ShareEpisode, 0, len(items))
	for _, item := range items {
		if item.SeasonNumber < 0 || item.EpisodeNumber < 0 {
			return nil, fmt.Errorf("季集信息无效")
		}
		if item.EpisodeNumber == 0 {
			return nil, fmt.Errorf("%s", shareSpecialEpisodeSkipReason)
		}
		if !seen[item] {
			seen[item] = true
			result = append(result, item)
		}
	}
	if len(result) == 0 {
		return nil, fmt.Errorf("缺少季集信息")
	}
	return result, nil
}
