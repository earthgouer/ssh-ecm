# 排障手册

先跑 `ssh-ecm version` 确认版本与配置目录，再加 `-v` 看解析结果（不会打印密码）；
只查服务器信息不登录用 `ssh-ecm <目标> -i`。

## 配置相关

| 报错 | 原因 | 处理 |
|---|---|---|
| `不认识的字段 "tokken_env"（可用：...）` | 字段名拼错 | 按提示改成 `token_env`；配置是严格模式，不会再静默忽略 |
| `第 N 行：非法的时间格式` | `timeout` 写法不对 | 用 `5s`、`500ms`，或整数（按秒） |
| `重复的键 "url"` | 同一段写了两次 | 删掉重复项，保留最后一次想生效的值 |
| `只允许一个 YAML 文档` | 文件里有多个 `---` 文档 | 合并成一个 |
| `jumps.xxx 缺少 host` / `端口非法` | 跳板定义不完整 | 补 `host`，端口写 1-65535 或留空 |
| `aliases.xxx 的 jump 指向未定义的跳板机` | 别名引用了不存在的 jumps 条目 | 先定义 jumps，再在 aliases 里引用 |
| `password_env ... 不是合法的环境变量名` | 变量名含 `-` 等非法字符 | 改成 `BASTION_PASSWORD` 这类名字 |
| `权限为 0644，建议 chmod 600` | 配置文件权限过宽 | `chmod 600 ~/.config/ssh-ecm/config.yaml` |

## 连接相关

| 报错 | 原因 | 处理 |
|---|---|---|
| `尚未配置 ECM API 地址` | `api.url` 为空 | 填真实地址，或把 `api.request.path` 写成绝对 URL |
| `ECM API 地址还是示例占位` | 用了 `ecm.example.com` | 改成真实域名 |
| `找不到跳板机 "xxx"` | 目标/别名引用的跳板未定义 | 在 config.yaml 的 `jumps` 里补上，或去掉 jump 改直连 |
| `主机指纹不一致` | 目标机重装或中间人 | 确认变更属实后删除 `known_hosts` 中对应行再连 |
| 登录后立即退出 / 无输出 | 远端 shell 或 PTY 配置异常 | 先用 `ssh-ecm <目标> "hostname"` 做非交互验证 |

默认**不会**自动走跳板：`jump` 列留空或写 `-` 都是直连；需要跳板时在清单里写别名或用 `-j`。

## SFTP / 传输

| 报错 | 原因 | 处理 |
|---|---|---|
| `建立 SFTP 会话失败` | 目标机未启用 sftp subsystem | sshd 配置加 `Subsystem sftp internal-sftp` |
| `SFTP 命令不支持 -u` | SFTP 固定 root 身份 | 去掉 `-u`，需要普通用户请走登录后的 `su` |
| `续传失败：已有 N 字节，比完整文件 M 字节还大` | 本地/远端文件不是同一个 | 删掉残缺文件重传，或换目标文件名 |
| `跳过（本地已完整）` | `-c` 时两边大小一致 | 正常行为；要强制重传请先删除目标文件或去掉 `-c` |
| 递归上传/下载很慢 | 每文件独立握手与进度行 | 正常；可先打包再传 |
| 重定向时只看到一行摘要 | 非 TTY 的进度策略 | 正常；终端里才会单行刷新 |

## servers.csv

| 报错 | 原因 | 处理 |
|---|---|---|
| `表头第 N 列：未知列 "prot"` | 列名拼错 | 改成 `port`；表头支持中英文与任意列序 |
| `列数多于表头` | 行尾多出有内容的列 | 表头补列或删掉多余内容 |
| `alias 为空` / `target 为空` | 该行缺必填项 | 每行都要有别名与目标 |
| `port 非法` | 端口不是 1-65535 | 改正或留空 |
| Excel 保存后乱码/未知列 | 存成了 GBK / UTF-16 | 另存为 **CSV UTF-8（逗号分隔）** |

## 交互式会话

- 提示符是 `sftp:/当前远端目录>`；`lcd` 改本地目录，`cd` 改远端目录。
- `Tab` 补全命令与路径；多候选会列出并保留公共前缀，继续输入可缩小范围，再按 `Tab` 重新列出。
- `Ctrl-C` 取消当前输入，`Ctrl-D` 在空行退出；`↑/↓` 翻历史。
- 管道批处理（`printf 'put ...\nexit\n' | ssh-ecm sftp host`）不打印提示符，
  最后一条命令失败会以非 0 退出，适合放进脚本。

## 多套配置

用 `SSH_ECM_CONFIG_DIR` 指向不同目录即可，例如：

```bash
SSH_ECM_CONFIG_DIR=~/.config/ssh-ecm-prod ssh-ecm list
SSH_ECM_CONFIG_DIR=~/.config/ssh-ecm-test ssh-ecm web1
```

生产目录建议 `chmod 700`，配置文件 `chmod 600`。
## 新功能相关（v1.5 开发分支）

### 配置与诊断

| 现象 | 原因 | 处理 |
|---|---|---|
| `配置版本 N 高于本工具支持` | 配置是更新版本写的 | 升级 ssh-ecm；或把 `version` 改回 1 |
| `跳板链路形成环` | jumps 互相引用 | 按报错里的链路删掉一环 |
| `ssh.keepalive 不能为负数` | 取值非法 | 写 30s，或 0 关闭 |
| doctor 的 `ECM 查询` 404 | 用别名查但 ECM 只认 ID/IP | `ssh-ecm doctor <别名>` 会自动解析；仍失败就检查清单 target |
| doctor 只报权限提示 | 配置目录/文件权限过宽 | 按提示 `chmod 700` 目录、`chmod 600` 文件 |

### 传输

| 现象 | 原因 | 处理 |
|---|---|---|
| `校验失败：sha256 不一致` | 传输损坏或远端文件被改 | 重传；仍失败检查磁盘/网络 |
| `重命名远端文件 ... 失败` | 服务端拒绝覆盖或 `--atomic` 与权限冲突 | 工具会尝试删目标再 rename；仍失败用 `--atomic=false` |
| `--concurrency` 没有生效 | 与 `-c` 或 `--limit` 同时使用 | 自动退回串行，属预期；去掉其一再试 |
| sync 每次都重传 | mtime 未保留/被远端改写 | 工具默认保留 mtime；确认远端盘支持 `Chtimes` |
| sync 的 `跳过` 数量为 0 | 本地文件确实变了 | 正常；看 `上传/更新` 数量 |

### 转发、审计与录制

| 现象 | 原因 | 处理 |
|---|---|---|
| `address already in use` | 本地端口被占用 | 换端口；`-L` 支持 `bind:port:host:port` |
| `-R` 启动失败 | 目标机 sshd 禁止远端监听/GatewayPorts | 让管理员放开，或改用 `-L` |
| 审计文件没有生成 | `audit.path` 为空 | 配置一个可写路径（0600 自动设置） |
| 录像是空的 | 非交互模式不录制 | 只在交互登录（不带远端命令）时生效 |
| 录像里没有输入 | 设计如此 | 只记录服务端输出，避免记录密码 |
| `known-hosts rm` 删不掉 | 条目是哈希格式（`|1|...`） | 按提示手工编辑 `known_hosts` |

### fuzz / 基准

```
make test                                   # 会跑种子用例
go test ./internal/config -fuzz FuzzDecodeStrict -fuzztime 30s
go test ./internal/cli -bench . -benchmem
```
