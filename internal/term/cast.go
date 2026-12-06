package term

import (
	"encoding/json"
	"fmt"
	"io"
	"time"
)

// castWriter 输出 asciinema v2 格式：首行 header，之后每行一个 ["o", 秒, "数据"] 事件。
// 只记录服务端输出，不记录键盘输入，避免把 su 密码等敏感输入写进录像。
type castWriter struct {
	w     io.Writer
	start time.Time
}

func newCastWriter(w io.Writer, width, height int) *castWriter {
	header := map[string]any{
		"version":   2,
		"width":     width,
		"height":    height,
		"timestamp": time.Now().Unix(),
		"env":       map[string]string{"SHELL": "/bin/sh", "TERM": "xterm-256color"},
	}
	b, _ := json.Marshal(header)
	_, _ = fmt.Fprintf(w, "%s\n", b)
	return &castWriter{w: w, start: time.Now()}
}

func (c *castWriter) Write(p []byte) (int, error) {
	event := []any{"o", time.Since(c.start).Seconds(), string(p)}
	b, err := json.Marshal(event)
	if err != nil {
		return 0, err
	}
	if _, err := fmt.Fprintf(c.w, "%s\n", b); err != nil {
		return 0, err
	}
	return len(p), nil
}
