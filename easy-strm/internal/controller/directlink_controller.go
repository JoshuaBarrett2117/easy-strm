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

	"easy-strm/internal/pkg/logger"
	driver "github.com/SheltonZhu/115driver/pkg/driver"

	"github.com/gin-gonic/gin"
	"golang.org/x/sync/singleflight"
)

// DirectLinkController 直链提取控制器
// 处理 /direct-link 路由，用于 STRM 播放，不需要认证
type DirectLinkController struct {
	recordPlayback func(string, string, int, string, string, string)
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

	// 获取指定的115云账号
	var cloud115 *Cloud115AccountBrief
	var err error
	cloud115Id := 0

	if cloud115IdStr != "" {
		fmt.Sscanf(cloud115IdStr, "%d", &cloud115Id)
		cloud115, err = c.getCloud115ByID(cloud115Id)
		if err != nil {
			logger.Errorf("DirectLinkController[GetDirectLink] 获取账号失败 ID %d: %v", cloud115Id, err)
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
		cloud115Id = cloud115.ID
	}

	// 解码路径
	decodedPath := path
	if path != "" {
		decodedPath, err = url.QueryUnescape(path)
		if err != nil {
			logger.Warnf("DirectLinkController[GetDirectLink] 路径解码失败: %v", err)
			decodedPath = path
		}
	}
	// 将Windows路径分隔符转换为正斜杠
	decodedPath = strings.ReplaceAll(decodedPath, "\\", "/")

	// 如果没有提供 pickcode，尝试从缓存或路径获取
	if pickcode == "" {
		pickcodeCacheKey := fmt.Sprintf("easy_strm:pickcode:%d:%s", cloud115Id, decodedPath)
		cachedPickcode, err := c.redisGet(pickcodeCacheKey)
		if err == nil && cachedPickcode != "" {
			pickcode = cachedPickcode
			logger.Debugf("DirectLinkController[GetDirectLink] 命中直链缓存")
		} else {
			pickcode, err = c.getPickCodeByPath(decodedPath, cloud115.ID, cloud115.Cookie)
			if err != nil {
				logger.Errorf("DirectLinkController[GetDirectLink] 根据路径获取pickcode失败: %v", err)
				ctx.JSON(404, gin.H{"error": fmt.Sprintf("File not found: %v", err)})
				return
			}
			// 缓存 pickcode（24小时）
			c.redisSet(pickcodeCacheKey, pickcode, 86400)
		}
	}

	// 获取客户端 User-Agent
	defer func() {
		if c.recordPlayback != nil && ctx.Writer.Status() == http.StatusFound && !sharePlaybackPrewarm(ctx) {
			c.recordPlayback(decodedPath, pickcode, cloud115Id, ctx.Writer.Header().Get("Location"), ctx.ClientIP(), ctx.Request.Method)
		}
	}()
	clientUA := ctx.GetHeader("User-Agent")
	if clientUA == "" && c.getDefaultUA != nil {
		clientUA = c.getDefaultUA()
	}
	clientUA = c.resolveClientUA(clientUA)

	// 检查是否配置了文件转存
	if cloud115.TransferAccountID > 0 {
		c.handleTransferAndRedirect(ctx, cloud115, pickcode, decodedPath, clientUA)
		return
	}

	// 没有配置转存，直接获取直链
	c.getDirectLinkAndRedirect(ctx, cloud115.ID, cloud115.Cookie, pickcode, clientUA)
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

// handleTransferAndRedirect 小号文件秒传到大号后在大号取直链（第三类 STRM，独有逻辑）。
// 秒传按源文件合并并发，结果长期缓存；最终取链与其他两类共用同一个直链缓存。
func (c *DirectLinkController) handleTransferAndRedirect(ctx *gin.Context, cloud115 *Cloud115AccountBrief, pickcode, decodedPath, clientUA string) {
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
	for attempt := 0; attempt < 2; attempt++ {
		newPickCode, cached, err := c.transferPickCode(ctx.Request.Context(), cacheKey, cloud115, targetCloud115, pickcode, decodedPath)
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
func (c *DirectLinkController) transferPickCode(reqCtx context.Context, cacheKey string, source, target *Cloud115AccountBrief, pickcode, decodedPath string) (string, bool, error) {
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
		pick, cached, err := c.runTransfer(cacheKey, source, target, pickcode, decodedPath)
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
func (c *DirectLinkController) runTransfer(cacheKey string, source, target *Cloud115AccountBrief, pickcode, decodedPath string) (string, bool, error) {
	done := make(chan struct{})
	var (
		pick   string
		cached bool
		err    error
	)
	go func() {
		defer close(done)
		pick, cached, err = c.runTransferOnce(cacheKey, source, target, pickcode, decodedPath)
	}()
	select {
	case <-done:
		return pick, cached, err
	case <-time.After(transferFlightTimeout):
		return "", false, fmt.Errorf("秒传超时（%s）", transferFlightTimeout)
	}
}

func (c *DirectLinkController) runTransferOnce(cacheKey string, source, target *Cloud115AccountBrief, pickcode, decodedPath string) (string, bool, error) {
	started := time.Now()
	sourceFile := c.sourceFileMeta(source, pickcode, decodedPath)
	sha1Key := ""
	if sourceFile != nil && strings.TrimSpace(sourceFile.Sha1) != "" {
		sha1Key = "easy_strm:sha1:cache:" + strings.ToLower(strings.TrimSpace(sourceFile.Sha1))
		if c.redisGet != nil {
			if existing, err := c.redisGet(sha1Key); err == nil && existing != "" && !c.badTransferPick(existing) {
				c.saveTransfer(cacheKey, sha1Key, existing)
				logger.WithContext(context.Background(), "directlink").Log(logger.INFO, "秒传命中SHA1缓存", logger.Fields{"event": "transfer", "source": "strm_transfer", "duration_ms": time.Since(started).Milliseconds()}, nil)
				return existing, true, nil
			}
		}
	}
	targetDirCID := c.transferCID(target, source.TransferDirectory)
	var newPickCode string
	var err error
	if sourceFile != nil && c.rapidTransferByMetadata != nil && sourceFile.PickCode != "" && sourceFile.Sha1 != "" && sourceFile.Size > 0 && sourceFile.Name != "" && strings.EqualFold(source.TransferMethod, "alist") {
		newPickCode, err = c.rapidTransferByMetadata(sourceFile.FileID, sourceFile.PickCode, sourceFile.Sha1, sourceFile.Size, source.ID, source.Cookie, targetDirCID, target.ID, target.Cookie, sourceFile.Name)
	} else {
		newPickCode, err = c.rapidTransferByMethod(pickcode, decodedPath, source.ID, source.Cookie, targetDirCID, target.ID, target.Cookie, "", source.TransferMethod, "", "")
	}
	if err != nil {
		return "", false, err
	}
	if newPickCode != "" {
		c.saveTransfer(cacheKey, sha1Key, newPickCode)
	}
	logger.WithContext(context.Background(), "directlink").Log(logger.INFO, "秒传完成", logger.Fields{"event": "transfer", "source": "strm_transfer", "duration_ms": time.Since(started).Milliseconds()}, nil)
	return newPickCode, false, nil
}

// transferSourceMetaTTL 源文件元数据缓存时长：小号里的源文件不变，大号定期清理后重新秒传可直接复用。
const transferSourceMetaTTL = 30 * 24 * 60 * 60

// sourceFileMeta 取源文件秒传元数据：先读缓存，再按 pickcode 查，查不到再按路径逐层定位，结果写缓存。
func (c *DirectLinkController) sourceFileMeta(source *Cloud115AccountBrief, pickcode, decodedPath string) *driver.File {
	metaKey := fmt.Sprintf("easy_strm:transfer_src_meta:%d:%s", source.ID, decodedPath)
	if c.redisGet != nil {
		if raw, err := c.redisGet(metaKey); err == nil && raw != "" {
			var file driver.File
			if json.Unmarshal([]byte(raw), &file) == nil && file.PickCode == pickcode && file.Sha1 != "" && file.Size > 0 {
				return &file
			}
		}
	}
	var file *driver.File
	if c.getFileInfo != nil {
		if info, err := c.getFileInfo(pickcode, source.ID, source.Cookie); err == nil && info != nil && info.Sha1 != "" {
			file = info
		} else if err != nil {
			logger.Debugf("DirectLinkController[handleTransfer] 按pickcode取源文件信息失败，改按路径定位: %v", err)
		}
	}
	if file == nil && c.locateSourceFile != nil {
		if info, err := c.locateSourceFile(decodedPath, source.ID, source.Cookie); err == nil && info != nil {
			file = info
		} else if err != nil {
			logger.Warnf("DirectLinkController[handleTransfer] 按路径定位源文件失败: %v", err)
		}
	}
	if file == nil {
		return nil
	}
	if file.PickCode == "" {
		file.PickCode = pickcode
	}
	if c.redisSet != nil && file.PickCode == pickcode && file.Sha1 != "" && file.Size > 0 {
		if raw, err := json.Marshal(file); err == nil {
			_ = c.redisSet(metaKey, string(raw), transferSourceMetaTTL)
		}
	}
	return file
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
