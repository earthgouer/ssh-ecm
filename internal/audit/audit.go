// Package audit 把登录、传输与转发事件写入本地 JSONL 审计日志。
// 只记录连接元数据，密码与 token 永不入库。
package audit

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Event 是一次审计事件。任何字段都不应包含密码或 token。
type Event struct {
	Action string // login/exec/get/put/rm/sync/forward
	Target string // 用户输入的目标/别名
	IP     string
	Port   int
	Jump   string
	Detail string // 额外说明：命令、路径、监听地址等
	OK     bool
	Bytes  int64
	Err    string
}

// Logger 串行追加 JSONL。path 为空时所有方法都是 no-op。
type Logger struct {
	path string
	mu   sync.Mutex
}

// New 创建日志器；path 支持 ~ 展开，目录不存在会自动创建（0700）。
func New(path string) *Logger {
	path = expandHome(path)
	if path == "" {
		return &Logger{}
	}
	return &Logger{path: path}
}

func (l *Logger) Enabled() bool { return l != nil && l.path != "" }

// Log 追加一条事件；写失败不会影响主流程，只返回错误供调用方决定是否提示。
func (l *Logger) Log(ev Event) error {
	if l == nil || l.path == "" {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	if dir := filepath.Dir(l.path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("创建审计目录失败：%w", err)
		}
	}
	rec := map[string]any{
		"time":   time.Now().UTC().Format(time.RFC3339Nano),
		"action": ev.Action,
		"target": ev.Target,
		"ok":     ev.OK,
	}
	if ev.IP != "" {
		rec["ip"] = ev.IP
	}
	if ev.Port > 0 {
		rec["port"] = ev.Port
	}
	if ev.Jump != "" {
		rec["jump"] = ev.Jump
	}
	if ev.Detail != "" {
		rec["detail"] = ev.Detail
	}
	if ev.Bytes > 0 {
		rec["bytes"] = ev.Bytes
	}
	if ev.Err != "" {
		rec["error"] = ev.Err
	}
	line, _ := json.Marshal(rec) // 字段都是字符串/数字/布尔，不会失败
	f, err := os.OpenFile(l.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("打开审计日志失败：%w", err)
	}
	defer f.Close()
	_ = f.Chmod(0o600)
	if _, err := f.Write(append(line, '\n')); err != nil {
		return fmt.Errorf("写入审计日志失败：%w", err)
	}
	return nil
}

func expandHome(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || p[0] != '~' {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	if p == "~" {
		return home
	}
	if len(p) > 1 && p[1] == '/' {
		return filepath.Join(home, p[2:])
	}
	return p
}
