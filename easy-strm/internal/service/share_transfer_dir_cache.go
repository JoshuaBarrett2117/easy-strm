package service

import (
	"context"
	"fmt"
	"path"
	"strings"
	"time"

	"easy-strm/internal/dao"
	"easy-strm/internal/domain"
	"easy-strm/internal/pkg/logger"
)

const (
	transferDirCIDKeyPrefix = "easy_strm:transfer_dir_cid:"
	transferDirCIDCacheTTL  = 7 * 24 * time.Hour
)

// cloud115DirMaker 可选能力：在已知父目录下直接新建一级目录，避免逐级列出大目录。
type cloud115DirMaker interface {
	Mkdir115(parentCID, name string, cloud115ID int, cookie string) (string, error)
}

// ensureTransferDir 返回映射转存目录 CID。转存根目录下每个映射一个子目录，数量可达上万，
// MkdirAll115 每次都要分页列出整个根目录；这里缓存目录 CID，并对新映射直接在根目录下新建。
// 缓存或直建失败时回退 MkdirAll115，结果以 115 为准。
func (s *ShareStrmService) ensureTransferDir(ctx context.Context, client Cloud115Client, account *domain.Cloud115, dir string) (string, error) {
	dir = strings.TrimSuffix(strings.ReplaceAll(dir, "\\", "/"), "/")
	if cid := s.cachedTransferDir(ctx, account.ID, dir); cid != "" {
		return cid, nil
	}
	parent, name := path.Dir(dir), path.Base(dir)
	if maker, ok := client.(cloud115DirMaker); ok && parent != "." && parent != "/" && name != "" {
		parentCID := s.cachedTransferDir(ctx, account.ID, parent)
		if parentCID == "" {
			var err error
			if parentCID, err = client.MkdirAll115(parent, account.ID, account.Cookie); err != nil {
				return "", err
			}
			s.saveTransferDir(ctx, account.ID, parent, parentCID)
		}
		if cid, err := maker.Mkdir115(parentCID, name, account.ID, account.Cookie); err == nil && cid != "" {
			s.saveTransferDir(ctx, account.ID, dir, cid)
			return cid, nil
		} else if ctx.Err() != nil {
			return "", ctx.Err()
		} else if err != nil {
			// 目录已存在、父目录缓存失效等情况走完整流程。
			logger.WithContext(ctx, "share_playback").Log(logger.DEBUG, "直接新建转存目录失败，回退逐级定位", logger.Fields{"source": "share_strm_playback"}, err)
		}
	}
	cid, err := client.MkdirAll115(dir, account.ID, account.Cookie)
	if err != nil {
		return "", err
	}
	s.saveTransferDir(ctx, account.ID, dir, cid)
	return cid, nil
}

func transferDirCIDKey(accountID int, dir string) string {
	return fmt.Sprintf("%s%d:%s", transferDirCIDKeyPrefix, accountID, dir)
}

func (s *ShareStrmService) cachedTransferDir(ctx context.Context, accountID int, dir string) string {
	client := dao.GetGlobalRedisClient()
	if client == nil {
		return ""
	}
	cid, _ := client.Get(ctx, transferDirCIDKey(accountID, dir)).Result()
	return strings.TrimSpace(cid)
}

func (s *ShareStrmService) saveTransferDir(ctx context.Context, accountID int, dir, cid string) {
	client := dao.GetGlobalRedisClient()
	if client == nil || strings.TrimSpace(cid) == "" {
		return
	}
	client.Set(ctx, transferDirCIDKey(accountID, dir), cid, transferDirCIDCacheTTL)
}

// forgetTransferDir 转存目录 CID 失效（目录被删）时清除缓存。
func (s *ShareStrmService) forgetTransferDir(ctx context.Context, accountID int, dir string) {
	if client := dao.GetGlobalRedisClient(); client != nil {
		client.Del(ctx, transferDirCIDKey(accountID, dir))
	}
}
