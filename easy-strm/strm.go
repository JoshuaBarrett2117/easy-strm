package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// StrmGenerator 只保留目录清理；STRM 写入与清单对账统一走 service.SyncCloud115Strm（公共 STRM 模块）。
type StrmGenerator struct {
	OutputDir string
	Extension string
	ServerURL string
}

// CleanupStrmFiles 清理生成的STRM文件
func (sg *StrmGenerator) CleanupStrmFiles() error {
	outputDir := strings.TrimSpace(sg.OutputDir)
	if outputDir == "" {
		return fmt.Errorf("STRM输出目录不能为空")
	}
	if filepath.Clean(outputDir) == "." {
		return fmt.Errorf("STRM输出目录不能是当前工作目录")
	}

	absOutputDir, err := filepath.Abs(outputDir)
	if err != nil {
		return fmt.Errorf("解析STRM输出目录失败: %v", err)
	}
	volumeRoot := filepath.VolumeName(absOutputDir) + string(filepath.Separator)
	if filepath.Clean(absOutputDir) == filepath.Clean(volumeRoot) {
		return fmt.Errorf("STRM输出目录不能是磁盘根目录: %s", absOutputDir)
	}

	Debug("Cleaning up STRM files in: %s", absOutputDir)

	// 检查目录是否存在
	info, err := os.Stat(absOutputDir)
	if os.IsNotExist(err) {
		Info("Output directory %s does not exist, skipping cleanup", absOutputDir)
		return nil
	}
	if err != nil {
		return fmt.Errorf("读取STRM输出目录失败: %v", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("STRM输出路径不是目录: %s", absOutputDir)
	}

	// 仅删除目录内的全部内容，保留配置的目标目录本身。
	entries, err := os.ReadDir(absOutputDir)
	if err != nil {
		return fmt.Errorf("读取STRM输出目录内容失败: %v", err)
	}
	for _, entry := range entries {
		entryPath := filepath.Join(absOutputDir, entry.Name())
		if err := os.RemoveAll(entryPath); err != nil {
			Error("Failed to cleanup STRM path %s: %v", entryPath, err)
			return fmt.Errorf("清理STRM目录项%s失败: %v", entry.Name(), err)
		}
	}

	Info("STRM files cleanup completed successfully for directory: %s", absOutputDir)
	return nil
}

// NewStrmGeneratorWithServer 创建新的STRM文件生成器（带服务器URL）
func NewStrmGeneratorWithServer(outputDir, serverURL, extension string) *StrmGenerator {
	if extension == "" {
		extension = ".strm"
	}
	return &StrmGenerator{
		OutputDir: outputDir,
		ServerURL: serverURL,
		Extension: extension,
	}
}
