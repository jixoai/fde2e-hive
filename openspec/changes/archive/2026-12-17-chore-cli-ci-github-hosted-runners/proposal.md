## Why

Hive 仓库公开。当前 CLI 工作流要求 self-hosted Linux X64 runner，但仓库没有注册 runner，PR 检查因此持续排队。公开仓库的 CI 应依赖 GitHub 托管 runner，并在 PR 修改工作流配置时触发检查。

## What Changes

- 将 CLI 单测、OpenAPI 漂移检查和跨平台构建统一改为 `ubuntu-latest` GitHub-hosted runner。
- 使用 `actions/setup-go` 缓存 Go 模块和构建缓存，不再依赖 self-hosted 持久目录。
- PR 路径过滤器包含 CLI workflow 文件本身，使单独调整 CI 配置也能运行检查。

## Capabilities

### Modified Capabilities

- `cli-parity` 增加公开仓库 CI runner 与工作流触发要求。

## Impact

- 修改 `.github/workflows/cli.yml` 和 `openspec/specs/cli-parity/spec.md`。
- CI 使用 GitHub-hosted `ubuntu-latest`，矩阵仍交叉构建 Linux、macOS 和 Windows 目标。
