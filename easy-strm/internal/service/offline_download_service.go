package service

import (
	"context"
	"sync"
	"time"

	driver "github.com/SheltonZhu/115driver/pkg/driver"

	"easy-strm/internal/dao"
	"easy-strm/internal/domain"
)

// 云下载服务常量
const (
	offlineTaskIDPrefix = "offline-"       // 任务中心任务ID前缀
	offlineDefaultDir   = "/云下载"           // 未指定保存目录时的默认目录
	offlineBatchSize    = 100              // 115单次云下载请求的链接数上限
	offlineQueueSize    = 1000             // 后台大批量提交队列容量
	offlinePollInterval = 10 * time.Second // 跟踪轮询115离线状态的间隔
	offlinePollTimeout  = 6 * time.Hour    // 单个跟踪任务的最长运行时间（到期后任务中心终态，115侧下载不受影响）
	offlineSyncMinGap   = 15 * time.Second // 列表查询触发同账号状态同步的最小间隔
	offlineListMaxPage  = 5                // 拉取115离线任务列表的最大页数
)

// Offline115Client 云下载所需的115客户端能力子集。
// 按调用场景单独定义（接口隔离），避免扩展 Cloud115Client 胖接口，也便于测试注入 mock。
type Offline115Client interface {
	// MkdirAll115 确保目录存在并返回目录cid
	MkdirAll115(path string, cloud115ID int, cookie string) (string, error)
	// AddOfflineTasks 批量提交离线下载链接，返回与链接顺序对应的info_hash（空串表示未被接受）
	AddOfflineTasks(uris []string, saveDirID string, cloud115ID int, cookie string) ([]string, error)
	// ListOfflineTasks 分页查询账号的离线下载任务列表（page从1开始）
	ListOfflineTasks(page int64, cloud115ID int, cookie string) (*driver.OfflineTaskResp, error)
	// DeleteOfflineTasks 删除离线下载任务，deleteFiles 为 true 时同时删除已下载文件
	DeleteOfflineTasks(hashes []string, deleteFiles bool, cloud115ID int, cookie string) error
}

// OfflineAccountStore 云下载所需的115账号读取能力（*dao.Cloud115DAO 满足该接口）
type OfflineAccountStore interface {
	GetByID(id int) (*domain.Cloud115, error)
}

type offlineAccountLister interface {
	GetAll(sortField, sortOrder string) ([]*domain.Cloud115, error)
}

type offlineRapidTransferClient interface {
	GetFileList(cid, showDir, offset, limit, cloud115ID int, cookie string) (*driver.FileListResp, error)
	RapidTransferFileByMetadata(sourceFileID, sourcePickCode, sourceSHA1 string, sourceSize int64, sourceCloud115ID int, sourceCookie string, targetDirID string, targetCloud115ID int, targetCookie string, fileName string) (string, error)
}

// OfflineDownloadService 115云下载（离线下载）服务
// 负责提交下载链接、记录持久化、轮询跟踪115任务状态并同步任务中心进度
type OfflineDownloadService struct {
	client      Offline115Client
	taskDAO     TaskDAO
	recordDAO   *dao.OfflineDownloadTaskDAO
	cloud115DAO OfflineAccountStore

	syncMu        sync.Mutex
	lastSync      map[int]time.Time // 账号维度最近一次成功同步115离线状态的时间，用于限频
	queue         chan offlineDownloadJob
	snapshots     map[offlineSnapshotKey]*offlineSnapshotEntry
	snapshotSlots chan struct{}
	syncing       map[int]*offlineSyncAttempt
}

// offlineDownloadJob 表示一个已通过入口校验、等待后台分批发送到115的大批量任务。
type offlineDownloadJob struct {
	ctx         context.Context
	taskID      string
	cloud115ID  int
	accountName string
	cookie      string
	directory   string
	urls        []string
	invalidURLs []string
	targetID    int
}

// NewOfflineDownloadService 创建云下载服务实例
// 参数:
//   - client: 115客户端能力（注入 main 包 *Client）
//   - taskDAO: 任务中心状态DAO（注入 *dao.TaskRedisDAO）
//   - recordDAO: 云下载记录PG DAO
//   - cloud115DAO: 115账号读取依赖（注入 *dao.Cloud115DAO）
func NewOfflineDownloadService(client Offline115Client, taskDAO TaskDAO, recordDAO *dao.OfflineDownloadTaskDAO, cloud115DAO OfflineAccountStore) *OfflineDownloadService {
	service := &OfflineDownloadService{
		client:      client,
		taskDAO:     taskDAO,
		recordDAO:   recordDAO,
		cloud115DAO: cloud115DAO,
		lastSync:    make(map[int]time.Time),
		queue:       make(chan offlineDownloadJob, offlineQueueSize),
	}
	go service.runSubmissionQueue()
	return service
}

// ==================== 提交云下载 ====================
