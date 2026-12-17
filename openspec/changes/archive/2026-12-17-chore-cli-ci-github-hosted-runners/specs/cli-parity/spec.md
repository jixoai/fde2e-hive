## ADDED Requirements

### Requirement: 公开仓库 CLI CI 使用 GitHub 托管 runner

公开仓库的 CLI 单测、OpenAPI 漂移检查及跨平台构建 MUST 使用 GitHub 托管 runner，不得依赖仓库管理员注册或维护 self-hosted runner。Go 依赖和构建缓存 MUST 通过 GitHub Actions 支持的缓存机制处理，不得依赖 runner 的持久工作目录。

#### Scenario: 没有 self-hosted runner 时仍执行 PR 检查

- **WHEN** CLI、服务端 HTTP API 实现或 OpenAPI 契约变更提交到公开仓库 PR
- **THEN** 单测、漂移检查和跨平台构建均使用 `ubuntu-latest` 并能由 GitHub Actions 调度

#### Scenario: PR 只修改 CLI workflow

- **WHEN** PR 仅修改 `.github/workflows/cli.yml`
- **THEN** CLI 检查工作流仍会被路径过滤器触发
