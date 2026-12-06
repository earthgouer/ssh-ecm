package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeInfo struct {
	name string
	dir  bool
}

func (f fakeInfo) Name() string       { return f.name }
func (f fakeInfo) Size() int64        { return 0 }
func (f fakeInfo) ModTime() time.Time { return time.Time{} }
func (f fakeInfo) IsDir() bool        { return f.dir }
func (f fakeInfo) Sys() any           { return nil }
func (f fakeInfo) Mode() os.FileMode {
	if f.dir {
		return os.ModeDir | 0o755
	}
	return 0o644
}

type fakeLister map[string][]os.FileInfo

func (f fakeLister) ReadDir(dir string) ([]os.FileInfo, error) {
	if e, ok := f[dir]; ok {
		return e, nil
	}
	return nil, os.ErrNotExist
}

func TestTokenAt(t *testing.T) {
	cases := []struct {
		line  string
		pos   int
		token string
		start int
	}{
		{"get /tmp/a", 10, "/tmp/a", 4},
		{"get", 3, "get", 0},
		{"get ", 4, "", 4},
		{"  ls  ", 6, "", 6},
		{"ls /tm", 6, "/tm", 3},
	}
	for _, tc := range cases {
		token, start := tokenAt([]rune(tc.line), tc.pos)
		if token != tc.token || start != tc.start {
			t.Errorf("tokenAt(%q,%d) = %q,%d，期望 %q,%d", tc.line, tc.pos, token, start, tc.token, tc.start)
		}
	}
}

func TestCommonPrefix(t *testing.T) {
	cases := []struct {
		items []string
		want  string
	}{
		{nil, ""},
		{[]string{"abc"}, "abc"},
		{[]string{"abc", "abd"}, "ab"},
		{[]string{"中文甲", "中文乙"}, "中文"},
		{[]string{"abc", "xyz"}, ""},
	}
	for _, tc := range cases {
		if got := commonPrefix(tc.items); got != tc.want {
			t.Errorf("commonPrefix(%v) = %q，期望 %q", tc.items, got, tc.want)
		}
	}
}

func TestCompletionKind(t *testing.T) {
	cases := []struct {
		cmd   string
		index int
		want  string
	}{
		{"ls", 1, "remote"},
		{"cd", 1, "remote"},
		{"lcd", 1, "local"},
		{"lls", 2, "local"},
		{"get", 1, "remote"},
		{"get", 2, "local"},
		{"put", 1, "local"},
		{"put", 2, "remote"},
		{"reget", 1, "remote"},
		{"reput", 2, "remote"},
		{"chmod", 1, ""},
		{"chmod", 2, "remote"},
		{"pwd", 1, ""},
		{"unknown", 1, ""},
	}
	for _, tc := range cases {
		if got := completionKind(tc.cmd, tc.index); got != tc.want {
			t.Errorf("completionKind(%q,%d) = %q，期望 %q", tc.cmd, tc.index, got, tc.want)
		}
	}
}

func TestCompletePath(t *testing.T) {
	lister := fakeLister{
		".":        {fakeInfo{"a.txt", false}, fakeInfo{"abc", true}, fakeInfo{".hidden", false}},
		"/tmp":     {fakeInfo{"a.txt", false}, fakeInfo{"abc", true}},
		"/tmp/abc": {fakeInfo{"inner.txt", false}},
	}
	identity := func(d string) string { return d }

	cases := []struct {
		token string
		want  []string
	}{
		{"a", []string{"a.txt", "abc/"}},
		{"/tmp/a", []string{"/tmp/a.txt", "/tmp/abc/"}},
		{"/tmp/", []string{"/tmp/a.txt", "/tmp/abc/"}},
		{".h", []string{".hidden"}},
		{"", []string{"a.txt", "abc/"}},
		{"/tmp/abc/", []string{"/tmp/abc/inner.txt"}},
		{"zz", nil},
		{"/missing/", nil},
	}
	for _, tc := range cases {
		got := completePath(lister.ReadDir, tc.token, filepath.Dir, filepath.Base, filepath.Join, identity)
		if strings.Join(got, "|") != strings.Join(tc.want, "|") {
			t.Errorf("completePath(%q) = %v，期望 %v", tc.token, got, tc.want)
		}
	}
}

func TestShellCompleteCommandsAndPaths(t *testing.T) {
	sh := &sftpShell{
		home:       "/home/u",
		remoteDir:  "/home/u",
		localDir:   t.TempDir(),
		remoteList: fakeLister{"/home/u": {fakeInfo{"logs", true}, fakeInfo{"notes.txt", false}}},
	}

	matches, start := sh.complete([]rune("pu"), 2)
	if start != 0 || strings.Join(matches, "|") != "put" {
		t.Errorf("命令补全错误：%v,%d", matches, start)
	}

	matches, start = sh.complete([]rune("ls lo"), 5)
	if start != 3 || strings.Join(matches, "|") != "logs/" {
		t.Errorf("远端相对路径补全错误：%v,%d", matches, start)
	}

	matches, start = sh.complete([]rune("ls ~/no"), 7)
	if start != 3 || strings.Join(matches, "|") != "~/notes.txt" {
		t.Errorf("远端 ~ 补全错误：%v,%d", matches, start)
	}

	matches, start = sh.complete([]rune("get -r lo"), 9)
	if start != 7 || strings.Join(matches, "|") != "logs/" {
		t.Errorf("带 flag 的远端补全错误：%v,%d", matches, start)
	}

	if matches, _ := sh.complete([]rune("chmod 64"), 8); len(matches) != 0 {
		t.Errorf("chmod 的模式参数不应补全，实际 %v", matches)
	}
}

func TestShellCompleteLocal(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "subdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	sh := &sftpShell{localDir: dir}

	matches, start := sh.complete([]rune("lcd "), 4)
	if start != 4 || strings.Join(matches, "|") != "a.txt|subdir/" {
		t.Errorf("本地目录补全错误：%v,%d", matches, start)
	}

	matches, _ = sh.complete([]rune("lcd a"), 5)
	if strings.Join(matches, "|") != "a.txt" {
		t.Errorf("本地前缀补全错误：%v", matches)
	}
}

func TestQuoteCandidates(t *testing.T) {
	got := quoteCandidates([]string{"plain", "with space", "dir/"}, "")
	if strings.Join(got, "|") != "plain|\"with space\"|dir/" {
		t.Errorf("含空格候选应加引号，实际 %v", got)
	}

	got = quoteCandidates([]string{"x"}, "'")
	if len(got) != 1 || got[0] != "'x'" {
		t.Errorf("应沿用已有引号，实际 %v", got)
	}

	if tok, q := stripQuote("\"a b"); tok != "a b" || q != "\"" {
		t.Errorf("stripQuote 双引号错误：%q,%q", tok, q)
	}
	if tok, q := stripQuote("'a"); tok != "a" || q != "'" {
		t.Errorf("stripQuote 单引号错误：%q,%q", tok, q)
	}
	if tok, q := stripQuote("plain"); tok != "plain" || q != "" {
		t.Errorf("stripQuote 无引号错误：%q,%q", tok, q)
	}
}
