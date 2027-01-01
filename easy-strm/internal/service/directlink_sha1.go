package service

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"unicode"

	"easy-strm/internal/domain"

	driver "github.com/SheltonZhu/115driver/pkg/driver"
)

// DirectLinkSHA1Service 先在本地确认唯一来源，取得该账号后再核对行为索引的文件身份。
type DirectLinkSHA1Service struct {
	find     func(context.Context, string, int) ([]domain.DirectLinkSHA1Source, error)
	fileByID func(context.Context, string, int, string) (*driver.File, error)
}

// NewDirectLinkSHA1Service 注入摘要索引和按文件 ID 查询 115 的能力。
func NewDirectLinkSHA1Service(
	find func(context.Context, string, int) ([]domain.DirectLinkSHA1Source, error),
	fileByID func(context.Context, string, int, string) (*driver.File, error),
) *DirectLinkSHA1Service {
	return &DirectLinkSHA1Service{find: find, fileByID: fileByID}
}

// Lookup 仅返回指定范围内的唯一候选，账号为零表示全局反查。
func (s *DirectLinkSHA1Service) Lookup(ctx context.Context, digest string, account int) (domain.DirectLinkSHA1Source, error) {
	var empty domain.DirectLinkSHA1Source
	if !domain.IsDirectLinkSHA1(digest) || account < 0 {
		return empty, domain.ErrDirectLinkSHA1NotFound
	}
	sources, err := s.find(ctx, strings.ToLower(digest), account)
	if err != nil {
		return empty, fmt.Errorf("查询直链 SHA1 索引失败: %w", err)
	}
	if len(sources) == 0 {
		return empty, domain.ErrDirectLinkSHA1NotFound
	}
	if len(sources) > 1 {
		return empty, domain.ErrDirectLinkSHA1Ambiguous
	}
	source := sources[0]
	if source.Cloud115ID <= 0 || account != 0 && source.Cloud115ID != account {
		return empty, domain.ErrDirectLinkSHA1NotFound
	}
	if source.FileID == "0" || strings.TrimSpace(source.FileID) != source.FileID {
		return empty, domain.ErrDirectLinkSHA1NotFound
	}
	source.PickCode = strings.TrimSpace(source.PickCode)
	source.FilePath = directLinkCloudPath(source.NetDiskPath, source.FilePath)
	if strings.EqualFold(source.FilePath, "/"+digest) {
		source.FilePath = ""
	}
	if source.FileID == "" && source.PickCode == "" && source.FilePath == "" {
		return empty, domain.ErrDirectLinkSHA1NotFound
	}
	return source, nil
}

// 旧表的 file_path 可能是相对路径。拼接前拒绝目录穿越，禁止清理后把脏路径指向其他文件。
func directLinkCloudPath(base, file string) string {
	base = domain.NormalizeStrm115Path(base)
	file = domain.NormalizeStrm115Path(file)
	if file == "" || base != "" && !path.IsAbs(base) {
		return ""
	}
	root := strings.TrimSuffix(base, "/")
	if !path.IsAbs(file) {
		if base == "" {
			return ""
		}
		file = root + "/" + file
	}
	if !strings.HasPrefix(file, root+"/") || strings.Contains(file, ":/") || strings.IndexFunc(file, unicode.IsControl) >= 0 {
		return ""
	}
	relative := strings.TrimPrefix(file, "/")
	if relative == "." || !fs.ValidPath(relative) {
		return ""
	}
	for _, part := range strings.Split(relative, "/") {
		if strings.TrimSpace(part) != part {
			return ""
		}
	}
	return file
}

// VerifyFile 使用命中账号核验文件 ID、摘要和已有提取码，避免旧索引指向其他文件。
func (s *DirectLinkSHA1Service) VerifyFile(ctx context.Context, source domain.DirectLinkSHA1Source, digest, cookie string) (*driver.File, error) {
	file, err := s.fileByID(ctx, source.FileID, source.Cloud115ID, cookie)
	if errors.Is(err, driver.ErrNotExist) || errors.Is(err, driver.ErrDownloadFileNotExistOrHasDeleted) {
		return nil, domain.ErrDirectLinkSHA1NotFound
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", domain.ErrDirectLinkSHA1Upstream, err)
	}
	if file == nil || file.IsDirectory || file.FileID != source.FileID || strings.TrimSpace(file.PickCode) == "" ||
		!domain.IsDirectLinkSHA1(file.Sha1) || !strings.EqualFold(file.Sha1, digest) {
		return nil, domain.ErrDirectLinkSHA1NotFound
	}
	if source.PickCode != "" && source.PickCode != file.PickCode {
		return nil, domain.ErrDirectLinkSHA1Ambiguous
	}
	if source.FilePath != "" && file.Name != "" && path.Base(source.FilePath) != file.Name {
		return nil, domain.ErrDirectLinkSHA1Ambiguous
	}
	return file, nil
}
