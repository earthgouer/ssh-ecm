# 更新日志

格式参考 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，版本号遵循语义化版本。

## [Unreleased]

### 新增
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

## [1.4.0] - 2026-11-07

### 新增
- `servers.csv` 服务器清单：中英文表头、任意列序、逗号/分号/Tab、BOM/CRLF。
- 显式跳板（`jump` 列或 `-j/-J`）与 SFTP 文件传输（ls/get/put/rm）。
- 全屏选择器、动态补全、TOFU 主机指纹校验。
