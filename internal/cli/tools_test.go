package cli

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/ecm/ssh-ecm/internal/config"
)

func TestParseLsArgs(t *testing.T) {
	opt, pos, err := parseLsArgs([]string{"-lh", "--sort=size", "--reverse", "/tmp"})
	if err != nil {
		t.Fatal(err)
	}
	if !opt.long || !opt.human || !opt.reverse || opt.sortBy != "size" || strings.Join(pos, "|") != "/tmp" {
		t.Errorf("组合参数解析错误：%+v, %v", opt, pos)
	}

	opt, pos, err = parseLsArgs([]string{"--sort", "time", "-r", "a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	if opt.sortBy != "time" || !opt.reverse || strings.Join(pos, "|") != "a|b" {
		t.Errorf("--sort 分离参数解析错误：%+v, %v", opt, pos)
	}

	if _, _, err := parseLsArgs([]string{"--sort"}); err == nil {
		t.Errorf("--sort 缺参数应报错")
	}
	if _, _, err := parseLsArgs([]string{"-x"}); err == nil {
		t.Errorf("未知短选项应报错")
	}

	opt, pos, err = parseLsArgs([]string{"--", "-l"})
	if err != nil || opt.long || strings.Join(pos, "|") != "-l" {
		t.Errorf("-- 之后应按路径处理：%+v, %v, %v", opt, pos, err)
	}
}

type sortInfo struct {
	name string
	size int64
	mod  time.Time
}

func (s sortInfo) Name() string       { return s.name }
func (s sortInfo) Size() int64        { return s.size }
func (s sortInfo) ModTime() time.Time { return s.mod }
func (s sortInfo) IsDir() bool        { return false }
func (s sortInfo) Sys() any           { return nil }
func (s sortInfo) Mode() os.FileMode  { return 0o644 }

func TestSortEntries(t *testing.T) {
	now := time.Now()
	infos := []os.FileInfo{
		sortInfo{"b", 20, now},
		sortInfo{"a", 10, now.Add(-time.Hour)},
		sortInfo{"c", 30, now.Add(time.Hour)},
	}
	sortEntries(infos, lsOptions{sortBy: "name"})
	if infos[0].Name() != "a" || infos[2].Name() != "c" {
		t.Errorf("按名字排序错误：%v", names(infos))
	}
	sortEntries(infos, lsOptions{sortBy: "size"})
	if infos[0].Size() != 10 || infos[2].Size() != 30 {
		t.Errorf("按大小排序错误：%v", infos)
	}
	sortEntries(infos, lsOptions{sortBy: "time", reverse: true})
	if !infos[0].ModTime().After(infos[1].ModTime()) {
		t.Errorf("按时间反序错误：%v", infos)
	}
}

func names(infos []os.FileInfo) []string {
	var out []string
	for _, i := range infos {
		out = append(out, i.Name())
	}
	return out
}

func TestHasGlob(t *testing.T) {
	for _, s := range []string{"*.log", "a?", "[ab]"} {
		if !hasGlob(s) {
			t.Errorf("%q 应识别为通配符", s)
		}
	}
	for _, s := range []string{"a.log", "/tmp/x"} {
		if hasGlob(s) {
			t.Errorf("%q 不应识别为通配符", s)
		}
	}
}

func TestShellQuote(t *testing.T) {
	got := shellQuote("/tmp/a b'c")
	want := "'/tmp/a b'\\''c'"
	if got != want {
		t.Errorf("shellQuote = %q，期望 %q", got, want)
	}
}

func TestTransferOptsFromFlags(t *testing.T) {
	opt, err := transferOptsFromFlags(true, true, true, 2, "5M", true, true, 4, false)
	if err != nil {
		t.Fatal(err)
	}
	if !opt.recursive || !opt.resume || !opt.dryRun || opt.retry != 2 ||
		opt.limit != 5*1024*1024 || !opt.preserve || !opt.checksum ||
		opt.concurrency != 4 || opt.atomic {
		t.Errorf("参数收敛错误：%+v", opt)
	}
	if _, err := transferOptsFromFlags(false, false, false, 0, "abc", false, false, 0, true); err == nil {
		t.Errorf("非法 limit 应报错")
	}
	if _, err := transferOptsFromFlags(false, false, false, -1, "", false, false, 0, true); err == nil {
		t.Errorf("负数 retry 应报错")
	}
}

func TestKnownHostsReadRemove(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(config.EnvConfigDir, dir)
	path := filepath.Join(dir, "known_hosts")

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	line := knownhosts.Line([]string{"[10.0.0.1]:2222", "10.0.0.1"}, signer.PublicKey())
	other := knownhosts.Line([]string{"10.0.0.2"}, signer.PublicKey())
	if err := os.WriteFile(path, []byte("# comment\n"+line+"\n"+other+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	entries, err := readKnownHosts()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || !strings.HasPrefix(entries[0].Fingerprint, "SHA256:") {
		t.Fatalf("指纹解析错误：%+v", entries)
	}

	n, err := removeKnownHost("10.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("应删除 1 条，实际 %d", n)
	}
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), ",10.0.0.1") || strings.HasSuffix(strings.TrimSpace(string(data)), "10.0.0.1") {
		t.Errorf("目标主机应被移除，剩余：%s", data)
	}
	if !strings.Contains(string(data), "[10.0.0.1]:2222") {
		t.Errorf("同行的其他主机应保留：%s", data)
	}

	if n, err := removeKnownHost("[10.0.0.1]:2222"); err != nil || n != 1 {
		t.Errorf("按 [host]:port 形式应能再删一条，实际 %d, %v", n, err)
	}
	if n, _ := removeKnownHost("nope"); n != 0 {
		t.Errorf("不存在的记录应返回 0，实际 %d", n)
	}
}
