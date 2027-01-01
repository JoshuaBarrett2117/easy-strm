package service

import (
	"context"
	"database/sql"
	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"easy-strm/internal/dao"

	"github.com/go-redis/redis/v8"
	"github.com/google/uuid"
)

const (
	shareStrmSettingsKey      = "share_strm_settings"
	transferPickCodeKeyPrefix = "easy_strm:transfer_pickcode:"
	transferPickCodeCacheTTL  = 7 * 24 * time.Hour
)

// ShareStrmStore 封装导出来源、播放映射及跨进程转存锁。
type ShareStrmStore interface {
	StrmSources(context.Context, domain.ShareLibraryQuery, int) ([]domain.ShareStrmSource, error)
	SaveStrmEntry(context.Context, domain.ShareStrmEntry) error
	SaveExportedStrmFile(context.Context, domain.StrmFile) error
	GetStrmEntry(context.Context, string) (domain.ShareStrmEntry, error)
	LockStrmPlayback(context.Context, string) (func(), error)
}

// ShareStrmService 负责资料库导出及按需转存播放，复用现有分类、任务和115能力。
type ShareStrmService struct {
	exportDB           *sql.DB
	store              ShareStrmStore
	settings           ShareTaskSettingsStore
	client             Cloud115Client
	tmdb               *TmdbService
	organizer          *OrganizeService
	tasks              *TaskService
	categories         func() ([]*domain.MediaCategory, error)
	categoriesContext  func(context.Context) ([]*domain.MediaCategory, error)
	account            func(int) (*domain.Cloud115, error)
	playbackAccount    func(context.Context, int) (*domain.Cloud115, error)
	playbackRevision   ShareStrmPlaybackRevisionReader
	directLink         func(string, int, string, string) (string, error)
	playbackDirectLink func(context.Context, string, int, string, string) (string, error)
	playbackClient     func(context.Context) Cloud115Client
	directLinksOnce    sync.Once
	playbackLinks      *playbackLinkCache
	strm115ServerURL   func() string
	coordOnce          sync.Once
	coordinator        *ShareOperationCoordinator
	nextPrewarm        *shareNextPrewarm
}

// SetStrm115ServerURL 注入应用 ServerURL，目录直链不使用分享导出的 BaseURL。
func (s *ShareStrmService) SetStrm115ServerURL(reader func() string) { s.strm115ServerURL = reader }

// SetExportDatabase 注入统一输出清单数据库。
func (s *ShareStrmService) SetExportDatabase(db *sql.DB) { s.exportDB = db }

// SetCategoryContextReader 注入可取消的分类读取；生产装配使用此入口，旧构造签名保持兼容。
func (s *ShareStrmService) SetCategoryContextReader(reader func(context.Context) ([]*domain.MediaCategory, error)) {
	s.categoriesContext = reader
}

// RunScheduledExport 在调度任务上下文中同步执行，不另建后台任务。
func (s *ShareStrmService) RunScheduledExport(ctx context.Context, id string) error {
	return s.RunExportQuery(ctx, id, domain.ShareLibraryQuery{})
}

// RunExportQuery 在已有任务中执行保存的筛选条件。
func (s *ShareStrmService) RunExportQuery(ctx context.Context, id string, q domain.ShareLibraryQuery) error {
	cfg, e := s.Settings()
	if e != nil {
		return e
	}
	if e = validateShareStrmSettings(&cfg); e != nil {
		return e
	}
	return s.export(s.Coordinator().batchContext(ctx, id), cfg, q, id)
}

// NewShareStrmService 在装配层注入持久化、外部客户端和现有业务服务。
func NewShareStrmService(store ShareStrmStore, settings ShareTaskSettingsStore, client Cloud115Client, tmdb *TmdbService, organizer *OrganizeService, tasks *TaskService, categories func() ([]*domain.MediaCategory, error), account func(int) (*domain.Cloud115, error), directLink func(string, int, string, string) (string, error)) *ShareStrmService {
	return &ShareStrmService{store: store, settings: settings, client: client, tmdb: tmdb, organizer: organizer, tasks: tasks, categories: categories, account: account, directLink: directLink, coordinator: NewShareOperationCoordinator()}
}

// Settings 获取持久化导出配置。
func (s *ShareStrmService) Settings() (domain.ShareStrmSettings, error) {
	return s.settingsContext(context.Background())
}

func (s *ShareStrmService) settingsContext(ctx context.Context) (domain.ShareStrmSettings, error) {
	v := domain.ShareStrmSettings{}
	row, err := (sharePlaybackSettings{ShareTaskSettingsStore: s.settings, ctx: ctx}).GetByKey(shareStrmSettingsKey)
	if err != nil || row == nil {
		return v, err
	}
	err = json.Unmarshal([]byte(row.ConfigVal), &v)
	if err == nil {
		v.DedupeExport = true
	}
	return v, err
}

func validateShareStrmSettings(v *domain.ShareStrmSettings) error {
	v.DedupeExport = true
	v.OutputPath = strings.TrimSpace(v.OutputPath)
	v.BaseURL = strings.TrimRight(strings.TrimSpace(v.BaseURL), "/")
	u, err := url.Parse(v.BaseURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return fmt.Errorf("播放地址须为HTTP(S)服务地址，不包含查询参数或账号密码")
	}
	if !filepath.IsAbs(v.OutputPath) {
		return fmt.Errorf("导出目录须为服务器上的绝对路径")
	}
	if v.Cloud115ID <= 0 {
		return fmt.Errorf("请选择115转存账号")
	}
	if v.TransferPath != "" {
		value, err := NormalizeShareTransferDirectory(v.TransferPath)
		if err != nil {
			return err
		}
		if strings.TrimSpace(v.TransferPath) == "" {
			v.TransferPath = ""
		} else {
			v.TransferPath = value
		}
	}
	return nil
}

// SaveSettings 保存导出与播放配置；新播放请求读取最新账号设置。
func (s *ShareStrmService) SaveSettings(v domain.ShareStrmSettings) error {
	if err := validateShareStrmSettings(&v); err != nil {
		return err
	}
	account, err := s.account(v.Cloud115ID)
	if err != nil {
		return err
	}
	if account == nil {
		return fmt.Errorf("115账号不存在")
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.settings.Upsert(shareStrmSettingsKey, string(raw))
}

// StartExport 为当前筛选的全部作品创建导出任务，分页条件不限制导出范围。
func (s *ShareStrmService) StartExport(q domain.ShareLibraryQuery) (string, error) {
	return s.StartExportContext(context.Background(), q)
}

// StartExportContext 保留 HTTP 请求与动作标识，异步任务脱离请求取消但仍受任务取消控制。
func (s *ShareStrmService) StartExportContext(parent context.Context, q domain.ShareLibraryQuery) (string, error) {
	if err := ValidateLibraryQuery(&q); err != nil {
		return "", err
	}
	cfg, err := s.Settings()
	if err != nil {
		return "", err
	}
	if err = validateShareStrmSettings(&cfg); err != nil {
		return "", err
	}
	if s.tasks == nil {
		return "", fmt.Errorf("任务服务未初始化")
	}
	q.FileIDs = sortedShareIDs(q.FileIDs)
	raw, _ := json.Marshal(struct {
		Query  domain.ShareLibraryQuery
		Work   string
		Files  []int
		Config domain.ShareStrmSettings
	}{q, q.WorkKey, q.FileIDs, cfg})
	key := "export:" + string(raw)
	generated, err := uuid.NewV7()
	if err != nil {
		return "", err
	}
	id := "share_strm_" + generated.String()
	parent = logger.WithTaskID(context.WithoutCancel(parent), id)
	taskID, created, err := s.Coordinator().registerRequest(parent, key, id, func() error { return s.tasks.CreateContext(parent, id, "strm_generate", "分享资料库STRM导出") })
	if err != nil {
		return "", err
	}
	if !created {
		return taskID, nil
	}
	ctx, cancel := context.WithCancel(s.Coordinator().batchContext(parent, id))
	s.tasks.RegisterCancel(id, cancel)
	go func() {
		defer s.Coordinator().finishRequest(key, id)
		defer s.tasks.RemoveCancel(id)
		defer cancel()
		defer func() {
			if v := recover(); v != nil {
				_ = s.tasks.SetErrorContext(ctx, id, fmt.Sprint(v))
			}
		}()
		if err := s.tasks.UpdateStatusContext(ctx, id, "running"); err != nil {
			_ = s.tasks.SetErrorContext(ctx, id, err.Error())
			return
		}
		err := s.export(ctx, cfg, q, id)
		if ctx.Err() != nil || s.tasks.IsCancelledContext(ctx, id) {
			_ = s.tasks.UpdateStatusContext(context.WithoutCancel(ctx), id, "cancelled")
			return
		}
		if err != nil {
			_ = s.tasks.SetErrorContext(ctx, id, err.Error())
			return
		}
		_ = s.tasks.UpdateStatusContext(ctx, id, "completed")
	}()
	return id, nil
}

// StartWorkExportContext 来源改选后立即重建单个作品的 STRM，
// 与全量导出共用任务/输出锁，避免并发写同一输出目录。
func (s *ShareStrmService) StartWorkExportContext(parent context.Context, work string) (string, error) {
	if strings.TrimSpace(work) == "" {
		return "", fmt.Errorf("作品键无效")
	}
	return s.StartExportContext(parent, domain.ShareLibraryQuery{WorkKey: work})
}

// StartAutoExport 已配置分享库输出目录时，为刚识别完成的文件创建独立增量导出任务。
func (s *ShareStrmService) StartAutoExport(fileIDs []int) (string, bool, error) {
	return s.StartAutoExportContext(context.Background(), fileIDs)
}

// StartAutoExportContext 自动导出沿用识别任务关联标识，不丢失最初 HTTP 请求。
func (s *ShareStrmService) StartAutoExportContext(ctx context.Context, fileIDs []int) (string, bool, error) {
	if len(fileIDs) == 0 {
		return "", false, nil
	}
	cfg, err := s.Settings()
	if err != nil {
		return "", false, err
	}
	if strings.TrimSpace(cfg.OutputPath) == "" {
		return "", false, nil
	}
	id, err := s.StartExportContext(ctx, domain.ShareLibraryQuery{FileIDs: append([]int(nil), fileIDs...)})
	return id, err == nil, err
}

func (s *ShareStrmService) strmRelativePath(source domain.ShareStrmSource, file domain.ShareFileInfo, cats []*domain.MediaCategory, sourceSuffix ...string) (string, error) {
	r := source.Result
	if !r.Success || strings.TrimSpace(r.Title) == "" || (r.MediaType != "tv" && r.MediaType != "movie") {
		return "", fmt.Errorf("作品识别信息不完整")
	}
	title := s.organizer.sanitizeFolderName(strings.NewReplacer("/", " ", "\\", " ").Replace(r.Title))
	title = strings.Trim(title, " .")
	if title == "" {
		return "", fmt.Errorf("作品名称无效")
	}
	folder := fmt.Sprintf("%s (%d)", title, r.Year)
	if r.TmdbID > 0 {
		folder += fmt.Sprintf(" {tmdb-%d}", r.TmdbID)
	} else {
		folder += " {" + uuid.NewSHA1(uuid.NameSpaceURL, []byte(source.WorkKey)).String()[:8] + "}"
	}
	category := s.organizer.matchCategoryPath(&r, cats)
	root := r.MediaType
	if category != "" {
		root = s.organizer.prependCategoryTargetPath("", category)
	}
	if root == ".." || filepath.IsAbs(root) {
		return "", fmt.Errorf("分类目录无效")
	}
	name := folder
	suffix := ""
	if len(sourceSuffix) > 0 {
		suffix = strings.TrimSpace(sourceSuffix[0])
	}
	if r.MediaType == "tv" {
		season, episode := r.SeasonNumber, r.EpisodeNumber
		// 集号 0 只有在持久化季集映射里明确存在（SxxE00）时才导出；结果里缺省的 0 仍视为未知集号。
		if episode < 0 || season < 0 || episode == 0 && !shareSourceHasEpisode(source, season, 0) {
			return "", fmt.Errorf("文件缺少持久化季集映射：%s", file.Path)
		}
		name = fmt.Sprintf("%s - S%02dE%02d", title, season, episode)
		if suffix != "" {
			name += "-" + suffix
		}
		return filepath.Join(root, folder, fmt.Sprintf("Season %02d", season), name+".strm"), nil
	}
	if suffix != "" {
		name += "-" + suffix
	}
	return filepath.Join(root, folder, name+".strm"), nil
}

// sha1CachePrefix / sha1CacheTTL：分享 STRM 播放选源时缓存 SHA1 → 文件映射的 Redis 键前缀与有效期。
const (
	sha1CachePrefix = "easy_strm:sha1:cache:"
	sha1CacheTTL    = 7 * 24 * time.Hour
)

func writeShareStrm(target, content string) error {
	if strings.TrimSpace(content) == "" || strings.ContainsAny(content, "\r\n\x00") {
		return fmt.Errorf("STRM 内容必须为非空单行")
	}
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		return err
	}
	// 临时文件写完再替换，播放器不会读到半个URL。
	f, err := os.CreateTemp(filepath.Dir(target), ".share-strm-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0644); err != nil {
		_ = f.Close()
		return err
	}
	if _, err = f.WriteString(content + "\n"); err != nil {
		_ = f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	validated, err := os.ReadFile(f.Name())
	if err != nil {
		return err
	}
	if string(validated) != content+"\n" {
		return fmt.Errorf("临时 STRM 内容校验失败，未替换目标")
	}
	if err = os.Rename(f.Name(), target); err != nil {
		return err
	}
	directory, err := os.Open(filepath.Dir(target))
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}

func (s *ShareStrmService) resolvePlayback(ctx context.Context, id, ua string, key [32]byte, resolved *sharePlaybackSnapshot) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	snapshot, err := s.playbackSnapshot(ctx, id)
	if err != nil {
		return "", err
	}
	release, err := s.Coordinator().acquire(ctx, nil, shareResource{key: "mapping-code:" + snapshot.entry.ShareCode}, shareResource{key: "mapping:" + id, exclusive: true})
	if err != nil {
		return "", err
	}
	defer release()
	snapshot, err = s.playbackSnapshot(ctx, id)
	if err != nil {
		return "", err
	}
	if snapshot.key(ua) != key {
		return "", errShareDirectLinkChanged
	}
	cfg, entry, account := snapshot.config, snapshot.entry, &snapshot.account
	unlock, err := s.store.LockStrmPlayback(ctx, fmt.Sprintf("share-strm:%d:%s:%s", cfg.Cloud115ID, cfg.TransferPath, id))
	if err != nil {
		return "", err
	}
	defer unlock()
	dir := path.Join(cfg.TransferPath, id)
	client := s.client
	if s.playbackClient != nil {
		client = s.playbackClient(ctx)
	}
	// 转存完成后缓存 PickCode；命中时直接取链，不再访问 115 目录（转存目录可能有上万个子目录）。
	cacheKey := shareTransferPickCodeKey(snapshot)
	if pick := s.getTransferPickCode(ctx, cacheKey); pick != "" {
		link, err := s.applyPlaybackDirectLink(ctx, pick, account, ua)
		if err == nil {
			snapshot.entry = entry
			*resolved = snapshot
			return link, nil
		}
		if ctx.Err() != nil || isSharePlaybackTimeout(err) || errors.Is(err, errPlaybackLinkBusy) {
			return "", fmt.Errorf("获取115直链失败：%w", err)
		}
		// 缓存的文件可能已被删除或失效：清掉缓存后按完整流程重新定位一次。
		logger.WithContext(ctx, "share_playback").Log(logger.WARN, "缓存的转存文件取链失败，重新定位", logger.Fields{"source": "share_strm_playback"}, err)
		s.deleteTransferPickCode(ctx, cacheKey)
	}
	pick, entry, err := s.locateOrTransfer(ctx, &snapshot, dir, client)
	if err != nil {
		return "", err
	}
	snapshot.entry = entry
	s.saveTransferPickCode(ctx, shareTransferPickCodeKey(snapshot), pick)
	if err = ctx.Err(); err != nil {
		return "", err
	}
	link, err := s.applyPlaybackDirectLink(ctx, pick, account, ua)
	if err != nil {
		return "", fmt.Errorf("获取115直链失败：%w", err)
	}
	snapshot.entry = entry
	*resolved = snapshot
	return link, nil
}

// applyPlaybackDirectLink 在全局取链并发槽内向 115 取直链。
func (s *ShareStrmService) applyPlaybackDirectLink(ctx context.Context, pick string, account *domain.Cloud115, ua string) (string, error) {
	logger.WithContext(ctx, "share_playback").Log(logger.INFO, "解析播放来源", logger.Fields{"event": "resolve", "source": "share_strm_playback", "source_id": account.ID}, nil)
	return s.directLinks().apply(ctx, func(call context.Context) (string, error) {
		if s.playbackDirectLink != nil {
			return s.playbackDirectLink(call, pick, account.ID, account.Cookie, ua)
		}
		return s.directLink(pick, account.ID, account.Cookie, ua)
	})
}

// locateOrTransfer 在映射独占目录里找已转存文件，找不到时从分享转存，返回文件 PickCode。
func (s *ShareStrmService) locateOrTransfer(ctx context.Context, snapshot *sharePlaybackSnapshot, dir string, client Cloud115Client) (string, domain.ShareStrmEntry, error) {
	cached := s.cachedTransferDir(ctx, snapshot.account.ID, dir) != ""
	pick, entry, err := s.locateOrTransferOnce(ctx, snapshot, dir, client)
	if err != nil && cached && ctx.Err() == nil && !isSharePlaybackTimeout(err) {
		// 缓存的目录 CID 可能已被删除：清掉后按逐级定位重试一次。
		s.forgetTransferDir(ctx, snapshot.account.ID, dir)
		s.forgetTransferDir(ctx, snapshot.account.ID, path.Dir(dir))
		return s.locateOrTransferOnce(ctx, snapshot, dir, client)
	}
	return pick, entry, err
}

func (s *ShareStrmService) locateOrTransferOnce(ctx context.Context, snapshot *sharePlaybackSnapshot, dir string, client Cloud115Client) (string, domain.ShareStrmEntry, error) {
	entry, account := snapshot.entry, &snapshot.account
	cid, err := s.ensureTransferDir(ctx, client, account, dir)
	if err != nil {
		return "", entry, fmt.Errorf("创建转存目录失败：%w", err)
	}
	// 每个映射独占目录，以列表查找精确文件名；网络错误不能被当成文件不存在。
	pick, err := s.findTransferred(ctx, cid, entry.FileName, account, client)
	if err != nil {
		return "", entry, err
	}
	if pick != "" {
		return pick, entry, nil
	}
	// 等锁期间另一请求可能已经缓存文件ID，重新读取后再按需定位。
	entry, err = s.store.GetStrmEntry(ctx, snapshot.id)
	if err != nil {
		return "", entry, err
	}
	if entry.FileID == "" {
		entry.FileID, err = s.resolveStrmFileID(ctx, entry, client)
		if err != nil {
			return "", entry, err
		}
		if err = s.store.SaveStrmEntry(ctx, entry); err != nil {
			return "", entry, err
		}
		entry, snapshot.revision, err = s.playbackEntry(ctx, snapshot.id)
		if err != nil {
			return "", entry, err
		}
	}
	if err = client.ReceiveShare(entry.ShareCode, entry.Password, entry.FileID, cid, account.ID, account.Cookie); err != nil {
		return "", entry, fmt.Errorf("115分享转存失败：%w", err)
	}
	for attempt := 0; attempt < 5; attempt++ {
		pick, err = s.findTransferred(ctx, cid, entry.FileName, account, client)
		if err != nil {
			return "", entry, err
		}
		if pick != "" {
			return pick, entry, nil
		}
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return "", entry, ctx.Err()
		case <-timer.C:
		}
	}
	return "", entry, fmt.Errorf("115已接受转存，但文件暂未可见，请稍后重试")
}

func (s *ShareStrmService) deleteTransferPickCode(ctx context.Context, key string) {
	if client := dao.GetGlobalRedisClient(); client != nil {
		client.Del(ctx, key)
	}
}

func (s *ShareStrmService) getTransferPickCode(ctx context.Context, key string) string {
	client := dao.GetGlobalRedisClient()
	if client == nil {
		return ""
	}
	pick, err := client.Get(ctx, key).Result()
	if err != nil && err != redis.Nil {
		logger.WithContext(ctx, "share_playback").Log(logger.WARN, "读取转存缓存失败", nil, err)
	}
	return strings.TrimSpace(pick)
}

func (s *ShareStrmService) saveTransferPickCode(ctx context.Context, key, pick string) {
	client := dao.GetGlobalRedisClient()
	if client == nil || strings.TrimSpace(pick) == "" {
		return
	}
	if err := client.Set(ctx, key, pick, transferPickCodeCacheTTL).Err(); err != nil {
		logger.WithContext(ctx, "share_playback").Log(logger.WARN, "保存转存缓存失败", nil, err)
	}
}

func (s *ShareStrmService) saveSHA1Cache(ctx context.Context, sha1, pick string) {
	client := dao.GetGlobalRedisClient()
	sha1 = strings.ToLower(strings.TrimSpace(sha1))
	if client == nil || sha1 == "" || strings.TrimSpace(pick) == "" {
		return
	}
	if err := client.Set(ctx, sha1CachePrefix+sha1, pick, sha1CacheTTL).Err(); err != nil {
		logger.WithContext(ctx, "share_playback").Log(logger.WARN, "保存文件缓存失败", nil, err)
	}
}

func (s *ShareStrmService) findTransferred(ctx context.Context, cid, name string, account *domain.Cloud115, client Cloud115Client) (string, error) {
	var directory int
	if _, err := fmt.Sscan(cid, &directory); err != nil {
		return "", fmt.Errorf("115目录ID无效")
	}
	for offset := 0; ; offset += 100 {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		files, err := client.GetFileList(directory, 0, offset, 100, account.ID, account.Cookie)
		if err != nil {
			return "", err
		}
		if files == nil {
			return "", fmt.Errorf("115文件列表为空响应")
		}
		for _, f := range files.Files {
			if f.Name == name && f.Type != "folder" && f.FileID != "" {
				if f.PickCode == "" {
					return "", fmt.Errorf("视频已转存，但115未返回提取码，请稍后重试")
				}
				s.saveSHA1Cache(ctx, f.Sha1, f.PickCode)
				return f.PickCode, nil
			}
		}
		if len(files.Files) < 100 {
			return "", nil
		}
	}
}

// Coordinator 返回导出与分享生命周期共用的资源协调器。
func (s *ShareStrmService) Coordinator() *ShareOperationCoordinator {
	s.coordOnce.Do(func() {
		if s.coordinator == nil {
			s.coordinator = NewShareOperationCoordinator()
		}
	})
	return s.coordinator
}

// shareSourceHasEpisode 判断导出来源的持久化季集映射中是否明确包含指定季集。
func shareSourceHasEpisode(source domain.ShareStrmSource, season, episode int) bool {
	for _, item := range source.Episodes {
		if item.SeasonNumber == season && item.EpisodeNumber == episode {
			return true
		}
	}
	return false
}
