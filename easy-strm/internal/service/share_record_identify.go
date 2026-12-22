package service

import (
	"context"
	"easy-strm/internal/dao"
	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
	"errors"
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

// errShareMediaStale 表示媒体在核对期间被更新或删除。
var errShareMediaStale = errors.New("媒体已更新或删除，请刷新后重试")

// ManualIdentifyWithCount 保存用户选择；勾选“同步核对同剧”时，把同一分享链接下同剧其他季、集的待核对文件一并关联。
// 返回实际保存的文件数。
func (s *ShareRecordService) ManualIdentifyWithCount(ctx context.Context, m domain.ShareMedia) (int, error) {
	if err := s.validateManualIdentify(ctx, m); err != nil {
		return 0, err
	}
	episodes, err := normalizeShareEpisodes(m.Result.MediaType, m.Episodes, m.Result.SeasonNumber, m.Result.EpisodeNumber)
	if err != nil {
		return 0, err
	}
	s.prepareManualResult(&m, episodes)
	if m.ApplyToSeries && m.Result.MediaType == "tv" {
		return s.manualIdentifySeries(ctx, m, episodes)
	}
	if err := s.manualIdentifySingle(ctx, &m, episodes); err != nil {
		return 0, err
	}
	s.invalidateShareWorks(ctx, m)
	return 1, nil
}

// validateManualIdentify 校验用户选择的结果；集号 0 是合法集号，必须通过 episodes 明确提交。
// 未填集号的剧集文件若文件名是第 0 集，提示用户明确填写，而不是把缺省的 0 当作第 0 集保存。
func (s *ShareRecordService) validateManualIdentify(ctx context.Context, m domain.ShareMedia) error {
	if isMaskedSharePath(m.FileName) {
		return fmt.Errorf("目录名称已脱敏，已跳过识别")
	}
	if m.ID <= 0 || m.Version <= 0 || !isValidManualResult(m.Result) {
		return fmt.Errorf("请选择有效的媒体搜索结果")
	}
	if m.Result.MediaType != "tv" || len(m.Episodes) > 0 || m.Result.EpisodeNumber > 0 {
		return nil
	}
	fresh, err := s.dao.FileCandidate(ctx, m.ID)
	if err != nil {
		return err
	}
	if fresh.Version != m.Version || (m.ShareID > 0 && fresh.ShareID != m.ShareID) {
		return errShareMediaStale
	}
	parser := s.tmdb
	if parser == nil {
		parser = &TmdbService{}
	}
	if hasShareZeroEpisode(parser.parseFilenameForMediaType(shareEpisodeInput(ctx, fresh.FileName, "tv"), "tv")) {
		return fmt.Errorf("缺少季集信息：文件名为第 0 集，请在集号中明确填写 0 或对应的特别篇集号")
	}
	return nil
}

func isValidManualResult(result *domain.TmdbIdentifyResult) bool {
	if result == nil || (result.MediaType != "movie" && result.MediaType != "tv") {
		return false
	}
	return strings.TrimSpace(result.Title) != "" && (result.TmdbID != 0 || result.MetadataID != "")
}

// prepareManualResult 补全手动识别结果；手动核对表单填的季/集必须落到 result 上，否则列表与导出会显示成 0/0。
func (s *ShareRecordService) prepareManualResult(m *domain.ShareMedia, episodes []domain.ShareEpisode) {
	m.Result.Success = true
	m.Result.Message = "手动识别"
	m.Result.Filename = m.FileName
	if s.tmdb != nil {
		s.tmdb.EnsureIdentifyMetadata(m.Result)
	}
	if m.Result.MediaType == "tv" && len(episodes) > 0 {
		m.Result.SeasonNumber, m.Result.EpisodeNumber = episodes[0].SeasonNumber, episodes[0].EpisodeNumber
	}
}

// manualIdentifySingle 在分享与文件锁内复核版本后保存单个文件的识别结果。
func (s *ShareRecordService) manualIdentifySingle(ctx context.Context, m *domain.ShareMedia, episodes []domain.ShareEpisode) error {
	if m.ShareID <= 0 {
		parent, err := s.dao.FileShareID(ctx, m.ID)
		if err != nil {
			return err
		}
		m.ShareID = parent
	}
	release, err := s.Coordinator().acquire(ctx, nil, shareResource{key: shareKey(m.ShareID)}, shareResource{key: fileKey(m.ID), exclusive: true})
	if err != nil {
		return err
	}
	defer release()
	fresh, err := s.dao.FileCandidate(ctx, m.ID)
	if err != nil {
		return err
	}
	if fresh.ShareID != m.ShareID || fresh.Version != m.Version {
		return errShareMediaStale
	}
	m.FileName = fresh.FileName
	m.Result.Filename = fresh.FileName
	if err := s.dao.Identify(ctx, *m, "identified", m.Result, "", episodes...); err != nil {
		logger.WithContext(ctx, "share_identify").Log(logger.WARN, "手动核对保存失败", manualIdentifyLogFields(*m), err)
		return manualIdentifySaveError(err, 1)
	}
	return nil
}

// manualIdentifySeries 把选择同步到同一分享下同剧的其他季集：先确定候选集合，加锁后复核版本再整批保存。
func (s *ShareRecordService) manualIdentifySeries(ctx context.Context, m domain.ShareMedia, episodes []domain.ShareEpisode) (int, error) {
	if s.tmdb == nil || m.ShareID <= 0 {
		return 0, fmt.Errorf("缺少剧集批量核对信息")
	}
	prefix := manualSeriesQueryPrefix(m)
	records, err := s.dao.ListManualBatchContext(ctx, m.ShareID, prefix)
	if err != nil {
		return 0, err
	}
	batch, err := s.buildManualSeriesBatch(m, episodes, records)
	if err != nil {
		return 0, err
	}
	release, err := s.Coordinator().acquire(ctx, nil, manualSeriesLockResources(m.ShareID, batch)...)
	if err != nil {
		return 0, err
	}
	defer release()
	// 固定初次确认的候选集合，等待后读取版本；新出现的文件留给下一次核对。
	if err := s.refreshManualSeriesBatch(ctx, m.ShareID, prefix, batch); err != nil {
		return 0, err
	}
	entry := logger.WithContext(ctx, "share_identify")
	if err := s.dao.IdentifyBatch(ctx, batch); err != nil {
		fields := manualIdentifyLogFields(m)
		fields["batch"] = len(batch)
		entry.Log(logger.WARN, "手动核对同剧批量保存失败，已整批回滚", fields, err)
		return 0, manualIdentifySaveError(err, len(batch))
	}
	logManualSeriesPropagation(entry, m, batch)
	s.invalidateShareWorks(ctx, batch...)
	return len(batch), nil
}

func manualSeriesLockResources(shareID int, batch []domain.ShareMedia) []shareResource {
	resources := []shareResource{{key: shareKey(shareID)}}
	for _, item := range batch {
		resources = append(resources, shareResource{key: fileKey(item.ID), exclusive: true})
	}
	return resources
}

// refreshManualSeriesBatch 重新读取候选的最新版本；任一文件已变化则整批放弃。
func (s *ShareRecordService) refreshManualSeriesBatch(ctx context.Context, shareID int, prefix string, batch []domain.ShareMedia) error {
	records, err := s.dao.ListManualBatchContext(ctx, shareID, prefix)
	if err != nil {
		return err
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
			return errShareMediaStale
		}
		batch[i].FileName = fresh.FileName
	}
	return nil
}

func logManualSeriesPropagation(entry *logger.Logger, m domain.ShareMedia, batch []domain.ShareMedia) {
	seasons := map[int]bool{}
	for _, item := range batch[1:] {
		seasons[item.Episodes[0].SeasonNumber] = true
		entry.Log(logger.DEBUG, "同剧同步核对", logger.Fields{"media_id": item.ID, "file": item.FileName, "season": item.Episodes[0].SeasonNumber, "episode": item.Episodes[0].EpisodeNumber}, nil)
	}
	fields := manualIdentifyLogFields(m)
	fields["propagated"], fields["seasons"] = len(batch)-1, len(seasons)
	entry.Log(logger.INFO, "手动核对已同步到同一分享下同剧的其他季集", fields, nil)
}

func manualIdentifyLogFields(m domain.ShareMedia) logger.Fields {
	return logger.Fields{"share_id": m.ShareID, "media_id": m.ID, "tmdb_id": m.Result.TmdbID, "title": m.Result.Title}
}

// invalidateShareWorks 让作品级识别缓存失效。
func (s *ShareRecordService) invalidateShareWorks(ctx context.Context, items ...domain.ShareMedia) {
	if s.tmdb == nil {
		return
	}
	for _, item := range items {
		s.tmdb.invalidateShareWork(ctx, item)
	}
}

// manualSeriesQueryPrefix 返回同剧批量核对的目录前缀（含结尾 /）；范围是整个分享根目录时返回空串表示不过滤。
func manualSeriesQueryPrefix(m domain.ShareMedia) string {
	if strings.Contains(m.FileName, "\\") || m.Result == nil {
		return ""
	}
	scope := manualSeriesScope(manualSeriesRoot(m.FileName), []string{m.Result.Title, m.Result.OriginalTitle})
	if scope == "" || scope == "." || scope == "/" {
		return ""
	}
	return scope + "/"
}

// manualIdentifySaveError 把写库失败翻译成用户能看懂的提示；版本冲突保持原文，其余说明已回滚。
func manualIdentifySaveError(err error, count int) error {
	msg := err.Error()
	if strings.Contains(msg, "请刷新后重试") {
		if count > 1 {
			return fmt.Errorf("同剧 %d 个文件中有文件在核对期间被更新或删除，本次未保存任何文件，请刷新后重试", count)
		}
		return err
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("保存核对结果超时或被取消，本次未保存任何文件，请稍后重试")
	}
	if count > 1 {
		return fmt.Errorf("保存同剧 %d 个文件的核对结果失败，本次未保存任何文件：%w", count, err)
	}
	return fmt.Errorf("保存核对结果失败：%w", err)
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

// manualSeriesScope 在剧集根目录的基础上，向上合并名称含确认作品片名的合集目录（如「宫锁珠帘 合集」下的多个版本目录），
// 最多两级；「G 开头」「电视剧」这类不含片名的目录不会被合并。
func manualSeriesScope(root string, titles []string) string {
	scope := root
	for i := 0; i < 2; i++ {
		if scope == "." || scope == "/" || scope == "" {
			break
		}
		parent := path.Dir(scope)
		if parent == "." || parent == "/" || parent == "" || !shareDirNamesTitle(path.Base(parent), titles) {
			break
		}
		scope = parent
	}
	return scope
}

func shareDirNamesTitle(dir string, titles []string) bool {
	name := canonicalShareTitle(dir)
	for _, title := range titles {
		if t := canonicalShareTitle(title); len([]rune(t)) >= 2 && strings.Contains(name, t) {
			return true
		}
	}
	return false
}

// shareTrailingEpisodeRE 兜底解析「片名 (10)」「片名-10」「片名 第10集」这类只带序号的文件名；只在用户已确认作品后的同剧同步中使用。
var shareTrailingEpisodeRE = regexp.MustCompile(`^(.*?)[\s._-]*(?:[(（\[【]\s*(\d{1,3})\s*[)）\]】]|第\s*(\d{1,3})\s*[集话話]|[\s._-](\d{1,3})|[eE][pP]?(\d{1,3}))$`)

func shareTrailingEpisode(fileName string) (string, int) {
	base := path.Base(strings.ReplaceAll(fileName, "\\", "/"))
	stem := strings.TrimSuffix(base, path.Ext(base))
	m := shareTrailingEpisodeRE.FindStringSubmatch(strings.TrimSpace(stem))
	if m == nil {
		return "", 0
	}
	for _, v := range m[2:] {
		if v != "" {
			n := 0
			fmt.Sscanf(v, "%d", &n)
			return strings.TrimSpace(m[1]), n
		}
	}
	return "", 0
}

var shareDirYearRE = regexp.MustCompile(`(?:^|[^0-9])((?:19[5-9]|20[0-3])[0-9])(?:[^0-9]|$)`)

// shareDirYearConflicts 判断合集目录内其他版本目录标注的年份是否与确认作品明显不同（翻拍版），只用于剧集根目录之外的文件。
func shareDirYearConflicts(relDir string, year int) bool {
	if year <= 0 || relDir == "" || relDir == "." {
		return false
	}
	found := false
	for _, m := range shareDirYearRE.FindAllStringSubmatch(relDir, -1) {
		y := 0
		fmt.Sscanf(m[1], "%d", &y)
		found = true
		if y >= year-1 && y <= year+1 {
			return false
		}
	}
	return found
}

// buildManualSeriesBatch 以用户确认的作品为准，把同一分享链接下同剧的其他季、集一并核对。
// 规则（2026-12-02 放宽）：
//   - 只看该分享中仍待核对（failed/pending）的可用文件，已识别（自动或手动）的不覆盖；
//   - 范围：目标剧集根目录（目标所在目录，或其季目录的上一级），再向上合并名称含片名的合集目录（≤2 级）；
//   - 同名：文件名解析出的片名与「确认作品的标题/原名」或「目标文件自身解析出的片名」一致（归一化后比较），
//     后者覆盖拼音/英文发布名（如 HNTV.Gong.Suo.Zhu.Lian.E01 确认为「宫锁珠帘」后，同名的 E02… 一并核对）；
//   - 剧集根目录之外（合集里的其他版本目录）若目录标注年份与作品年份相差 >1 年视为翻拍版，跳过；
//   - 季号≥1、集号≥1：优先用解析结果；解析不到集号时兜底「片名 (10)」「片名-10」「片名 第10集」，季号取季目录或 1
//     （目标不是第 1 季且没有季目录时不推断）；特别篇/第 0 集不推断。
func (s *ShareRecordService) buildManualSeriesBatch(target domain.ShareMedia, episodes []domain.ShareEpisode, records []domain.ShareRecord) ([]domain.ShareMedia, error) {
	root := manualSeriesRoot(target.FileName)
	titles := []string{target.Result.Title, target.Result.OriginalTitle}
	scope := manualSeriesScope(root, titles)
	targetParsed := s.tmdb.parseFilenameForMediaType(shareEpisodeInput(context.Background(), target.FileName, "tv"), "tv")
	names := map[string]bool{}
	for _, title := range append(titles, targetParsed.Title) {
		if t := canonicalShareTitle(title); t != "" {
			names[t] = true
		}
	}
	targetSeason := 0
	if len(episodes) > 0 {
		targetSeason = episodes[0].SeasonNumber
	}
	batch := []domain.ShareMedia{}
	found := false
	seen := map[int]bool{}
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
			if seen[item.ID] || item.Status != "" && item.Status != "failed" && item.Status != "pending" {
				continue
			}
			if !withinManualSeriesRoot(scope, item.FileName) || isMaskedSharePath(item.FileName) {
				continue
			}
			if !withinManualSeriesRoot(root, item.FileName) {
				rel := strings.TrimPrefix(path.Dir(strings.ReplaceAll(item.FileName, "\\", "/")), scope)
				if shareDirYearConflicts(rel, target.Result.Year) {
					continue
				}
			}
			season, episode, ok := s.manualSeriesEpisode(item.FileName, names, targetSeason)
			if !ok {
				continue
			}
			seen[item.ID] = true
			item.Result = cloneShareWorkResult(target.Result)
			item.Result.Filename = item.FileName
			item.Result.SeasonNumber, item.Result.EpisodeNumber = season, episode
			item.Result.Message = "同剧手动批量核对"
			item.Episodes = []domain.ShareEpisode{{SeasonNumber: season, EpisodeNumber: episode}}
			batch = append(batch, item)
		}
	}
	if !found {
		return nil, fmt.Errorf("目标文件已更新或不在待核对队列，请刷新后重试")
	}
	return batch, nil
}

// manualSeriesEpisode 判断文件是否与确认作品同名，并给出季、集；不同名或季集不可靠时返回 false。
func (s *ShareRecordService) manualSeriesEpisode(fileName string, names map[string]bool, targetSeason int) (int, int, bool) {
	parsed := s.tmdb.parseFilenameForMediaType(shareEpisodeInput(context.Background(), fileName, "tv"), "tv")
	// 用户已手动确认作品身份，这里不再用文件名里的年份去否决：发布组写错年份（如 1883 标成 2018）会让整批静默跳过。
	// 第 0 集可能对应本季第 0 集或某个特别篇，必须逐个核对，不随同剧批量推断。
	if hasShareZeroEpisode(parsed) {
		return 0, 0, false
	}
	if parsed.Season > 0 && parsed.Episode > 0 && names[canonicalShareTitle(parsed.Title)] {
		return parsed.Season, parsed.Episode, true
	}
	if parsed.HasEpisode() {
		return 0, 0, false
	}
	title, episode := shareTrailingEpisode(fileName)
	if episode <= 0 || !names[canonicalShareTitle(title)] {
		return 0, 0, false
	}
	season := parsed.Season
	if season <= 0 {
		season = shareSeasonFromDir(fileName)
	}
	if season <= 0 {
		if targetSeason != 1 {
			return 0, 0, false
		}
		season = 1
	}
	return season, episode, true
}

var shareSeasonNumberRE = regexp.MustCompile(`(?i)^(?:season[ ._-]*|s)(\d{1,3})$`)

func shareSeasonFromDir(fileName string) int {
	dir := strings.TrimSpace(path.Base(path.Dir(strings.ReplaceAll(fileName, "\\", "/"))))
	if m := shareSeasonNumberRE.FindStringSubmatch(dir); m != nil {
		n := 0
		fmt.Sscanf(m[1], "%d", &n)
		return n
	}
	return 0
}

func (s *ShareRecordService) identifyOne(ctx context.Context, m domain.ShareMedia, retry bool) (bool, error) {
	ok, _, err := s.identifyOneDetailed(ctx, m, retry)
	return ok, err
}

// identifyOneDetailed 同 identifyOne，额外返回识别未成功时写入媒体的失败原因（供任务中心失败项导出）；
// 未写入原因的失败（如媒体已变更、资源获取失败）返回空原因，由调用方回退到 err。
func (s *ShareRecordService) identifyOneDetailed(ctx context.Context, m domain.ShareMedia, retry bool) (bool, string, error) {
	if isMaskedSharePath(m.FileName) {
		return false, "", fmt.Errorf("目录名称已脱敏，已跳过识别")
	}
	if m.ID <= 0 {
		return false, "", fmt.Errorf("文件ID无效")
	}

	if m.ShareID <= 0 {
		parent, err := s.dao.FileShareID(ctx, m.ID)
		if err != nil {
			return false, "", err
		}
		m.ShareID = parent
	}
	settings, err := s.unitSettings(ctx)
	if err != nil {
		return false, "", err
	}
	release, err := s.Coordinator().acquire(ctx, []int{m.ShareID}, shareResource{key: shareKey(m.ShareID)}, shareResource{key: fileKey(m.ID), exclusive: true}, shareResource{key: "budget:identify", limit: settings.WorkerCount})
	if err != nil {
		return false, "", err
	}
	defer release()
	if _, background := ctx.Value(shareEpochContext{}).(map[int]uint64); background {
		records, err := s.dao.ListIdentifyMedia(ctx, dao.ShareIdentifyFilter{RecordIDs: []int{m.ShareID}, MediaIDs: []int{m.ID}, ForceRefresh: true})
		if err != nil {
			return false, "", err
		}
		if len(records) == 0 || len(records[0].Media) == 0 {
			return false, "", ErrShareUnitSkipped
		}
		m = records[0].Media[0]
		m.ShareID = records[0].ID
		m.MediaType = records[0].MediaType
	} else {
		fresh, err := s.dao.FileCandidate(ctx, m.ID)
		if err != nil {
			return false, "", err
		}
		if fresh.ShareID != m.ShareID || m.Version > 0 && fresh.Version != m.Version {
			return false, "", fmt.Errorf("媒体已更新或删除，请刷新后重试")
		}
		source := m.MetadataSource
		m = fresh
		if source != "" {
			m.MetadataSource = source
		}
	}

	if isMaskedSharePath(m.FileName) {
		return false, "", fmt.Errorf("目录名称已脱敏，已跳过识别")
	}
	if !retry && m.Status == "identified" && (m.MediaType == "" || m.MediaType == "auto" || (m.Result != nil && m.Result.MediaType == m.MediaType)) {
		return true, "", nil
	}
	if s.tmdb == nil {
		return false, "", fmt.Errorf("元数据识别服务未初始化")
	}
	ctx = context.WithValue(ctx, shareWorkScopeKey{}, m.ShareID)
	r, e := s.tmdb.IdentifyShareFile(ctx, m.FileName, m.MetadataSource, m.MediaType)
	if e != nil {
		logger.WithContext(ctx, "share_identify").Log(logger.ERROR, "元数据识别异常", logger.Fields{"file": m.FileName, "metadata_source": m.MetadataSource}, e)
		return false, e.Error(), s.dao.RecordIdentifyError(ctx, m, e.Error())
	}
	// 作品识别内部按作品补全详情；失败结果不能进入详情补全。
	if !r.Success {
		return false, r.Message, s.dao.Identify(ctx, m, "failed", r, r.Message)
	}
	// 与识别阶段使用同一上下文输入（季目录 + “第0集”等写法会被改写为 SxxEyy），保证保存的季集与识别结果一致。
	episodes, episodeErr := shareIdentifiedEpisodes(r, s.tmdb.ParseFilename(shareEpisodeInput(ctx, m.FileName, m.MediaType)))
	if episodeErr != nil {
		reason := episodeErr.Error()
		if special := shareSpecialRouteReason(m.FileName); special != "" && reason == "缺少季集信息" {
			reason = special
		}
		return false, reason, s.dao.Identify(ctx, m, "failed", r, reason)
	}
	if len(episodes) > 0 {
		r.SeasonNumber = episodes[0].SeasonNumber
		r.EpisodeNumber = episodes[0].EpisodeNumber
	}
	logger.WithContext(ctx, "share_identify").Log(logger.DEBUG, "元数据识别结果", logger.Fields{"file": m.FileName, "success": r.Success, "media_type": r.MediaType, "tmdb_id": r.TmdbID, "title": r.Title, "year": r.Year, "episodes": len(episodes)}, nil)
	return true, "", s.dao.Identify(ctx, m, "identified", r, "", episodes...)
}

// shareIdentifiedEpisodes 自动识别成功后要保存的季集：识别结果给出集号时以它为准；
// SxxE00 已在识别阶段唯一对应到特别篇 S00Eyy 时，文件名里的第 0 集不再参与保存；
// 核验为本季第 0 集时保留文件名中的集号列表，季号以识别阶段（含季目录推断）为准。
func shareIdentifiedEpisodes(r *domain.TmdbIdentifyResult, parsed *ParsedFilename) ([]domain.ShareEpisode, error) {
	switch {
	case r.EpisodeNumber > 0 && hasShareZeroEpisode(parsed):
		parsed.Episodes = nil
		parsed.Season, parsed.Episode = r.SeasonNumber, r.EpisodeNumber
	case r.EpisodeNumber > 0:
		parsed.Season, parsed.Episode = r.SeasonNumber, r.EpisodeNumber
	case hasShareZeroEpisode(parsed):
		parsed.Season = r.SeasonNumber
	}
	return normalizeShareEpisodes(r.MediaType, nil, parsed.Season, parsed.Episode, parsed.Episodes...)
}

// normalizeShareEpisodes 归一化要保存的季集列表：explicit 优先，其次 more（文件名解析出的明确集号，可含 0），
// 最后才用正数 episode；单独的 episode == 0 表示未知，不会生成第 0 集。负数季集一律拒绝。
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
