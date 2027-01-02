package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"easy-strm/internal/pkg/logger"
)

// 字幕伴生同步（M4 4.2 的字幕部分）：新生成的 STRM 写入成功后异步排队，后台从 115 拉取同目录字幕放到 STRM 旁。
//
//   - 只处理“本次新建”的 STRM（内容更新、已存在的 STRM 不排队），历史数据不回填；
//   - 完全异步：生成流程只做一次非阻塞入队，字幕失败只记 WARN，不影响 STRM 生成结果；
//   - 起播保护：后台小并发（2）、115 调用之间至少间隔 1.5 秒、检测到最近有播放取链时先让路，
//     115 返回限流时整体退避；使用后台驱动，不占用播放取链的独立驱动和全局取链槽位；
//   - 开关：t_system_config「strm_subtitle_sync:<输出ID>」=false 关闭该输出（默认开）；
//     「strm_subtitle_extensions」可覆盖扩展名列表（默认 .srt,.ass,.ssa,.vtt,.sub,.idx,.sup）。

const (
	// SubtitleSyncKeyPrefix 单个 STRM 输出的字幕同步开关键前缀（值为 false 时关闭，缺省开启）。
	SubtitleSyncKeyPrefix = "strm_subtitle_sync:"
	// SubtitleExtensionsKey 字幕扩展名列表（逗号分隔，空为默认）。
	SubtitleExtensionsKey = "strm_subtitle_extensions"

	subtitleQueueSize     = 20000
	subtitleWorkers       = 2
	subtitleMaxBytes      = 64 << 20
	subtitleListTTL       = 2 * time.Minute
	subtitleCallInterval  = 1500 * time.Millisecond
	subtitlePlaybackQuiet = 10 * time.Second
	subtitlePlaybackWait  = 2 * time.Minute
	subtitleRateBackoff   = 2 * time.Minute
	subtitleJobTimeout    = 10 * time.Minute
)

// ShareSubtitleConfigID 分享 STRM 在字幕开关中使用的输出 ID（与 t_strm_file 中分享的 strm_config_id=-1 一致）。
const ShareSubtitleConfigID = -1

// SubtitleSyncKey 返回 STRM 输出的字幕开关键。
func SubtitleSyncKey(configID int) string { return SubtitleSyncKeyPrefix + strconv.Itoa(configID) }

// SubtitleSyncEnabledValue 解析开关值：只有明确的 false/0/off 视为关闭。
func SubtitleSyncEnabledValue(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "false", "0", "off", "no":
		return false
	}
	return true
}

var lastPlaybackActivity atomic.Int64

// NotePlaybackActivity 记录一次播放取链请求（仅一次原子写，放在播放入口不影响起播）。
// 后台字幕同步在最近有播放时暂缓调用 115。
func NotePlaybackActivity() { lastPlaybackActivity.Store(time.Now().UnixNano()) }

// SubtitleJob 一个新生成 STRM 的字幕同步请求。
type SubtitleJob struct {
	ConfigID int    // STRM 输出 ID，用于读取开关；<=0 时只看全局默认（开启）
	Account  int    // 115 账号 ID
	CloudDir string // 视频所在网盘目录（绝对路径）
	Video    string // 视频文件名
	StrmPath string // 已写入的 STRM 本地路径
	Source   string // 来源（日志用）：full / incremental / organize / behavior / share
	// 分享来源：ShareCode 非空时 CloudDir 是分享内目录路径（"" 或 "." 为分享根），Account 为下载用账号。
	ShareCode, SharePassword string
}

// SubtitleRemoteFile 网盘目录中的一个文件。
type SubtitleRemoteFile struct {
	Name, PickCode string
	Size           int64
}

// SubtitleSyncDeps 字幕同步依赖（app 装配时注入真实 115 客户端与配置读取）。
type SubtitleSyncDeps struct {
	Cookie   func(ctx context.Context, account int) (string, error)
	List     func(ctx context.Context, dir string, account int, cookie string) ([]SubtitleRemoteFile, error)
	Download func(ctx context.Context, pickCode, target string, maxBytes int64, account int, cookie string) (int64, error)
	Settings func(ctx context.Context, keys ...string) (map[string]string, error)
	// 分享来源：分页读取分享目录一层（dirID "0" 为分享根），按分享码下载文件。
	ShareList     func(ctx context.Context, shareCode, password, dirID string, offset int) ([]SubtitleShareEntry, int, error)
	ShareDownload func(ctx context.Context, shareCode, password, fileID, target string, maxBytes int64, account int, cookie string) (int64, error)
}

// SubtitleShareEntry 分享目录中的一项。
type SubtitleShareEntry struct {
	ID, Name string
	IsDir    bool
	Size     int64
}

type subtitleListing struct {
	files []SubtitleRemoteFile
	dirs  map[string]string // 分享目录下的子目录 名称 → ID
	until time.Time
}

type subtitleDirID struct {
	id    string
	until time.Time
}

const subtitleShareDirTTL = 24 * time.Hour

// SubtitleSyncer 字幕同步队列与后台执行器。
type SubtitleSyncer struct {
	deps    SubtitleSyncDeps
	jobs    chan SubtitleJob
	mu      sync.Mutex
	pending map[string]bool
	lists   map[string]subtitleListing
	dirIDs  map[string]subtitleDirID    // 分享目录路径 → 目录 ID
	listing map[string]*subtitleKeyLock // 同一目录同时只列一次，后到者等待并读缓存

	gate    sync.Mutex
	last    time.Time
	backoff time.Time

	callInterval, playbackQuiet, playbackWait, rateBackoff time.Duration
	idle                                                   sync.WaitGroup
}

// NewSubtitleSyncer 创建执行器（不启动）。
func NewSubtitleSyncer(deps SubtitleSyncDeps) *SubtitleSyncer {
	return &SubtitleSyncer{
		deps: deps, jobs: make(chan SubtitleJob, subtitleQueueSize), pending: map[string]bool{}, lists: map[string]subtitleListing{}, dirIDs: map[string]subtitleDirID{}, listing: map[string]*subtitleKeyLock{},
		callInterval: subtitleCallInterval, playbackQuiet: subtitlePlaybackQuiet, playbackWait: subtitlePlaybackWait, rateBackoff: subtitleRateBackoff,
	}
}

// Start 启动 n 个后台 worker。
func (s *SubtitleSyncer) Start(n int) {
	for i := 0; i < n; i++ {
		go s.loop()
	}
}

// Enqueue 非阻塞入队；同一 STRM 已在队列中时忽略，队列满时丢弃并告警。
func (s *SubtitleSyncer) Enqueue(job SubtitleJob) bool {
	if job.StrmPath == "" || job.Video == "" || job.Account <= 0 {
		return false
	}
	s.mu.Lock()
	if s.pending[job.StrmPath] {
		s.mu.Unlock()
		return false
	}
	s.pending[job.StrmPath] = true
	s.mu.Unlock()
	s.idle.Add(1)
	select {
	case s.jobs <- job:
		return true
	default:
		s.finish(job)
		logger.WithContext(context.Background(), "subtitle_sync").Log(logger.WARN, "字幕同步队列已满，丢弃本条", logger.Fields{"strm": job.StrmPath, "source": job.Source}, nil)
		return false
	}
}

// Wait 等待已入队任务全部完成（测试用）。
func (s *SubtitleSyncer) Wait() { s.idle.Wait() }

func (s *SubtitleSyncer) finish(job SubtitleJob) {
	s.mu.Lock()
	delete(s.pending, job.StrmPath)
	s.mu.Unlock()
	s.idle.Done()
}

func (s *SubtitleSyncer) loop() {
	for job := range s.jobs {
		func() {
			defer s.finish(job)
			defer func() {
				if r := recover(); r != nil {
					logger.WithContext(context.Background(), "subtitle_sync").Log(logger.WARN, "字幕同步异常", logger.Fields{"strm": job.StrmPath, "panic": fmt.Sprint(r)}, nil)
				}
			}()
			ctx, cancel := context.WithTimeout(context.Background(), subtitleJobTimeout)
			defer cancel()
			s.Process(ctx, job)
		}()
	}
}

// SubtitleSyncResult 单个 STRM 的字幕同步结果。
type SubtitleSyncResult struct {
	Matched, Downloaded, Skipped, Failed int
	Disabled                             bool
}

// Process 同步一个 STRM 的字幕（同步执行，供 worker 和测试调用）。
func (s *SubtitleSyncer) Process(ctx context.Context, job SubtitleJob) (result SubtitleSyncResult) {
	log := logger.WithContext(ctx, "subtitle_sync")
	fields := func(extra logger.Fields) logger.Fields {
		f := logger.Fields{"strm": job.StrmPath, "source": job.Source, "config_id": job.ConfigID}
		for k, v := range extra {
			f[k] = v
		}
		return f
	}
	enabled, exts := s.settings(ctx, job.ConfigID)
	if !enabled {
		result.Disabled = true
		log.Log(logger.DEBUG, "字幕同步已关闭，跳过", fields(nil), nil)
		return result
	}
	if _, err := os.Stat(job.StrmPath); err != nil {
		log.Log(logger.DEBUG, "STRM 已不存在，跳过字幕同步", fields(nil), nil)
		return result
	}
	cookie, err := s.deps.Cookie(ctx, job.Account)
	if err != nil || strings.TrimSpace(cookie) == "" {
		result.Failed++
		log.Log(logger.WARN, "字幕同步失败：读取115账号凭据失败", fields(logger.Fields{"account": job.Account}), err)
		return result
	}
	dir := path.Clean("/" + strings.Trim(strings.ReplaceAll(job.CloudDir, "\\", "/"), "/"))
	var files []SubtitleRemoteFile
	if job.ShareCode != "" {
		files, err = s.listShare(ctx, job.ShareCode, job.SharePassword, dir)
	} else {
		files, err = s.list(ctx, dir, job.Account, cookie)
	}
	if err != nil {
		result.Failed++
		log.Log(logger.WARN, "字幕同步失败：列出网盘目录失败", fields(logger.Fields{"cloud_dir": dir}), err)
		return result
	}
	names := make([]string, 0, len(files))
	byName := make(map[string]SubtitleRemoteFile, len(files))
	for _, f := range files {
		names = append(names, f.Name)
		byName[f.Name] = f
	}
	strmBase := strings.TrimSuffix(filepath.Base(job.StrmPath), filepath.Ext(job.StrmPath))
	plan := PlanVideoSubtitles(job.Video, strmBase, names, exts, behaviorVideo)
	result.Matched = len(plan)
	if len(plan) == 0 {
		log.Log(logger.DEBUG, "目录内没有属于该视频的字幕", fields(logger.Fields{"cloud_dir": dir}), nil)
		return result
	}
	localDir := filepath.Dir(job.StrmPath)
	for _, sub := range sortedKeys(plan) {
		targetName := plan[sub]
		remote := byName[sub]
		if targetName == "" || targetName != filepath.Base(targetName) || strings.HasPrefix(targetName, ".") || strings.ContainsAny(targetName, "/\\\x00") {
			result.Failed++
			log.Log(logger.WARN, "字幕同步跳过：落盘名不安全", fields(logger.Fields{"subtitle": sub}), nil)
			continue
		}
		target := filepath.Join(localDir, targetName)
		if info, statErr := os.Stat(target); statErr == nil && info.Mode().IsRegular() && (remote.Size <= 0 || info.Size() == remote.Size) {
			result.Skipped++
			log.Log(logger.DEBUG, "字幕已存在且大小一致，跳过", fields(logger.Fields{"subtitle": sub, "target": target}), nil)
			continue
		}
		if remote.Size > subtitleMaxBytes {
			result.Failed++
			log.Log(logger.WARN, "字幕同步跳过：文件过大", fields(logger.Fields{"subtitle": sub, "size": remote.Size}), nil)
			continue
		}
		if _, err = os.Stat(job.StrmPath); err != nil {
			log.Log(logger.DEBUG, "STRM 已被删除，停止字幕同步", fields(nil), nil)
			return result
		}
		var size int64
		err = s.call(ctx, func() error {
			var e error
			if job.ShareCode != "" {
				size, e = s.deps.ShareDownload(ctx, job.ShareCode, job.SharePassword, remote.PickCode, target, subtitleMaxBytes, job.Account, cookie)
			} else {
				size, e = s.deps.Download(ctx, remote.PickCode, target, subtitleMaxBytes, job.Account, cookie)
			}
			return e
		})
		if err != nil {
			result.Failed++
			log.Log(logger.WARN, "字幕下载失败", fields(logger.Fields{"subtitle": sub, "target": target}), err)
			continue
		}
		result.Downloaded++
		log.Log(logger.INFO, "字幕已同步", fields(logger.Fields{"subtitle": sub, "target": target, "bytes": size}), nil)
	}
	if result.Downloaded > 0 || result.Failed > 0 {
		log.Log(logger.INFO, "字幕同步完成", fields(logger.Fields{"matched": result.Matched, "downloaded": result.Downloaded, "skipped": result.Skipped, "failed": result.Failed}), nil)
	}
	return result
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (s *SubtitleSyncer) settings(ctx context.Context, configID int) (bool, map[string]bool) {
	if s.deps.Settings == nil {
		return true, ParseSubtitleExtensions("")
	}
	keys := []string{SubtitleExtensionsKey}
	if configID != 0 {
		keys = append(keys, SubtitleSyncKey(configID))
	}
	values, err := s.deps.Settings(ctx, keys...)
	if err != nil {
		// 读不到配置时按默认（开启）处理，字幕同步本身不影响 STRM。
		logger.WithContext(ctx, "subtitle_sync").Log(logger.DEBUG, "读取字幕同步配置失败，按默认开启", logger.Fields{"config_id": configID}, err)
		return true, ParseSubtitleExtensions("")
	}
	enabled := true
	if configID != 0 {
		if value, ok := values[SubtitleSyncKey(configID)]; ok {
			enabled = SubtitleSyncEnabledValue(value)
		}
	}
	return enabled, ParseSubtitleExtensions(values[SubtitleExtensionsKey])
}

type subtitleKeyLock struct {
	mu   sync.Mutex
	refs int
}

// lockKey 按目录键串行化列目录（引用计数，用完即删），避免两个 worker 同时列同一目录。
func (s *SubtitleSyncer) lockKey(key string) func() {
	s.mu.Lock()
	l := s.listing[key]
	if l == nil {
		l = &subtitleKeyLock{}
		s.listing[key] = l
	}
	l.refs++
	s.mu.Unlock()
	l.mu.Lock()
	return func() {
		l.mu.Unlock()
		s.mu.Lock()
		if l.refs--; l.refs == 0 {
			delete(s.listing, key)
		}
		s.mu.Unlock()
	}
}

func (s *SubtitleSyncer) list(ctx context.Context, dir string, account int, cookie string) ([]SubtitleRemoteFile, error) {
	key := strconv.Itoa(account) + "\x00" + dir
	defer s.lockKey(key)()
	s.mu.Lock()
	if cached, ok := s.lists[key]; ok && time.Now().Before(cached.until) {
		s.mu.Unlock()
		return cached.files, nil
	}
	s.mu.Unlock()
	var files []SubtitleRemoteFile
	err := s.call(ctx, func() error {
		var e error
		files, e = s.deps.List(ctx, dir, account, cookie)
		return e
	})
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	now := time.Now()
	for k, v := range s.lists {
		if now.After(v.until) {
			delete(s.lists, k)
		}
	}
	s.lists[key] = subtitleListing{files: files, until: now.Add(subtitleListTTL)}
	s.mu.Unlock()
	return files, nil
}

// listShare 按路径在分享内逐级定位目录（目录 ID 缓存 24 小时），返回目标目录内的文件（PickCode 字段为分享文件 ID）。
func (s *SubtitleSyncer) listShare(ctx context.Context, code, password, dir string) ([]SubtitleRemoteFile, error) {
	if s.deps.ShareList == nil || s.deps.ShareDownload == nil {
		return nil, fmt.Errorf("未装配分享字幕读取")
	}
	id := s.shareDirID(code, dir)
	if id == "" {
		parts := []string{}
		if dir != "/" {
			parts = strings.Split(strings.Trim(dir, "/"), "/")
		}
		id = "0"
		current := "/"
		for _, part := range parts {
			listing, err := s.shareListing(ctx, code, password, id)
			if err != nil {
				return nil, err
			}
			child, ok := listing.dirs[part]
			if !ok {
				return nil, fmt.Errorf("分享内找不到目录 %q", path.Join(current, part))
			}
			id, current = child, path.Join(current, part)
			s.mu.Lock()
			s.dirIDs[code+"\x00"+current] = subtitleDirID{id: id, until: time.Now().Add(subtitleShareDirTTL)}
			s.mu.Unlock()
		}
	}
	listing, err := s.shareListing(ctx, code, password, id)
	if err != nil {
		return nil, err
	}
	return listing.files, nil
}

func (s *SubtitleSyncer) shareDirID(code, dir string) string {
	if dir == "/" {
		return "0"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if cached, ok := s.dirIDs[code+"\x00"+dir]; ok && time.Now().Before(cached.until) {
		return cached.id
	}
	return ""
}

func (s *SubtitleSyncer) shareListing(ctx context.Context, code, password, dirID string) (subtitleListing, error) {
	key := "share\x00" + code + "\x00" + dirID
	defer s.lockKey(key)()
	s.mu.Lock()
	if cached, ok := s.lists[key]; ok && time.Now().Before(cached.until) {
		s.mu.Unlock()
		return cached, nil
	}
	s.mu.Unlock()
	listing := subtitleListing{dirs: map[string]string{}}
	for offset, pages := 0, 0; ; pages++ {
		if pages >= 50 {
			return listing, fmt.Errorf("分享目录分页过多")
		}
		var entries []SubtitleShareEntry
		var total int
		err := s.call(ctx, func() error {
			var e error
			entries, total, e = s.deps.ShareList(ctx, code, password, dirID, offset)
			return e
		})
		if err != nil {
			return listing, err
		}
		for _, entry := range entries {
			if entry.IsDir {
				listing.dirs[entry.Name] = entry.ID
			} else {
				listing.files = append(listing.files, SubtitleRemoteFile{Name: entry.Name, PickCode: entry.ID, Size: entry.Size})
			}
		}
		offset += len(entries)
		if len(entries) == 0 || offset >= total {
			break
		}
	}
	s.mu.Lock()
	listing.until = time.Now().Add(subtitleListTTL)
	s.lists[key] = listing
	s.mu.Unlock()
	return listing, nil
}

// call 串行化后台 115 调用：让路播放、保持最小间隔、限流时退避并重试一次。
func (s *SubtitleSyncer) call(ctx context.Context, fn func() error) error {
	for attempt := 0; ; attempt++ {
		if err := s.acquire(ctx); err != nil {
			return err
		}
		err := fn()
		s.gate.Lock()
		s.last = time.Now()
		limited := err != nil && isSubtitleRateLimited(err)
		if limited {
			s.backoff = time.Now().Add(s.rateBackoff)
		}
		s.gate.Unlock()
		if !limited || attempt >= 1 {
			return err
		}
		logger.WithContext(ctx, "subtitle_sync").Log(logger.WARN, "115 限流，字幕同步退避后重试", logger.Fields{"backoff_seconds": int(s.rateBackoff.Seconds())}, err)
	}
}

func (s *SubtitleSyncer) acquire(ctx context.Context) error {
	s.gate.Lock()
	defer s.gate.Unlock()
	deadline := time.Now().Add(s.playbackWait)
	for {
		now := time.Now()
		wait := time.Duration(0)
		if d := s.last.Add(s.callInterval).Sub(now); d > wait {
			wait = d
		}
		if d := s.backoff.Sub(now); d > wait {
			wait = d
		}
		if last := lastPlaybackActivity.Load(); last > 0 && now.Before(deadline) {
			if d := time.Unix(0, last).Add(s.playbackQuiet).Sub(now); d > wait {
				wait = d
				if now.Add(wait).After(deadline) {
					wait = deadline.Sub(now)
				}
			}
		}
		if wait <= 0 {
			s.last = now // 预占本次调用的时间槽，另一个 worker 需再等一个间隔
			return nil
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func isSubtitleRateLimited(err error) bool {
	if err == nil {
		return false
	}
	text := strings.ToLower(err.Error())
	for _, mark := range []string{"频繁", "too many", "429", "405", "190044", "rate limit"} {
		if strings.Contains(text, mark) {
			return true
		}
	}
	return false
}

// --- 全局执行器 ---

var defaultSubtitleSync struct {
	sync.RWMutex
	syncer *SubtitleSyncer
}

// ConfigureSubtitleSync 装配并启动全局字幕同步执行器（进程内只启动一次）。
func ConfigureSubtitleSync(deps SubtitleSyncDeps) *SubtitleSyncer {
	defaultSubtitleSync.Lock()
	defer defaultSubtitleSync.Unlock()
	if defaultSubtitleSync.syncer != nil {
		return defaultSubtitleSync.syncer
	}
	syncer := NewSubtitleSyncer(deps)
	syncer.Start(subtitleWorkers)
	defaultSubtitleSync.syncer = syncer
	return syncer
}

// EnqueueStrmSubtitles 新 STRM 写入成功后调用：非阻塞入队，未装配时什么也不做。
func EnqueueStrmSubtitles(job SubtitleJob) { enqueueStrmSubtitles(job) }

// enqueueStrmSubtitles 可在测试中替换以观察入队。
var enqueueStrmSubtitles = func(job SubtitleJob) {
	defaultSubtitleSync.RLock()
	syncer := defaultSubtitleSync.syncer
	defaultSubtitleSync.RUnlock()
	if syncer == nil {
		return
	}
	syncer.Enqueue(job)
}

func subtitleExtensionsForCleanup() map[string]bool {
	defaultSubtitleSync.RLock()
	syncer := defaultSubtitleSync.syncer
	defaultSubtitleSync.RUnlock()
	if syncer == nil || syncer.deps.Settings == nil {
		return ParseSubtitleExtensions("")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	values, err := syncer.deps.Settings(ctx, SubtitleExtensionsKey)
	if err != nil {
		return ParseSubtitleExtensions("")
	}
	return ParseSubtitleExtensions(values[SubtitleExtensionsKey])
}

func listDirNames(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.Type().IsRegular() {
			names = append(names, entry.Name())
		}
	}
	return names, nil
}

// RemoveStrmSubtitles 删除 STRM 旁属于它的字幕（STRM 被删除后调用）；失败只告警。
func RemoveStrmSubtitles(strmPath string) int {
	names, err := listDirNames(filepath.Dir(strmPath))
	if err != nil {
		return 0
	}
	removed := 0
	for _, name := range StrmSidecarSubtitles(strmPath, names, subtitleExtensionsForCleanup()) {
		target := filepath.Join(filepath.Dir(strmPath), name)
		if err = os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
			logger.WithContext(context.Background(), "subtitle_sync").Log(logger.WARN, "删除伴生字幕失败", logger.Fields{"target": target}, err)
			continue
		}
		removed++
	}
	if removed > 0 {
		logger.WithContext(context.Background(), "subtitle_sync").Log(logger.INFO, "已删除 STRM 的伴生字幕", logger.Fields{"strm": strmPath, "count": removed}, nil)
	}
	return removed
}

// MoveStrmSubtitles STRM 从 oldPath 移到 newPath 时，把伴生字幕一起移动并改名（保留语言/标记后缀）。
// 目标已存在同名文件时保留原文件不覆盖。
func MoveStrmSubtitles(oldPath, newPath string) int {
	if oldPath == newPath {
		return 0
	}
	names, err := listDirNames(filepath.Dir(oldPath))
	if err != nil {
		return 0
	}
	oldBase := strings.TrimSuffix(filepath.Base(oldPath), filepath.Ext(oldPath))
	newBase := strings.TrimSuffix(filepath.Base(newPath), filepath.Ext(newPath))
	moved := 0
	for _, name := range StrmSidecarSubtitles(oldPath, names, subtitleExtensionsForCleanup()) {
		if len(name) < len(oldBase) || !strings.EqualFold(name[:len(oldBase)], oldBase) {
			continue
		}
		source := filepath.Join(filepath.Dir(oldPath), name)
		target := filepath.Join(filepath.Dir(newPath), newBase+name[len(oldBase):])
		if _, statErr := os.Lstat(target); statErr == nil {
			continue
		}
		if err = os.MkdirAll(filepath.Dir(target), 0755); err == nil {
			err = os.Rename(source, target)
		}
		if err != nil {
			logger.WithContext(context.Background(), "subtitle_sync").Log(logger.WARN, "移动伴生字幕失败", logger.Fields{"source": source, "target": target}, err)
			continue
		}
		moved++
	}
	if moved > 0 {
		logger.WithContext(context.Background(), "subtitle_sync").Log(logger.INFO, "已随 STRM 移动伴生字幕", logger.Fields{"from": oldPath, "to": newPath, "count": moved}, nil)
	}
	return moved
}
