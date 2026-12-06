// Package config 负责 ssh-ecm 的配置加载：
//
//	~/.config/ssh-ecm/config.yaml    全局项（API、默认端口、跳板机定义）
//	~/.config/ssh-ecm/servers.csv    服务器清单（CSV，带表头，Excel 友好）
//	~/.config/ssh-ecm/known_hosts    TOFU 主机指纹
//
// 目录可用 SSH_ECM_CONFIG_DIR 覆盖，便于多套配置/测试切换。
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/ecm/ssh-ecm/internal/expr"
)

const (
	// EnvConfigDir 覆盖默认配置目录。
	EnvConfigDir = "SSH_ECM_CONFIG_DIR"

	dirPerm  os.FileMode = 0o700
	filePerm os.FileMode = 0o600
)

// Duration 让 YAML 可以直接写 "5s"、"500ms"（yaml.v3 原生不支持 time.Duration）。
type Duration time.Duration

// UnmarshalYAML 支持字符串与整数（整数按秒处理）。
func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	// 整数写的是秒。必须先看 YAML tag：yaml.v3 允许把 !!int 直接解码成字符串，
	// 否则 "timeout: 3" 会被当成 3ns 的非法字符串。
	if n.Tag == "!!int" {
		var i int64
		if err := n.Decode(&i); err != nil {
			return fmt.Errorf("第 %d 行：非法的时间格式（示例：5s、500ms）", n.Line)
		}
		*d = Duration(time.Duration(i) * time.Second)
		return nil
	}
	var s string
	if err := n.Decode(&s); err != nil {
		return fmt.Errorf("第 %d 行：非法的时间格式（示例：5s、500ms）", n.Line)
	}
	s = strings.TrimSpace(s)
	if s == "" {
		*d = 0
		return nil
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("第 %d 行：非法的时间格式 %q（示例：5s、500ms）", n.Line, s)
	}
	*d = Duration(v)
	return nil
}

// APIConfig 对应 config.yaml 的 api 段。
type APIConfig struct {
	URL      string   `yaml:"url"`
	TokenEnv string   `yaml:"token_env"`
	Timeout  Duration `yaml:"timeout"`

	// 以下均为可选：不写就使用内置的默认行为（GET {url}/servers/{目标} + 自动猜字段）。
	Request      RequestConfig `yaml:"request"`
	Success      SuccessConfig `yaml:"success"`
	ErrorMessage string        `yaml:"error_message"`
	Extract      ExtractConfig `yaml:"extract"`
	Info         InfoConfig    `yaml:"info"`
}

// RequestConfig 描述怎么调 ECM 接口。
type RequestConfig struct {
	Method  string            `yaml:"method"`  // 默认 GET
	Path    string            `yaml:"path"`    // 支持 ${表达式}；绝对 URL 则忽略 api.url
	Query   map[string]string `yaml:"query"`   // 值支持 ${表达式}
	Headers map[string]string `yaml:"headers"` // 值支持 ${表达式}
	Body    string            `yaml:"body"`    // 支持 ${表达式}；留空表示无 body
}

// SuccessConfig 判定业务成功：把 path 求值后与 equals 比较（equals 为空按 "0"）。
type SuccessConfig struct {
	Path   string `yaml:"path"`
	Equals string `yaml:"equals"`
}

// ExtractConfig 从响应 JSON 里取服务器信息，字段值都是表达式。
// 某个字段留空时，该字段退回内置的候选键自动识别。
type ExtractConfig struct {
	IP       string `yaml:"ip"`
	Port     string `yaml:"port"`
	Password string `yaml:"password"`
}

// InfoConfig 自定义 --info 打印的行；配置了就整体替换默认 8 行。
type InfoConfig struct {
	Rows []InfoRowConfig `yaml:"rows"`
}

// InfoRowConfig 是一行 "标签 + 表达式"。
type InfoRowConfig struct {
	Label string `yaml:"label"`
	Value string `yaml:"value"`
}

// TimeoutDuration 返回解析后的超时，未配置时 5s。
func (a APIConfig) TimeoutDuration() time.Duration {
	if a.Timeout <= 0 {
		return 5 * time.Second
	}
	return time.Duration(a.Timeout)
}

var allowedMethods = map[string]bool{
	"GET": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true,
}

// validate 在加载配置时就把表达式/模板的语法错误指出来，避免登录到一半才炸。
func (a *APIConfig) validate() error {
	if m := strings.ToUpper(strings.TrimSpace(a.Request.Method)); m != "" {
		if !allowedMethods[m] {
			return fmt.Errorf("api.request.method 不支持 %q（可用：GET/POST/PUT/PATCH/DELETE）", a.Request.Method)
		}
		a.Request.Method = m
	}

	checkTemplate := func(key, src string) error {
		if strings.TrimSpace(src) == "" {
			return nil
		}
		if _, err := expr.ParseTemplate(src); err != nil {
			return fmt.Errorf("%s 配置有误：%w", key, err)
		}
		return nil
	}
	if err := checkTemplate("api.request.path", a.Request.Path); err != nil {
		return err
	}
	if err := checkTemplate("api.request.body", a.Request.Body); err != nil {
		return err
	}
	for k, v := range a.Request.Query {
		if err := checkTemplate("api.request.query."+k, v); err != nil {
			return err
		}
	}
	for k, v := range a.Request.Headers {
		if err := checkTemplate("api.request.headers."+k, v); err != nil {
			return err
		}
	}

	// extract / info 不允许读环境变量，避免把 token 拼到密码或打印出来。
	checkExpr := func(key, src string) error {
		if strings.TrimSpace(src) == "" {
			return nil
		}
		if strings.Contains(src, "${") {
			return fmt.Errorf("%s 直接写表达式即可（例如 data.ip），不需要 ${}；${} 只用于 api.request 的 path/query/headers/body", key)
		}
		e, err := expr.Compile(src)
		if err != nil {
			return fmt.Errorf("%s 配置有误：%w", key, err)
		}
		if e.RefsEnv() {
			return fmt.Errorf("%s 不允许使用 env.*（只有 api.request 里可以读取环境变量）", key)
		}
		return nil
	}
	if err := checkExpr("api.success.path", a.Success.Path); err != nil {
		return err
	}
	if err := checkExpr("api.error_message", a.ErrorMessage); err != nil {
		return err
	}
	for key, src := range map[string]string{
		"api.extract.ip":       a.Extract.IP,
		"api.extract.port":     a.Extract.Port,
		"api.extract.password": a.Extract.Password,
	} {
		if err := checkExpr(key, src); err != nil {
			return err
		}
	}

	for i, row := range a.Info.Rows {
		if strings.TrimSpace(row.Label) == "" {
			return fmt.Errorf("api.info.rows[%d] 缺少 label", i)
		}
		if strings.TrimSpace(row.Value) == "" {
			return fmt.Errorf("api.info.rows[%d]（%s）缺少 value 表达式", i, row.Label)
		}
		if err := checkExpr(fmt.Sprintf("api.info.rows[%d].value", i), row.Value); err != nil {
			return err
		}
	}
	return nil
}

// DefaultsConfig 对应 config.yaml 的 defaults 段。
type DefaultsConfig struct {
	Port int `yaml:"port"`
}

// SSHConfig 对应 config.yaml 的 ssh 段。
type SSHConfig struct {
	// KeepAlive 是 SSH 保活间隔；0 表示关闭。
	KeepAlive Duration `yaml:"keepalive"`
}

// AuditConfig 对应 config.yaml 的 audit 段。Path 为空表示不记录。
type AuditConfig struct {
	Path string `yaml:"path"`
}

// JumpConfig 是一台跳板机的定义。
type JumpConfig struct {
	Name string `yaml:"-"`
	Host string `yaml:"host"`
	Port int    `yaml:"port"`
	User string `yaml:"user"`
	Key  string `yaml:"key"`
	// Jump 指向下一跳跳板机别名，空或 "-" 表示这一跳直接连目标。
	Jump string `yaml:"jump"`
	// PasswordEnv 指定存放跳板机密码的环境变量名。不配时，如果跳板机只允许密码登录，
	// 工具会在公钥认证失败后于终端提示输入（不回显、不落盘）。
	PasswordEnv string `yaml:"password_env"`
}

// AliasConfig 是 config.yaml 里兼容保留的 aliases 段条目。
type AliasConfig struct {
	Target string `yaml:"target"`
	Port   int    `yaml:"port"`
	SuUser string `yaml:"su_user"`
	Jump   string `yaml:"jump"`
	NoJump bool   `yaml:"no_jump"`
	Note   string `yaml:"note"`
}

// Config 是 config.yaml 的内存表示。
type Config struct {
	// Version 是配置格式版本，缺省按 1 处理。
	Version  int                    `yaml:"version"`
	API      APIConfig              `yaml:"api"`
	Defaults DefaultsConfig         `yaml:"defaults"`
	SSH      SSHConfig              `yaml:"ssh"`
	Audit    AuditConfig            `yaml:"audit"`
	Jumps    map[string]JumpConfig  `yaml:"jumps"`
	Aliases  map[string]AliasConfig `yaml:"aliases"`

	// Servers 由 LoadServers 填充（servers.csv 解析结果），不来自 YAML。
	Servers []ServerEntry `yaml:"-"`
}

// Target 是"别名/命令行目标"解析后的结果。
type Target struct {
	Alias        string // 命中的别名（未命中时等于用户输入）
	IDOrIP       string // 交给 ECM API 的查询键：ECM ID 或 IPv4
	Port         int    // 0 = 稍后按 API/配置/22 决定
	PortExplicit bool   // servers.csv 显式写了 port，优先于 ECM 返回值
	SuUser       string // 登录后 su - <user>；空表示不切换
	NoSu         bool   // servers.csv 里 su 列写了 "-"（显式不切换）
	JumpAlias    string // 跳板别名；空 = 直连
	NoJump       bool   // 强制直连（servers.csv 跳板列写了 "-"，或 --no-jump）
	Note         string
	Source       string // 该条目的来源描述，用于 -v / 报错
}

// ConfigDir 返回配置目录：$SSH_ECM_CONFIG_DIR 或 ~/.config/ssh-ecm。
func ConfigDir() string {
	if d := strings.TrimSpace(os.Getenv(EnvConfigDir)); d != "" {
		return expandHome(d)
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		home = os.Getenv("HOME")
	}
	if home == "" {
		home = "."
	}
	return filepath.Join(home, ".config", "ssh-ecm")
}

// ConfigPath 返回 config.yaml 绝对路径。
func ConfigPath() string { return filepath.Join(ConfigDir(), "config.yaml") }

// ServersPath 返回 servers.csv 绝对路径。
func ServersPath() string { return filepath.Join(ConfigDir(), "servers.csv") }

// KnownHostsPath 返回本工具专用的 known_hosts 路径。
func KnownHostsPath() string { return filepath.Join(ConfigDir(), "known_hosts") }

// EnsureDir 创建配置目录（0700）。
func EnsureDir() error {
	dir := ConfigDir()
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return fmt.Errorf("创建配置目录 %s 失败：%w", dir, err)
	}
	// MkdirAll 不会修正已存在目录的权限，这里尽量收敛；
	// 只读挂载等场景下 chmod 会失败，这不影响读取，不阻断。
	_ = os.Chmod(dir, dirPerm)
	return nil
}

const configTemplate = `# ssh-ecm 全局配置（服务器清单请编辑同目录下的 servers.csv）
version: 1

ssh:
  keepalive: 30s          # SSH 保活间隔（如 30s），0 关闭

audit:
  path: ""                # 审计日志（JSONL）；留空不记录，例：~/.config/ssh-ecm/audit.jsonl

api:
  url: https://ecm.example.com/api/v1   # 改成真实的 ECM API 地址
  token_env: ECM_TOKEN                  # token 从该环境变量读取（export ECM_TOKEN=...）
  timeout: 5s

  # ↓↓↓ 以下是"对接 ECM 接口"的可选项，全部注释掉时走内置默认：
  #     GET {url}/servers/{目标}，自动从常见字段名里取 ip / 端口 / root 密码
  #
  # request:                            # 怎么调接口
  #   method: GET                       # GET/POST/PUT/PATCH/DELETE
  #   path: /servers/${urlescape(meta.target)}   # 支持 ${表达式}；写绝对 URL 则忽略上面的 url
  #   query:                            # 值支持 ${表达式}
  #     id: ${meta.target}
  #   headers:
  #     Content-Type: application/json
  #     X-Tenant: ${env.ECM_TENANT}     # 只有这里能读 env.*
  #   body: '{"server_id":"${meta.target}"}'     # POST 时的请求体
  #
  # success:                            # 业务成功判定（不写就只看 HTTP 状态码 + code/success）
  #   path: code
  #   equals: "0"
  # error_message: msg                  # 失败时取这句话
  #
  # extract:                            # 从响应 JSON 取服务器信息（表达式，留空的字段回退到自动识别）
  #   ip: data.ip
  #   port: data.ssh_port
  #   password: data.root_password      # 也支持截取/拼接，见下方 info 示例
  #
  # info:                               # 自定义 --info 打印的行（写了就整体替换默认 8 行）
  #   rows:
  #     - {label: 别名,     value: meta.alias}
  #     - {label: ECM ID,   value: meta.target}
  #     - {label: IP,       value: meta.ip}
  #     - {label: 端口,     value: meta.port}
  #     - {label: 跳板,     value: meta.jump}
  #     - {label: 机房,     value: data.idc}          # 直接取响应 JSON 字段（裸写 idc 也行）
  #     - {label: 备注,     value: meta.note}
  #     - {label: root密码, value: meta.password}
  #
  # extract/info 里直接写表达式（不要加 ${}，${} 只用于上面 request 的 path/query/headers/body）。
  # 表达式可用：data.*（响应 JSON，可简写成裸字段名）、
  #            meta.*（alias/target/ip/port/jump/su/note/password）
  # 函数：substr/trim/upper/lower/replace/default/urlencode/urlescape
  # 例：password: substr(data.root_password, 0, 8) + "@2026"

defaults:
  port: 22

jumps:
  # bastion:
  #   host: 10.10.0.1
  #   port: 22
  #   user: myname
#   key: ~/.ssh/id_rsa                # 缺省用 ~/.ssh/id_rsa / id_ed25519 + ssh-agent
#   password_env: BASTION_PASSWORD    # 跳板机只允许密码登录时用（不配则在终端提示输入）
#   jump: bastion2                    # 多级跳板：先经 bastion2，再到本机
`

const serversTemplate = `# ssh-ecm 服务器清单（CSV，带表头；可直接用 Excel 编辑）
# 列：alias,target,su,jump,port,note,tags
# su 留空 = 不切换用户，写 - = 显式不切换
# jump 留空或写 - = 直连；要走跳板写 jumps 里的别名
# port 留空 = 用 ECM 返回/默认端口，写了则优先于 ECM 返回值
# tags 多个用 ; 分隔，例如 prod;web
alias,target,su,jump,port,note,tags
# 示例：web1,10.20.30.40,app,bastion,22,生产 web 前端,prod;web
`

// EnsureServersFile 首次运行创建 servers.csv（已存在则不动）。
func EnsureServersFile() error {
	if err := EnsureDir(); err != nil {
		return err
	}
	return ensureFile(ServersPath(), serversTemplate)
}

func ensureFile(path, tpl string) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("检查文件 %s 失败：%w", path, err)
	}
	if err := os.WriteFile(path, []byte(tpl), filePerm); err != nil {
		return fmt.Errorf("创建文件 %s 失败：%w", path, err)
	}
	return nil
}

// Load 读取配置文件；首次运行会自动创建目录与模板文件。
func Load(cfgPath string) (*Config, error) {
	if strings.TrimSpace(cfgPath) == "" {
		cfgPath = ConfigPath()
	}
	if err := EnsureDir(); err != nil {
		return nil, err
	}
	if err := ensureFile(cfgPath, configTemplate); err != nil {
		return nil, err
	}
	if err := EnsureServersFile(); err != nil {
		return nil, err
	}
	warnLoosePerm(cfgPath)

	data, err := os.ReadFile(cfgPath)
	if err != nil {
		return nil, fmt.Errorf("读取配置 %s 失败：%w", cfgPath, err)
	}
	cfg, lines, err := decodeStrict(cfgPath, data)
	if err != nil {
		return nil, err
	}
	if cfg.Jumps == nil {
		cfg.Jumps = map[string]JumpConfig{}
	}
	if cfg.Aliases == nil {
		cfg.Aliases = map[string]AliasConfig{}
	}
	if err := cfg.validate(cfgPath, lines); err != nil {
		return nil, err
	}
	return cfg, nil
}

// validate 校验 config.yaml 的语义。结构层面的问题（字段名、类型、重复键）
// 已在 decodeStrict 里拦掉；这里检查取值范围与跨字段引用，并尽量带上行号。
// currentConfigVersion 是当前支持的配置格式版本。
const currentConfigVersion = 1

func (c *Config) validate(path string, lines *yamlLineIndex) error {
	fail := func(line int, format string, args ...any) error {
		msg := fmt.Sprintf(format, args...)
		if line > 0 {
			return fmt.Errorf("配置 %s 第 %d 行：%s", path, line, msg)
		}
		return fmt.Errorf("配置 %s：%s", path, msg)
	}

	switch {
	case c.Version < 0:
		return fail(lines.at("version"), "version 非法：%d（应为 1）", c.Version)
	case c.Version > currentConfigVersion:
		return fail(lines.at("version"), "配置版本 %d 高于本工具支持的 %d，请升级 ssh-ecm", c.Version, currentConfigVersion)
	}
	if c.SSH.KeepAlive < 0 {
		return fail(lines.at("ssh", "keepalive"), "ssh.keepalive 不能为负数：%s", time.Duration(c.SSH.KeepAlive))
	}

	for name, j := range c.Jumps {
		if name == "" {
			return fail(lines.at("jumps"), "jumps 段存在空名称的跳板机")
		}
		if strings.TrimSpace(j.Host) == "" {
			return fail(lines.at("jumps", name), "jumps.%s 缺少 host（跳板机地址，例如 10.10.0.1）", name)
		}
		if j.Port < 0 || j.Port > 65535 {
			return fail(lines.at("jumps", name, "port"), "jumps.%s 端口非法：%d（应为 1-65535，不写用 22）", name, j.Port)
		}
		if j.PasswordEnv != "" && !envNameRe.MatchString(j.PasswordEnv) {
			return fail(lines.at("jumps", name, "password_env"),
				"jumps.%s 的 password_env %q 不是合法的环境变量名（只能含字母、数字、下划线，且不能以数字开头）", name, j.PasswordEnv)
		}
		if next := normalizeDash(j.Jump); next != "" {
			if next == name {
				return fail(lines.at("jumps", name, "jump"), "jumps.%s 的 jump 不能指向自己", name)
			}
			if _, ok := c.Jumps[next]; !ok {
				return fail(lines.at("jumps", name, "jump"), "jumps.%s 的 jump 指向未定义的跳板机 %q", name, next)
			}
		}
	}
	if err := c.checkJumpCycles(path, lines); err != nil {
		return err
	}
	for name, a := range c.Aliases {
		if name == "" {
			return fail(lines.at("aliases"), "aliases 段存在空名称的别名")
		}
		if strings.TrimSpace(a.Target) == "" {
			return fail(lines.at("aliases", name), "aliases.%s 缺少 target（ECM ID 或 IP）", name)
		}
		if a.Port < 0 || a.Port > 65535 {
			return fail(lines.at("aliases", name, "port"), "aliases.%s 端口非法：%d（应为 1-65535）", name, a.Port)
		}
		if j := normalizeDash(a.Jump); j != "" {
			if _, ok := c.Jumps[j]; !ok {
				return fail(lines.at("aliases", name, "jump"), "aliases.%s 的 jump 指向未定义的跳板机 %q", name, j)
			}
		}
	}
	if p := c.Defaults.Port; p < 0 || p > 65535 {
		return fail(lines.at("defaults", "port"), "defaults.port 非法：%d（应为 1-65535）", p)
	}
	if c.API.Timeout < 0 {
		return fail(lines.at("api", "timeout"), "api.timeout 不能为负数：%s", time.Duration(c.API.Timeout))
	}
	if err := c.API.validate(); err != nil {
		return fmt.Errorf("配置 %s：%w", path, err)
	}
	return nil
}

// LoadServersInto 解析 servers.csv 并填充到 c.Servers。
func (c *Config) LoadServersInto() error {
	entries, err := LoadServers(ServersPath())
	if err != nil {
		return err
	}
	c.Servers = entries
	return nil
}

// ResolveTarget 解析目标（别名 → 目标字段），并按 servers.csv 单行 + config defaults 合并。
// 所有未显式指定跳板的目标都直连；要走跳板必须在 jump 列或命令行 -j/-J 指定。
//
// 合并顺序：调用方后续再叠加命令行 flag（flag > 单行 > defaults）。
func (c *Config) ResolveTarget(name string) (*Target, *JumpConfig, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, nil, fmt.Errorf("目标不能为空")
	}
	tg := &Target{Alias: name}

	if e := c.findServer(name); e != nil {
		tg.IDOrIP = e.Target
		tg.Port = e.Port
		tg.PortExplicit = e.Port > 0
		tg.SuUser = e.SuUser
		tg.NoSu = e.NoSu
		tg.Note = e.Note
		tg.JumpAlias = e.Jump
		tg.NoJump = e.NoJump
		tg.Source = fmt.Sprintf("servers.csv 第 %d 行", e.Line)
	} else if c.hasAlias(name) {
		a := c.Aliases[name]
		tg.IDOrIP = a.Target
		tg.Port = a.Port
		tg.SuUser = normalizeDash(a.SuUser)
		tg.JumpAlias = normalizeDash(a.Jump)
		tg.NoJump = a.NoJump
		tg.Note = a.Note
		tg.Source = "config.yaml 的 aliases 段"
	} else {
		tg.IDOrIP = name
		// 未入清单的临时目标（通常是裸 IP）默认直连；要走跳板请显式 -j / -J。
		tg.NoJump = true
		tg.Source = "命令行参数"
	}

	jump, err := c.ResolveJump(tg.JumpAlias)
	if err != nil {
		return nil, nil, err
	}
	return tg, jump, nil
}

func (c *Config) findServer(alias string) *ServerEntry {
	for i := range c.Servers {
		if c.Servers[i].Alias == alias {
			return &c.Servers[i]
		}
	}
	return nil
}

func (c *Config) hasAlias(alias string) bool {
	_, ok := c.Aliases[alias]
	return ok
}

// ResolveJump 按别名取跳板机定义；空别名表示直连。
// checkJumpCycles 用 DFS 检测多级跳板链路里的环。
func (c *Config) checkJumpCycles(path string, lines *yamlLineIndex) error {
	const (
		white = iota
		gray
		black
	)
	state := make(map[string]int, len(c.Jumps))
	names := make([]string, 0, len(c.Jumps))
	for name := range c.Jumps {
		names = append(names, name)
	}
	sort.Strings(names)

	var stack []string
	var visit func(string) error
	visit = func(name string) error {
		state[name] = gray
		stack = append(stack, name)
		next := normalizeDash(c.Jumps[name].Jump)
		if next != "" && state[next] == gray {
			start := 0
			for i, n := range stack {
				if n == next {
					start = i
					break
				}
			}
			cycle := append(append([]string{}, stack[start:]...), next)
			return fmt.Errorf("配置 %s 第 %d 行：jumps.%s 的跳板链路形成环：%s",
				path, lines.at("jumps", name, "jump"), name, strings.Join(cycle, " → "))
		}
		if next != "" && state[next] == white {
			if err := visit(next); err != nil {
				return err
			}
		}
		stack = stack[:len(stack)-1]
		state[name] = black
		return nil
	}
	for _, name := range names {
		if state[name] == white {
			if err := visit(name); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *Config) ResolveJump(alias string) (*JumpConfig, error) {
	alias = strings.TrimSpace(alias)
	if alias == "" {
		return nil, nil
	}
	chain, err := c.ResolveJumpChain(alias)
	if err != nil || len(chain) == 0 {
		return nil, err
	}
	return chain[0], nil
}

// ResolveJumpChain 返回从入口跳板到目标的完整跳板链路（可能为空，表示直连）。
func (c *Config) ResolveJumpChain(alias string) ([]*JumpConfig, error) {
	alias = strings.TrimSpace(alias)
	if alias == "" {
		return nil, nil
	}
	var chain []*JumpConfig
	seen := map[string]bool{}
	for name := alias; name != ""; {
		if seen[name] {
			return nil, fmt.Errorf("跳板链路形成环：%s", alias)
		}
		seen[name] = true
		j, ok := c.Jumps[name]
		if !ok {
			return nil, fmt.Errorf("找不到跳板机 %q：请先在 %s 的 jumps 段定义该别名", name, ConfigPath())
		}
		chain = append(chain, fillJump(name, j))
		name = normalizeDash(j.Jump)
	}
	return chain, nil
}

// fillJump 给一跳跳板补默认端口/用户并展开密钥路径。
func fillJump(name string, j JumpConfig) *JumpConfig {
	res := j
	res.Name = name
	res.Jump = normalizeDash(res.Jump)
	if res.Port == 0 {
		res.Port = 22
	}
	if strings.TrimSpace(res.User) == "" {
		res.User = CurrentUser()
	}
	res.Key = expandHome(res.Key)
	return &res
}

// CurrentUser 返回本机当前用户名（跳板机默认用户）。
func CurrentUser() string {
	for _, k := range []string{"USER", "LOGNAME"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		return filepath.Base(home)
	}
	return "root"
}

func normalizeDash(s string) string {
	s = strings.TrimSpace(s)
	if s == "-" {
		return ""
	}
	return s
}

func warnLoosePerm(path string) {
	info, err := os.Stat(path)
	if err != nil {
		return
	}
	if info.Mode().Perm()&0o077 != 0 {
		fmt.Fprintf(os.Stderr, "警告：%s 权限为 %04o，建议 chmod 600（文件里可能含敏感配置）\n", path, info.Mode().Perm())
	}
}

// expandHome 把开头的 ~ 替换为用户主目录（配置里的路径不依赖 shell）。
func expandHome(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || !strings.HasPrefix(p, "~") {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(home, p[2:])
	}
	return p
}
