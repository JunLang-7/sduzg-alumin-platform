.PHONY: all help gendb swagger swagger-tool fmt fmt-check lint test test-backend test-frontend test-e2e-config build docs-check check e2e

all: check ## 等同 check

# 列出可用目标；命令说明以此处注释为唯一来源。
help: ## 列出可用目标
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z0-9_-]+:.*## / {printf "  %-14s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

gendb: ## 按 server/gen.yml 重新生成 GORM 模型
	@cd server && gentool -c gen.yml

# 接口文档生成器版本，需与 .github/workflows/ci.yml 中的固定版本保持一致。
SWAG_VERSION ?= v1.16.6
SWAG ?= swag

# 安装固定版本的 swag CLI，供 make swagger 使用。
swagger-tool: ## 安装固定版本的 swag CLI
	@go install github.com/swaggo/swag/cmd/swag@$(SWAG_VERSION)

# 根据 handler 注解重新生成接口规范；生成物需提交入库。
swagger: ## 由 handler 注解重新生成接口规范
	@cd server && $(SWAG) init -g main.go -d cmd/api,internal -o internal/docs --outputTypes go,json --quiet

# 格式化会修改工作区；提交前运行一次。
fmt: ## 格式化 Go 和前端文件（会修改工作区）
	@cd server && gofmt -w $$(find . -name '*.go' -type f)
	@cd web && npm run format

fmt-check: ## 仅检查格式
	@unformatted="$$(cd server && gofmt -l $$(find . -name '*.go' -type f))"; test -z "$$unformatted" || { echo "请运行 make fmt："; echo "$$unformatted"; exit 1; }
	@cd web && npm run format:check

lint: ## 执行 Go vet 与前端 ESLint
	@cd server && go vet ./...
	@cd web && npm run lint

test: test-backend test-frontend test-e2e-config ## 执行后端、前端与 E2E 配置测试

test-backend: ## 执行后端 race 测试
	@cd server && go test -race -count=1 ./...

test-frontend: ## 执行前端 Vitest
	@cd web && npm run test

test-e2e-config: ## 校验 E2E 按工作树隔离项目与端口
	@node --test web/scripts/e2e-config.node-test.mjs

build: ## 构建 API 和 Web
	@cd server && mkdir -p tmp && go build -o ./tmp/api ./cmd/api
	@cd web && npm run build

docs-check: ## 检查 Markdown 相对链接
	@bash .github/scripts/check-doc-links.sh

check: fmt-check lint test build docs-check ## 执行格式、静态检查、测试、构建与文档链接检查

e2e: ## 启动隔离环境并运行浏览器冒烟测试
	@cd web && npm run test:e2e
