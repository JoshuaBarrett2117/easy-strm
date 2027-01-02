package app

import (
	"context"
	"easy-strm/internal/config"
	"easy-strm/internal/controller"
	"easy-strm/internal/dao"
	"easy-strm/internal/service"
	"easy-strm/internal/store"
	"fmt"
	"strings"
	"time"

	driver "github.com/SheltonZhu/115driver/pkg/driver"
	"github.com/gin-gonic/gin"
)

// SetupPublicRoutes 注册无需登录的路由（登录、登出、令牌校验等）。
func SetupPublicRoutes(r *gin.Engine, deps Deps) {
	cfg, client := deps.Config, deps.Client
	// --- 初始化 AuthController ---
	userDAO := dao.NewUserDAO()
	authService := service.NewAuthService(userDAO, cfg.JWTSecret)
	authController := controller.NewAuthController(authService)

	// 注入 AuthController 回调依赖
	authController.SetGetUserByName(func(name string) (*controller.UserInfo, error) {
		user, err := store.GetUserByName(name)
		if err != nil {
			return nil, err
		}
		return &controller.UserInfo{
			ID:         user.ID,
			Name:       user.Name,
			Password:   user.Password,
			Role:       user.Role,
			CreateTime: user.CreateTime,
			UpdateTime: user.UpdateTime,
		}, nil
	})
	authController.SetGetUserByID(func(id int) (*controller.UserInfo, error) {
		user, err := store.GetUserByID(id)
		if err != nil {
			return nil, err
		}
		return &controller.UserInfo{
			ID:         user.ID,
			Name:       user.Name,
			Password:   user.Password,
			Role:       user.Role,
			CreateTime: user.CreateTime,
			UpdateTime: user.UpdateTime,
		}, nil
	})
	authController.SetVerifyPassword(func(hashedPassword, password string) error {
		return store.VerifyPassword(hashedPassword, password)
	})
	authController.SetUpdatePassword(store.UpdateUserPassword)
	authController.SetGenerateToken(func(userID int, secret string) (string, error) {
		return GenerateToken(userID, secret)
	})
	authController.SetSetToken(func(userID int, token string) error {
		return store.SetToken(userID, token)
	})
	authController.SetGetToken(func(userID int) (string, error) {
		return store.GetToken(userID)
	})
	authController.SetJWTSecret(cfg.JWTSecret)
	authController.SetVerifyTokenAndReturnUserID(func(tokenString string, secret string) (int, error) {
		claims, err := VerifyToken(tokenString, secret)
		if err != nil {
			return 0, err
		}
		return claims.UserID, nil
	})

	// --- 初始化 DirectLinkController ---
	directLinkController := controller.NewDirectLinkController()
	sha1Service := service.NewDirectLinkSHA1Service(dao.NewStrmConfigDAO().FindDirectLinkSHA1, client.GetFileByID)
	directLinkController.SetDirectLinkSHA1(sha1Service.Lookup, sha1Service.VerifyFile)
	playbackService := service.NewPlaybackRecordService(dao.NewPlaybackRecordDAO(store.Redis()))
	directLinkController.SetRecordPlayback(playbackService.Record)
	directLinkController.SetGetCloud115ByID(func(id int) (*controller.Cloud115AccountBrief, error) {
		cloud115, err := store.GetCloud115ByIDForPlayback(id)
		if err != nil {
			return nil, err
		}
		return convertCloud115ToBrief(cloud115), nil
	})
	directLinkController.SetGetAllCloud115(func(sortField, sortOrder string) ([]*controller.Cloud115AccountBrief, error) {
		list, err := store.GetAllCloud115(sortField, sortOrder)
		if err != nil {
			return nil, err
		}
		result := make([]*controller.Cloud115AccountBrief, len(list))
		for i, acc := range list {
			result[i] = convertCloud115ToBrief(acc)
		}
		return result, nil
	})
	directLinkController.SetGetPickCodeByPath(func(path string, cloud115ID int, cookie string) (string, error) {
		return client.GetPickCodeByPath(path, cloud115ID, cookie)
	})
	directLinkController.SetGetFileDirectLink(func(uid int, pickCode string, cloud115ID int, cookie string, userAgent string) (interface{}, error) {
		directLink, err := client.GetFileDirectLink(uid, pickCode, cloud115ID, cookie, userAgent)
		if err != nil {
			return nil, err
		}
		// 返回 URL 字符串，由 controller 负责重定向
		directLinkURL := directLink.Url.Url
		if directLinkURL == "" || !strings.HasPrefix(directLinkURL, "http") {
			return nil, fmt.Errorf("invalid direct link URL")
		}
		return directLinkURL, nil
	})
	// 三类 STRM 共用同一份直链缓存与取链槽位（分享播放在 protected.go 绑定同一实例）。
	directLinkController.SetCachedDirectLink(func(ctx context.Context, cloud115ID int, cookie, pickcode, ua string) (string, error) {
		return sharedPlaybackLinks.DirectLink(ctx, cloud115ID, cookie, pickcode, ua, func(call context.Context) (string, error) {
			link, err := client.GetFileDirectLinkContext(call, pickcode, cookie, ua)
			if err != nil {
				return "", err
			}
			if link == nil || link.Url.Url == "" || !strings.HasPrefix(link.Url.Url, "http") {
				return "", fmt.Errorf("invalid direct link URL")
			}
			return link.Url.Url, nil
		})
	})
	directLinkController.SetRapidTransferByMetadata(func(fileID, pickCode, sha1 string, size int64, sourceID int, sourceCookie, targetDirID string, targetID int, targetCookie, fileName string) (string, error) {
		return client.RapidTransferFileByMetadata(fileID, pickCode, sha1, size, sourceID, sourceCookie, targetDirID, targetID, targetCookie, fileName)
	})
	directLinkController.SetLocateSourceFile(func(path string, cloud115ID int, cookie string) (*driver.File, error) {
		meta, err := client.LocateFileByPath(path, cookie)
		if err != nil {
			return nil, err
		}
		return &driver.File{FileID: meta.FileID, PickCode: meta.PickCode, Sha1: strings.ToUpper(meta.Sha1), Size: meta.Size, Name: meta.Name}, nil
	})
	directLinkController.SetListSourceDir(func(dir string, cloud115ID int, cookie string) ([]*driver.File, error) {
		metas, err := client.ListSourceDir(dir, cloud115ID, cookie)
		if err != nil {
			return nil, err
		}
		files := make([]*driver.File, 0, len(metas))
		for _, meta := range metas {
			files = append(files, &driver.File{FileID: meta.FileID, PickCode: meta.PickCode, Sha1: strings.ToUpper(meta.Sha1), Size: meta.Size, Name: meta.Name})
		}
		return files, nil
	})
	directLinkController.SetRedisDel(func(key string) error {
		return store.Redis().Del(context.Background(), key).Err()
	})
	directLinkController.SetRapidTransferByMethod(func(pickCode, decodedPath string, sourceID int, sourceCookie string, targetDirCID string, targetID int, targetCookie string, targetDir string, transferMethod string, alistUrl string, alistToken string) (string, error) {
		return client.RapidTransferByMethod(pickCode, decodedPath, sourceID, sourceCookie, targetDirCID, targetID, targetCookie, targetDir, transferMethod, alistUrl, alistToken)
	})
	directLinkController.SetGetCIDByPath(func(path string, cloud115ID int, cookie string) (string, error) {
		return client.GetCIDByPath(path, cloud115ID, cookie)
	})
	directLinkController.SetRedisGet(func(key string) (string, error) {
		return store.Redis().Get(context.Background(), key).Result()
	})
	directLinkController.SetRedisSet(func(key string, value string, expirationSec int) error {
		return store.Redis().Set(context.Background(), key, value, time.Duration(expirationSec)*time.Second).Err()
	})
	directLinkController.SetGetFileInfo(func(pickCode string, cloud115ID int, cookie string) (*driver.File, error) {
		return client.GetFileInfo(pickCode, cloud115ID, cookie)
	})
	directLinkController.SetGetDefaultUA(func() string {
		return driver.UA115Disk
	})
	directLinkController.SetGetServerUA(func() string {
		return config.Get().DirectLinkServerUA
	})

	// --- 注册公开路由 ---
	r.POST("/login", authController.Login)
	r.POST("/auth/login", authController.Login)
	r.GET("/direct-link", directLinkController.GetDirectLink)
	// Emby 会通过 HEAD 预解析 STRM 中的远程地址；返回最终 CDN Location 后，
	// Emby 可直接把 115 直链交给播放器，避免客户端访问仅在内网可达的中转地址。
	r.HEAD("/direct-link", directLinkController.GetDirectLink)
}
