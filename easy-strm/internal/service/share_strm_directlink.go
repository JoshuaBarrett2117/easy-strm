package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"syscall"

	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"

	driver "github.com/SheltonZhu/115driver/pkg/driver"
	"github.com/google/uuid"
)

var errShareDirectLinkChanged = errors.New("播放映射或转存配置已变化，请重试")

type sharePlaybackSnapshot struct {
	id       string
	revision string
	config   domain.ShareStrmSettings
	entry    domain.ShareStrmEntry
	account  domain.Cloud115
}

type sharePlaybackSettings struct {
	ShareTaskSettingsStore
	ctx context.Context
}

func (settings sharePlaybackSettings) GetByKey(key string) (*domain.SystemConfig, error) {
	if reader, ok := settings.ShareTaskSettingsStore.(interface {
		GetByKeyContext(context.Context, string) (*domain.SystemConfig, error)
	}); ok {
		return reader.GetByKeyContext(settings.ctx, key)
	}
	return settings.ShareTaskSettingsStore.GetByKey(key)
}

// 按路径合并首次 FileID 回填，完整身份仍保存在结果中，外部修改 FileID 不复用旧链接。
func (snapshot sharePlaybackSnapshot) key(ua string) [32]byte {
	snapshot.revision = ""
	if snapshot.entry.FilePath != "" {
		snapshot.entry.FileID = ""
	}
	return snapshot.identity(ua)
}

func (snapshot sharePlaybackSnapshot) identity(ua string) [32]byte {
	class := PlaybackLinkUAClass(ua)
	identity := []any{snapshot.id, snapshot.revision, snapshot.config, snapshot.entry, snapshot.account.ID, snapshot.account.Cookie, snapshot.account.TransferDirectory, snapshot.account.TransferAccountID, snapshot.account.Status, snapshot.account.UpdateTime, class, sha256.Sum256([]byte(ua))}
	raw, _ := json.Marshal(identity)
	return sha256.Sum256(raw)
}

func (service *ShareStrmService) playbackSnapshot(ctx context.Context, id string) (sharePlaybackSnapshot, error) {
	snapshot := sharePlaybackSnapshot{id: id}
	if err := ctx.Err(); err != nil {
		return snapshot, err
	}
	var err error
	snapshot.config, err = service.settingsContext(ctx)
	if err != nil {
		return snapshot, err
	}
	if err = validateShareStrmSettings(&snapshot.config); err != nil {
		return snapshot, err
	}
	snapshot.entry, snapshot.revision, err = service.playbackEntry(ctx, id)
	if err != nil {
		return snapshot, err
	}
	var account *domain.Cloud115
	if service.playbackAccount != nil {
		account, err = service.playbackAccount(ctx, snapshot.config.Cloud115ID)
	} else {
		account, err = service.account(snapshot.config.Cloud115ID)
	}
	if err != nil {
		return snapshot, err
	}
	if account == nil {
		return snapshot, errors.New("115转存账号不存在")
	}
	snapshot.account = *account
	snapshot.config.TransferPath, err = ResolveShareTransferDirectory(sharePlaybackSettings{ShareTaskSettingsStore: service.settings, ctx: ctx}, snapshot.config.TransferPath, account.TransferDirectory)
	return snapshot, err
}

// ShareStrmPlaybackRevisionReader 原子读取播放映射及短期缓存所需的数据库版本。
type ShareStrmPlaybackRevisionReader interface {
	GetStrmPlaybackEntry(context.Context, string) (domain.ShareStrmEntry, string, error)
}

// SetPlaybackRevisionReader 在启动时绑定必需的版本读取器；生产路径不允许降级为无版本读取。
func (service *ShareStrmService) SetPlaybackRevisionReader(reader ShareStrmPlaybackRevisionReader) {
	if reader == nil {
		panic("播放映射版本读取器不能为空")
	}
	service.playbackRevision = reader
}

func (service *ShareStrmService) playbackEntry(ctx context.Context, id string) (domain.ShareStrmEntry, string, error) {
	if service.playbackRevision != nil {
		entry, revision, err := service.playbackRevision.GetStrmPlaybackEntry(ctx, id)
		if err == nil && revision == "" {
			err = errors.New("播放映射版本缺失")
		}
		return entry, revision, err
	}
	if reader, ok := service.store.(ShareStrmPlaybackRevisionReader); ok {
		return reader.GetStrmPlaybackEntry(ctx, id)
	}
	entry, err := service.store.GetStrmEntry(ctx, id)
	return entry, "", err
}

// SetPlaybackDirectLink 注入携带真实上游上下文的取链能力，仅用于分享播放。
func (service *ShareStrmService) SetPlaybackDirectLink(resolve func(context.Context, string, int, string, string) (string, error)) {
	service.playbackDirectLink = resolve
}

// SetPlaybackClient 注入带任务上下文的115适配器，使建目录、转存及分页同样可取消。
func (service *ShareStrmService) SetPlaybackClient(factory func(context.Context) Cloud115Client) {
	service.playbackClient = factory
}

// SetPlaybackAccountReader 注入可取消的账号读取，避免分离任务超出数据库等待预算。
func (service *ShareStrmService) SetPlaybackAccountReader(reader func(context.Context, int) (*domain.Cloud115, error)) {
	service.playbackAccount = reader
}

func (service *ShareStrmService) directLinks() *playbackLinkCache {
	service.directLinksOnce.Do(func() {
		if service.playbackLinks == nil {
			service.playbackLinks = newPlaybackLinkCache()
		}
	})
	return service.playbackLinks
}

// SetPlaybackLinks 绑定与 /direct-link 共用的直链缓存；须在启动时、首次播放前调用。
func (service *ShareStrmService) SetPlaybackLinks(links *PlaybackLinks) {
	if links != nil {
		service.playbackLinks = links.cache
	}
}

// Playback 在映射串行锁之前合并取链；命中缓存仍检查映射、配置与账号，不访问115目录。
func (service *ShareStrmService) Playback(ctx context.Context, id, ua string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, playbackLinkLifetime)
	defer cancel()
	if strings.TrimSpace(ua) == "" {
		ua = ""
	} else {
		ua = strings.Trim(ua, " \t")
	}
	if parsed, err := uuid.Parse(id); err == nil {
		id = parsed.String()
	}
	snapshot, err := service.playbackSnapshot(ctx, id)
	if err != nil {
		return "", err
	}
	key := snapshot.key(ua)
	result, err := service.directLinks().resolve(ctx, key, snapshot.identity(ua), func(work context.Context) (playbackLinkResult, error) {
		var resolved sharePlaybackSnapshot
		link, resolveErr := service.resolvePlayback(work, id, ua, key, &resolved)
		return playbackLinkResult{link: link, identity: resolved.identity(ua)}, resolveErr
	})
	if err != nil {
		return "", err
	}
	release, err := service.Coordinator().acquire(ctx, nil, shareResource{key: "mapping-code:" + snapshot.entry.ShareCode}, shareResource{key: "mapping:" + id})
	if err != nil {
		return "", err
	}
	defer release()
	current, err := service.playbackSnapshot(ctx, id)
	if err != nil {
		return "", err
	}
	if current.key(ua) != key || current.identity(ua) != result.identity {
		return "", errShareDirectLinkChanged
	}
	if _, err = playbackLinkDeadline(result.link, service.directLinks().now()); err != nil {
		return "", err
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	return result.link, nil
}

func shareDirectLinkFailureFields(err error) logger.Fields {
	info := DescribeSharePlaybackError(err)
	fields := logger.Fields{"event": "share_strm_directlink_singleflight_v1", "source": "share_strm_playback", "upstream_errno": "unknown", "upstream_http_status": "unknown", "risk_control": "unknown", "timeout": false, "canceled": errors.Is(err, context.Canceled), "error_type": "resolution_failed", "detail": logger.SanitizeText(info.Category)}
	if info.Errno != "" {
		fields["upstream_errno"] = info.Errno
	}
	var upstream *domain.DirectLinkError
	if errors.As(err, &upstream) {
		fields["error_type"] = "upstream_error"
		fields["detail"] = logger.SanitizeText(info.Category + "；" + upstream.Error())
		if upstream.HTTPStatus != 0 {
			fields["upstream_http_status"] = upstream.HTTPStatus
		}
	}
	fields["cause_type"] = shareDirectLinkCauseType(err)
	if isSharePlaybackTimeout(err) {
		fields["timeout"], fields["error_type"] = true, "timeout"
	} else if errors.Is(err, context.Canceled) {
		fields["error_type"] = "canceled"
	} else if errors.Is(err, errPlaybackLinkURL) {
		fields["error_type"] = "invalid_url"
	} else if errors.Is(err, errPlaybackLinkBusy) {
		fields["error_type"] = "busy"
	}
	if errors.Is(err, driver.ErrLoginTwoStepVerify) || info.Errno == "40101010" {
		fields["risk_control"] = "verification_required"
	}
	return fields
}

func shareDirectLinkCauseType(err error) string {
	var network net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return "canceled"
	case isSharePlaybackTimeout(err):
		return "timeout"
	case errors.Is(err, syscall.ECONNRESET):
		return "connection_reset"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connection_refused"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "unexpected_eof"
	case errors.As(err, &network):
		return "network_error"
	case errors.Is(err, driver.ErrPasswordIncorrect):
		return "password_incorrect"
	case errors.Is(err, driver.ErrLoginTwoStepVerify):
		return "verification_required"
	default:
		return "unknown"
	}
}

func logShareDirectLinkFailure(ctx context.Context, err error) {
	// SDK 错误链可能携带完整响应体；仅记录已归类字段，不记录原始链或 URL。
	logger.WithContext(ctx, "directlink").Log(logger.WARN, "分享直链解析失败", shareDirectLinkFailureFields(err), nil)
}

func shareTransferPickCodeKey(snapshot sharePlaybackSnapshot) string {
	return fmt.Sprintf("%sv2:%x", transferPickCodeKeyPrefix, snapshot.identity(""))
}
