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
- [x] G2a 手写：accounts(admin)/invites/tokens/audit/settings/api（现有 47/65 操作覆盖）
- [x] G2b 管理面补齐（服务端 op 已就绪，纯 CLI）：accounts create/reset-initial-password、
      subaccounts list/create、capabilities catalog、overview、webrtc ice/usage/credentials revoke、health
      说明：audit 2026-11-14 确认 commands_todo 的「blocked on OpenAPI」已失效
      交付：由 P1/P2 落地（`5cb3ee6`）
- [x] G3 接入点命令（endpoints list/get/create/update/revoke/release/rotate-token/bandwidth/options）
- [x] G4 应用命令（Bugsink 14 + Skills 8；`317c9db`）
- [x] G5 危险操作确认与 `--yes`；非 TTY 保护

## V. 验证与发布

- [x] V1 单测：config 优先级、PKCE、错误映射、输出格式、确认门
- [ ] V2 真机 E2E：login→whoami→accounts list→tokens create→audit list→logout（生产/本地各一轮）
      **进展**：本地第一轮已跑（2026-11-14，PKCE + token-stdin 双模式）；缺陷修复后由 P7 复跑并出报告
- [x] V3 多 profile：两个 origin 切换互不串凭据（单测覆盖）
- [ ] V4 发布：CI 产物 + SHA256SUMS + 聚合仓 + 镜像下载页；归档本 change

## P. 下一期（Phase 2）CLI 完备化（2026-11-14 Owner 立项）

> 依据 audits/2026-11-14：服务端 65 op，CLI 已覆盖 47；缺 11 条管理面 +
> 7 条浏览器会话面（设计排除但需写入文档）。执行顺序 S4 → S5 → S1/S2；S6/S7 可并行；S8 收口。

- [x] P1 管理面补齐 A（原 G2b）：accounts create/reset-password、subaccounts list/create、
      capabilities catalog、overview；一次性明文只走 stderr/`--*-out` + `--yes` 门
      （2026-11-14 交付 `5cb3ee6`；测试 `management_test.go`）
- [x] P2 WebRTC 与 health 命令族：`webrtc ice|usage|revoke`、`health [--json]`；
      `turn:read` 403 一等文案；ice 凭据不打印到 stdout（`5cb3ee6`）
- [x] P3 列表体验统一：`total=` 上屏（accounts/endpoints/audit/invites…）、分页边界按契约
      （accounts 1000 / 其余 100）、不允许静默 clamp（`4882ca2`）。
      未做：可选 `--all-pages`（低优先，随 P8 契约收口决定去留）
- [x] P4 覆盖矩阵守卫 + CI 骨架：CLI 命令表 op 集 ∪ 白名单 == spec op 集；`hive spec check`、
      go vet/test、gofmt、交叉编译进 CI；漏一条命令即红（`ad2ec92`；`coverage_test.go` + `.github/workflows/cli.yml`）
- [ ] P5 G1 生成器 v1：Go 注册处补 `x-hive-audience/name/destructive` 扩展；生成表驱动命令表
      （不生成 auth/config/一次性凭据/复杂交互命令，白名单化）；`gen --check` 字节漂移门；
      删除旧 `openapi/hive.openapi.json` 双 spec
- [ ] P6 V4 发布：ldflags 版本注入、6 平台产物、SHA256SUMS、聚合仓 `hive-v<ver>`、镜像下载页；
      消歧 server 二进制同名 `hive`
- [ ] P7 V2 E2E 双轮：本地全链（一次性 PG + 临时 HOME/文件凭据 + CLI token 双模式）＋生产只读链；
      HTML 图文报告；进程/数据清理证据
      **进展（2026-11-14 交接）**：本地第一轮已跑通（PKCE 浏览器腿真机模拟 + token-stdin 双模式
      + 54 步命令链），发现 3 处缺陷 → 拆入 change `hive-cli-admin-ops`（set-turn 路径 /
      CLI 令牌 console 权限 / total 上屏噪声）。修复落地后需**干净 DB 重跑全绿**。
      E2E 复现环境与脚本：`cli/scripts/e2e/`（README + 00-setup + 01-login + 10-chain）；
      详细交接见 handoff 文档。
- [ ] P8 契约收口：`--dry-run/--quiet/--debug/config unset` 补齐或显式废弃并改 spec；
      匿名 `hive api --anonymous`；动态 completion；文档删除旧 spec 路径
- [ ] P9 浏览器会话面白名单：auth login/logout/password/register/registration-policy/
      username-available 明确标注「仅网页会话」，CLI 不提供并给出替代路径
