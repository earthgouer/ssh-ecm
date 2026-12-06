package config

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

// captureStderr 临时接管 os.Stderr，返回 fn 期间输出的内容。
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("创建管道失败：%v", err)
	}
	os.Stderr = w
	defer func() { os.Stderr = old }()
	fn()
	if err := w.Close(); err != nil {
		t.Fatalf("关闭管道失败：%v", err)
	}
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("读取 stderr 失败：%v", err)
	}
	_ = r.Close()
	return string(out)
}

func TestDurationUnmarshalYAML(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		want    Duration
		wantErr bool
	}{
		{"字符串时长", "t: 500ms\n", Duration(500 * time.Millisecond), false},
		{"整数按秒", "t: 3\n", Duration(3 * time.Second), false},
		{"空字符串", "t: \"\"\n", 0, false},
		{"非法字符串", "t: abc\n", 0, true},
		{"列表不是时间", "t: [1]\n", 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var v struct {
				T Duration "yaml:\"t\""
			}
			err := yaml.Unmarshal([]byte(tc.body), &v)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("应当报错")
				}
				if !strings.Contains(err.Error(), "非法的时间格式") {
					t.Errorf("错误信息应说明时间格式，实际 %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("应当解析成功：%v", err)
			}
			if v.T != tc.want {
				t.Errorf("期望 %v，实际 %v", tc.want, v.T)
			}
		})
	}
}

func TestDurationUnmarshalBadIntNode(t *testing.T) {
	// 直接构造带 !!int tag 的非法节点，覆盖解码失败的防御分支。
	n := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: "not-a-number", Line: 4}
	var d Duration
	err := d.UnmarshalYAML(n)
	if err == nil || !strings.Contains(err.Error(), "第 4 行") {
		t.Fatalf("非法整数节点应报错并带行号，实际 %v", err)
	}
}

func TestTimeoutDuration(t *testing.T) {
	if got := (APIConfig{}).TimeoutDuration(); got != 5*time.Second {
		t.Errorf("未配置应为 5s，实际 %v", got)
	}
	if got := (APIConfig{Timeout: Duration(2 * time.Second)}).TimeoutDuration(); got != 2*time.Second {
		t.Errorf("应返回配置值，实际 %v", got)
	}
}

func TestAPIValidateTemplateAndExprErrors(t *testing.T) {
	badTpl := "bad $" + "{meta.x"
	cases := []struct {
		name string
		api  APIConfig
		want string
	}{
		{"request.body 模板错误", APIConfig{Request: RequestConfig{Body: badTpl}}, "api.request.body"},
		{"request.query 模板错误", APIConfig{Request: RequestConfig{Query: map[string]string{"id": badTpl}}}, "api.request.query.id"},
		{"request.headers 模板错误", APIConfig{Request: RequestConfig{Headers: map[string]string{"X": badTpl}}}, "api.request.headers.X"},
		{"success.path 表达式错误", APIConfig{Success: SuccessConfig{Path: "data."}}, "api.success.path"},
		{"error_message 表达式错误", APIConfig{ErrorMessage: "data."}, "api.error_message"},
		{"info.value 为空", APIConfig{Info: InfoConfig{Rows: []InfoRowConfig{{Label: "X"}}}}, "缺少 value 表达式"},
		{"info.value 表达式错误", APIConfig{Info: InfoConfig{Rows: []InfoRowConfig{{Label: "X", Value: "data."}}}}, "api.info.rows[0].value"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.api.validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("期望错误含 %q，实际 %v", tc.want, err)
			}
		})
	}
}

func TestConfigValidateWithoutLineIndex(t *testing.T) {
	c := &Config{Jumps: map[string]JumpConfig{"bastion": {Port: 22}}}
	err := c.validate("config.yaml", nil)
	if err == nil {
		t.Fatalf("缺少 host 应当报错")
	}
	if got, want := err.Error(), "配置 config.yaml：jumps.bastion 缺少 host"; !strings.Contains(got, want) {
		t.Errorf("没有行号时应使用简洁格式，期望含 %q，实际 %s", want, got)
	}
}

func TestConfigDirAndPaths(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	t.Setenv(EnvConfigDir, "~/cfg")
	if got := ConfigDir(); got != filepath.Join(home, "cfg") {
		t.Errorf("配置目录里的 ~ 应展开，实际 %q", got)
	}

	t.Setenv(EnvConfigDir, "  ")
	if got := ConfigDir(); got != filepath.Join(home, ".config", "ssh-ecm") {
		t.Errorf("空环境变量应回退到默认目录，实际 %q", got)
	}
	if got := ConfigPath(); got != filepath.Join(ConfigDir(), "config.yaml") {
		t.Errorf("ConfigPath 错误：%q", got)
	}
	if got := ServersPath(); got != filepath.Join(ConfigDir(), "servers.csv") {
		t.Errorf("ServersPath 错误：%q", got)
	}
	if got := KnownHostsPath(); got != filepath.Join(ConfigDir(), "known_hosts") {
		t.Errorf("KnownHostsPath 错误：%q", got)
	}

	t.Setenv("HOME", "")
	if got := ConfigDir(); got != filepath.Join(".", ".config", "ssh-ecm") {
		t.Errorf("拿不到家目录时应退化为当前目录，实际 %q", got)
	}
}

func TestExpandHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	cases := []struct{ in, want string }{
		{"", ""},
		{"/abs/x", "/abs/x"},
		{"~", home},
		{"~/a/b", filepath.Join(home, "a", "b")},
		{"~user/x", "~user/x"},
	}
	for _, tc := range cases {
		if got := expandHome(tc.in); got != tc.want {
			t.Errorf("expandHome(%q) = %q，期望 %q", tc.in, got, tc.want)
		}
	}

	t.Setenv("HOME", "")
	for _, in := range []string{"~", "~/x"} {
		if got := expandHome(in); got != in {
			t.Errorf("拿不到家目录时应原样返回 %q，实际 %q", in, got)
		}
	}
}

func TestCurrentUser(t *testing.T) {
	cases := []struct {
		name string
		user string
		log  string
		home string
		want string
	}{
		{"USER 优先", "alice", "bob", "/home/bob", "alice"},
		{"USER 为空用 LOGNAME", "", "bob", "/home/bob", "bob"},
		{"都为空用家目录名", "", "", "/home/carol", "carol"},
		{"都拿不到用 root", "", "", "", "root"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("USER", tc.user)
			t.Setenv("LOGNAME", tc.log)
			t.Setenv("HOME", tc.home)
			if got := CurrentUser(); got != tc.want {
				t.Errorf("期望 %q，实际 %q", tc.want, got)
			}
		})
	}
}

func TestEnsureDirAndServersFile(t *testing.T) {
	t.Run("正常创建目录与文件", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "cfg")
		t.Setenv(EnvConfigDir, dir)
		if err := EnsureDir(); err != nil {
			t.Fatalf("创建目录失败：%v", err)
		}
		info, err := os.Stat(dir)
		if err != nil || info.Mode().Perm() != 0o700 {
			t.Fatalf("目录权限应为 0700，实际 %v, %v", info, err)
		}
		if err := EnsureDir(); err != nil {
			t.Fatalf("重复调用应成功：%v", err)
		}
		if err := EnsureServersFile(); err != nil {
			t.Fatalf("创建 servers.csv 失败：%v", err)
		}
		if err := EnsureServersFile(); err != nil {
			t.Fatalf("重复调用应成功：%v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "servers.csv")); err != nil {
			t.Fatalf("servers.csv 应存在：%v", err)
		}
	})

	t.Run("目录创建失败", func(t *testing.T) {
		base := filepath.Join(t.TempDir(), "plain")
		if err := os.WriteFile(base, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv(EnvConfigDir, filepath.Join(base, "cfg"))
		if err := EnsureDir(); err == nil || !strings.Contains(err.Error(), "创建配置目录") {
			t.Fatalf("期望创建目录失败，实际 %v", err)
		}
		if err := EnsureServersFile(); err == nil || !strings.Contains(err.Error(), "创建配置目录") {
			t.Fatalf("EnsureServersFile 应透传目录错误，实际 %v", err)
		}
	})
}

func TestEnsureFileBranches(t *testing.T) {
	dir := t.TempDir()

	existing := filepath.Join(dir, "exists.txt")
	if err := os.WriteFile(existing, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ensureFile(existing, "new"); err != nil {
		t.Fatalf("已存在的文件不应报错：%v", err)
	}
	if data, _ := os.ReadFile(existing); string(data) != "keep" {
		t.Errorf("已存在的文件不应被覆盖，实际 %q", data)
	}

	if err := ensureFile(filepath.Join(dir, "new.txt"), "hello"); err != nil {
		t.Fatalf("创建文件失败：%v", err)
	}

	base := filepath.Join(dir, "plain")
	if err := os.WriteFile(base, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ensureFile(filepath.Join(base, "x.txt"), "x"); err == nil || !strings.Contains(err.Error(), "检查文件") {
		t.Fatalf("父路径是文件时应报检查失败，实际 %v", err)
	}
	if err := ensureFile(filepath.Join(dir, "missing", "x.txt"), "x"); err == nil || !strings.Contains(err.Error(), "创建文件") {
		t.Fatalf("父目录不存在时应报创建失败，实际 %v", err)
	}
}

func TestLoadEnsureServersFileError(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(EnvConfigDir, dir)
	// servers.csv 指向一个不存在的目录，写模板时失败，Load 应原样返回错误。
	if err := os.Symlink(filepath.Join(dir, "nope", "servers.csv"), filepath.Join(dir, "servers.csv")); err != nil {
		t.Fatalf("创建符号链接失败：%v", err)
	}
	if _, err := Load(""); err == nil || !strings.Contains(err.Error(), "创建文件") {
		t.Fatalf("期望 servers.csv 创建失败，实际 %v", err)
	}
}

func TestLoadServersIntoAndLoadServers(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(EnvConfigDir, dir)

	if entries, err := LoadServers(filepath.Join(dir, "none.csv")); err != nil || entries != nil {
		t.Fatalf("文件不存在应返回空列表，实际 %v, %v", entries, err)
	}

	bad := filepath.Join(dir, "dir.csv")
	if err := os.Mkdir(bad, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadServers(bad); err == nil || !strings.Contains(err.Error(), "读取") {
		t.Fatalf("读取目录应报错，实际 %v", err)
	}

	good := filepath.Join(dir, "servers.csv")
	if err := os.WriteFile(good, []byte("alias,target\nweb1,1.2.3.4\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := &Config{}
	if err := c.LoadServersInto(); err != nil {
		t.Fatalf("加载 servers.csv 失败：%v", err)
	}
	if len(c.Servers) != 1 || c.Servers[0].Alias != "web1" {
		t.Fatalf("加载结果错误：%+v", c.Servers)
	}

	// 换成目录后应报错
	if err := os.Remove(good); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(good, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := c.LoadServersInto(); err == nil {
		t.Fatalf("servers.csv 是目录时应报错")
	}
}

func TestResolveTargetBranches(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USER", "tester")

	cfg := &Config{
		Jumps: map[string]JumpConfig{
			"bastion": {Host: "1.1.1.1"},
			"noport":  {Host: "2.2.2.2", Port: 2222, User: "ops", Key: "~/k"},
		},
		Aliases: map[string]AliasConfig{
			"alias1": {Target: "web-01", Port: 2200, SuUser: "-", Jump: "bastion", Note: "备注"},
			"alias2": {Target: "1.2.3.4", Jump: "-", NoJump: true},
		},
		Servers: []ServerEntry{
			{Alias: "web1", Target: "10.1.1.1", Port: 22, SuUser: "app", Jump: "bastion", Note: "清单", Line: 7},
			{Alias: "db1", Target: "10.1.1.2"},
			{Alias: "broken", Target: "10.1.1.3", Jump: "nope"},
		},
	}

	if _, _, err := cfg.ResolveTarget("   "); err == nil || !strings.Contains(err.Error(), "目标不能为空") {
		t.Fatalf("空目标应报错，实际 %v", err)
	}

	tg, jump, err := cfg.ResolveTarget("web1")
	if err != nil {
		t.Fatalf("解析 web1 失败：%v", err)
	}
	if tg.IDOrIP != "10.1.1.1" || tg.Port != 22 || !tg.PortExplicit || tg.SuUser != "app" || tg.Note != "清单" {
		t.Errorf("清单条目解析错误：%+v", tg)
	}
	if !strings.Contains(tg.Source, "第 7 行") {
		t.Errorf("来源应带行号，实际 %q", tg.Source)
	}
	if jump == nil || jump.Name != "bastion" || jump.Port != 22 || jump.User != "tester" {
		t.Errorf("跳板解析错误：%+v", jump)
	}

	tg, jump, err = cfg.ResolveTarget("alias1")
	if err != nil {
		t.Fatalf("解析 alias1 失败：%v", err)
	}
	if tg.IDOrIP != "web-01" || tg.Port != 2200 || tg.SuUser != "" || tg.JumpAlias != "bastion" {
		t.Errorf("aliases 条目解析错误：%+v", tg)
	}
	if tg.Source != "config.yaml 的 aliases 段" || jump == nil {
		t.Errorf("aliases 来源/跳板错误：%+v, %+v", tg, jump)
	}

	tg, jump, err = cfg.ResolveTarget("alias2")
	if err != nil {
		t.Fatalf("解析 alias2 失败：%v", err)
	}
	if !tg.NoJump || tg.JumpAlias != "" || jump != nil {
		t.Errorf("jump 写 - 应直连：%+v, %+v", tg, jump)
	}

	tg, jump, err = cfg.ResolveTarget("128.1.2.3")
	if err != nil {
		t.Fatalf("解析裸 IP 失败：%v", err)
	}
	if tg.IDOrIP != "128.1.2.3" || !tg.NoJump || jump != nil || tg.Source != "命令行参数" {
		t.Errorf("裸 IP 应直连：%+v, %+v", tg, jump)
	}

	if _, _, err := cfg.ResolveTarget("broken"); err == nil || !strings.Contains(err.Error(), "找不到跳板机") {
		t.Fatalf("引用未定义跳板应报错，实际 %v", err)
	}

	if j, err := cfg.ResolveJump("  "); err != nil || j != nil {
		t.Errorf("空跳板别名应直连，实际 %+v, %v", j, err)
	}
	j, err := cfg.ResolveJump("noport")
	if err != nil {
		t.Fatalf("解析 noport 失败：%v", err)
	}
	if j.Port != 2222 || j.User != "ops" || j.Key != filepath.Join(home, "k") {
		t.Errorf("跳板默认值/路径展开错误：%+v", j)
	}
	if _, err := cfg.ResolveJump("missing"); err == nil || !strings.Contains(err.Error(), "找不到跳板机") {
		t.Fatalf("未定义跳板应报错，实际 %v", err)
	}
}

func TestNormalizeDashAndTagsText(t *testing.T) {
	if got := normalizeDash(" - "); got != "" {
		t.Errorf(" - 应归一化为空，实际 %q", got)
	}
	if got := normalizeDash(" keep "); got != "keep" {
		t.Errorf("应去掉首尾空格，实际 %q", got)
	}
	e := ServerEntry{Tags: []string{"prod", "web"}}
	if got := e.TagsText(); got != "prod;web" {
		t.Errorf("TagsText 应为 prod;web，实际 %q", got)
	}
}

func TestWarnLoosePerm(t *testing.T) {
	dir := t.TempDir()

	loose := filepath.Join(dir, "loose.yaml")
	if err := os.WriteFile(loose, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := captureStderr(t, func() { warnLoosePerm(loose) })
	if !strings.Contains(out, "警告") || !strings.Contains(out, "chmod 600") {
		t.Errorf("权限过宽应告警，实际 %q", out)
	}

	tight := filepath.Join(dir, "tight.yaml")
	if err := os.WriteFile(tight, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := captureStderr(t, func() { warnLoosePerm(tight) }); out != "" {
		t.Errorf("0600 不应告警，实际 %q", out)
	}

	if out := captureStderr(t, func() { warnLoosePerm(filepath.Join(dir, "none.yaml")) }); out != "" {
		t.Errorf("文件不存在不应告警，实际 %q", out)
	}
}

func TestParseServersEdgeCases(t *testing.T) {
	t.Run("BOM 与空白文件", func(t *testing.T) {
		entries, err := parseServers([]byte("\xef\xbb\xbfalias,target\nweb1,1.2.3.4\n"), "s.csv")
		if err != nil || len(entries) != 1 {
			t.Fatalf("BOM 应被忽略，实际 %+v, %v", entries, err)
		}
		if entries, err := parseServers([]byte("  \n\t\n"), "s.csv"); err != nil || entries != nil {
			t.Fatalf("空白文件应返回空列表，实际 %+v, %v", entries, err)
		}
	})

	t.Run("只有注释", func(t *testing.T) {
		entries, err := parseServers([]byte("# 只有注释\n# 第二行\n"), "s.csv")
		if err != nil || entries != nil {
			t.Fatalf("只有注释应返回空列表，实际 %+v, %v", entries, err)
		}
	})

	t.Run("表头引号不闭合", func(t *testing.T) {
		_, err := parseServers([]byte("\"alias,target\nweb1,1.2.3.4\n"), "s.csv")
		if err == nil || !strings.Contains(err.Error(), "表头解析失败") {
			t.Fatalf("表头格式错误应报错，实际 %v", err)
		}
	})

	t.Run("数据行引号不闭合", func(t *testing.T) {
		_, err := parseServers([]byte("alias,target\n\"web1,1.2.3.4\n"), "s.csv")
		if err == nil || !strings.Contains(err.Error(), "s.csv") {
			t.Fatalf("数据行格式错误应报错，实际 %v", err)
		}
	})

	t.Run("别名重复以后者为准", func(t *testing.T) {
		data := []byte("alias,target,port\nweb1,1.0.0.1,22\nweb1,1.0.0.2,2222\n")
		var entries []ServerEntry
		var err error
		out := captureStderr(t, func() { entries, err = parseServers(data, "s.csv") })
		if err != nil {
			t.Fatalf("解析失败：%v", err)
		}
		if len(entries) != 1 || entries[0].Port != 2222 {
			t.Fatalf("重复别名应保留后者，实际 %+v", entries)
		}
		if !strings.Contains(out, "重复") {
			t.Errorf("重复别名应告警，实际 %q", out)
		}
	})

	t.Run("空表头列与缺失可选列", func(t *testing.T) {
		entries, err := parseServers([]byte("alias,target,,port\nweb1,1.2.3.4,,22\n"), "s.csv")
		if err != nil {
			t.Fatalf("解析失败：%v", err)
		}
		if len(entries) != 1 || entries[0].Port != 22 {
			t.Fatalf("空表头列应被跳过，实际 %+v", entries)
		}

		entries, err = parseServers([]byte("alias,target\nweb1,1.2.3.4\n"), "s.csv")
		if err != nil || len(entries) != 1 || entries[0].Port != 0 {
			t.Fatalf("缺失可选列应按零值处理，实际 %+v, %v", entries, err)
		}
	})

	t.Run("空白标签与空行", func(t *testing.T) {
		entries, err := parseServers([]byte("alias,target,tags\n , , \nweb1,1.2.3.4,prod; ;web\n"), "s.csv")
		if err != nil || len(entries) != 1 {
			t.Fatalf("解析失败：%v", err)
		}
		if got := strings.Join(entries[0].Tags, "|"); got != "prod|web" {
			t.Errorf("空白标签应被忽略，实际 %q", got)
		}
	})
}

func TestCanonicalColumn(t *testing.T) {
	cases := map[string]string{
		"alias": "alias", "Alias": "alias", "别名": "alias", "名称": "alias", "name": "alias",
		"target": "target", "IP": "target", "ecm-id": "target", "host": "target", "地址": "target",
		"su": "su", "su_user": "su", "su用户": "su", "切换用户": "su",
		"jump": "jump", "bastion": "jump", "跳板": "jump", "跳板机": "jump",
		"port": "port", "端口": "port",
		"note": "note", "desc": "note", "description": "note", "备注": "note", "说明": "note",
		"tag": "tags", "tags": "tags", "标签": "tags",
		"prot": "",
	}
	for in, want := range cases {
		if got := canonicalColumn(in); got != want {
			t.Errorf("canonicalColumn(%q) = %q，期望 %q", in, got, want)
		}
	}
}

func TestDetectDelimiter(t *testing.T) {
	cases := []struct {
		data string
		want rune
	}{
		{"alias,target\n", ','},
		{"alias;target\n", ';'},
		{"alias\ttarget\n", '\t'},
		{"# 注释\n\nalias;target\n", ';'},
		{"\"a,b\";c\n", ';'},
		{"# 只有注释\n", ','},
	}
	for _, tc := range cases {
		if got := detectDelimiter([]byte(tc.data)); got != tc.want {
			t.Errorf("detectDelimiter(%q) = %q，期望 %q", tc.data, got, tc.want)
		}
	}
}

func TestRowEmpty(t *testing.T) {
	if !rowEmpty([]string{"", "  "}) {
		t.Errorf("全空行应判为空")
	}
	if rowEmpty([]string{"", "x"}) {
		t.Errorf("有内容不应判为空")
	}
}

func TestDecodeStrictEmptyDocument(t *testing.T) {
	cfg, lines, err := decodeStrict("x.yaml", []byte("---\n"))
	if err != nil {
		t.Fatalf("空文档应能解码：%v", err)
	}
	if cfg == nil {
		t.Fatalf("空文档应返回非 nil 配置")
	}
	if lines != nil {
		t.Logf("空文档返回了行号索引（非致命）：%+v", lines)
	}
}

func TestResolveNodeNil(t *testing.T) {
	if got := resolveNode(nil); got != nil {
		t.Errorf("nil 节点应返回 nil，实际 %+v", got)
	}
}
