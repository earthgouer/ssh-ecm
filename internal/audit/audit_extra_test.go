package audit

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExpandHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	cases := []struct{ in, want string }{
		{"", ""},
		{"/abs/x", "/abs/x"},
		{"~", home},
		{"~/a.jsonl", filepath.Join(home, "a.jsonl")},
		{"~user/x", "~user/x"},
	}
	for _, tc := range cases {
		if got := expandHome(tc.in); got != tc.want {
			t.Errorf("expandHome(%q) = %q，期望 %q", tc.in, got, tc.want)
		}
	}

	t.Setenv("HOME", "")
	if got := expandHome("~/x"); got != "~/x" {
		t.Errorf("拿不到家目录时应原样返回，实际 %q", got)
	}
}

func TestLogPathErrors(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "plain")
	if err := os.WriteFile(base, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := New(filepath.Join(base, "audit.jsonl")).Log(Event{Action: "x"}); err == nil {
		t.Errorf("目录创建失败应报错")
	}
	if err := New(dir).Log(Event{Action: "x"}); err == nil {
		t.Errorf("目标是目录时应报打开失败")
	}
	// /dev/full 写入必失败，用来覆盖写错误分支（仅 Linux）。
	if _, err := os.Stat("/dev/full"); err == nil {
		if err := New("/dev/full").Log(Event{Action: "x"}); err == nil {
			t.Errorf("写入失败应报错")
		}
	}
}
