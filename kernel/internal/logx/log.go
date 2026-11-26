// Package logx 实现 §6.1 ② 日志初始化：stderr 人读 + state/logs/octd.jsonl
// 轮转（5×10MB JSONL）。诊断码检索依赖 JSONL 结构化字段（§5.8）。
package logx

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	jsonlMaxSize = 10 * 1024 * 1024 // 单文件 10MB
	jsonlKeep    = 5                // 保留 5 份（octd.jsonl + 4 个历史）
)

// Logger 是 octd 的双通道日志：stderr 人读 + JSONL 结构化（§6.1 ②）。
type Logger struct {
	mu    sync.Mutex
	human *log.Logger
	jsonl *jsonlWriter
}

type jsonlWriter struct {
	dir  string
	cur  *os.File
	size int64
	mu   sync.Mutex
}

type jsonlEntry struct {
	TS     string         `json:"ts"`
	Level  string         `json:"level"`
	Msg    string         `json:"msg"`
	Fields map[string]any `json:"fields,omitempty"`
}

// New 创建双通道日志。dir 为空时仅输出 stderr（开发态兜底）。
func New(dir string) (*Logger, error) {
	l := &Logger{human: log.New(os.Stderr, "", log.LstdFlags)}
	if dir == "" {
		return l, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("logx: 创建日志目录 %s: %w", dir, err)
	}
	jw := &jsonlWriter{dir: dir}
	if err := jw.openCurrent(); err != nil {
		return nil, err
	}
	l.jsonl = jw
	return l, nil
}

// Close 关闭 JSONL 文件。
func (l *Logger) Close() {
	if l.jsonl == nil {
		return
	}
	l.jsonl.mu.Lock()
	defer l.jsonl.mu.Unlock()
	if l.jsonl.cur != nil {
		_ = l.jsonl.cur.Close()
		l.jsonl.cur = nil
	}
}

func (l *Logger) logf(level, format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	msg := fmt.Sprintf(format, args...)
	l.human.Printf("[%s] %s", level, msg)
	if l.jsonl != nil {
		l.jsonl.write(jsonlEntry{
			TS:    time.Now().Format(time.RFC3339Nano),
			Level: level,
			Msg:   msg,
		})
	}
}

func (l *Logger) logfFields(level, format string, fields map[string]any, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	msg := fmt.Sprintf(format, args...)
	l.human.Printf("[%s] %s", level, msg)
	if l.jsonl != nil {
		l.jsonl.write(jsonlEntry{
			TS:     time.Now().Format(time.RFC3339Nano),
			Level:  level,
			Msg:    msg,
			Fields: fields,
		})
	}
}

// Infof/Warnf/Errorf 人读 + JSONL。
func (l *Logger) Infof(format string, args ...any)  { l.logf("info", format, args...) }
func (l *Logger) Warnf(format string, args ...any)  { l.logf("warn", format, args...) }
func (l *Logger) Errorf(format string, args ...any) { l.logf("error", format, args...) }

// InfoFields 带结构化字段的 info（诊断码检索用，§5.8）。
func (l *Logger) InfoFields(fields map[string]any, format string, args ...any) {
	l.logfFields("info", format, fields, args...)
}

// WarnFields 带结构化字段的 warn。
func (l *Logger) WarnFields(fields map[string]any, format string, args ...any) {
	l.logfFields("warn", format, fields, args...)
}

// openCurrent 打开（或新建）当前 JSONL 文件。
func (jw *jsonlWriter) openCurrent() error {
	f, err := os.OpenFile(filepath.Join(jw.dir, "octd.jsonl"),
		os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("logx: 打开 octd.jsonl: %w", err)
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return err
	}
	jw.cur, jw.size = f, st.Size()
	return nil
}

// write 写一条 JSONL 并做 5×10MB 轮转（§6.1 ②）。
func (jw *jsonlWriter) write(e jsonlEntry) {
	jw.mu.Lock()
	defer jw.mu.Unlock()
	if jw.cur == nil {
		return
	}
	b, err := json.Marshal(e)
	if err != nil {
		return
	}
	b = append(b, '\n')
	if jw.size+int64(len(b)) > jsonlMaxSize {
		jw.rotate()
	}
	n, err := jw.cur.Write(b)
	jw.size += int64(n)
	if err != nil {
		// 磁盘满等场景：日志尽力而为，不阻塞内核。
		return
	}
}

// rotate 轮转：octd.jsonl → octd.1.jsonl → … → octd.4.jsonl（最旧丢弃）。
func (jw *jsonlWriter) rotate() {
	_ = jw.cur.Close()
	jw.cur = nil
	_ = os.Remove(filepath.Join(jw.dir, fmt.Sprintf("octd.%d.jsonl", jsonlKeep-1)))
	for i := jsonlKeep - 1; i >= 1; i-- {
		src := filepath.Join(jw.dir, fmt.Sprintf("octd.%d.jsonl", i))
		dst := filepath.Join(jw.dir, fmt.Sprintf("octd.%d.jsonl", i+1))
		_ = os.Rename(src, dst)
	}
	_ = os.Rename(filepath.Join(jw.dir, "octd.jsonl"),
		filepath.Join(jw.dir, "octd.1.jsonl"))
	_ = jw.openCurrent()
}

// Write 实现 io.Writer（按 info 级写入，仅人读通道）。
func (l *Logger) Write(p []byte) (int, error) {
	l.logf("info", "%s", string(p))
	return len(p), nil
}

// 确保接口满足。
var _ io.Writer = (*Logger)(nil)
