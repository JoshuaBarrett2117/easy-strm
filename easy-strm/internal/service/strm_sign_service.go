package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"easy-strm/internal/dao"
	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
	"easy-strm/internal/pkg/strmsign"
)

// STRM 签名相关的系统配置键；只经专用接口读写，通用设置接口不可见。
const (
	StrmSignKeyKey         = "strm_sign_key"
	StrmSignPreviousKeyKey = "strm_sign_key_previous"
	StrmSignEnforceKey     = "strm_sign_enforce"
)

// StrmSignConfigStore 是签名密钥所在的系统配置存储。
type StrmSignConfigStore interface {
	GetByKey(key string) (*domain.SystemConfig, error)
	Upsert(key, val string) error
	InsertIfAbsent(key, val string) (bool, error)
}

func newStrmSignKey() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func readConfigValue(configs StrmSignConfigStore, key string) (string, error) {
	row, err := configs.GetByKey(key)
	if err != nil || row == nil {
		return "", err
	}
	return strings.TrimSpace(row.ConfigVal), nil
}

// InitStrmSigning 启动时载入（首次则生成并保存）签名密钥，配置进程内签名器；之后签名与校验都不再访问数据库。
// 必须在任何 STRM 生成与播放请求之前调用。失败时签名保持关闭（不签名、不校验），不影响播放。
func InitStrmSigning(configs StrmSignConfigStore) error {
	current, err := readConfigValue(configs, StrmSignKeyKey)
	if err != nil {
		return err
	}
	if current == "" {
		generated, genErr := newStrmSignKey()
		if genErr != nil {
			return genErr
		}
		if _, err = configs.InsertIfAbsent(StrmSignKeyKey, generated); err != nil {
			return err
		}
		if current, err = readConfigValue(configs, StrmSignKeyKey); err != nil {
			return err
		}
		logger.WithContext(nil, "strm_sign").Log(logger.INFO, "已生成 STRM 签名密钥", nil, nil)
	}
	return applyStrmSignConfig(configs, current)
}

func applyStrmSignConfig(configs StrmSignConfigStore, current string) error {
	key, err := hex.DecodeString(current)
	if err != nil || len(key) < 16 {
		return fmt.Errorf("STRM 签名密钥格式无效")
	}
	var previous []byte
	if raw, readErr := readConfigValue(configs, StrmSignPreviousKeyKey); readErr != nil {
		return readErr
	} else if raw != "" {
		if previous, err = hex.DecodeString(raw); err != nil {
			previous = nil
		}
	}
	enforce, err := readConfigValue(configs, StrmSignEnforceKey)
	if err != nil {
		return err
	}
	strmsign.Configure(key, previous, enforce == "true")
	return nil
}

// StrmSignStatus 签名开关与运行期计数。
type StrmSignStatus struct {
	Enabled          bool              `json:"enabled"`
	Enforce          bool              `json:"enforce"`
	UnsignedAccepted int64             `json:"unsigned_accepted"`
	Rejected         int64             `json:"rejected"`
	LastUnsignedAt   *time.Time        `json:"last_unsigned_at,omitempty"`
	Resign           *StrmResignStatus `json:"resign,omitempty"`
}

// StrmResignOptions 一次性重签参数。
type StrmResignOptions struct {
	Rotate      bool `json:"rotate"`       // 先轮换密钥（旧密钥保留为可接受的上一把）
	RefreshEmby bool `json:"refresh_emby"` // 完成后刷新 Emby 全部媒体库
}

// StrmResignStatus 重签任务进度与结果。
type StrmResignStatus struct {
	Running      bool       `json:"running"`
	StartedAt    time.Time  `json:"started_at"`
	FinishedAt   *time.Time `json:"finished_at,omitempty"`
	Total        int        `json:"total"`
	Processed    int        `json:"processed"`
	Rewritten    int        `json:"rewritten"`
	Unchanged    int        `json:"unchanged"`
	NotPlayback  int        `json:"not_playback"`
	Missing      int        `json:"missing"`
	Failed       int        `json:"failed"`
	Pending      int        `json:"pending_resigned"`
	Errors       []string   `json:"errors,omitempty"`
	EmbyRefresh  string     `json:"emby_refresh,omitempty"`
	Error        string     `json:"error,omitempty"`
	DurationMS   int64      `json:"duration_ms"`
	RotatedKey   bool       `json:"rotated_key"`
	RefreshAsked bool       `json:"refresh_emby"`
}

// StrmSignService 管理签名开关、密钥轮换与一次性重写全部已登记 STRM。
type StrmSignService struct {
	configs StrmSignConfigStore
	files   *dao.StrmResignDAO
	emby    interface {
		RefreshAll() ([]EmbyLibraryRefreshResult, error)
	}
	mu  sync.Mutex
	job *StrmResignStatus
}

// NewStrmSignService 注入配置存储、STRM 清单 DAO 与 Emby 刷新。
func NewStrmSignService(configs StrmSignConfigStore, files *dao.StrmResignDAO, emby interface {
	RefreshAll() ([]EmbyLibraryRefreshResult, error)
}) *StrmSignService {
	return &StrmSignService{configs: configs, files: files, emby: emby}
}

// Status 返回当前签名状态与最近一次重签结果（纯内存）。
func (s *StrmSignService) Status() StrmSignStatus {
	unsigned, rejected, last := strmsign.Stats()
	status := StrmSignStatus{Enabled: strmsign.Enabled(), Enforce: strmsign.Enforced(), UnsignedAccepted: unsigned, Rejected: rejected}
	if last > 0 {
		t := time.Unix(last, 0)
		status.LastUnsignedAt = &t
	}
	s.mu.Lock()
	if s.job != nil {
		copied := *s.job
		copied.Errors = append([]string(nil), s.job.Errors...)
		status.Resign = &copied
	}
	s.mu.Unlock()
	return status
}

// SetEnforce 持久化并立即切换“拒绝无签名请求”。
func (s *StrmSignService) SetEnforce(enforce bool) error {
	if !strmsign.Enabled() {
		return fmt.Errorf("STRM 签名未启用")
	}
	if err := s.configs.Upsert(StrmSignEnforceKey, fmt.Sprintf("%t", enforce)); err != nil {
		return err
	}
	strmsign.SetEnforce(enforce)
	logger.WithContext(nil, "strm_sign").Log(logger.INFO, "STRM 签名强制校验已切换", logger.Fields{"enforce": enforce}, nil)
	return nil
}

// rotate 生成新密钥，旧密钥保留为上一把（轮换期间旧 STRM 仍可播放）。
func (s *StrmSignService) rotate() error {
	current, err := readConfigValue(s.configs, StrmSignKeyKey)
	if err != nil {
		return err
	}
	next, err := newStrmSignKey()
	if err != nil {
		return err
	}
	if current != "" {
		if err = s.configs.Upsert(StrmSignPreviousKeyKey, current); err != nil {
			return err
		}
	}
	if err = s.configs.Upsert(StrmSignKeyKey, next); err != nil {
		return err
	}
	return applyStrmSignConfig(s.configs, next)
}

// StartResign 后台重写全部已登记 STRM 的签名；同一时间只跑一个。
func (s *StrmSignService) StartResign(opts StrmResignOptions) (StrmResignStatus, error) {
	if !strmsign.Enabled() {
		return StrmResignStatus{}, fmt.Errorf("STRM 签名未启用")
	}
	s.mu.Lock()
	if s.job != nil && s.job.Running {
		copied := *s.job
		s.mu.Unlock()
		return copied, fmt.Errorf("重签任务正在运行")
	}
	s.job = &StrmResignStatus{Running: true, StartedAt: time.Now(), RefreshAsked: opts.RefreshEmby}
	copied := *s.job
	s.mu.Unlock()
	go s.runResign(context.Background(), opts)
	return copied, nil
}

func (s *StrmSignService) update(fn func(*StrmResignStatus)) {
	s.mu.Lock()
	fn(s.job)
	s.mu.Unlock()
}

func (s *StrmSignService) fail(path string, err error) {
	s.update(func(j *StrmResignStatus) {
		j.Failed++
		if len(j.Errors) < 20 {
			j.Errors = append(j.Errors, fmt.Sprintf("%s: %v", path, err))
		}
	})
}

func (s *StrmSignService) runResign(ctx context.Context, opts StrmResignOptions) {
	log := logger.WithContext(ctx, "strm_sign")
	started := time.Now()
	finish := func(err error) {
		now := time.Now()
		s.update(func(j *StrmResignStatus) {
			j.Running, j.FinishedAt, j.DurationMS = false, &now, now.Sub(started).Milliseconds()
			if err != nil {
				j.Error = err.Error()
			}
		})
		st := s.Status().Resign
		fields := logger.Fields{"total": st.Total, "rewritten": st.Rewritten, "unchanged": st.Unchanged, "not_playback": st.NotPlayback, "missing": st.Missing, "failed": st.Failed, "emby_refresh": st.EmbyRefresh, "duration_ms": st.DurationMS}
		if err != nil || st.Failed > 0 {
			log.Log(logger.WARN, "STRM 签名重写结束（有失败）", fields, err)
			return
		}
		log.Log(logger.INFO, "STRM 签名重写完成", fields, nil)
	}
	defer func() {
		if r := recover(); r != nil {
			finish(fmt.Errorf("重签异常: %v", r))
		}
	}()
	if opts.Rotate {
		if err := s.rotate(); err != nil {
			finish(fmt.Errorf("轮换密钥失败: %w", err))
			return
		}
		s.update(func(j *StrmResignStatus) { j.RotatedKey = true })
	}
	paths, err := s.files.OwnedStrmPaths(ctx)
	if err != nil {
		finish(err)
		return
	}
	s.update(func(j *StrmResignStatus) { j.Total = len(paths) })
	for _, p := range paths {
		outcome, fileErr := resignStrmFile(ctx, s.files, p)
		s.update(func(j *StrmResignStatus) {
			j.Processed++
			switch outcome {
			case resignRewritten:
				j.Rewritten++
			case resignUnchanged:
				j.Unchanged++
			case resignNotPlayback:
				j.NotPlayback++
			case resignMissing:
				j.Missing++
			}
		})
		if fileErr != nil {
			s.fail(p, fileErr)
		}
	}
	if pending, pendErr := s.files.PendingContents(ctx); pendErr == nil {
		for p, content := range pending {
			if next, ours := strmsign.Resign(content); ours && next != content {
				if err := s.files.UpdatePendingContent(ctx, p, content, next); err == nil {
					s.update(func(j *StrmResignStatus) { j.Pending++ })
				}
			}
		}
	}
	if opts.RefreshEmby && s.emby != nil {
		result := "已发送全部媒体库刷新请求"
		if _, refreshErr := s.emby.RefreshAll(); refreshErr != nil {
			result = "刷新失败: " + refreshErr.Error()
		}
		s.update(func(j *StrmResignStatus) { j.EmbyRefresh = result })
	}
	finish(nil)
}

type resignOutcome int

const (
	resignFailed resignOutcome = iota
	resignRewritten
	resignUnchanged
	resignNotPlayback
	resignMissing
)

// resignStrmFile 重签一个 STRM：只改本服务播放入口，原子替换文件后同步登记指纹。
func resignStrmFile(ctx context.Context, files *dao.StrmResignDAO, p string) (resignOutcome, error) {
	info, err := os.Lstat(p)
	if errors.Is(err, os.ErrNotExist) {
		return resignMissing, nil
	}
	if err != nil {
		return resignFailed, err
	}
	if !info.Mode().IsRegular() || info.Size() > 8192 {
		return resignNotPlayback, nil
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return resignFailed, err
	}
	old := string(data)
	next, ours := strmsign.Resign(old)
	if !ours {
		return resignNotPlayback, nil
	}
	line := strings.TrimRight(next, "\r\n")
	written := line + "\n"
	if written == old {
		return resignUnchanged, nil
	}
	if err = writeShareStrm(p, line); err != nil {
		return resignFailed, err
	}
	sum := func(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
	if err = files.UpdateResignedFingerprints(ctx, p, sum(p+"\x00"+old), sum(p+"\x00"+written), sum(old), sum(written)); err != nil {
		return resignRewritten, fmt.Errorf("文件已重签但登记失败: %w", err)
	}
	return resignRewritten, nil
}
