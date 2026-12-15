# llmgate 常用命令（`make` 或 `make help` 列出全部目标）
SHELL := /bin/sh
.DEFAULT_GOAL := help

.PHONY: help dev-backend dev-web build-web build test fmt lint up down restart logs ps docker clean clean-data

help: ## 显示可用目标
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z_-]+:.*## / {printf "  \033[36m%-12s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

dev-backend: ## 本地开发：启动后端（无前端嵌入，读 ./config.yaml）
	go run ./cmd/server

dev-web: ## 本地开发：启动前端（vite，代理 /api 与 /v1 到 :8080）
	cd web && npm run dev

build-web: ## 构建前端产物到 internal/web/dist（供 go:embed）
	sh scripts/build-web.sh

build: build-web ## 本地完整构建（嵌入前端），产物 bin/llmgate
	go build -tags embedweb -trimpath -ldflags="-s -w" -o bin/llmgate ./cmd/server

test: ## 运行 Go 测试
	go test ./...

fmt: ## 格式化 Go 代码
	gofmt -w internal cmd

lint: ## 静态检查（go vet + golangci-lint，可选）
	go vet ./...
	@command -v golangci-lint >/dev/null 2>&1 && golangci-lint run || echo "golangci-lint 未安装，已跳过"

up: ## 启动容器（构建镜像）
	docker compose up -d --build

docker: up ## 同 up（兼容 docs/deploy.md 中的 make docker）

down: ## 停止并移除容器
	docker compose down

restart: ## 重构启动容器（down + up --build）
	docker compose down
	docker compose up -d --build

logs: ## 跟随容器日志
	docker compose logs -f --tail=100

ps: ## 查看容器状态
	docker compose ps

clean: ## 清理构建产物（不删数据）
	rm -rf bin internal/web/dist web/dist

clean-data: ## 删除本地数据目录 data/（SQLite 数据库，不可恢复）
	rm -rf data
