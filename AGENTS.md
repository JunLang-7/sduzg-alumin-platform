# AGENTS.md

本文件为在本仓库内工作的 AI/自动化编码代理提供项目约定。作用范围为仓库根目录及其所有子目录。

## 项目概览

这是“政管全球校友数字化平台和院史在线平台”：管理端提供校友档案数据管理与查询、数据大屏、管理员账号管理，校友端提供个人资料维护与院史共编。当前业务方案、验收清单和维护说明见 [docs/README.md](docs/README.md)，具体开发范围以关联 Issue 的验收条件为准。

技术栈：后端 Go 1.26.11 + Gin/GORM/MySQL/Redis，前端 React 18 + Vite/TypeScript/Ant Design，本地由 `docker-compose.yml` 编排。命令、目录、端口和配置不在此重复，见 `make help`、[后端说明](server/README.md)、[前端说明](web/README.md) 与[部署说明](docs/deployment.md)。

## 后端约定

- 保持 `handler -> service -> repository -> model/database` 分层；不要把数据库细节写进 handler，也不要把 HTTP 细节写进 service。
- 新接口挂在 `router.New` 的 `/api/v1` 分组；handler 负责请求绑定、状态码、业务错误码和响应消息，service 返回明确的业务错误。
- API 响应统一使用 `internal/response`，成功 `code=0`。新增或修改接口时同步 handler 上的 swag 注解并运行 `make swagger`。
- 配置通过 Viper 从环境变量或 `server/.env` 读取；保持 `DB_ENABLED=false`、`REDIS_ENABLED=false` 时骨架服务可运行。
- 密码只允许哈希存储；认证相关改动不得暴露账号是否存在等敏感细节。
- `internal/model/*.gen.go`、`internal/query/*.gen.go` 和 `internal/docs` 是生成代码，不要手工修改；表结构变更后运行 `make gendb`。
- 涉及权限、数据域或审计日志时，先读 [docs/README.md](docs/README.md) 列出的现行文档，并遵守既有角色与功能权限边界。

## 前端约定

- 使用 React + TypeScript + Ant Design 的现有风格，优先复用 `src/components`、`src/types`、`src/utils` 中的能力。
- API 请求统一走 `src/api/http.ts` 的 `request<T>`；新增接口类型放 `src/types/`，不要在页面内联重复定义复杂响应结构。
- 路由权限由 `RequireAuth` 和角色层级控制（`alumni`、`admin`、`super_admin`）；登录态只通过 `src/store/authStore.ts` 读写。
- UI 文案默认中文，并保持政管学院/MPA 校友平台语境一致；样式复用 `src/styles/global.css` 的现有变量与页面结构。

## 数据与安全

- 迁移放在 `server/migrations/`，使用递增编号；表结构变更同时更新迁移、生成模型、DTO/API 类型和文档。
- Compose 的默认端口、账号与配置以 `docker-compose.yml`、`server/.env.example`、`web/.env.example` 为准。
- 默认超级管理员账号仅用于启动和开发；生产部署必须更换默认密码与 JWT secret。
- 不提交 `.env`、日志、构建产物和密钥，也不要在 PR、Issue、日志或截图中写入真实个人信息。

## 测试与验证

- 后端业务逻辑优先在同包补 `_test.go`；修改配置加载、路由、中间件、认证或权限时必须补测试。
- 修改前端路由、权限、API 类型或构建配置时补 Vitest 测试。
- 新功能覆盖正常路径、关键边界和失败路径；缺陷修复必须有回归测试；权限、个人信息和数据域改动必须覆盖未登录、越权和跨域访问。
- 影响联调流程时用 `docker compose up --build` 验证；涉及登录、路由权限、校友管理或附件上传下载删除时运行 `make e2e`。
- 本地并行执行 `make e2e` 不需要手动指定 `E2E_*`：脚本按工作树路径派生唯一 Compose 项目与端口；显式覆盖仍可用。

## 规则与执行

| 规则 | 由什么执行 |
| --- | --- |
| 受保护接口必须在 Swagger 中声明 401 | `server/internal/docs/spec_test.go` 的 `TestSpecRequiresUnauthorizedResponseForProtectedRoutes` |
| 本地并行 E2E 必须使用独立 Compose 项目与端口 | `web/scripts/e2e-config.mjs` 默认按工作树派生；`make test-e2e-config` |
| PR 必须关联 Issue | `.github/scripts/check-linked-issue.sh` |
| 提交标题必须符合 `type(scope): 描述` | `.github/scripts/check-commit-messages.sh` |

## 工作注意事项

- 开始改动前检查工作区状态，避免覆盖用户已有修改。
- 先阅读关联 Issue 的范围和验收条件；没有关联 Issue 时先创建或补齐。范围变化时先更新 Issue，再更新 PR。
- 提交标题、关联 Issue、分支与合并要求见 [CONTRIBUTING.md](CONTRIBUTING.md)，对应规则由 CI 脚本校验。
- 提交前运行 `make check`；涉及 MySQL、Redis 或迁移时补对应集成验证。
- 保持改动聚焦，不做无关格式化、重命名或大范围重构。
- 需求或权限不明确时，以关联 Issue、`docs/` 现行文档和发布说明为准；不要擅自引入活动、通用内容管理、AI、支付等未约定模块。
- 涉及个人信息展示、导出、搜索和权限时，优先保证：游客不可见、校友端只提供本人资料与院史共编、管理员按数据域维护、超级管理员管理账号。
