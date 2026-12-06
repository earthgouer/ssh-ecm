package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSplitArgs(t *testing.T) {
	cases := []struct {
		line string
		want []string
	}{
		{"ls -l /tmp", []string{"ls", "-l", "/tmp"}},
		{"  put   ./a   /tmp/a  ", []string{"put", "./a", "/tmp/a"}},
		{"get \"a b.txt\" \"c d.txt\"", []string{"get", "a b.txt", "c d.txt"}},
		{"rm 'my file'", []string{"rm", "my file"}},
		{"cd a\\ b", []string{"cd", "a b"}},
		{"echo \"it's ok\"", []string{"echo", "it's ok"}},
		{"", nil},
		{"   ", nil},
	}
	for _, tc := range cases {
		got, err := splitArgs(tc.line)
		if err != nil {
			t.Fatalf("splitArgs(%q) 出错：%v", tc.line, err)
		}
		if strings.Join(got, "|") != strings.Join(tc.want, "|") {
			t.Errorf("splitArgs(%q) = %v，期望 %v", tc.line, got, tc.want)
		}
	}

	if _, err := splitArgs("get \"unclosed"); err == nil || !strings.Contains(err.Error(), "引号没有闭合") {
		t.Fatalf("引号未闭合应报错，实际 %v", err)
	}
}

func TestSplitFlags(t *testing.T) {
	flags, pos, err := splitFlags([]string{"-l", "/tmp", "-l"}, map[string]bool{"-l": true})
	if err != nil {
		t.Fatal(err)
	}
	if !flags["-l"] || strings.Join(pos, "|") != "/tmp" {
		t.Errorf("flag 解析错误：%v, %v", flags, pos)
	}

	flags, pos, err = splitFlags([]string{"-f", "--", "-l", "x"}, map[string]bool{"-f": true})
	if err != nil {
		t.Fatal(err)
	}
	if !flags["-f"] || strings.Join(pos, "|") != "-l|x" {
		t.Errorf("-- 之后的参数应原样保留：%v, %v", flags, pos)
	}

	if _, _, err := splitFlags([]string{"-x"}, map[string]bool{"-l": true}); err == nil {
		t.Fatalf("不支持的选项应报错")
	}

	_, pos, err = splitFlags([]string{"-"}, map[string]bool{})
	if err != nil || strings.Join(pos, "|") != "-" {
		t.Errorf("单独的 - 应按位置参数处理：%v, %v", pos, err)
	}
}

func TestSftpShellPaths(t *testing.T) {
	local := t.TempDir()
	sh := &sftpShell{home: "/home/u", remoteDir: "/var/www", localDir: local}

	remoteCases := []struct{ in, want string }{
		{"", "/var/www"},
		{".", "/var/www"},
		{"~", "/home/u"},
		{"~/logs", "/home/u/logs"},
		{"..", "/var"},
		{"/etc", "/etc"},
		{"a/b", "/var/www/a/b"},
		{"./x/../y", "/var/www/y"},
	}
	for _, tc := range remoteCases {
		if got := sh.remotePath(tc.in); got != tc.want {
			t.Errorf("remotePath(%q) = %q，期望 %q", tc.in, got, tc.want)
		}
	}

	if got := sh.localPath(""); got != local {
		t.Errorf("空本地路径应返回当前本地目录，实际 %q", got)
	}
	if got := sh.localPath("sub"); got != filepath.Join(local, "sub") {
		t.Errorf("相对本地路径应拼到本地当前目录，实际 %q", got)
	}
	if got := sh.localPath("/tmp/x"); got != "/tmp/x" {
		t.Errorf("绝对本地路径应保持，实际 %q", got)
	}
	home, _ := os.UserHomeDir()
	if got := sh.localPath("~/x"); got != filepath.Join(home, "x") {
		t.Errorf("本地 ~ 应展开，实际 %q", got)
	}
	if got := sh.localPath("~"); got != home {
		t.Errorf("本地 ~ 应展开为家目录，实际 %q", got)
	}
}

func TestParseFileMode(t *testing.T) {
	cases := []struct {
		in      string
		want    os.FileMode
		wantErr bool
	}{
		{"644", 0o644, false},
		{"0755", 0o755, false},
		{"600", 0o600, false},
		{"abc", 0, true},
		{"999", 0, true},
		{"0", 0, true},
		{"77777", 0, true},
	}
	for _, tc := range cases {
		got, err := parseFileMode(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("parseFileMode(%q) 应报错", tc.in)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("parseFileMode(%q) = %v, %v，期望 %v", tc.in, got, err, tc.want)
		}
	}
}

func TestSftpShellUnknownCommand(t *testing.T) {
	var out, errOut strings.Builder
	sh := &sftpShell{out: &out, errOut: &errOut, remoteDir: "/"}
	quit, err := sh.exec([]string{"nope"})
	if quit || err == nil || !strings.Contains(err.Error(), "未知命令") {
		t.Fatalf("未知命令应报错，实际 quit=%v err=%v", quit, err)
	}
	quit, err = sh.exec([]string{"help"})
	if quit || err != nil || !strings.Contains(out.String(), "get [-r]") {
		t.Fatalf("help 应输出命令列表，实际 quit=%v err=%v out=%q", quit, err, out.String())
	}
	quit, err = sh.exec([]string{"EXIT"})
	if !quit || err != nil {
		t.Fatalf("EXIT 应结束会话，实际 quit=%v err=%v", quit, err)
	}
}
