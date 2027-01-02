package app

import (
	"context"
	"fmt"

	"easy-strm/internal/cloud115"
	"easy-strm/internal/dao"
	"easy-strm/internal/service"

	driver "github.com/SheltonZhu/115driver/pkg/driver"
)

// configureSubtitleSync 装配后台字幕同步：115 列目录/下载走后台共享驱动，开关与扩展名读系统配置快照。
func configureSubtitleSync(client *cloud115.Client, accounts *dao.Cloud115DAO, configs *dao.SystemConfigDAO) {
	service.ConfigureSubtitleSync(service.SubtitleSyncDeps{
		Cookie: func(ctx context.Context, account int) (string, error) {
			item, err := accounts.GetByIDContext(ctx, account)
			if err != nil {
				return "", err
			}
			if item == nil {
				return "", fmt.Errorf("115账号不存在: %d", account)
			}
			return item.Cookie, nil
		},
		List: func(_ context.Context, dir string, account int, cookie string) ([]service.SubtitleRemoteFile, error) {
			files, err := client.ListSourceDir(dir, account, cookie)
			if err != nil {
				return nil, err
			}
			out := make([]service.SubtitleRemoteFile, 0, len(files))
			for _, file := range files {
				if file != nil {
					out = append(out, service.SubtitleRemoteFile{Name: file.Name, PickCode: file.PickCode, Size: file.Size})
				}
			}
			return out, nil
		},
		Download: client.DownloadSmallFile115,
		Settings: configs.GetHotConfigs,
		ShareList: func(_ context.Context, shareCode, password, dirID string, offset int) ([]service.SubtitleShareEntry, int, error) {
			// 直接用公共快照客户端（与 cloud115.Client.GetShareSnap 相同），避免其逐次 INFO 日志。
			response, err := driver.Default().GetShareSnap(shareCode, password, dirID, driver.QueryLimit(100), driver.QueryOffset(offset))
			if err != nil {
				return nil, 0, err
			}
			out := make([]service.SubtitleShareEntry, 0, len(response.Data.List))
			for _, item := range response.Data.List {
				// share/snap：fc=0 为目录，目录的 cid 是自身 ID；文件用 fid。
				if item.IsFile == 0 {
					out = append(out, service.SubtitleShareEntry{ID: string(item.CategoryID), Name: item.FileName, IsDir: true})
					continue
				}
				out = append(out, service.SubtitleShareEntry{ID: item.FileID, Name: item.FileName, Size: int64(item.Size)})
			}
			return out, response.Data.Count, nil
		},
		ShareDownload: client.DownloadShareSmallFile115,
	})
}
