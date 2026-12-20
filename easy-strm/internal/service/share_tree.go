package service

import (
	"context"
	"database/sql"
	"easy-strm/internal/domain"
	"errors"
	"fmt"
	"strings"
)

// ErrShareTreeNotFound 分享或文件不存在（控制器映射为 404）。
var ErrShareTreeNotFound = errors.New("分享或文件不存在")

// ErrShareTreeInvalid 目录树参数无效（控制器映射为 400）。
var ErrShareTreeInvalid = errors.New("目录参数无效")

// normalizeShareTreePath 把目录路径规范为分享内相对路径：统一 "/" 分隔，去掉首尾与重复斜杠；
// 含 "." / ".." 段视为无效。空串表示根目录。
func normalizeShareTreePath(raw string) (string, error) {
	raw = strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	parts := make([]string, 0, 8)
	for _, part := range strings.Split(raw, "/") {
		if part == "" {
			continue
		}
		if part == "." || part == ".." {
			return "", ErrShareTreeInvalid
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, "/"), nil
}

// buildShareTreeAncestors 返回从根往下依次展开到 dir（含 dir 本身）所需的目录路径；根目录返回空切片。
func buildShareTreeAncestors(dir string) []string {
	out := []string{}
	if dir == "" {
		return out
	}
	parts := strings.Split(dir, "/")
	for i := range parts {
		out = append(out, strings.Join(parts[:i+1], "/"))
	}
	return out
}

// splitShareFilePath 拆出文件所在目录与文件名；无目录时 dir 为空。
func splitShareFilePath(path string) (dir, name string) {
	path = strings.TrimLeft(path, "/")
	if i := strings.LastIndex(path, "/"); i >= 0 {
		return path[:i], path[i+1:]
	}
	return "", path
}

func shareTreePrefix(dir string) string {
	if dir == "" {
		return ""
	}
	return dir + "/"
}

func (s *ShareRecordService) ensureShareTreeRecord(ctx context.Context, shareID int) error {
	if shareID < 1 {
		return ErrShareTreeInvalid
	}
	exists, err := s.dao.ShareRecordExists(ctx, shareID)
	if err != nil {
		return err
	}
	if !exists {
		return ErrShareTreeNotFound
	}
	return nil
}

// ListShareTree 返回分享某一层目录：全部子目录（含递归文件数、大小）与按页的直接文件。
// limit 须在 1..ShareTreeMaxFileLimit 之间（控制器缺省传默认页大小），offset 不得为负。
func (s *ShareRecordService) ListShareTree(ctx context.Context, q domain.ShareTreeQuery) (domain.ShareTreePage, error) {
	if q.Offset < 0 || q.Limit < 1 || q.Limit > domain.ShareTreeMaxFileLimit {
		return domain.ShareTreePage{}, ErrShareTreeInvalid
	}
	dir, err := normalizeShareTreePath(q.Path)
	if err != nil {
		return domain.ShareTreePage{}, err
	}
	if err = s.ensureShareTreeRecord(ctx, q.ShareID); err != nil {
		return domain.ShareTreePage{}, err
	}
	page, err := s.dao.ListShareTree(ctx, q.ShareID, shareTreePrefix(dir), q.Offset, q.Limit, domain.ShareTreeMaxDirs)
	if err != nil {
		return page, fmt.Errorf("读取分享目录失败: %w", err)
	}
	page.Path = dir
	return page, nil
}

// RevealShareTree 计算定位目标需要展开的目录链。fileID>0 时定位文件（并给出它在目录中的下标），
// 否则定位 path 指向的目录。
func (s *ShareRecordService) RevealShareTree(ctx context.Context, shareID, fileID int, path string) (domain.ShareTreeReveal, error) {
	out := domain.ShareTreeReveal{ShareID: shareID, Ancestors: []string{}}
	if fileID < 0 {
		return out, ErrShareTreeInvalid
	}
	if err := s.ensureShareTreeRecord(ctx, shareID); err != nil {
		return out, err
	}
	if fileID == 0 {
		dir, err := normalizeShareTreePath(path)
		if err != nil {
			return out, err
		}
		out.Dir, out.Ancestors = dir, buildShareTreeAncestors(dir)
		return out, nil
	}
	filePath, err := s.dao.GetShareFilePath(ctx, shareID, fileID)
	if errors.Is(err, sql.ErrNoRows) {
		return out, ErrShareTreeNotFound
	}
	if err != nil {
		return out, fmt.Errorf("读取分享文件失败: %w", err)
	}
	dir, name := splitShareFilePath(filePath)
	index, err := s.dao.ShareTreeFileIndex(ctx, shareID, shareTreePrefix(dir), name, fileID)
	if err != nil {
		return out, fmt.Errorf("定位分享文件失败: %w", err)
	}
	out.Dir, out.Ancestors, out.FileID, out.FilePath, out.FileIndex = dir, buildShareTreeAncestors(dir), fileID, filePath, index
	return out, nil
}
