package cloud115

import (
	"context"
	"errors"

	driver "github.com/SheltonZhu/115driver/pkg/driver"
)

// GetFileByID 按源账号的文件 ID 读取元数据，复用播放请求的超时、取消和错误脱敏。
func (c *Client) GetFileByID(ctx context.Context, fileID string, cloud115ID int, cookie string) (*driver.File, error) {
	if fileID == "" || cloud115ID <= 0 || cookie == "" {
		return nil, errors.New("115 文件查询缺少文件 ID 或账号信息")
	}
	upstream, transport, err := c.WithPlaybackContext(ctx).playbackDriver(cloud115ID, cookie)
	if err != nil {
		return nil, err
	}
	file, err := upstream.GetFile(fileID)
	if err := transport.failure(err); err != nil {
		return nil, err
	}
	return file, nil
}
