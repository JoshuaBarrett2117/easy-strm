package service

import (
	"context"
	"time"

	"easy-strm/internal/dao"
	"easy-strm/internal/domain"

	"github.com/go-redis/redis/v8"
)

const (
	shareCacheKeyPrefix              = "easy_strm:share:cache:" // 分享缓存Redis key前缀
	shareCacheTTL                    = 5 * time.Minute          // 分享缓存过期时间
	shareTransferPasswordMetadataKey = "share_transfer_password"

	// 转存状态常量
	transferStatusQueued       = "queued"
	transferStatusTransferring = "transferring"
	transferStatusCompleted    = "completed"
	transferStatusPartialFail  = "partial_failed"
	transferStatusFailed       = "failed"
	transferStatusCancelled    = "cancelled"

	// 日志状态
	logStatusPending = "pending"
	logStatusSuccess = "success"
	logStatusSkipped = "skipped"
	logStatusFailed  = "failed"
)

// ShareTransferService 115分享链接转存服务
// 提供分享链接解析、文件浏览和批量转存的核心业务逻辑
type ShareTransferService struct {
	settings           ShareTaskSettingsStore
	client             Cloud115Client           // 115客户端接口
	taskDAO            TaskDAO                  // 任务状态DAO（接口，便于测试注入内存实现）
	logDAO             *dao.ShareTransferLogDAO // 转存日志PG DAO
	cloud115DAO        *dao.Cloud115DAO         // 115账号DAO
	redisClient        *redis.Client            // Redis客户端
	transferLimiter    *TransferLimiter         // 转存速率控制器
	organizer          PostTransferOrganizer    // 转存后自动整理依赖（支持临时 *MediaSource 直传）
	localScraper       PostTransferScraper      // 本地媒体源刮削适配器（真实 NFO 写入）
	cloud115Scraper    PostTransferScraper      // 115 云盘刮削降级适配器（本期 skipped）
	mediaSourceService *MediaSourceService      // 复用既有媒体源（organize_source_id>0 时）
}

// TaskDAO 任务状态 DAO 接口（抽象 dao.TaskRedisDAO），便于单元测试注入内存实现。
// 仅声明 ShareTransferService 实际调用的子集。
type TaskDAO interface {
	Create(taskID, taskType, taskName string) error
	Get(taskID string) (map[string]interface{}, error)
	UpdateStatus(taskID, status string) error
	UpdateProgress(taskID string, totalFiles, processedFiles, successFiles, failedFiles int) error
	SetError(taskID, errMsg string) error
	UpdateMetadata(taskID string, metadata map[string]interface{}) error
	IsCancelled(taskID string) bool
	AddProcessedFileID(taskID string, fileID string) error
	SetCancelFlag(taskID string) error
	ClearCancelFlag(taskID string) error
}

// PostTransferOrganizer 转存后自动整理依赖接口。
// 抽象 OrganizeService.OrganizeDirectoryForSource，便于测试时注入 mock。
type PostTransferOrganizer interface {
	OrganizeDirectoryForSource(ctx context.Context, source *domain.MediaSource, sourcePath, targetPath, mediaType, template, conflictPolicy, operationMode string, fileIDs []string, useCategory bool, manualItems []domain.OrganizeManualOverride, renameItems []domain.OrganizeRenameOverride, progress func(OrganizeExecutionProgress), shouldStop func() bool) ([]OrganizeResult, error)
}

// NewShareTransferService 创建分享转存服务实例
// 参数:
//   - client: 115客户端接口
//   - taskDAO: 任务状态DAO（注入 *dao.TaskRedisDAO 即可）
//   - logDAO: 转存日志DAO
//   - cloud115DAO: 115账号DAO
//   - organizer: 转存后整理服务（注入 OrganizeService 以满足 PostTransferOrganizer）
//   - localScraper: 本地源刮削适配器
//   - cloud115Scraper: 115 云盘刮削降级适配器
//   - mediaSourceService: 媒体源服务（organize_source_id>0 时取复用源）
//
// 返回:
//   - *ShareTransferService: 服务实例
func NewShareTransferService(
	client Cloud115Client,
	taskDAO TaskDAO,
	logDAO *dao.ShareTransferLogDAO,
	cloud115DAO *dao.Cloud115DAO,
	organizer PostTransferOrganizer,
	localScraper PostTransferScraper,
	cloud115Scraper PostTransferScraper,
	mediaSourceService *MediaSourceService,
) *ShareTransferService {
	redisCli := dao.GetGlobalRedisClient()
	return &ShareTransferService{
		settings:           dao.NewSystemConfigDAO(),
		client:             client,
		taskDAO:            taskDAO,
		logDAO:             logDAO,
		cloud115DAO:        cloud115DAO,
		redisClient:        redisCli,
		transferLimiter:    NewTransferLimiter(redisCli),
		organizer:          organizer,
		localScraper:       localScraper,
		cloud115Scraper:    cloud115Scraper,
		mediaSourceService: mediaSourceService,
	}
}

// ==================== 分享链接解析 ====================
