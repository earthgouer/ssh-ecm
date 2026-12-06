// Package progress 在文件传输时输出进度与速率。
package progress

import (
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

// Meter 实现 io.Writer：把写入的字节数计入进度，并按固定间隔刷新一行状态。
// 用法：io.Copy(dst, io.TeeReader(src, meter))，不需要改动拷贝逻辑。
type Meter struct {
	out   io.Writer
	label string
	total int64
	tty   bool
	now   func() time.Time
	every time.Duration

	mu    sync.Mutex
	start time.Time
	last  time.Time
	n     int64
}

// New 创建进度输出。total<=0 表示大小未知，只显示已传输量与速率。
// tty 为真时用  原地刷新；否则只在结束时打印一行摘要。
func New(out io.Writer, label string, total int64, tty bool) *Meter {
	now := time.Now
	t := now()
	return &Meter{
		out:   out,
		label: label,
		total: total,
		tty:   tty,
		now:   now,
		every: 200 * time.Millisecond,
		start: t,
		last:  t,
	}
}

// Write 记录已传输字节数；到刷新间隔时输出当前进度。
func (m *Meter) Write(p []byte) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.n += int64(len(p))
	if m.tty && m.now().Sub(m.last) >= m.every {
		m.last = m.now()
		fmt.Fprint(m.out, m.line(false))
	}
	return len(p), nil
}

// Finish 结束进度：TTY 下补一个换行，非 TTY 下打印一行摘要。
func (m *Meter) Finish() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.tty {
		fmt.Fprintln(m.out, m.line(true))
		return
	}
	fmt.Fprintln(m.out, m.summary())
}

// Abort 在传输失败时收尾，避免进度行与错误信息粘在一起。
func (m *Meter) Abort() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.tty {
		fmt.Fprintln(m.out)
	}
}

func (m *Meter) line(final bool) string {
	elapsed := m.elapsed()
	var b strings.Builder
	b.WriteString("\r")
	b.WriteString(m.label)
	b.WriteString("  ")
	if m.total > 0 {
		pct := m.n * 100 / m.total
		if pct > 100 {
			pct = 100
		}
		fmt.Fprintf(&b, "%s/%s  %d%%  ", HumanBytes(m.n), HumanBytes(m.total), pct)
	} else {
		fmt.Fprintf(&b, "%s  ", HumanBytes(m.n))
	}
	b.WriteString(HumanRate(m.n, elapsed))
	if !final && m.total > 0 && m.n < m.total && elapsed > 0 {
		rate := float64(m.n) / elapsed.Seconds()
		if rate > 0 {
			remain := time.Duration(float64(m.total-m.n) / rate * float64(time.Second))
			fmt.Fprintf(&b, "  剩 %s", HumanDuration(remain))
		}
	}
	return b.String()
}

func (m *Meter) summary() string {
	return fmt.Sprintf("%s 完成：%s，用时 %s（%s）",
		m.label, HumanBytes(m.n), HumanDuration(m.elapsed()), HumanRate(m.n, m.elapsed()))
}

func (m *Meter) elapsed() time.Duration {
	d := m.now().Sub(m.start)
	if d < 0 {
		return 0
	}
	return d
}

// HumanBytes 按 1024 进制格式化字节数，例如 2.0 KiB。
func HumanBytes(n int64) string {
	if n < 0 {
		n = 0
	}
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	v := float64(n)
	for _, unit := range []string{"KiB", "MiB", "GiB", "TiB", "PiB"} {
		v /= 1024
		if v < 1024 {
			return fmt.Sprintf("%.1f %s", v, unit)
		}
	}
	return fmt.Sprintf("%.1f EiB", v/1024)
}

// HumanRate 返回平均速率，例如 3.4 MiB/s。
func HumanRate(n int64, d time.Duration) string {
	if d <= 0 || n <= 0 {
		return "0 B/s"
	}
	rate := float64(n) / d.Seconds()
	return HumanBytes(int64(rate)) + "/s"
}

// HumanDuration 返回易读的时长：1.2s / 1:05。
func HumanDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	sec := int64(d / time.Second)
	return fmt.Sprintf("%d:%02d", sec/60, sec%60)
}
