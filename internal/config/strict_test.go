package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

// writeTempConfig 把 body 写到临时配置目录的 config.yaml，并把 SSH_ECM_CONFIG_DIR 指过去。
func writeTempConfig(t *testing.T, body string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv(EnvConfigDir, dir)
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(body), 0o600); err != nil {
		t.Fatalf("写配置失败：%v", err)
	}
}

func TestLoadStrictRejectsBadConfig(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		want    []string
		notWant []string
	}{
		{
			name: "顶层字段拼写错误",
			body: "aip:\n  url: http://x\n",
			want: []string{"顶层不认识的字段", "是不是想写 \"api\""},
		},
		{
			name: "api 字段拼写错误带行号与建议",
			body: "api:\n  url: http://x\n  tokken_env: ECM_TOKEN\n",
			want: []string{"第 3 行", "api 段不认识的字段", "是不是想写 \"token_env\""},
		},
		{
			name: "request 字段拼写错误",
			body: "api:\n  url: http://x\n  request:\n    methd: GET\n",
			want: []string{"第 4 行", "api.request 段", "是不是想写 \"method\""},
		},
		{
			name: "extract 字段拼写错误",
			body: "api:\n  url: http://x\n  extract:\n    ips: data.ip\n",
			want: []string{"api.extract 段", "是不是想写 \"ip\""},
		},
		{
			name: "info 行字段拼写错误",
			body: "api:\n  url: http://x\n  info:\n    rows:\n      - {lable: 别名, value: meta.alias}\n",
			want: []string{"api.info.rows 里的一行", "是不是想写 \"label\""},
		},
		{
			name: "defaults 字段拼写错误",
			body: "defaults:\n  posts: 22\n",
			want: []string{"defaults 段", "是不是想写 \"port\""},
		},
		{
			name: "jumps 字段拼写错误",
			body: "jumps:\n  bastion:\n    host: 1.2.3.4\n    prot: 22\n",
			want: []string{"jumps 段里的一台跳板机", "是不是想写 \"port\""},
		},
		{
			name: "aliases 字段拼写错误",
			body: "aliases:\n  web1:\n    target: 1.2.3.4\n    prot: 22\n",
			want: []string{"aliases 段里的一个别名", "是不是想写 \"port\""},
		},
		{
			name:    "未知字段差太远不瞎猜",
			body:    "api:\n  url: http://x\n  zzzzzzzzzz: 1\n",
			want:    []string{"第 3 行", "api 段不认识的字段", "可用："},
			notWant: []string{"是不是想写"},
		},
		{
			name: "字段类型错误",
			body: "defaults:\n  port: abc\n",
			want: []string{"第 2 行", "cannot unmarshal"},
		},
		{
			name: "timeout 格式错误",
			body: "api:\n  url: http://x\n  timeout: abc\n",
			want: []string{"第 3 行", "非法的时间格式"},
		},
		{
			name: "重复键",
			body: "api:\n  url: http://a\n  url: http://b\n",
			want: []string{"第 3 行", "重复的键", "url", "第 2 行已经定义过"},
		},
		{
			name: "YAML 语法错误",
			body: "api: [\n",
			want: []string{"解析配置", "失败"},
		},
		{
			name: "多个 YAML 文档",
			body: "api:\n  url: http://x\n---\napi:\n  url: http://y\n",
			want: []string{"只允许一个 YAML 文档"},
		},
		{
			name: "jumps 缺 host",
			body: "jumps:\n  bastion:\n    port: 22\n",
			want: []string{"第 2 行", "jumps.bastion 缺少 host"},
		},
		{
			name: "jumps 端口越界",
			body: "jumps:\n  bastion:\n    host: 1.2.3.4\n    port: 70000\n",
			want: []string{"第 4 行", "端口非法"},
		},
		{
			name: "jumps password_env 非法",
			body: "jumps:\n  bastion:\n    host: 1.2.3.4\n    password_env: bad-name\n",
			want: []string{"第 4 行", "不是合法的环境变量名"},
		},
		{
			name: "jumps 空名称",
			body: "jumps:\n  \"\":\n    host: 1.2.3.4\n",
			want: []string{"第 1 行", "空名称的跳板机"},
		},
		{
			name: "aliases 缺 target",
			body: "aliases:\n  web1:\n    port: 22\n",
			want: []string{"第 2 行", "aliases.web1 缺少 target"},
		},
		{
			name: "aliases 端口越界",
			body: "aliases:\n  web1:\n    target: 1.2.3.4\n    port: 70000\n",
			want: []string{"第 4 行", "端口非法"},
		},
		{
			name: "aliases 指向未定义的跳板机",
			body: "jumps:\n  bastion:\n    host: 1.2.3.4\naliases:\n  web1:\n    target: 1.2.3.4\n    jump: bastoin\n",
			want: []string{"aliases.web1 的 jump 指向未定义的跳板机", "bastoin"},
		},
		{
			name: "aliases 空名称",
			body: "aliases:\n  \"\":\n    target: 1.2.3.4\n",
			want: []string{"第 1 行", "空名称的别名"},
		},
		{
			name: "defaults 端口非法",
			body: "defaults:\n  port: -1\n",
			want: []string{"第 2 行", "defaults.port 非法"},
		},
		{
			name: "timeout 负数",
			body: "api:\n  url: http://x\n  timeout: -1s\n",
			want: []string{"第 3 行", "api.timeout 不能为负数"},
		},
		{
			name: "method 非法",
			body: "api:\n  url: http://x\n  request:\n    method: FETCH\n",
			want: []string{"api.request.method 不支持"},
		},
		{
			name: "info 行缺 value",
			body: "api:\n  url: http://x\n  info:\n    rows:\n      - {label: 别名}\n",
			want: []string{"缺少 value 表达式"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			writeTempConfig(t, tc.body)
			_, err := Load("")
			if err == nil {
				t.Fatalf("配置应当被拒绝，实际加载成功")
			}
			got := err.Error()
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Errorf("错误信息应含 %q，实际：%s", want, got)
				}
			}
			for _, bad := range tc.notWant {
				if strings.Contains(got, bad) {
					t.Errorf("错误信息不应含 %q，实际：%s", bad, got)
				}
			}
		})
	}
}

func TestLoadStrictAcceptsFullConfig(t *testing.T) {
	body := "api:\n" +
		"  url: http://127.0.0.1:18080/api\n" +
		"  token_env: ECM_TOKEN\n" +
		"  timeout: 500ms\n" +
		"  request:\n" +
		"    method: post\n" +
		"    path: /servers/x\n" +
		"    query:\n" +
		"      from: ssh-ecm\n" +
		"    headers:\n" +
		"      Content-Type: application/json\n" +
		"  success:\n" +
		"    path: code\n" +
		"    equals: \"0\"\n" +
		"  error_message: msg\n" +
		"  extract:\n" +
		"    ip: data.ip\n" +
		"    port: data.ssh_port\n" +
		"    password: data.root_password\n" +
		"  info:\n" +
		"    rows:\n" +
		"      - {label: 别名, value: meta.alias}\n" +
		"      - {label: root密码, value: meta.password}\n" +
		"defaults:\n" +
		"  port: 2222\n" +
		"jumps:\n" +
		"  bastion:\n" +
		"    host: 10.0.0.1\n" +
		"    port: 12222\n" +
		"    user: root\n" +
		"    key: ~/.ssh/id_rsa\n" +
		"    password_env: BASTION_PASSWORD\n" +
		"aliases:\n" +
		"  web1:\n" +
		"    target: web-01\n" +
		"    port: 2201\n" +
		"    su_user: app\n" +
		"    jump: bastion\n" +
		"    note: 生产 web\n"

	writeTempConfig(t, body)
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("完整配置应能加载：%v", err)
	}

	if cfg.API.URL != "http://127.0.0.1:18080/api" || cfg.API.TokenEnv != "ECM_TOKEN" {
		t.Errorf("api 基础字段错误：%+v", cfg.API)
	}
	if got := cfg.API.TimeoutDuration(); got != 500*time.Millisecond {
		t.Errorf("timeout 应为 500ms，实际 %v", got)
	}
	if cfg.API.Request.Method != "POST" {
		t.Errorf("method 应规范化为 POST，实际 %q", cfg.API.Request.Method)
	}
	if cfg.API.Request.Query["from"] != "ssh-ecm" || cfg.API.Request.Headers["Content-Type"] != "application/json" {
		t.Errorf("query/headers 解析错误：%+v", cfg.API.Request)
	}
	if cfg.API.Success.Path != "code" || cfg.API.Success.Equals != "0" {
		t.Errorf("success 解析错误：%+v", cfg.API.Success)
	}
	if cfg.API.Extract.IP != "data.ip" || cfg.API.Extract.Port != "data.ssh_port" || cfg.API.Extract.Password != "data.root_password" {
		t.Errorf("extract 解析错误：%+v", cfg.API.Extract)
	}
	if len(cfg.API.Info.Rows) != 2 || cfg.API.Info.Rows[1].Label != "root密码" {
		t.Errorf("info 行解析错误：%+v", cfg.API.Info.Rows)
	}
	if cfg.Defaults.Port != 2222 {
		t.Errorf("defaults.port 应为 2222，实际 %d", cfg.Defaults.Port)
	}
	j, ok := cfg.Jumps["bastion"]
	if !ok || j.Host != "10.0.0.1" || j.Port != 12222 || j.User != "root" || j.PasswordEnv != "BASTION_PASSWORD" {
		t.Errorf("jumps 解析错误：%+v", cfg.Jumps)
	}
	a, ok := cfg.Aliases["web1"]
	if !ok || a.Target != "web-01" || a.Port != 2201 || a.SuUser != "app" || a.Jump != "bastion" || a.Note != "生产 web" {
		t.Errorf("aliases 解析错误：%+v", cfg.Aliases)
	}
}

func TestLoadEmptyConfigUsesDefaults(t *testing.T) {
	for _, body := range []string{"", "\n", "# 只有注释\n", "---\n"} {
		writeTempConfig(t, body)
		cfg, err := Load("")
		if err != nil {
			t.Fatalf("空配置 %q 应当加载成功：%v", body, err)
		}
		if cfg.Jumps == nil || cfg.Aliases == nil {
			t.Errorf("空配置应初始化空的 jumps/aliases：%+v", cfg)
		}
		if got := cfg.API.TimeoutDuration(); got != 5*time.Second {
			t.Errorf("默认超时应为 5s，实际 %v", got)
		}
	}
}

func TestExampleConfigLoads(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "config.example.yaml"))
	if err != nil {
		t.Fatalf("读取 config.example.yaml 失败：%v", err)
	}
	// 复制到 0600 的临时文件再加载，避免示例文件权限触发告警。
	writeTempConfig(t, string(data))
	if _, err := Load(""); err != nil {
		t.Fatalf("config.example.yaml 必须能被严格解析：%v", err)
	}
}

func TestDefaultTemplateLoads(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(EnvConfigDir, dir)

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("首次运行应创建并加载默认模板：%v", err)
	}
	if cfg.API.URL == "" || cfg.Defaults.Port != 22 {
		t.Errorf("默认模板内容异常：%+v", cfg)
	}
	for _, name := range []string{"config.yaml", "servers.csv"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("首次运行应创建 %s：%v", name, err)
		}
	}
	if _, err := Load(""); err != nil {
		t.Fatalf("已有配置时应能再次加载：%v", err)
	}
}

func TestLoadErrorPaths(t *testing.T) {
	t.Run("配置目录创建失败", func(t *testing.T) {
		base := filepath.Join(t.TempDir(), "plain")
		if err := os.WriteFile(base, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv(EnvConfigDir, filepath.Join(base, "cfg"))
		if _, err := Load(""); err == nil || !strings.Contains(err.Error(), "创建配置目录") {
			t.Fatalf("期望创建目录失败，实际 %v", err)
		}
	})

	t.Run("模板文件检查失败", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv(EnvConfigDir, dir)
		base := filepath.Join(dir, "plain")
		if err := os.WriteFile(base, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(filepath.Join(base, "config.yaml")); err == nil || !strings.Contains(err.Error(), "检查文件") {
			t.Fatalf("期望检查文件失败，实际 %v", err)
		}
	})

	t.Run("读取配置失败", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv(EnvConfigDir, dir)
		if err := os.Mkdir(filepath.Join(dir, "config.yaml"), 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(""); err == nil || !strings.Contains(err.Error(), "读取配置") {
			t.Fatalf("期望读取配置失败，实际 %v", err)
		}
	})
}

func TestDescribeYAMLError(t *testing.T) {
	cases := []struct {
		raw  string
		want []string
		not  []string
	}{
		{
			raw:  "line 3: field tokken_env not found in type config.APIConfig",
			want: []string{"第 3 行", "api 段", "是不是想写 \"token_env\""},
		},
		{
			raw:  "line 9: field completely_unknown not found in type config.JumpConfig",
			want: []string{"第 9 行", "jumps 段里的一台跳板机", "可用："},
			not:  []string{"是不是想写"},
		},
		{
			raw:  "line 5: mapping key \"url\" already defined at line 4",
			want: []string{"第 5 行", "重复的键", "url", "第 4 行已经定义过"},
		},
		{
			raw:  "cannot unmarshal !!str into int",
			want: []string{"cannot unmarshal"},
			not:  []string{"第 "},
		},
	}
	for _, tc := range cases {
		got := describeYAMLError(tc.raw)
		for _, want := range tc.want {
			if !strings.Contains(got, want) {
				t.Errorf("%q 的整理结果应含 %q，实际 %s", tc.raw, want, got)
			}
		}
		for _, bad := range tc.not {
			if strings.Contains(got, bad) {
				t.Errorf("%q 的整理结果不应含 %q，实际 %s", tc.raw, bad, got)
			}
		}
	}
}

func TestUnknownFieldHintWithoutKnownType(t *testing.T) {
	got := unknownFieldHint("x", "config.NotAStruct")
	if !strings.Contains(got, "NotAStruct 段") {
		t.Errorf("未知类型应回退到类型名，实际 %s", got)
	}
	if strings.Contains(got, "可用：") {
		t.Errorf("未知类型不应列出字段，实际 %s", got)
	}
}

func TestClosestField(t *testing.T) {
	if got := closestField("port", []string{"port"}); got != "" {
		t.Errorf("完全匹配不应提示，实际 %q", got)
	}
	if got := closestField("qqqqqqqqqq", []string{"port", "host"}); got != "" {
		t.Errorf("差太远不应猜，实际 %q", got)
	}
	if got := closestField("urls", []string{"url"}); got != "url" {
		t.Errorf("前缀相近应提示 url，实际 %q", got)
	}
	if got := yamlFieldNames("NotAStruct"); got != nil {
		t.Errorf("未知类型不应返回字段，实际 %v", got)
	}
}

func TestYAMLLineIndex(t *testing.T) {
	var nilIdx *yamlLineIndex
	if got := nilIdx.at("api"); got != 0 {
		t.Errorf("nil 索引应返回 0，实际 %d", got)
	}
	if got := (&yamlLineIndex{}).at("api"); got != 0 {
		t.Errorf("空索引应返回 0，实际 %d", got)
	}
	if got := (&yamlLineIndex{root: &yaml.Node{}}).at(); got != 0 {
		t.Errorf("空路径应返回 0，实际 %d", got)
	}

	var doc yaml.Node
	if err := yaml.Unmarshal([]byte("a: &x\n  b: 1\nc: *x\n"), &doc); err != nil {
		t.Fatal(err)
	}
	li := &yamlLineIndex{root: &doc}
	if got := li.at("a"); got != 1 {
		t.Errorf("a 应在第 1 行，实际 %d", got)
	}
	if got := li.at("a", "b"); got != 2 {
		t.Errorf("a.b 应在第 2 行，实际 %d", got)
	}
	if got := li.at("c", "b"); got != 2 {
		t.Errorf("别名引用应定位到原节点第 2 行，实际 %d", got)
	}
	if got := li.at("zzz"); got != 0 {
		t.Errorf("不存在的键应返回 0，实际 %d", got)
	}

	var seq yaml.Node
	if err := yaml.Unmarshal([]byte("- 1\n- 2\n"), &seq); err != nil {
		t.Fatal(err)
	}
	if got := (&yamlLineIndex{root: &seq}).at("a"); got != 0 {
		t.Errorf("非映射节点应返回 0，实际 %d", got)
	}
}
