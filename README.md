# ssh-ecm

[![CI](https://github.com/ecm/ssh-ecm/actions/workflows/ci.yml/badge.svg)](https://github.com/ecm/ssh-ecm/actions/workflows/ci.yml)
![Go](https://img.shields.io/badge/Go-1.21%2B-00ADD8?logo=go&logoColor=white)
![Platform](https://img.shields.io/badge/platform-linux%20amd64%20%7C%20arm64-blue)
![Status](https://img.shields.io/badge/status-%E5%86%85%E9%83%A8%E9%A1%B9%E7%9B%AE-lightgrey)

在麒麟 V10 桌面终端一键 root 登录内网服务器：IP 与 root 密码实时取自 ECM 平台 HTTP API，
密码不落盘；需要时可经跳板机（本机到跳板机已配置密钥免密）登录。
支持交互 shell、非交互命令和 SFTP 文件传输，跳板模式下同样可用。

完全自己实现 SSH 协议 + 真 PTY，不依赖 expect / sshpass / 系统 ssh 命令。
产物是单个静态二进制，无运行时依赖。

## 特性

- **零依赖**：单文件静态二进制，麒麟 / 主流 Linux amd64、arm64 直接运行。
- **密码不落盘**：token 只从环境变量读，root 密码仅在内存中流转，TOFU 指纹独立存放。
- **配置严格可诊断**：未知字段直接报错并提示拼写，类型/重复键/端口/超时越界都带行号。
- **连接链路完整**：直连或跳板、ECM 自动查询、远端 PTY、退出码透传。
- **选择器好用**：全屏界面按终端宽度自适应列宽，独立展示标签；`/` 过滤支持空格分隔多个关键词（AND）。
- **SFTP 好用**：ls/get/put/rm/sync，通配符、递归、断点续传、原子写入、重试、限速、
  sha256 校验、并发分块、实时速率；交互式会话支持 Tab 补全与历史。
- **可诊断**：`config validate`、`doctor`、`known-hosts` 管理，配置错误带行号与拼写建议。
- **可运维**：审计 JSONL、会话录制（仅输出侧）、端口转发 `-L/-R/-D`、多级跳板、SSH 保活。
- **可验证**：关键包（config/progress/audit）100% 单测覆盖，Docker e2e 覆盖直连/跳板/交互/续传/
  同步/转发/审计。

## 目录

- [特性](#特性)
- [构建](#构建)
- [首次运行](#首次运行)
- [config.yaml](#configyaml)
- [servers.csv（服务器清单）](#serverscsv服务器清单)
- [Excel 使用流程](#excel-使用流程)
- [常用命令](#常用命令)
- [SFTP 文件传输](#sftp-文件传输)
- [增量同步](#增量同步)
- [端口转发](#端口转发)
- [审计与录制](#审计与录制)
- [补全](#补全)
- [开发](#开发)
- [安全约定](#安全约定)
- [排障手册](docs/troubleshooting.md) · [架构说明](docs/architecture.md) · [更新日志](CHANGELOG.md)

## 构建

```bash
./scripts/build.sh          # 产出 dist/ssh-ecm-linux-amd64 与 dist/ssh-ecm-linux-arm64
make build                  # 同上（版本号自动取 git describe）
```

要求 Go ≥ 1.21（`CGO_ENABLED=0` 静态编译，麒麟 glibc 2.28 级别即可运行）。

## 首次运行

首次运行 `ssh-ecm list`、登录或 SFTP 命令时会自动创建（`version` 只读取路径，不会创建）：

```
~/.config/ssh-ecm/          0700
├── config.yaml             0600  全局配置（API、默认端口、跳板机定义）
├── servers.csv             服务器清单（CSV 带表头，Excel 友好）
└── known_hosts             TOFU 主机指纹（自动维护）
```

- 目录可用环境变量 `SSH_ECM_CONFIG_DIR` 覆盖，便于多套配置/测试切换。
- 任何文件都不保存密码、token。token 从 `api.token_env` 指定的环境变量读取。
- 本工具只使用自己的 `known_hosts`，不会污染 `~/.ssh/known_hosts`。

## config.yaml

```yaml
version: 1                             # 配置格式版本，>1 会被拒绝

ssh:
  keepalive: 30s                      # SSH 保活，0 关闭

audit:
  path: ""                            # 审计 JSONL 路径，留空不记录

api:
  url: https://ecm.example.com/api/v1   # 改成真实地址
  token_env: ECM_TOKEN                  # export ECM_TOKEN=...
  timeout: 5s

defaults:
  port: 22

jumps:
  bastion:
    host: 10.10.0.1
    port: 22
    user: myname
    key: ~/.ssh/id_rsa                  # 缺省用 ~/.ssh/id_rsa / id_ed25519 + ssh-agent
    password_env: BASTION_PASSWORD      # 跳板机只允许密码登录时用；不配则在终端提示输入
    # jump: bastion2                    # 多级跳板：先经 bastion2，再到本机
```

跳板机认证顺序：ssh-agent / `key` / `~/.ssh/id_{rsa,ed25519,ecdsa}` → 密码。密码只在公钥被拒、
服务器要求密码（含 keyboard-interactive）时才提示，不回显、不落盘；非交互场景请用 `password_env`。

### 对接 ECM 接口（全部可选）

`api` 下的 `request / success / error_message / extract / info` 都不写时，走内置默认：
`GET {url}/servers/{目标}`，再从响应里自动识别 `ip / 端口 / root 密码`。
真实接口不一样时按下面配置，完整样例见仓库根目录的 `config.example.yaml`。

```yaml
api:
  url: https://ecm.example.com/api/v1
  token_env: ECM_TOKEN
  timeout: 5s

  request:                                  # 怎么调接口
    method: POST
    path: /server/detail
    query:
      from: ssh-ecm
    headers:
      X-Tenant: ${env.ECM_TENANT}           # 只有这里能读 env.*
    body: '{"server_id":"${meta.target}"}'

  success:                                  # 业务成功判定
    path: code
    equals: "0"
  error_message: msg

  extract:                                  # 从响应 JSON 取服务器信息
    ip: data.data.ip
    port: data.data.ssh_port
    password: 'substr(data.data.root_password, 0, 8) + "@2026"'

  info:                                     # 自定义 --info 打印的行
    rows:
      - {label: 机房, value: data.data.idc}
      - {label: root密码, value: meta.password}
```

表达式规则（mini DSL，无赋值/循环/分支）：

| 写法 | 含义 |
|---|---|
| `data.a.b` / `a.b` | 响应 JSON 字段（裸字段名等价于 `data.` 前缀），取不到为空不报错 |
| `data.items[0].ip` 或 `data.items.0.ip` | 数组下标 |
| `meta.alias/target/ip/port/jump/su/note/password` | 本地解析结果 |
| `env.NAME` | 环境变量，**仅** `api.request` 的 path/query/headers/body 可用 |
| `substr(v, start, len)` | 按字符截取（中文安全）；start 为负从末尾算，len 为负取到末尾 |
| `trim/upper/lower(v)`、`replace(v, old, new)` | 常规字符串处理 |
| `default(v, fallback)` | `v` 为空时用兜底值 |
| `urlencode(v)` / `urlescape(v)` | URL 编码 / 路径段编码 |
| `a + b` | 字符串拼接（数字会自动转文本） |

要点：

- `extract / info / success / error_message` 里**直接写表达式**，不要加 `${}`；
  `${}` 只用于 `request` 的 path/query/headers/body 插值。
- `info.rows` 写了就**整体替换**默认 8 行；如果没包含 `meta.password`，`--info` 会提示不会打印密码。
- 配置在加载时严格校验：**字段名写错（会提示"是不是想写 xxx"）、类型不对、重复键、端口越界**都会直接报错，并尽量带行号；表达式语法错误、`extract` 里用 `env.*`、表格行缺 label 等也会指明是哪个键。

## servers.csv（服务器清单）

CSV 带表头，列顺序任意，也支持中文表头：

```csv
alias,target,su,jump,port,note,tags
web1,10.20.30.40,app,bastion,22,生产 web 前端,prod;web
db1,10.20.30.40,,,22,生产数据库,prod;db
```

| 列 | 含义 | 必填 |
|----|------|------|
| alias | 别名（命令行/补全用的名字） | 是 |
| target | 目标：ECM 中的服务器 ID/名称，或 IPv4 | 是 |
| su | su 用户（登录后 `su - <user>`） | 否 |
| jump | 跳板：跳板别名 / `-` / 空 | 否 |
| port | 端口；留空用 ECM 返回或默认值，写了优先于 ECM | 否 |
| note | 备注；含逗号时要加双引号 | 否 |
| tags | 标签，多个用 `;` 或 `|` 分隔 | 否 |

规则：

- 第一行必须是表头；列顺序任意，列名大小写不敏感，支持中文（别名/目标/su用户/跳板/端口/备注/标签）。
- 不会自动走跳板：jump 列留空或写 `-` 都表示直连；要用跳板必须在 jump 列写 `jumps` 里的别名，或命令行 `-j 别名` / `-J host:port`。
- 其他空字段 = 用默认（su 不切换、端口用 ECM/默认）；su 列写 `-` 也是不切换。
- `#` 开头的整行是注释。
- 别名重复时后者覆盖前者并在 stderr 警告；缺列、未知列、端口非法都会报错并带行号。
- 支持 CRLF、UTF-8 BOM，以及逗号/分号/Tab 分隔（Excel 不同区域设置导出的 CSV 都能读）。
- 备注里有逗号时用双引号：`web1,10.0.0.1,,,22,"生产,web",prod;web`。

## Excel 使用流程

1. 用 Excel 打开 `~/.config/ssh-ecm/servers.csv`（或执行 `ssh-ecm edit`）。
2. 保留第一行表头，按列填 alias、target、su、jump、port、note、tags。
3. 另存为 **CSV UTF-8（逗号分隔）**。
4. 执行 `ssh-ecm list` 校验解析结果。

jump 空单元格表示直连；要用跳板就填 `jumps` 里的别名。su 空单元格表示不切换用户。

## 常用命令

```bash
ssh-ecm web1                  # 登录（交互 shell，root）
ssh-ecm web1 -i               # 只查询并打印服务器信息（含 root 密码），不登录
ssh-ecm web1 -j bastion       # 走指定跳板机（必须给别名）
ssh-ecm web1 -J 10.1.1.1:22   # 临时指定跳板机地址
ssh-ecm web1 -u app           # 登录后自动 su - app
ssh-ecm web1 -p 2222          # 覆盖端口
ssh-ecm web1 --no-jump        # 显式直连（默认行为）
ssh-ecm web1 "hostname"       # 非交互执行命令，退出码 = 远端退出码
ssh-ecm -v web1               # 打印解析后的连接信息（不打印密码）
ssh-ecm                       # 无参数：上下键选服务器，回车连接（↑/↓ 或 j/k，q 退出）
ssh-ecm list                  # 列出全部服务器
ssh-ecm ls web1 /tmp          # SFTP：列出远端目录
ssh-ecm get web1 /tmp/a ./a   # SFTP：下载文件
ssh-ecm get -c web1 /tmp/a .    # SFTP：断点续传
ssh-ecm put web1 ./a /tmp/a   # SFTP：上传文件
ssh-ecm rm web1 /tmp/a        # SFTP：删除远端文件
ssh-ecm sftp web1             # 交互式 SFTP（Tab 补全、断点续传、速率）
ssh-ecm sync web1 ./dist /opt/app   # 增量同步目录（--delete 清理多余）
ssh-ecm config validate       # 校验 config.yaml 与 servers.csv
ssh-ecm doctor web1           # 环境自检（--connect 验证登录）
ssh-ecm known-hosts list      # 查看/清理 TOFU 指纹
ssh-ecm forward web1 -L 10022:127.0.0.1:22   # 端口转发（也支持 -R / -D）
ssh-ecm web1 --record /tmp/session.cast      # 录制会话输出（不记录键盘）
ssh-ecm edit                  # 编辑 servers.csv（$EDITOR，默认 vi）
ssh-ecm completion bash       # 输出 bash 补全脚本
ssh-ecm version               # 版本与编译信息
```

`-j` 必须跟跳板别名（例如 `ssh-ecm web1 -j bastion`）；没有默认跳板机，jump 留空的清单条目和裸 IP 都直连。

无参数启动是全屏选择器：`↑/↓`（或 `j/k`）移动、`Home/End` 跳首尾、`Enter` 连接、
`/` 进入关键字过滤、`q`/`Esc`/`Ctrl-C` 退出；列表比屏幕长时自动滚动，中文按 2 列宽度对齐截断。
列宽按终端实际宽度和内容自适应并铺满整行，标签有独立列；终端太窄时依次隐藏备注、标签等次要列。

过滤规则：对**别名、目标、su 用户、跳板、备注、标签**做大小写不敏感的包含匹配（支持中文）。
多个关键词用空格（含全角空格）分隔时是 **AND** 关系：每个关键词都必须命中任意字段，
例如 `prod web` 只保留同时命中这两个词的服务器。输入时用 `Backspace` 删字符，
`Esc` 清除过滤词并回到完整列表，`Enter` 直接连接当前选中项。
stdin/stdout 不是终端时（管道、脚本、CI）自动退化为编号输入，原有用法不受影响。

## SFTP 文件传输

`ls / get / put / rm` 与交互式 `sftp` 复用同一套目标解析、ECM 查询和跳板链路；跳板模式不需要额外配置，`Dial` 返回的已经是到目标机的 SSH 连接。

```bash
ssh-ecm ls web1 /var/log                 # 列目录
ssh-ecm ls -l web1 /var/log              # 长格式（权限/大小/时间）
ssh-ecm ls --human --sort size web1 /var/log   # 人类可读大小、按大小排序（--reverse 反序）
ssh-ecm ls web1 '/var/log/*.log'         # 通配符
ssh-ecm get web1 /var/log/app.log ./     # 下载文件
ssh-ecm get -r web1 /var/log/app ./logs  # 递归下载目录
ssh-ecm get -c web1 /var/log/big.log ./  # 断点续传（本地已有部分）
ssh-ecm get -n web1 '/var/log/*.log' ./  # 只打印计划，不下载
ssh-ecm get --checksum --concurrency 4 --preserve web1 /data/big ./   # 校验+并发+保留 mtime
ssh-ecm get --limit 5M web1 /data/big ./ # 限速下载
ssh-ecm put web1 ./app.conf /etc/app.conf
ssh-ecm put -c web1 ./big.iso /opt/big.iso  # 断点续传（远端已有部分）
ssh-ecm put -r web1 ./dist /opt/app
ssh-ecm put --retry 3 --atomic=false web1 ./a /tmp/a   # 失败重试、关闭原子写
ssh-ecm rm web1 /tmp/a /tmp/b
ssh-ecm rm -r web1 /tmp/dir
```

说明：

- 目标机需要启用 SFTP subsystem（常见配置是 `Subsystem sftp internal-sftp`）；跳板机只需要允许 TCP 转发。
- SFTP 会话始终以 root 身份运行，`-u/--su-user` 不适用（会直接报错）。
- `get` 不写本地路径时使用远端文件名；`put` 不写远端路径时使用本地文件名。
- `-r` 用于目录；`rm -f` 忽略不存在的路径。
- `-c/--resume` 断点续传：按本地/远端已有大小从断点继续；两边大小一致（且非空）时跳过，
  已有部分比完整文件还大时报错（避免把错误文件悄悄覆盖）。交互式里也可以用 `reget` / `reput`。
- 上传默认**原子写**：先写 `.ssh-ecm-<pid>.part` 再重命名；`--atomic=false` 关闭。
- `--checksum` 传完后比对 sha256（上传通过远端 `sha256sum`）；`--concurrency N` 对大文件分块并发
  （与 `-c` 或 `--limit` 同时使用时自动退回串行）。
- `--retry N` 失败后按 1s/2s/4s… 退避重试，重试时自动续传；`--preserve` 保留 mtime（没有短选项，
  因为 `-p` 是全局端口参数）。
- SFTP 命令不支持 `-i/--info`。

### 交互式会话

```bash
ssh-ecm sftp web1              # 进入交互式会话，提示符 sftp:/root>
```

| 命令 | 作用 |
|---|---|
| `ls [-l] [路径]` / `pwd` / `cd <目录>` | 浏览远端（`~` 家目录、`..` 上级） |
| `lls [-l] [路径]` / `lpwd` / `lcd <目录>` | 浏览本地 |
| `get [-r] [-c] <远端> [本地]` / `put [-r] [-c] <本地> [远端]` | 上传下载，实时显示百分比、速率、剩余时间；`-c` 续传 |
| `reget` / `reput` | 等同 `get -c` / `put -c`，总是断点续传 |
| `mkdir` / `rmdir` / `rm [-r] [-f]` / `mv` / `chmod` | 远端文件管理 |
| `help` / `exit` | 帮助、退出 |

行编辑：`Tab` 补全命令与远端/本地路径（多候选时列出并保留公共前缀），`↑/↓` 翻历史，
`←/→` 移动光标，`Ctrl-A/E` 跳到行首/行尾，`Ctrl-U/K` 删到行首/行尾，`Ctrl-W` 删词，
`Ctrl-C` 取消当前输入，`Ctrl-D` 在空行时退出。

脚本里可以批处理：`printf 'put ./a /tmp/a\nexit\n' | ssh-ecm sftp web1`
（非终端不打印提示符，任何一条命令失败都会以非 0 退出）。

传输进度写到 stderr：终端里单行原地刷新（`45%  1.2 MiB/2.6 MiB  3.4 MiB/s  剩 1s`），
重定向或管道时只输出一行摘要（`下载 /var/log/a.log 完成：2.6 MiB，用时 1.2s（2.2 MiB/s）`）；
`-r` 递归传输时每个文件一行。单独使用 `get/put` 命令同样会显示速率。

## 增量同步

```bash
ssh-ecm sync web1 ./dist /opt/app              # 本地目录 → 远端
ssh-ecm sync -n web1 ./dist /opt/app           # 预演
ssh-ecm sync --delete web1 ./dist /opt/app     # 删除远端多余文件与空目录
ssh-ecm sync --checksum --concurrency 4 web1 ./dist /opt/app
```

按 `size + mtime（1s 容差）` 判断增量，并顺手保留 mtime，否则第二次同步会认为所有文件都变了。
只做本地 → 远端；需要反向请先用 `get -r` 拉回或直接 `put`。

## 端口转发

```bash
ssh-ecm forward web1 -L 127.0.0.1:10022:127.0.0.1:22   # 本地 10022 → 目标机 22
ssh-ecm forward web1 -L 8080:db.internal:3306 -D 1080  # 本地端口 + SOCKS5
ssh-ecm forward web1 -R 0.0.0.0:9000:127.0.0.1:8080    # 远端监听 → 本地
```

- 链路与登录一致（支持跳板）；可同时给多个 `-L/-R/-D`，`Ctrl-C` 停止全部。
- `-L/-D` 默认只绑 `127.0.0.1`，需要对外时显式写绑定地址；`-R` 默认 `0.0.0.0`，
  受目标机 sshd `GatewayPorts` 限制。
- SOCKS5 仅支持 CONNECT + 无认证；IPv6 目标暂不支持。

## 审计与录制

```yaml
audit:
  path: /var/log/ssh-ecm/audit.jsonl   # 留空关闭
```

- JSONL，文件 0600；记录 login/exec/ls/get/put/rm/sync/forward 的时间、目标、IP、端口、跳板、结果、
  字节数与错误。**密码与 token 永不写入**。
- 交互式登录加 `--record <file>` 输出 asciinema v2 cast：只记录服务端输出，不记录键盘输入，
  避免把 `su` 密码写进录像。

## 补全

```bash
source <(ssh-ecm completion bash)   # ~/.bashrc
source <(ssh-ecm completion zsh)    # ~/.zshrc
ssh-ecm completion fish > ~/.config/fish/completions/ssh-ecm.fish
```

`ssh-ecm <TAB>` 会列出 `servers.csv` 的全部别名（备注作为提示），每次按需重新读文件，
新增机器即时生效。

## 开发

```bash
make help          # 所有开发目标
make test          # 单元测试
make race          # 竞态检测
make cover-gate    # internal/config、internal/progress、internal/audit 必须 100%
make e2e           # 启动 Docker 测试环境并跑验证集
make build         # 交叉编译 linux/amd64、linux/arm64
```

- 目录结构、登录/传输时序、配置三层校验见 [docs/architecture.md](docs/architecture.md)。
- 本次功能扩展的完整计划与取舍见 [docs/plan-feature-expansion.md](docs/plan-feature-expansion.md)。
- 常见报错对照表见 [docs/troubleshooting.md](docs/troubleshooting.md)。
- 开发约定与提交流程见 [CONTRIBUTING.md](CONTRIBUTING.md)，安全问题见 [SECURITY.md](SECURITY.md)。

## 安全约定

- 密码只在内存中流转，不写入命令行参数、日志、任何文件。
- 唯一例外：`-i/--info` 查询模式按设计把 root 密码打印到 stdout（用于快速查密码）。
- `-v` 只打印 IP/端口/跳板链路，不打印密码。
- 主机指纹 TOFU：首次连接自动记录到 `~/.config/ssh-ecm/known_hosts`，指纹变化直接拒绝并
  提示当前指纹，防止中间人攻击。
