# ssh-ecm 开发入口：make help 查看所有目标。
GO ?= go
PKGS ?= ./...
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COVER_PKGS ?= ./internal/config ./internal/progress ./internal/audit
GOFILES = $(shell find . -name '*.go' -not -path './dist/*')

.PHONY: help fmt fmt-check vet test race cover cover-gate build e2e clean

help: ## 显示可用目标
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  %-12s %s\n", $$1, $$2}'

fmt: ## 格式化 Go 代码
	@gofmt -w $(GOFILES)

fmt-check: ## 检查格式（CI 用，不修改文件）
	@out=$$(gofmt -l $(GOFILES)); \
	if [ -n "$$out" ]; then echo "以下文件未格式化："; echo "$$out"; exit 1; fi

vet: ## go vet 静态检查
	$(GO) vet $(PKGS)

test: ## 单元测试
	$(GO) test $(PKGS)

race: ## 单元测试 + 竞态检测
	$(GO) test -race $(PKGS)

cover: ## 生成 coverage.out / coverage.html
	$(GO) test $(PKGS) -coverprofile=coverage.out
	$(GO) tool cover -html=coverage.out -o coverage.html
	@$(GO) tool cover -func=coverage.out | tail -1

cover-gate: ## 关键包覆盖率必须 100%
	@for pkg in $(COVER_PKGS); do \
		got=$$($(GO) test $$pkg -cover 2>&1 | grep -o 'coverage: [0-9.]*%' | awk '{print $$2}'); \
		if [ "$$got" != "100.0%" ]; then echo "FAIL $$pkg 覆盖率 $$got（要求 100.0%）"; exit 1; fi; \
		echo "OK   $$pkg 覆盖率 $$got"; \
	done

build: ## 交叉编译 linux/amd64、linux/arm64
	VERSION=$(VERSION) ./scripts/build.sh

e2e: ## 拉 Docker 测试环境并跑非交互验证集
	./testenv/up.sh
	./testenv/verify.sh

clean: ## 清理构建与覆盖率产物
	rm -rf dist coverage.out coverage.html
