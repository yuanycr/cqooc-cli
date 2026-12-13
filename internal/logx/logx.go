// Package logx 提供带时间戳与账号前缀的日志，同时输出到控制台和日志文件。
//
// 输出格式与 yatori 对齐：
//
//	[2026-12-10 00:00:36] [cqooc][17754923285] 【课程】【章节】【课件】 >>> 提交状态：true 观看时间：30/30 观看进度：100.00%
package logx

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Logger 同时写控制台与日志文件。
//
// 每次运行生成一个独立文件：logs/cqooc-20261213-233645.log，
// 不会把多次运行的输出混在一起。
type Logger struct {
	mu      sync.Mutex
	dir     string
	name    string
	file    *os.File
	account string
}

// New 创建日志器；dir 不存在会自动创建。
//
// 文件名在创建时就定下，带到秒的时间戳，所以每次运行都是新文件。
func New(dir string) *Logger {
	l := &Logger{dir: dir}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		l.dir = "" // 建不了目录就只写控制台
		return l
	}
	// 同一秒内重启会命中同名文件，建时就把序号定下，
	// 这样 Path() 打印的路径和实际写入的文件一致。
	base := "cqooc-" + time.Now().Format("20060102-150405")
	name := base + ".log"
	for i := 1; i < 100; i++ {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			break
		}
		name = fmt.Sprintf("%s-%d.log", base, i)
	}
	l.name = name
	return l
}

// SetAccount 设置 [账号] 前缀，登录成功后调用。
func (l *Logger) SetAccount(account string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.account = account
}

// Path 返回今天的日志文件路径（可能为空）。
func (l *Logger) Path() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.dir == "" {
		return ""
	}
	return filepath.Join(l.dir, l.name)
}

// Close 关闭文件句柄。
func (l *Logger) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		_ = l.file.Close()
		l.file = nil
	}
}

func (l *Logger) ensureFile() {
	if l.dir == "" || l.file != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(l.dir, l.name),
		os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err == nil {
		l.file = f
	}
}

func (l *Logger) write(level, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	line := fmt.Sprintf("[%s] ", time.Now().Format("2006-01-02 15:04:05"))
	line += "[cqooc]"
	if l.account != "" {
		line += "[" + l.account + "]"
	}
	if level != "" {
		line += " [" + level + "]"
	}
	line += " " + msg

	l.mu.Lock()
	defer l.mu.Unlock()
	fmt.Fprintln(os.Stdout, line)
	l.ensureFile()
	if l.file != nil {
		fmt.Fprintln(l.file, line)
	}
}

// Infof 普通信息。
func (l *Logger) Infof(format string, args ...any) { l.write("", format, args...) }

// Warnf 警告。
func (l *Logger) Warnf(format string, args ...any) { l.write("警告", format, args...) }

// Errorf 错误。
func (l *Logger) Errorf(format string, args ...any) { l.write("错误", format, args...) }
