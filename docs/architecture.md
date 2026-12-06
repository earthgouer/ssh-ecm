# 架构说明

## 模块

| 包 | 职责 |
|---|---|
| `cmd/ssh-ecm` | 入口，调用 `cli.Execute` |
| `internal/cli` | 命令树（login/list/edit/ls/get/put/rm/sftp/completion/version）、选择器、SFTP 会话与行编辑 |
| `internal/config` | config.yaml 严格解析与校验、servers.csv 解析、目标/跳板解析 |
| `internal/ecm` | ECM HTTP 客户端：按配置拼请求、判断业务成功、提取 IP/端口/密码 |
| `internal/expr` | 模板（`${...}`）与表达式（`data.*` / `meta.*`）的解析求值 |
| `internal/sshx` | SSH 拨号、跳板认证、known_hosts TOFU |
| `internal/term` | 远端 PTY、本地 raw mode、窗口尺寸同步、su 注入 |
| `internal/progress` | 传输进度与速率（TTY 单行刷新 / 非 TTY 摘要） |

依赖方向：`cli → {config, ecm, expr, sshx, term, progress}`；`ecm → {config, expr}`。
`config` 与 `progress` 不依赖上层，便于单测。

## 登录链路

```mermaid
sequenceDiagram
  participant U as 用户
  participant CLI as ssh-ecm
  participant CFG as config
  participant ECM as ECM API
  participant J as 跳板机
  participant T as 目标机
  U->>CLI: ssh-ecm web1
  CLI->>CFG: 解析 servers.csv / config.yaml
  CFG-->>CLI: 目标、端口、跳板
  CLI->>ECM: 按 api.request 查询服务器
  ECM-->>CLI: IP、端口、root 密码
  alt 有跳板
    CLI->>J: SSH（公钥/密码，TOFU）
    J->>T: TCP 转发
    CLI->>T: SSH（root + 密码）
  else 直连
    CLI->>T: SSH（root + 密码）
  end
  CLI->>T: PTY / 执行命令 / SFTP 子系统
```

密码只在内存中流转；TOFU 指纹写入配置目录的 `known_hosts`，指纹变化直接拒绝。

## 配置加载

`config.Load` 分三层：

1. **结构层**（`decodeStrict`）：`yaml.Decoder.KnownFields(true)`，未知字段、类型错误、重复键、
   多文档都报错；未知字段会按编辑距离给出"是不是想写 xxx"的提示。
2. **语义层**（`Config.validate`）：jumps/aliases/defaults 的取值范围、跨字段引用、
   `api.timeout` 非负；错误尽量带 YAML 行号。
3. **表达式层**（`APIConfig.validate`）：模板与表达式语法、extract/info 禁止 `env.*`。

servers.csv 走"宽容但可诊断"的路线：支持 BOM/CRLF、三种分隔符、中英文表头、任意列序、
尾随空列；未知列/缺列/端口非法会带行号报错。

## SFTP 传输

- `getFile/putFile` 用 `io.TeeReader` 把字节数喂给 `progress.Meter`，不改变拷贝逻辑。
- `-c` 续传：`resumeOffset(have, total)` 决定跳过、续传还是报错；get 用 `Seek` 定位远端，
  put 用 `OpenFile(O_APPEND)` 追加。两边大小一致时直接跳过。
- 交互式会话：真终端走 raw 行编辑器（Tab 补全、历史、光标），管道退回 `bufio.Scanner` 批处理；
  批处理中最后一条命令失败会让整个进程非 0 退出。

## 并发与失败处理

- 单进程内串行执行；远端退出码通过 `ExitCodeError` 原样透传。
- 连接、会话、文件句柄均有 `defer Close`；进度条失败时补换行，避免与错误信息粘连。
