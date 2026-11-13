# Proposal: hive-cli-go

## Why

CLI 仍是 Node/TypeScript，且只覆盖旧契约：

- 没有 `~/.hive/config.toml`：无法指向自部署的 Hive（客户有自己的域名），只能靠环境变量硬编码；
- 没有真正的 `hive auth login`：现有流程依赖旧生成器与浏览器页面，登录态管理不完整；
- 新资源（接入点/应用集成/带宽/TURN 策略）没有命令覆盖，无法成为「全面管理能力」的入口。

## What Changes

1. **Go 重写 CLI**（`cli/` 或 `server/cmd/hive-cli`），单静态二进制，多平台发布。
2. **`~/.hive/config.toml`**：origin、默认 profile、输出格式、超时；支持多 profile（多 Hive 部署）。
3. **`hive auth login`**：本机回环 + 浏览器批准 + PKCE S256；凭据存 OS keychain（不可用时 600 文件）。
4. **全面管理命令**：accounts/subaccounts/invites/capabilities/tokens/audit/settings/endpoints/webrtc/
   apps(bugsink,skills)；读默认表格、`--json/-o json` 机器可读、`--yes` 危险操作确认。
5. **契约生成 + 手写**：从 Hive OpenAPI（单源）生成资源命令与参数校验，手写 auth/login/complete/
   config/version；生成物零手改 + 漂移门。
6. **CLI 自测**：`hive auth whoami`、`hive api` 逃生口；发布走 CI + 聚合仓。

## Impact

- 新目录与构建产物；`apps/cli`（TS）归档。
- CI：Go 交叉编译 + 校验（sha256）+ 聚合仓发布。
- 文档：安装、登录、profile、命令示例。

## Non-Goals

- 不做交互式 TUI。
- 不在 v1 实现插件/脚本扩展。
- 不保留 TS CLI 的旧命令别名（破坏性；文档给迁移表）。
