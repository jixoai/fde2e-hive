# 验收记录

## 已验证

- [x] `actionlint .github/workflows/cli.yml` 通过。
- [x] 三个 workflow job 均使用 GitHub-hosted `ubuntu-latest`，不再依赖仓库内注册的 self-hosted runner。
- [x] `actions/setup-go` 使用内建 Go module/build cache，并通过 `cli/go.sum` 和 `server/go.sum` 识别缓存依赖。
- [x] `push` 与 `pull_request` 的 paths filter 均包含服务端 HTTP API、OpenAPI 和 `.github/workflows/cli.yml`。
- [x] `go run ./cmd/hive spec check`、`go run ./cmd/hive spec lint-cli` 和 `go run . gen --check` 通过。
- [x] OpenSpec change 与 `cli-parity` 主规格 strict validation 通过，`git diff --check` 通过。

## GitHub CI

本变更推送到公开仓库 `main` 后会触发新的 GitHub-hosted run。原 PR 检查仍引用旧工作流版本，提交人需将最新 `main` 更新到 PR 分支，以新工作流重跑 PR checks。不能把仍排队的旧 run 视作通过。
