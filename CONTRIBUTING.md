# 参与开发

## 环境

- Go 1.21+
- Docker（跑 e2e 需要）
- Linux/macOS；Windows 建议 WSL

## 常用命令

```bash
make help          # 查看所有目标
make fmt           # 格式化
make vet           # 静态检查
make test          # 单元测试
make race          # 竞态检测
make cover         # 覆盖率报告（coverage.html）
make cover-gate    # internal/config 与 internal/progress 必须 100%
make e2e           # 启动 Docker 测试环境并跑验证集
make build         # 交叉编译 linux/amd64、linux/arm64
```

## 约束

- `internal/config`、`internal/progress` 覆盖率不得低于 100%；新增分支要补用例。
- 配置解析保持"严格"：新增字段必须同时更新结构体 tag、默认模板、`config.example.yaml` 与测试。
- 传输/登录路径不得打印或落盘密码；日志与错误信息要脱敏。
- 提交信息使用 `type(scope): 摘要`，例如 `feat(sftp): 支持断点续传`。

## 提交流程

1. 从 `main` 切功能分支（如 `dev/sftp-resume`）。
2. 本地跑 `make fmt-check vet test race cover-gate`，涉及传输再跑 `make e2e`。
3. 提 PR，按模板填写变更点、验证方式与风险。
4. 至少一名维护者 review 后合并。
