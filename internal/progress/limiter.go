package progress

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// ParseSize 解析 5K / 2M / 1G 形式的大小；纯数字按字节。0 表示不限速。
func ParseSize(s string) (int64, error) {
	s = strings.TrimSpace(strings.ToUpper(s))
	if s == "" {
		return 0, nil
	}
	mult := int64(1)
	switch {
	case strings.HasSuffix(s, "K") || strings.HasSuffix(s, "KB"):
		mult = 1024
		s = strings.TrimSuffix(strings.TrimSuffix(s, "B"), "K")
	case strings.HasSuffix(s, "M") || strings.HasSuffix(s, "MB"):
		mult = 1024 * 1024
		s = strings.TrimSuffix(strings.TrimSuffix(s, "B"), "M")
	case strings.HasSuffix(s, "G") || strings.HasSuffix(s, "GB"):
		mult = 1024 * 1024 * 1024
		s = strings.TrimSuffix(strings.TrimSuffix(s, "B"), "G")
	case strings.HasSuffix(s, "B"):
		s = strings.TrimSuffix(s, "B")
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || v < 0 {
		return 0, fmt.Errorf("大小格式错误 %q（示例：500K、2M）", s)
	}
	return int64(v * float64(mult)), nil
}

// Limiter 是读侧令牌桶限速：按累计字节数计算应耗时并补齐睡眠。
// bps <= 0 时直通。
type Limiter struct {
	r     io.Reader
	bps   int64
	start time.Time
	n     int64
}

func NewLimiter(r io.Reader, bytesPerSecond int64) io.Reader {
	if bytesPerSecond <= 0 {
		return r
	}
	return &Limiter{r: r, bps: bytesPerSecond, start: time.Now()}
}

func (l *Limiter) Read(p []byte) (int, error) {
	n, err := l.r.Read(p)
	l.n += int64(n)
	if n > 0 && l.bps > 0 {
		want := time.Duration(float64(l.n) / float64(l.bps) * float64(time.Second))
		if sleep := want - time.Since(l.start); sleep > 0 {
			time.Sleep(sleep)
		}
	}
	return n, err
}
