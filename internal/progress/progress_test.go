package progress

import (
	"bytes"
	"math"
	"strings"
	"testing"
	"time"
)

func newTestMeter(out *bytes.Buffer, total int64) (*Meter, *time.Time) {
	now := time.Unix(1700000000, 0)
	m := &Meter{
		out:   out,
		label: "下载 /tmp/a",
		total: total,
		now:   func() time.Time { return now },
		every: time.Second,
		start: now,
		last:  now,
	}
	return m, &now
}

func TestHumanBytes(t *testing.T) {
	cases := []struct {
		in   int64
		want string
	}{
		{0, "0 B"},
		{1023, "1023 B"},
		{1024, "1.0 KiB"},
		{1536, "1.5 KiB"},
		{5 * 1024 * 1024, "5.0 MiB"},
		{3 * 1024 * 1024 * 1024, "3.0 GiB"},
		{-1, "0 B"},
	}
	for _, tc := range cases {
		if got := HumanBytes(tc.in); got != tc.want {
			t.Errorf("HumanBytes(%d) = %q，期望 %q", tc.in, got, tc.want)
		}
	}
}

func TestHumanRate(t *testing.T) {
	if got := HumanRate(0, time.Second); got != "0 B/s" {
		t.Errorf("零字节速率应为 0 B/s，实际 %q", got)
	}
	if got := HumanRate(100, 0); got != "0 B/s" {
		t.Errorf("零时长速率应为 0 B/s，实际 %q", got)
	}
	if got := HumanRate(2048, time.Second); got != "2.0 KiB/s" {
		t.Errorf("速率格式错误：%q", got)
	}
}

func TestHumanDuration(t *testing.T) {
	cases := []struct {
		in   time.Duration
		want string
	}{
		{0, "0.0s"},
		{500 * time.Millisecond, "0.5s"},
		{1500 * time.Millisecond, "1.5s"},
		{65 * time.Second, "1:05"},
		{-time.Second, "0.0s"},
	}
	for _, tc := range cases {
		if got := HumanDuration(tc.in); got != tc.want {
			t.Errorf("HumanDuration(%v) = %q，期望 %q", tc.in, got, tc.want)
		}
	}
}

func TestNewStartsWithRealClock(t *testing.T) {
	var buf bytes.Buffer
	m := New(&buf, "上传 x", 1024, false)
	if m.total != 1024 || m.label != "上传 x" || m.tty {
		t.Fatalf("New 参数未生效：%+v", m)
	}
	if m.every <= 0 || m.start.IsZero() {
		t.Fatalf("New 应初始化刷新间隔与起始时间：%+v", m)
	}
	m.Write(make([]byte, 1024))
	m.Finish()
	if !strings.Contains(buf.String(), "完成") {
		t.Errorf("Finish 应输出摘要，实际 %q", buf.String())
	}
}

func TestMeterPctCappedAndNegativeElapsed(t *testing.T) {
	var buf bytes.Buffer
	m, now := newTestMeter(&buf, 100)
	m.tty = true
	m.every = 0
	m.Write(make([]byte, 200))
	m.Finish()
	if !strings.Contains(buf.String(), "100%") {
		t.Errorf("超过总量应封顶 100%%，实际 %q", buf.String())
	}

	var b2 bytes.Buffer
	m2, now2 := newTestMeter(&b2, 100)
	m2.tty = true
	m2.every = 0
	*now2 = now2.Add(-time.Second) // 时钟回拨
	m2.Write(make([]byte, 10))
	m2.Finish()
	if !strings.Contains(b2.String(), "0 B/s") {
		t.Errorf("负时长速率应为 0，实际 %q", b2.String())
	}
	_ = now
}

func TestHumanBytesMaxInt(t *testing.T) {
	if got := HumanBytes(math.MaxInt64); got != "8.0 EiB" {
		t.Errorf("最大 int64 应格式化到 EiB，实际 %q", got)
	}
}

func TestMeterNonTTYPrintsSummaryOnly(t *testing.T) {
	var buf bytes.Buffer
	m, now := newTestMeter(&buf, 2048)

	if _, err := m.Write(make([]byte, 1024)); err != nil {
		t.Fatal(err)
	}
	if buf.Len() != 0 {
		t.Fatalf("非 TTY 传输中不应输出，实际 %q", buf.String())
	}
	*now = now.Add(time.Second)
	if _, err := m.Write(make([]byte, 1024)); err != nil {
		t.Fatal(err)
	}
	m.Finish()

	out := buf.String()
	for _, want := range []string{"下载 /tmp/a 完成：2.0 KiB", "用时 1.0s", "2.0 KiB/s"} {
		if !strings.Contains(out, want) {
			t.Errorf("摘要应含 %q，实际 %q", want, out)
		}
	}
}

func TestMeterTTYRefreshesAndFinishes(t *testing.T) {
	var buf bytes.Buffer
	m, now := newTestMeter(&buf, 1024)
	m.tty = true

	m.Write(make([]byte, 512)) // 未到刷新间隔
	if buf.Len() != 0 {
		t.Fatalf("未到间隔不应刷新，实际 %q", buf.String())
	}

	*now = now.Add(time.Second)
	m.Write(make([]byte, 256))
	first := buf.String()
	for _, want := range []string{"\r下载 /tmp/a", "768 B/1.0 KiB", "75%", "剩"} {
		if !strings.Contains(first, want) {
			t.Errorf("进度行应含 %q，实际 %q", want, first)
		}
	}

	*now = now.Add(time.Second)
	m.Write(make([]byte, 256))
	m.Finish()
	out := buf.String()
	if !strings.Contains(out, "100%") {
		t.Errorf("结束时进度应到 100%%，实际 %q", out)
	}
	if !strings.HasSuffix(out, "\n") {
		t.Errorf("TTY 结束应补换行，实际 %q", out)
	}
}

func TestMeterUnknownTotal(t *testing.T) {
	var buf bytes.Buffer
	m, now := newTestMeter(&buf, 0)
	m.tty = true

	m.Write(make([]byte, 1024))
	*now = now.Add(time.Second)
	m.Write(make([]byte, 1024))
	out := buf.String()
	if !strings.Contains(out, "2.0 KiB") || strings.Contains(out, "100%") {
		t.Errorf("未知大小不应显示百分比，实际 %q", out)
	}
	m.Finish()
}

func TestMeterAbortAndNoETAOnFinish(t *testing.T) {
	var buf bytes.Buffer
	m, _ := newTestMeter(&buf, 1024)
	m.tty = true
	m.Write(make([]byte, 1024))
	m.Abort()
	if buf.String() != "\n" {
		t.Errorf("Abort 只应补一个换行，实际 %q", buf.String())
	}

	var b2 bytes.Buffer
	m2, _ := newTestMeter(&b2, 0)
	m2.tty = false
	m2.Abort()
	if b2.Len() != 0 {
		t.Errorf("非 TTY Abort 不应输出，实际 %q", b2.String())
	}
}
