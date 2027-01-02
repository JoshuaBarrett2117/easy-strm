package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
	"easy-strm/internal/pkg/strmsign"
	driver "github.com/SheltonZhu/115driver/pkg/driver"

	"github.com/gin-gonic/gin"
	"golang.org/x/sync/singleflight"
)

// DirectLinkController 直链提取控制器
// 处理 /direct-link 路由，用于 STRM 播放，不需要认证
type DirectLinkController struct {
	recordPlayback func(string, string, int, string, string, string)
	lookupSHA1     func(context.Context, string, int) (domain.DirectLinkSHA1Source, error)
	verifySHA1File func(context.Context, domain.DirectLinkSHA1Source, string, string) (*driver.File, error)
	// --- 回调依赖：main 包全局函数通过依赖注入解耦 ---

	// getCloud115ByID: 根据 ID 获取 115 账号（main.GetCloud115ByID）
	getCloud115ByID func(id int) (*Cloud115AccountBrief, error)
	// getAllCloud115: 获取所有 115 账号（main.GetAllCloud115）
	getAllCloud115 func(sortField, sortOrder string) ([]*Cloud115AccountBrief, error)
	// getPickCodeByPath: 根据路径获取 pickcode（main.Client.GetPickCodeByPath）
	getPickCodeByPath func(path string, cloud115ID int, cookie string) (string, error)
	// getFileDirectLink: 获取文件直链（main.Client.GetFileDirectLink）
	getFileDirectLink func(uid int, pickCode string, cloud115ID int, cookie string, userAgent string) (interface{}, error)
	// rapidTransferByMethod: 秒传（main.Client.RapidTransferByMethod）
	rapidTransferByMethod func(pickCode, decodedPath string, sourceID int, sourceCookie string, targetDirCID string, targetID int, targetCookie string, targetDir string, transferMethod string, alistUrl string, alistToken string) (string, error)
	// getCIDByPath: 根据路径获取 CID（main.Client.GetCIDByPath）
	getCIDByPath func(path string, cloud115ID int, cookie string) (string, error)
	// redisGet: 从 Redis 获取值
	redisGet func(key string) (string, error)
	// redisSet: 设置 Redis 键值对（带过期时间，单位秒）
	redisSet    func(key string, value string, expirationSec int) error
	getFileInfo func(pickCode string, cloud115ID int, cookie string) (*driver.File, error)
	// getDefaultUA: 获取默认 User-Agent
	getDefaultUA func() string
	// getServerUA: Emby 服务端取源时改用的 UA（为空则沿用请求方 UA）
	getServerUA func() string

	// cachedDirectLink 三类 STRM 共用的直链缓存（service.PlaybackLinks.DirectLink）。
	cachedDirectLink func(ctx context.Context, cloud115ID int, cookie, pickcode, ua string) (string, error)
	// rapidTransferByMetadata 已知源文件元数据时直接秒传，免去逐层遍历目录。
	rapidTransferByMetadata func(fileID, pickCode, sha1 string, size int64, sourceID int, sourceCookie, targetDirID string, targetID int, targetCookie, fileName string) (string, error)
	redisDel                func(key string) error
	// locateSourceFile 按路径在源账号逐层定位文件（按 pickcode 查不到时兜底）。
	locateSourceFile func(path string, cloud115ID int, cookie string) (*driver.File, error)
	transferFlights  singleflight.Group
	transferCIDs     sync.Map
	// listSourceDir 按目录路径一次定位并列出源账号目录下的文件（整季元数据一次拿齐）。
	listSourceDir func(dir string, cloud115ID int, cookie string) ([]*driver.File, error)
	// sourceDirs 源目录列表的进程内缓存，供下一集预秒传找下一集。
	sourceDirs sync.Map
	// preTransfers 已触发过下一集预秒传的源文件，避免播放器重连反复触发。
	preTransfers sync.Map
	// preTransferHook 测试用：下一集预秒传结束时回调。
	preTransferHook func(path string, err error)
}

// resolveClientUA 处理 115 直链的 UA 绑定问题。
// Emby 服务端（UA 以 Emby/ 开头）取到 302 后，真正下载的是 ffmpeg，
// 其 UA（Lavf/x.y.z）与申请时不一致会被 115 判 403；此时改用配置的服务端 UA。
func (c *DirectLinkController) resolveClientUA(clientUA string) string {
	if c.getServerUA == nil || !strings.HasPrefix(clientUA, "Emby/") {
		return clientUA
	}
	serverUA := strings.TrimSpace(c.getServerUA())
	if serverUA == "" {
		return clientUA
	}
	logger.Debugf("DirectLinkController 服务端取源改用 UA: %s", serverUA)
	return serverUA
}

// SetRecordPlayback 注入成功直链调用的记录能力。
func (c *DirectLinkController) SetRecordPlayback(fn func(string, string, int, string, string, string)) {
	c.recordPlayback = fn
}

// SetCachedDirectLink 注入共用直链缓存。
func (c *DirectLinkController) SetCachedDirectLink(fn func(ctx context.Context, cloud115ID int, cookie, pickcode, ua string) (string, error)) {
	c.cachedDirectLink = fn
}

// SetRapidTransferByMetadata 注入按元数据秒传。
func (c *DirectLinkController) SetRapidTransferByMetadata(fn func(fileID, pickCode, sha1 string, size int64, sourceID int, sourceCookie, targetDirID string, targetID int, targetCookie, fileName string) (string, error)) {
	c.rapidTransferByMetadata = fn
}

// SetLocateSourceFile 注入按路径定位源文件。
func (c *DirectLinkController) SetLocateSourceFile(fn func(path string, cloud115ID int, cookie string) (*driver.File, error)) {
	c.locateSourceFile = fn
}

// SetListSourceDir 注入按目录路径列出源账号文件。
func (c *DirectLinkController) SetListSourceDir(fn func(dir string, cloud115ID int, cookie string) ([]*driver.File, error)) {
	c.listSourceDir = fn
}

// SetRedisDel 注入 Redis 删除。
func (c *DirectLinkController) SetRedisDel(fn func(key string) error) {
	c.redisDel = fn
}

func NewDirectLinkController() *DirectLinkController {
	return &DirectLinkController{}
}

// --- 回调注入方法 ---

func (c *DirectLinkController) SetGetCloud115ByID(fn func(id int) (*Cloud115AccountBrief, error)) {
	c.getCloud115ByID = fn
}

func (c *DirectLinkController) SetGetAllCloud115(fn func(sortField, sortOrder string) ([]*Cloud115AccountBrief, error)) {
	c.getAllCloud115 = fn
}

func (c *DirectLinkController) SetGetPickCodeByPath(fn func(path string, cloud115ID int, cookie string) (string, error)) {
	c.getPickCodeByPath = fn
}

func (c *DirectLinkController) SetGetFileDirectLink(fn func(uid int, pickCode string, cloud115ID int, cookie string, userAgent string) (interface{}, error)) {
	c.getFileDirectLink = fn
}

func (c *DirectLinkController) SetRapidTransferByMethod(fn func(pickCode, decodedPath string, sourceID int, sourceCookie string, targetDirCID string, targetID int, targetCookie string, targetDir string, transferMethod string, alistUrl string, alistToken string) (string, error)) {
	c.rapidTransferByMethod = fn
}

func (c *DirectLinkController) SetGetCIDByPath(fn func(path string, cloud115ID int, cookie string) (string, error)) {
	c.getCIDByPath = fn
}

func (c *DirectLinkController) SetRedisGet(fn func(key string) (string, error)) {
	c.redisGet = fn
}

func (c *DirectLinkController) SetRedisSet(fn func(key string, value string, expirationSec int) error) {
	c.redisSet = fn
}

// SetGetFileInfo 设置获取115文件元数据的回调，用于成功转存后建立SHA1缓存。
func (c *DirectLinkController) SetGetFileInfo(fn func(pickCode string, cloud115ID int, cookie string) (*driver.File, error)) {
	c.getFileInfo = fn
}

func (c *DirectLinkController) SetGetDefaultUA(fn func() string) {
	c.getDefaultUA = fn
}

// SetGetServerUA 注入「Emby 服务端取源时改用的 UA」读取能力。
func (c *DirectLinkController) SetGetServerUA(fn func() string) {
	c.getServerUA = fn
}

// GetDirectLink 根据路径获取文件直链（用于STRM播放，不需要认证）
// Route: GET /direct-link
// NOTE: 此处理器逻辑复杂，涉及秒传、转存等业务，
// 通过回调注入 main 包的 Client 方法和 Redis 操作
func (c *DirectLinkController) GetDirectLink(ctx *gin.Context) {
	defer beginDirectLinkRequest(ctx, "strm_playback")()
	logger.Debugf("DirectLinkController[GetDirectLink] 获取直链 from %s", ctx.ClientIP())

	// 获取查询参数
	pickcode := ctx.Query("pickcode")
	path := ctx.Query("path")
	cloud115IdStr := ctx.Query("cloud115_id")

	// 验证必要参数：pickcode 或 path 二选一
	if pickcode == "" && path == "" {
		logger.Warnf("DirectLinkController[GetDirectLink] 缺少必要参数 from %s", ctx.ClientIP())
		ctx.JSON(400, gin.H{"error": "pickcode or path is required"})
		return
	}
	// 签名校验：纯内存 HMAC，不查库、不查 Redis。
	if strmsign.VerifyDirectLink(pickcode, path, cloud115IdStr, ctx.Query(strmsign.Param)) == strmsign.Rejected {
		logger.Warnf("DirectLinkController[GetDirectLink] 签名无效 from %s", ctx.ClientIP())
		ctx.JSON(http.StatusForbidden, gin.H{"error": "invalid signature"})
		return
	}

	decodedPath, err := url.QueryUnescape(path)
	if err != nil {
		logger.Warnf("DirectLinkController[GetDirectLink] 路径解码失败: %v", err)
		decodedPath = path
	}
	decodedPath = domain.NormalizeStrm115Path(decodedPath)

	// 旧 STRM 的摘要必须先确定唯一归属，不能借用默认账号或把摘要当文件名。
	var cloud115 *Cloud115AccountBrief
	file := directLinkFile{pickcode: pickcode, path: decodedPath}
	bySHA1 := pickcode == "" && domain.IsDirectLinkSHA1(decodedPath)
	if bySHA1 {
		cloud115, file, err = c.resolveDirectLinkSHA1(ctx, decodedPath)
		if err != nil {
			writeDirectLinkSHA1Error(ctx, err)
			return
		}
	} else if cloud115IdStr != "" {
		var id int
		fmt.Sscanf(cloud115IdStr, "%d", &id)
		cloud115, err = c.getCloud115ByID(id)
		if err != nil || cloud115 == nil {
			logger.Errorf("DirectLinkController[GetDirectLink] 获取账号失败 ID %d: %v", id, err)
			ctx.JSON(404, gin.H{"error": "Cloud115 account not found"})
			return
		}
	} else {
		cloud115List, err := c.getAllCloud115("", "")
		if err != nil {
			logger.Errorf("DirectLinkController[GetDirectLink] 获取账号列表失败: %v", err)
			ctx.JSON(500, gin.H{"error": "Failed to get cloud115 accounts"})
			return
		}
		if len(cloud115List) == 0 {
			ctx.JSON(404, gin.H{"error": "No cloud115 accounts found"})
			return
		}
		cloud115 = cloud115List[0]
	}
	// 如果没有提供 pickcode，尝试从缓存或路径获取
	if file.pickcode == "" {
		pickcodeCacheKey := fmt.Sprintf("easy_strm:pickcode:%d:%s", cloud115.ID, file.path)
		cachedPickcode, err := c.redisGet(pickcodeCacheKey)
		if err == nil && cachedPickcode != "" {
			file.pickcode = cachedPickcode
			logger.Debugf("DirectLinkController[GetDirectLink] 命中直链缓存")
		} else {
			file.pickcode, err = c.getPickCodeByPath(file.path, cloud115.ID, cloud115.Cookie)
			if bySHA1 && (err != nil || file.pickcode == "") {
				writeDirectLinkSHA1Error(ctx, domain.ErrDirectLinkSHA1NotFound)
				return
			}
			if err != nil {
				logger.Errorf("DirectLinkController[GetDirectLink] 根据路径获取pickcode失败: %v", err)
				ctx.JSON(404, gin.H{"error": fmt.Sprintf("File not found: %v", err)})
				return
			}
			// 缓存 pickcode（24小时）
			c.redisSet(pickcodeCacheKey, file.pickcode, 86400)
		}
	}

	// 获取客户端 User-Agent
	defer func() {
		if c.recordPlayback != nil && ctx.Writer.Status() == http.StatusFound && !sharePlaybackPrewarm(ctx) {
			c.recordPlayback(file.path, file.pickcode, cloud115.ID, ctx.Writer.Header().Get("Location"), ctx.ClientIP(), ctx.Request.Method)
		}
	}()
	clientUA := ctx.GetHeader("User-Agent")
	if clientUA == "" && c.getDefaultUA != nil {
		clientUA = c.getDefaultUA()
	}
	clientUA = c.resolveClientUA(clientUA)

	// 检查是否配置了文件转存
	if cloud115.TransferAccountID > 0 {
		c.handleTransferAndRedirect(ctx, cloud115, file, clientUA)
		return
	}

	// 没有配置转存，直接获取直链
	c.getDirectLinkAndRedirect(ctx, cloud115.ID, cloud115.Cookie, file.pickcode, clientUA)
	if ctx.Writer.Status() == http.StatusFound {
		c.prewarmNextLink(cloud115, file.path, clientUA)
	}
}

// transferPickCodeTTL 秒传结果缓存时长。文件已在大号里，不会过期；失效时取链失败会清缓存重做。
const transferPickCodeTTL = 7 * 24 * 60 * 60

// transferCIDTTL 大号转存目录 CID 的进程内缓存时长。
const transferCIDTTL = time.Hour

// transferFlightTimeout 一次秒传（含签名校验读 CDN）的上限；请求方断开不打断，后续请求可直接加入。
const transferFlightTimeout = 90 * time.Second

type transferCIDEntry struct {
	cid   string
	until time.Time
}

type directLinkFile struct {
	pickcode string
	path     string
	verified *driver.File
}

// handleTransferAndRedirect 小号文件秒传到大号后在大号取直链（第三类 STRM，独有逻辑）。
// 秒传按源文件合并并发，结果长期缓存；最终取链与其他两类共用同一个直链缓存。
func (c *DirectLinkController) handleTransferAndRedirect(ctx *gin.Context, cloud115 *Cloud115AccountBrief, file directLinkFile, clientUA string) {
	pickcode, decodedPath := file.pickcode, file.path
	targetCloud115, err := c.getCloud115ByID(cloud115.TransferAccountID)
	if err != nil {
		logger.Errorf("DirectLinkController[handleTransfer] 获取转存目标账号失败 ID %d: %v", cloud115.TransferAccountID, err)
		ctx.JSON(500, gin.H{"error": fmt.Sprintf("Transfer target account not found: %v", err)})
		return
	}
	if cloud115.TransferMethod == "" {
		// 没有配置秒传方式，直接从源账号获取直链
		c.getDirectLinkAndRedirect(ctx, cloud115.ID, cloud115.Cookie, pickcode, clientUA)
		return
	}
	cacheKey := fmt.Sprintf("easy_strm:transfer_pickcode:%d:%s", cloud115.ID, decodedPath)
	if decodedPath == "" {
		cacheKey = fmt.Sprintf("easy_strm:transfer_pickcode:pick:%d:%d:%s", cloud115.ID, targetCloud115.ID, pickcode)
	}
	for attempt := 0; attempt < 2; attempt++ {
		newPickCode, cached, err := c.transferPickCode(ctx.Request.Context(), cacheKey, cloud115, targetCloud115, file)
		if reqErr := ctx.Request.Context().Err(); reqErr != nil {
			// 请求方已断开（如 ffprobe 短超时重连）：秒传在后台继续，下一次请求直接拿结果。
			ctx.AbortWithStatus(499)
			return
		}
		if err != nil || newPickCode == "" {
			if err != nil {
				logger.Warnf("DirectLinkController[handleTransfer] 秒传失败: %v", err)
			}
			// 从源账号获取直链
			c.getDirectLinkAndRedirect(ctx, cloud115.ID, cloud115.Cookie, pickcode, clientUA)
			return
		}
		link, err := c.fetchDirectLink(ctx.Request.Context(), targetCloud115.ID, targetCloud115.Cookie, newPickCode, clientUA)
		if err == nil || !cached || ctx.Request.Context().Err() != nil {
			c.redirectDirectLink(ctx, targetCloud115.ID, link, err)
			if err == nil {
				c.preTransferNext(cloud115, targetCloud115, decodedPath)
			}
			return
		}
		// 缓存的大号文件可能已被删除：清掉缓存后重新秒传一次。
		logger.Warnf("DirectLinkController[handleTransfer] 缓存的转存文件取链失败，重新秒传: %v", err)
		c.forgetTransfer(cacheKey, newPickCode)
	}
	c.getDirectLinkAndRedirect(ctx, cloud115.ID, cloud115.Cookie, pickcode, clientUA)
}

// transferBadPickPrefix 标记已失效的大号 pickcode（如 /EmbyCache 被定时清理），SHA1 缓存命中它时作废。
const transferBadPickPrefix = "easy_strm:transfer_bad_pick:"

// forgetTransfer 清除秒传结果缓存，并标记失效的 pickcode，使指向它的 SHA1 缓存不再被复用。
func (c *DirectLinkController) forgetTransfer(cacheKey, pick string) {
	if c.redisDel != nil {
		_ = c.redisDel(cacheKey)
	} else if c.redisSet != nil {
		_ = c.redisSet(cacheKey, "", 1)
	}
	if pick != "" && c.redisSet != nil {
		_ = c.redisSet(transferBadPickPrefix+pick, "1", 24*60*60)
	}
}

func (c *DirectLinkController) badTransferPick(pick string) bool {
	if c.redisGet == nil {
		return false
	}
	value, err := c.redisGet(transferBadPickPrefix + pick)
	return err == nil && value != ""
}

// transferPickCode 返回大号中的 pickcode；cached 表示来自缓存（可能已失效）。
func (c *DirectLinkController) transferPickCode(reqCtx context.Context, cacheKey string, source, target *Cloud115AccountBrief, file directLinkFile) (string, bool, error) {
	if c.redisGet != nil {
		if cachedPickcode, err := c.redisGet(cacheKey); err == nil && cachedPickcode != "" {
			return cachedPickcode, true, nil
		}
	}
	type transferResult struct {
		pick   string
		cached bool
	}
	result := c.transferFlights.DoChan(cacheKey, func() (any, error) {
		pick, cached, err := c.runTransfer(cacheKey, source, target, file)
		return transferResult{pick: pick, cached: cached}, err
	})
	select {
	case <-reqCtx.Done():
		return "", false, reqCtx.Err()
	case outcome := <-result:
		if outcome.Err != nil {
			return "", false, outcome.Err
		}
		value := outcome.Val.(transferResult)
		return value.pick, value.cached, nil
	}
}

// runTransfer 在合并后的单次执行里完成秒传：先用 pickcode 取源文件元数据（一次接口），
// SHA1 缓存命中则直接复用大号已有文件，否则按元数据秒传，不再从根目录逐层遍历。
func (c *DirectLinkController) runTransfer(cacheKey string, source, target *Cloud115AccountBrief, file directLinkFile) (string, bool, error) {
	done := make(chan struct{})
	var (
		pick   string
		cached bool
		err    error
	)
	go func() {
		defer close(done)
		pick, cached, err = c.runTransferOnce(cacheKey, source, target, file)
	}()
	select {
	case <-done:
		return pick, cached, err
	case <-time.After(transferFlightTimeout):
		return "", false, fmt.Errorf("秒传超时（%s）", transferFlightTimeout)
	}
}

func (c *DirectLinkController) runTransferOnce(cacheKey string, source, target *Cloud115AccountBrief, file directLinkFile) (string, bool, error) {
	started := time.Now()
	sourceFile, metaFrom := file.verified, "file_id"
	if sourceFile == nil {
		sourceFile, metaFrom = c.sourceFileMeta(source, file.pickcode, file.path)
	}
	metaMs := time.Since(started).Milliseconds()
	sha1Key := ""
	if sourceFile != nil && strings.TrimSpace(sourceFile.Sha1) != "" {
		digest := strings.ToLower(strings.TrimSpace(sourceFile.Sha1))
		sha1Key = "easy_strm:sha1:cache:" + digest
		if file.path == "" {
			sha1Key = fmt.Sprintf("easy_strm:sha1:cache:target:%d:%s", target.ID, digest)
		}
		if c.redisGet != nil {
			if existing, err := c.redisGet(sha1Key); err == nil && existing != "" && !c.badTransferPick(existing) {
				c.saveTransfer(cacheKey, sha1Key, existing)
				logger.WithContext(context.Background(), "directlink").Log(logger.INFO, "秒传命中SHA1缓存", logger.Fields{"event": "transfer", "source": "strm_transfer", "duration_ms": time.Since(started).Milliseconds()}, nil)
				return existing, true, nil
			}
		}
	}
	cidStarted := time.Now()
	targetDirCID := c.transferCID(target, source.TransferDirectory)
	cidMs := time.Since(cidStarted).Milliseconds()
	var newPickCode string
	var err error
	if sourceFile != nil && c.rapidTransferByMetadata != nil && sourceFile.PickCode != "" && sourceFile.Sha1 != "" && sourceFile.Size > 0 && sourceFile.Name != "" && strings.EqualFold(source.TransferMethod, "alist") {
		newPickCode, err = c.rapidTransferByMetadata(sourceFile.FileID, sourceFile.PickCode, sourceFile.Sha1, sourceFile.Size, source.ID, source.Cookie, targetDirCID, target.ID, target.Cookie, sourceFile.Name)
	} else if file.path == "" && strings.EqualFold(source.TransferMethod, "alist") {
		// alist 的旧回退实现需要逐层定位路径，缺少路径时由上层直接取源账号直链。
		return "", false, fmt.Errorf("缺少秒传所需的源文件元数据")
	} else {
		newPickCode, err = c.rapidTransferByMethod(file.pickcode, file.path, source.ID, source.Cookie, targetDirCID, target.ID, target.Cookie, "", source.TransferMethod, "", "")
	}
	if err != nil {
		return "", false, err
	}
	if newPickCode != "" {
		c.saveTransfer(cacheKey, sha1Key, newPickCode)
	}
	logger.WithContext(context.Background(), "directlink").Log(logger.INFO, "秒传完成", logger.Fields{"event": "transfer", "source": "strm_transfer", "duration_ms": time.Since(started).Milliseconds(), "meta_ms": metaMs, "meta_from": metaFrom, "cid_ms": cidMs}, nil)
	return newPickCode, false, nil
}

// transferSourceMetaTTL 源文件元数据缓存时长：小号里的源文件不变，大号定期清理后重新秒传可直接复用。
const transferSourceMetaTTL = 30 * 24 * 60 * 60

// sourceFileMeta 取源文件秒传元数据：先读缓存；注入了目录列表时一次列出所在目录并把整季写缓存；
// 再按 pickcode 查，查不到按路径逐层定位。返回元数据与来源（cache/dir/info/locate）。
func (c *DirectLinkController) sourceFileMeta(source *Cloud115AccountBrief, pickcode, decodedPath string) (*driver.File, string) {
	if file := c.cachedSourceMeta(source.ID, decodedPath, pickcode); file != nil {
		return file, "cache"
	}
	if file := c.sourceMetaFromDir(source, pickcode, decodedPath); file != nil {
		return file, "dir"
	}
	var file *driver.File
	from := ""
	if c.getFileInfo != nil {
		if info, err := c.getFileInfo(pickcode, source.ID, source.Cookie); err == nil && info != nil && info.Sha1 != "" {
			file, from = info, "info"
		} else if err != nil {
			logger.Debugf("DirectLinkController[handleTransfer] 按pickcode取源文件信息失败，改按路径定位: %v", err)
		}
	}
	if file == nil && decodedPath != "" && c.locateSourceFile != nil {
		if info, err := c.locateSourceFile(decodedPath, source.ID, source.Cookie); err == nil && info != nil {
			file, from = info, "locate"
		} else if err != nil {
			logger.Warnf("DirectLinkController[handleTransfer] 按路径定位源文件失败: %v", err)
		}
	}
	if file == nil {
		return nil, ""
	}
	if file.PickCode == "" {
		file.PickCode = pickcode
	}
	if file.PickCode == pickcode {
		c.storeSourceMeta(source.ID, decodedPath, file)
	}
	return file, from
}

func sourceMetaKey(sourceID int, filePath, pickcode string) string {
	if filePath == "" {
		return fmt.Sprintf("easy_strm:transfer_src_meta:pick:%d:%s", sourceID, pickcode)
	}
	return fmt.Sprintf("easy_strm:transfer_src_meta:%d:%s", sourceID, filePath)
}

func (c *DirectLinkController) cachedSourceMeta(sourceID int, filePath, pickcode string) *driver.File {
	if c.redisGet == nil {
		return nil
	}
	raw, err := c.redisGet(sourceMetaKey(sourceID, filePath, pickcode))
	if err != nil || raw == "" {
		return nil
	}
	var file driver.File
	if json.Unmarshal([]byte(raw), &file) != nil || file.Sha1 == "" || file.Size <= 0 {
		return nil
	}
	if pickcode != "" && file.PickCode != pickcode {
		return nil
	}
	return &file
}

func (c *DirectLinkController) storeSourceMeta(sourceID int, filePath string, file *driver.File) {
	if c.redisSet == nil || file == nil || file.PickCode == "" || file.Sha1 == "" || file.Size <= 0 {
		return
	}
	if raw, err := json.Marshal(file); err == nil {
		_ = c.redisSet(sourceMetaKey(sourceID, filePath, file.PickCode), string(raw), transferSourceMetaTTL)
	}
}

// sourceDirTTL 源目录列表进程内缓存时长（只用于找下一集，元数据另有 Redis 缓存）。
const sourceDirTTL = 30 * time.Minute

type sourceDirEntry struct {
	files []*driver.File
	until time.Time
}

func splitSourcePath(filePath string) (dir, name string) {
	index := strings.LastIndex(filePath, "/")
	if index < 0 {
		return "", filePath
	}
	dir = filePath[:index]
	if dir == "" {
		dir = "/"
	}
	return dir, filePath[index+1:]
}

func joinSourcePath(dir, name string) string {
	if strings.HasSuffix(dir, "/") {
		return dir + name
	}
	return dir + "/" + name
}

// sourceDirFiles 列出源目录（进程内缓存），并把目录里每个文件的元数据写入缓存。
func (c *DirectLinkController) sourceDirFiles(source *Cloud115AccountBrief, dir string, fresh bool) []*driver.File {
	if c.listSourceDir == nil || dir == "" {
		return nil
	}
	key := fmt.Sprintf("%d\x00%s", source.ID, dir)
	if !fresh {
		if value, ok := c.sourceDirs.Load(key); ok {
			if entry := value.(sourceDirEntry); time.Now().Before(entry.until) {
				return entry.files
			}
		}
	}
	files, err := c.listSourceDir(dir, source.ID, source.Cookie)
	if err != nil {
		logger.Warnf("DirectLinkController[handleTransfer] 列出源目录失败，改走原有定位: %v", err)
		return nil
	}
	c.sourceDirs.Store(key, sourceDirEntry{files: files, until: time.Now().Add(sourceDirTTL)})
	for _, file := range files {
		c.storeSourceMeta(source.ID, joinSourcePath(dir, file.Name), file)
	}
	return files
}

func (c *DirectLinkController) sourceMetaFromDir(source *Cloud115AccountBrief, pickcode, decodedPath string) *driver.File {
	dir, name := splitSourcePath(decodedPath)
	if name == "" {
		return nil
	}
	for _, file := range c.sourceDirFiles(source, dir, true) {
		if file.Name == name && file.Sha1 != "" && file.Size > 0 && (pickcode == "" || file.PickCode == "" || file.PickCode == pickcode) {
			found := *file
			if found.PickCode == "" {
				found.PickCode = pickcode
			}
			return &found
		}
	}
	return nil
}

// preTransferVideoExts 下一集预秒传只考虑视频文件。
var preTransferVideoExts = map[string]bool{".mp4": true, ".mkv": true, ".ts": true, ".m2ts": true, ".iso": true, ".avi": true, ".rmvb": true, ".wmv": true, ".mov": true, ".flv": true, ".webm": true, ".mpg": true, ".mpeg": true, ".m4v": true}

// preTransferGuardTTL 同一集触发过预秒传后，这段时间内不再重复触发（播放器重连会反复请求）。
const preTransferGuardTTL = 30 * time.Minute

func isVideoName(name string) bool {
	index := strings.LastIndex(name, ".")
	return index >= 0 && preTransferVideoExts[strings.ToLower(name[index:])]
}

// nextSourceFile 按文件名排序找同目录里当前集之后的下一个视频文件。
func nextSourceFile(files []*driver.File, current string) *driver.File {
	var next *driver.File
	for _, file := range files {
		if file.Name <= current || !isVideoName(file.Name) || file.PickCode == "" {
			continue
		}
		if next == nil || file.Name < next.Name {
			next = file
		}
	}
	return next
}

// claimNextPrepare 同一集触发下一集准备后，一段时间内不再重复触发（播放器重连会反复请求）。
func (c *DirectLinkController) claimNextPrepare(sourceID int, decodedPath string) bool {
	guardKey := fmt.Sprintf("%d\x00%s", sourceID, decodedPath)
	if value, ok := c.preTransfers.Load(guardKey); ok && time.Now().Before(value.(time.Time)) {
		return false
	}
	c.preTransfers.Store(guardKey, time.Now().Add(preTransferGuardTTL))
	return true
}

// prewarmNextLink 主号 115 文件 STRM 某集开播后，后台把同目录下一集的直链取好放进共用直链缓存，
// 与小号的下一集预秒传对应。直链按 账号+pickcode+UA 缓存，文件或 pickcode 变化自然不命中。
func (c *DirectLinkController) prewarmNextLink(source *Cloud115AccountBrief, decodedPath, clientUA string) {
	if c.listSourceDir == nil || decodedPath == "" || !c.claimNextPrepare(source.ID, decodedPath) {
		return
	}
	go func() {
		dir, name := splitSourcePath(decodedPath)
		next := nextSourceFile(c.sourceDirFiles(source, dir, false), name)
		if next == nil {
			return
		}
		nextPath := joinSourcePath(dir, next.Name)
		started := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), transferFlightTimeout)
		defer cancel()
		_, err := c.fetchDirectLink(ctx, source.ID, source.Cookie, next.PickCode, clientUA)
		if err != nil {
			logger.Warnf("DirectLinkController[GetDirectLink] 下一集直链预热失败: %v", err)
		} else {
			logger.WithContext(context.Background(), "directlink").Log(logger.INFO, "下一集直链预热完成", logger.Fields{"event": "prewarm", "source": "strm_next", "duration_ms": time.Since(started).Milliseconds()}, nil)
		}
		if c.preTransferHook != nil {
			c.preTransferHook(nextPath, err)
		}
	}()
}

// preTransferNext 小号某集开播后，后台把同目录下一集也秒传到大号，点下一集时直接命中缓存。
func (c *DirectLinkController) preTransferNext(source, target *Cloud115AccountBrief, decodedPath string) {
	if c.listSourceDir == nil || decodedPath == "" || !c.claimNextPrepare(source.ID, decodedPath) {
		return
	}
	go func() {
		dir, name := splitSourcePath(decodedPath)
		next := nextSourceFile(c.sourceDirFiles(source, dir, false), name)
		if next == nil {
			return
		}
		nextPath := joinSourcePath(dir, next.Name)
		cacheKey := fmt.Sprintf("easy_strm:transfer_pickcode:%d:%s", source.ID, nextPath)
		started := time.Now()
		pick, cached, err := c.transferPickCode(context.Background(), cacheKey, source, target, directLinkFile{pickcode: next.PickCode, path: nextPath})
		if err != nil {
			logger.Warnf("DirectLinkController[handleTransfer] 下一集预秒传失败: %v", err)
		} else {
			logger.WithContext(context.Background(), "directlink").Log(logger.INFO, "下一集预秒传完成", logger.Fields{"event": "transfer", "source": "strm_pretransfer", "cached": cached, "found": pick != "", "duration_ms": time.Since(started).Milliseconds()}, nil)
		}
		if c.preTransferHook != nil {
			c.preTransferHook(nextPath, err)
		}
	}()
}

func (c *DirectLinkController) saveTransfer(cacheKey, sha1Key, pick string) {
	if c.redisSet == nil {
		return
	}
	_ = c.redisSet(cacheKey, pick, transferPickCodeTTL)
	if sha1Key != "" {
		if err := c.redisSet(sha1Key, pick, transferPickCodeTTL); err != nil {
			logger.Warnf("DirectLinkController[handleTransfer] 写入SHA1缓存失败: %v", err)
		}
	}
}

// transferCID 返回大号转存目录 CID，进程内缓存一小时；失败退回根目录（与原逻辑一致）。
func (c *DirectLinkController) transferCID(target *Cloud115AccountBrief, dir string) string {
	if dir == "" || c.getCIDByPath == nil {
		return "0"
	}
	key := fmt.Sprintf("%d\x00%s", target.ID, dir)
	if value, ok := c.transferCIDs.Load(key); ok {
		if entry := value.(transferCIDEntry); time.Now().Before(entry.until) {
			return entry.cid
		}
	}
	cid, err := c.getCIDByPath(dir, target.ID, target.Cookie)
	if err != nil || cid == "" {
		logger.Warnf("DirectLinkController[handleTransfer] 获取转存目录CID失败: %v", err)
		return "0"
	}
	c.transferCIDs.Store(key, transferCIDEntry{cid: cid, until: time.Now().Add(transferCIDTTL)})
	return cid
}

// getDirectLinkAndRedirect 获取直链并重定向（三类 STRM 共用：优先走共用直链缓存）。
func (c *DirectLinkController) getDirectLinkAndRedirect(ctx *gin.Context, cloud115ID int, cookie, pickcode, clientUA string) {
	link, err := c.fetchDirectLink(ctx.Request.Context(), cloud115ID, cookie, pickcode, clientUA)
	c.redirectDirectLink(ctx, cloud115ID, link, err)
}

// fetchDirectLink 取 115 直链：注入了共用缓存时按账号+pickcode+UA 合并并缓存，否则直接调用。
func (c *DirectLinkController) fetchDirectLink(reqCtx context.Context, cloud115ID int, cookie, pickcode, clientUA string) (string, error) {
	logger.WithContext(reqCtx, "directlink").Log(logger.INFO, "解析播放来源", logger.Fields{"event": "resolve", "source": "strm_playback", "source_id": cloud115ID}, nil)
	if c.cachedDirectLink != nil {
		return c.cachedDirectLink(reqCtx, cloud115ID, cookie, pickcode, clientUA)
	}
	result, err := c.getFileDirectLink(0, pickcode, cloud115ID, cookie, clientUA)
	if err != nil {
		return "", err
	}
	if redirectURL, ok := result.(string); ok {
		return redirectURL, nil
	}
	return "", fmt.Errorf("unexpected direct link result")
}

func (c *DirectLinkController) redirectDirectLink(ctx *gin.Context, cloud115ID int, redirectURL string, err error) {
	if err != nil {
		logger.WithContext(ctx.Request.Context(), "directlink").Log(logger.ERROR, "获取直链失败", nil, err)
		ctx.JSON(500, gin.H{"error": err.Error()})
		return
	}
	if redirectURL == "" || !strings.HasPrefix(redirectURL, "http") {
		logger.WithContext(ctx.Request.Context(), "directlink").Log(logger.ERROR, "无效的直链地址，内容已省略", nil, nil)
		ctx.JSON(500, gin.H{"error": "Failed to get valid direct link"})
		return
	}
	ctx.Header("Cache-Control", "no-store")
	ctx.Redirect(http.StatusFound, redirectURL)
}
