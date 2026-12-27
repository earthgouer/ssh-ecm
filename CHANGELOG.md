# 更新日志

格式参考 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，版本号遵循语义化版本。

## [Unreleased]

## [1.6.0] - 2026-12-27

### 变更
- 选择器过滤支持空格分隔多个关键词（全部命中，AND），字段命中规则不变。
- 选择器列宽按终端宽度与内容自适应并铺满整行，新增独立「标签」列；窄屏自动隐藏次要列，
  终端尺寸获取失败时回退到 `$COLUMNS`/`$LINES`。

## [1.5.0] - 2026-12-16

### 新增
- 配置：`version: 1`、`ssh.keepalive`、`audit.path`、多级跳板 `jumps.*.jump`（含环检测）。
- 诊断：`config validate [--json]`、`doctor [目标] [--connect]`、`known-hosts list|rm`。
- SFTP：通配符（ls/get/put/rm）、`ls --human --sort name|size|time --reverse`、`list --json`。
- 传输：原子上传、`--retry`、`--limit`、`--preserve`、`--checksum`、
  `--concurrency`、`--dry-run/-n`、递归汇总；新增 `ssh-ecm sync` 增量同步（--delete）。
- 运维：`audit.path` JSONL 审计、`--record` asciinema v2 录制（仅输出）、
  `forward -L/-R/-D`（含 SOCKS5）、SSH keepalive、多级跳板 `DialChain`。
- 工程：fuzz（config/servers/splitArgs/forwardSpec/lsArgs）、benchmark、pty e2e、darwin 交叉编译、
  覆盖率门禁扩展到 `internal/audit`。
- 交互式 SFTP 会话 `ssh-ecm sftp <目标>`：ls/cd/lcd/pwd/get/put/mkdir/rmdir/rm/mv/chmod，
  本地与远端双目录，`~ /` `..` 解析。
- SFTP 行编辑：`Tab` 补全命令与远端/本地路径，历史、光标移动、Ctrl-A/E/U/K/W/C/D。
- 传输速率：`get/put` 显示百分比、平均速率、剩余时间；终端单行刷新，重定向只输出摘要。
- 断点续传：`get/put -c`，交互式 `reget/reput`；已完整跳过、越界报错。
- `Makefile`：fmt/vet/test/race/cover/cover-gate/build/e2e/clean。
- `docs/` 架构说明与排障手册；CHANGELOG、SECURITY、CONTRIBUTING、issue/PR 模板。

### 变更
- `config.yaml` 改为严格解析：未知字段（带拼写建议）、类型错误、重复键、多文档、
  端口/超时范围、非法 `password_env` 都会直接报错并尽量带行号。
- 默认模板首次运行后即可通过严格校验；`config.example.yaml` 纳入测试守卫。
- CI 增加 gofmt、race、关键包 100% 覆盖率门禁、双架构构建与 Docker e2e。

### 修复
- `api.timeout` 写整数（如 `3`）时被当作字符串解析失败的问题，现在按秒处理。
- 断点续传、原子上传与覆盖写：部分 sftp-server 拒绝覆盖 rename，现自动退化为删除后重命名。
- `--preserve` 去掉短选项 `-p`，避免与全局端口参数冲突。

### 取舍
- **不做 ECM 响应缓存**：响应含 root 密码，落盘违反“密码不落盘”；只缓存 IP/端口又省不掉取密码的请求，
  收益为零。此项明确不实现。

## [1.4.0] - 2026-11-07

### 新增
- `servers.csv` 服务器清单：中英文表头、任意列序、逗号/分号/Tab、BOM/CRLF。
- 显式跳板（`jump` 列或 `-j/-J`）与 SFTP 文件传输（ls/get/put/rm）。
- 全屏选择器、动态补全、TOFU 主机指纹校验。
