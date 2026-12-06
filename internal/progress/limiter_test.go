package progress

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"time"
)

func TestParseSize(t *testing.T) {
	cases := []struct {
		in      string
		want    int64
		wantErr bool
	}{
		{"", 0, false},
		{"0", 0, false},
		{"512", 512, false},
		{"512B", 512, false},
		{"1K", 1024, false},
		{"2kb", 2048, false},
		{"1.5M", 1572864, false},
		{"2G", 2 * 1024 * 1024 * 1024, false},
		{"abc", 0, true},
		{"-1M", 0, true},
	}
	for _, tc := range cases {
		got, err := ParseSize(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("ParseSize(%q) 应报错", tc.in)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("ParseSize(%q) = %d, %v，期望 %d", tc.in, got, err, tc.want)
		}
	}
}

func TestLimiterPassThrough(t *testing.T) {
	data := []byte("hello")
	r := NewLimiter(bytes.NewReader(data), 0)
	if _, ok := r.(*bytes.Reader); !ok {
		t.Fatalf("限速 0 应原样返回 reader")
	}
	out, err := io.ReadAll(r)
	if err != nil || string(out) != "hello" {
		t.Fatalf("限速 0 应直通，实际 %q, %v", out, err)
	}
}

func TestLimiterSlowsDown(t *testing.T) {
	src := strings.NewReader(strings.Repeat("x", 200*1024))
	lim := NewLimiter(src, 400*1024) // 200K 至少 0.5s
	start := time.Now()
	out, err := io.ReadAll(lim)
	elapsed := time.Since(start)
	if err != nil || len(out) != 200*1024 {
		t.Fatalf("限速读取失败：%d, %v", len(out), err)
	}
	if elapsed < 400*time.Millisecond {
		t.Fatalf("限速未生效，用时 %v", elapsed)
	}
}
