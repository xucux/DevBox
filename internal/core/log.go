package core

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// 日志文件保留天数。
const logKeepDays = 7

// Logger 包住 slog，并持有日志文件句柄。
type Logger struct {
	*slog.Logger
	file *os.File
}

// NewLogger 创建按天分文件的日志：logs/devbox-YYYYMMDD.log，保留 7 天。
// 文件打不开时回落到标准错误，保证程序不因日志失败而无法启动。
func NewLogger(p Paths, level string) *Logger {
	lvl := parseLevel(level)
	opts := &slog.HandlerOptions{Level: lvl}

	path := filepath.Join(p.Logs, "devbox-"+time.Now().Format("20060102")+".log")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return &Logger{Logger: slog.New(slog.NewTextHandler(os.Stderr, opts))}
	}
	pruneLogs(p.Logs)

	return &Logger{
		Logger: slog.New(slog.NewTextHandler(file, opts)),
		file:   file,
	}
}

// Close 关闭日志文件；未打开文件时是空操作。
func (l *Logger) Close() error {
	if l == nil || l.file == nil {
		return nil
	}
	return l.file.Close()
}

// Writer 暴露底层写入目标，便于把框架自身的诊断接进来。
func (l *Logger) Writer() io.Writer {
	if l == nil || l.file == nil {
		return os.Stderr
	}
	return l.file
}

func parseLevel(raw string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	}
	return slog.LevelInfo
}

// pruneLogs 删除超过保留期的历史日志，失败不影响启动。
func pruneLogs(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := time.Now().AddDate(0, 0, -logKeepDays)
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, "devbox-") || !strings.HasSuffix(name, ".log") {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		// 清理失败不阻塞启动：文件可能被其它实例占用。
		_ = os.Remove(filepath.Join(dir, name))
	}
}
