# 功能扩展计划（2026-12）

目标：把 ssh-ecm 从"能用"推进到"样板间"——配置可诊断、传输可靠、运维可审计、工程可验证。
本计划覆盖上一轮讨论的全部方向，按阶段落地，每阶段独立提交、可回滚。

> 状态：已完成并合入 dev/strict-config 分支；唯一未实现项是 ECM 缓存（原因见阶段 P3）。

## 阶段 P0：配置与基础（schema 版本、audit/keepalive/多级跳板字段）

- [x] config.yaml 增加 `version: 1`：缺省视为 1，>1 直接报错，为未来格式迁移留口。
- [x] 增加 `audit.path`（空 = 关闭）与 `ssh.keepalive`（0 = 关闭，模板给 30s）。
- [x] `jumps.<名>.jump` 支持多级跳板：校验引用存在、禁止自引用与环。
- [x] 严格解析的白名单同步：模板、config.example.yaml、单测、CHANGELOG。
- 验收：新增字段可解析、错误带行号；`make cover-gate` 仍 100%。

## 阶段 P1：可诊断与易用（小功能合集）

- [x] `ssh-ecm config validate [--json]`：校验 config.yaml + servers.csv，打印摘要。
- [x] `ssh-ecm doctor [目标]`：权限、token、jumps、servers、ECM 查询逐项 ✓/✗ 并给修复建议；
      可选 `--connect` 验证 SSH 连通性。
- [x] `ssh-ecm known-hosts list|rm <host>`：列出指纹、删除指定主机记录（原子写回）。
- [x] 远端通配符：`ls/get/rm` 支持 `* ? []`；`put` 支持本地 glob；交互式命令同步生效。
- [x] `ls -h`（人类可读大小）、`--sort name|size|time`、`--reverse`。
- [x] `list --json`：输出 alias/target/su/jump/port/note/tags。
- [x] `completion bash|zsh|fish`：zsh/fish 用 cobra 生成器，bash 保持现有动态补全。
- [x] `get/put/rm --dry-run/-n`：只打印计划（文件、字节数、覆盖关系），不传不删。
- 验收：单测覆盖新增纯逻辑；e2e 增加 glob、dry-run、known-hosts、config validate。

## 阶段 P2：传输可靠性

- [x] 传输参数收敛为 `transferOpts`（recursive/resume/dryRun/retry/limit/preserve/atomic/checksum/concurrency）。
- [x] 原子上传：默认写 `.ssh-ecm-part.*` 后 rename；`--no-atomic` 关闭；续传时退回直接追加。
- [x] `--retry N`：失败按 1s/2s/4s 退避重试，重试自动从已传字节续传。
- [x] `--limit 5M`：令牌桶限速（读侧），支持 B/K/M/G 后缀。
- [x] `-p/--preserve`：上传用 `Chtimes` 保留 mtime，下载用 `os.Chtimes`。
- [x] `--checksum`：传输后比对 sha256（远端通过 `sha256sum` 执行，路径严格转义）。
- [x] `--concurrency N`：上传走 `ReadFromWithConcurrency`，下载用分块 `ReadAt/WriteAt`；
      与 `--resume` 冲突时自动降级为串行并提示。
- [x] `ssh-ecm sync <目标> <本地目录> <远端目录> [--delete] [--dry-run]`：
      按 size+mtime（1s 容差）判断增量；默认本地 → 远端。
- [x] 递归传输结束打印汇总：文件数、总字节、总耗时、平均速率。
- 验收：e2e 覆盖原子、retry（人为中断难造，改为校验断点续传逻辑）、限速参数、checksum、
      concurrency、sync 增量/删除/dry-run。

## 阶段 P3：运维与审计

- [x] `internal/audit`：JSONL，0600，字段 time/action/target/ip/port/jump/ok/bytes/error；
      密码与 token 永不入库；`audit.path` 为空不产生文件。
- [x] 接入点：登录成功/失败、远程命令、get/put/rm/sync、转发启动/停止。
- [x] `ssh-ecm <目标> --record <file>`：输出侧 asciinema v2 cast（只记录服务端输出，
      避免把 `su` 密码等输入写进录像）。
- [x] 多级跳板：`sshx.DialChain` 逐跳拨号；`-v` 打印完整链路；环检测报错。
- [x] `ssh-ecm forward <目标> -L [bind:]lport:rhost:rport | -R [bind:]rport:lhost:lport | -D [bind:]port`：
      支持多实例、`Ctrl-C` 统一退出、审计记录。
- [x] 保活：`ssh.keepalive` > 0 时每周期发 `keepalive@openssh.com`，失败即关闭连接。
- [x] ECM 缓存：**不做**。ECM 响应含 root 密码，落盘违反"密码不落盘"；只缓存 IP/端口又无法
      省掉取密码的请求，收益为零。此取舍写入文档与 CHANGELOG。
- 验收：audit 文件权限/内容单测（脱敏断言）；多级跳板 e2e（jump → target 两跳用现有两个容器
      构造：宿主机→bastion→target 已是两段）；forward 用 `-L` 转发目标 22 并用 ssh 验证；
      record 文件可解析。

## 阶段 P4：工程质量

- [x] fuzz：`FuzzParseServers`、`FuzzDecodeStrict`、`FuzzSplitArgs`、`FuzzResumeOffset`。
- [x] benchmark：补全、进度输出、CSV 解析各一组。
- [x] pty e2e：`script` 下验证提示符、Tab 补全、Ctrl-C；无 `script` 时跳过并标注。
- [x] CI：构建矩阵增加 darwin/amd64、darwin/arm64 交叉编译检查。
- [x] 覆盖率门禁扩展到 `internal/cli` 中新增纯逻辑文件（阈值 100%，交互 I/O 文件不强制）。
- 验收：`make fmt-check vet test race cover-gate` + e2e 全绿。

## 阶段 P5：文档与发布

- [x] README 增加新命令、取舍说明；docs/architecture.md 更新模块与时序；
      docs/troubleshooting.md 补新错误；CHANGELOG 记录全部新增与取舍。
- [x] 版本：保留 git describe 注入；不手工改版本常量，打 tag 时由 CI 注入。
- [x] 最终全量验证（含 e2e）后提交并 push 分支。

## 风险与回滚

- 传输参数重构影响面最大：先改签名与调用点，保持行为不变跑通测试，再逐项加能力。
- forward 与 record 扩大安全面：默认关闭（forward 必须显式子命令；record 必须显式 flag），
  审计记录可追溯。
- 并发传输在部分服务端可能不稳定：`--concurrency` 默认 0（串行），失败时给出降级提示。
