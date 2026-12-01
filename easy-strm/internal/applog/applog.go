package applog

import (
	"easy-strm/internal/config"
	pkglogger "easy-strm/internal/pkg/logger"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// 定义日志级别
type LogLevel int

const (
	DEBUG LogLevel = iota
	INFO
	WARN
	ERROR
)

// Logger 日志记录器
type Logger struct {
	outputType string
	logDir     string
	keepDays   atomic.Int64
	infoFile   io.Closer
	debugFile  io.Closer
}

// rollingFile 按日期滚动写入 {prefix}_YYYY-MM-DD.log。
// 旧实现只在启动时计算一次文件名，长期运行的容器会把所有日志写进同一天的文件，
// 也导致系统日志页面看不到当天的 debug 文件。
type rollingFile struct {
	mu     sync.Mutex
	dir    string
	prefix string
	date   string
	file   *os.File
}

func newRollingFile(dir, prefix string) (*rollingFile, error) {
	writer := &rollingFile{dir: dir, prefix: prefix}
	if err := writer.rotate(time.Now().Format("2006-01-02")); err != nil {
		return nil, err
	}
	return writer, nil
}

func (writer *rollingFile) rotate(date string) error {
	file, err := os.OpenFile(filepath.Join(writer.dir, fmt.Sprintf("%s_%s.log", writer.prefix, date)), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	if writer.file != nil {
		_ = writer.file.Close()
	}
	writer.file = file
	writer.date = date
	return nil
}

func (writer *rollingFile) Write(p []byte) (int, error) {
	writer.mu.Lock()
	defer writer.mu.Unlock()
	if date := time.Now().Format("2006-01-02"); date != writer.date {
		if err := writer.rotate(date); err != nil {
			return 0, err
		}
	}
	return writer.file.Write(p)
}

func (writer *rollingFile) Close() error {
	writer.mu.Lock()
	defer writer.mu.Unlock()
	if writer.file == nil {
		return nil
	}
	err := writer.file.Close()
	writer.file = nil
	return err
}

var logger *Logger

// Init 初始化日志系统（文件按日期滚动；服务层 pkg/logger 共用同一输出与级别）。
func Init(config *config.Config) {
	currentLevel := INFO
	// 设置日志级别
	switch strings.ToUpper(config.Log.LogLevel) {
	case "DEBUG":
		currentLevel = DEBUG
	case "INFO":
		currentLevel = INFO
	case "WARN":
		currentLevel = WARN
	case "ERROR":
		currentLevel = ERROR
	default:
		currentLevel = INFO
	}

	var debugOutput, infoOutput, warnOutput, errorOutput io.Writer

	// 获取日志目录
	logDir := config.Log.LogDir
	if logDir == "" {
		logDir = "logs"
	}

	// 获取保留天数
	keepDays := config.Log.KeepDays
	if keepDays <= 0 {
		keepDays = 7
	}

	// 始终创建日志文件输出（拆分为INFO和DEBUG两个文件）
	infoFileOutput, infoFile, debugFileOutput, debugFile, err := setupFileOutput(logDir)
	if err != nil {
		pkglogger.WithContext(nil, "startup").Log(pkglogger.ERROR, "日志文件初始化失败，使用控制台输出", nil, err)
	}

	// 文件写入始终开启（系统日志页面依赖这些文件）；DEBUG 是否落到标准输出由输出模式决定。
	if infoFileOutput != nil && debugFileOutput != nil {
		// info 文件：INFO 及以上，适合日常查看；
		// debug 文件：全部级别的完整时间线（含 INFO/WARN/ERROR），排查问题时只看这一个文件即可。
		infoOutput = io.MultiWriter(os.Stdout, infoFileOutput, debugFileOutput)
		warnOutput = io.MultiWriter(os.Stdout, infoFileOutput, debugFileOutput)
		errorOutput = io.MultiWriter(os.Stderr, infoFileOutput, debugFileOutput)
		if config.Log.OutputType == "console" {
			debugOutput = io.MultiWriter(os.Stdout, debugFileOutput)
		} else {
			// 文件模式：DEBUG 只落 debug 文件，避免把容器标准输出刷爆。
			debugOutput = debugFileOutput
		}
	} else {
		debugOutput = os.Stdout
		infoOutput = os.Stdout
		warnOutput = os.Stdout
		errorOutput = os.Stderr
	}

	// 创建日志记录器
	logger = &Logger{
		outputType: config.Log.OutputType,
		logDir:     logDir,
		infoFile:   infoFile,
		debugFile:  debugFile,
	}
	logger.keepDays.Store(int64(keepDays))

	// 服务层与主程序共用输出文件和级别，避免系统日志页面遗漏识别等业务日志。
	pkglogger.SetOutputs(debugOutput, infoOutput, warnOutput, errorOutput)
	pkglogger.SetLevel(pkglogger.Level(currentLevel))
	pkglogger.SetFormat(os.Getenv("LOG_FORMAT"))
	log.SetFlags(0)
	log.SetOutput(pkglogger.Writer("stdlib"))

	// 清理旧日志
	go func() {
		if err := CleanOldLogs(logDir, keepDays); err != nil {
			pkglogger.WithContext(nil, "logger").Log(pkglogger.WARN, "旧日志清理未完全成功", nil, err)
		}
	}()

	// 启动定时清理任务（每小时检查一次）
	// 周期清理由统一调度管理。
}

// setupFileOutput 设置日志文件输出（拆分为INFO和DEBUG两个文件，按日期滚动）
func setupFileOutput(logDir string) (io.Writer, io.Closer, io.Writer, io.Closer, error) {
	// 创建日志目录
	if err := os.MkdirAll(logDir, 0755); err != nil {
		return nil, nil, nil, nil, err
	}

	// INFO日志文件（包含INFO、WARN、ERROR级别）
	infoFile, err := newRollingFile(logDir, "info")
	if err != nil {
		return nil, nil, nil, nil, err
	}

	// DEBUG日志文件（全部级别的完整时间线）
	debugFile, err := newRollingFile(logDir, "debug")
	if err != nil {
		_ = infoFile.Close()
		return nil, nil, nil, nil, err
	}

	return infoFile, infoFile, debugFile, debugFile, nil
}

// cleanOldLogs 清理旧日志
func CleanOldLogs(logDir string, keepDays int) error {
	var firstErr error
	// 获取当前时间
	now := time.Now()

	// 计算过期时间
	expireTime := now.AddDate(0, 0, -keepDays)

	// 遍历日志目录，匹配info_*.log和debug_*.log
	patterns := []string{"info_*.log", "debug_*.log"}

	for _, pattern := range patterns {
		files, err := filepath.Glob(filepath.Join(logDir, pattern))
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			pkglogger.WithContext(nil, "logger").Log(pkglogger.WARN, "日志匹配失败", pkglogger.Fields{"pattern": pattern}, err)
			continue
		}

		// 删除超过保留天数的日志文件
		for _, file := range files {
			// 获取文件信息
			info, err := os.Stat(file)
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				pkglogger.WithContext(nil, "logger").Log(pkglogger.WARN, "日志属性读取失败", nil, err)
				continue
			}

			// 检查文件是否过期
			if info.ModTime().Before(expireTime) {
				if err := os.Remove(file); err != nil {
					if firstErr == nil {
						firstErr = err
					}
					pkglogger.WithContext(nil, "logger").Log(pkglogger.WARN, "过期日志删除失败", nil, err)
				} else {
					pkglogger.WithContext(nil, "logger").Log(pkglogger.INFO, "过期日志已删除", nil, nil)
				}
			}
		}
	}
	return firstErr
}

// Dir 返回日志目录；未初始化时为空。
func Dir() string {
	if logger == nil {
		return ""
	}
	return logger.logDir
}

// Initialized 报告 Init 是否已执行。
func Initialized() bool { return logger != nil }

// KeepDays 返回当前日志保留天数；未初始化时为 0。
func KeepDays() int {
	if logger == nil {
		return 0
	}
	return int(logger.keepDays.Load())
}

// SetKeepDays 更新日志保留天数（系统日志页修改配置后调用）。
func SetKeepDays(days int) {
	if logger != nil {
		logger.keepDays.Store(int64(days))
	}
}
