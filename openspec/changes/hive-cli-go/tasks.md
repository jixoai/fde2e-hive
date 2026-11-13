# Tasks: hive-cli-go

## C. 基础

- [x] C1 Go module + cobra 骨架；`version`/`completion`；构建矩阵（darwin/linux/windows × amd64/arm64）
- [x] C2 `~/.hive/config.toml`：profiles/origin/默认输出；`config get|set|list|path`
- [x] C3 凭据存储抽象：keychain（mac/win/linux）+ 600 文件回退；`--profile`/`--origin` 优先级

## A. 认证

- [x] A1 `hive auth login`：回环 + state + PKCE S256 + 浏览器批准 + code 换票
- [x] A2 `whoami`/`logout`；401/封禁/令牌吊销的错误映射
- [x] A3 非 TTY/浏览器不可用时的 `--token-stdin` 兜底（供 CI）

## G. 命令生成与覆盖

- [ ] G1 OpenAPI → 资源命令生成器（参数/分页/过滤/输出），`generate --check` 漂移门
- [x] G2 手写：accounts/subaccounts/invites/capabilities/tokens/audit/settings/webrtc/api
- [x] G3 接入点命令（endpoints list/get/create/update/revoke/release/rotate-token/bandwidth/options）
- [x] G4 应用命令（Bugsink 14 + Skills 8；`317c9db`）
- [x] G5 危险操作确认与 `--yes`；非 TTY 保护

## V. 验证与发布

- [x] V1 单测：config 优先级、PKCE、错误映射、输出格式、确认门
- [ ] V2 真机 E2E：login→whoami→accounts list→tokens create→audit list→logout（生产/本地各一轮）
- [x] V3 多 profile：两个 origin 切换互不串凭据（单测覆盖）
- [ ] V4 发布：CI 产物 + SHA256SUMS + 聚合仓 + 镜像下载页；归档本 change
