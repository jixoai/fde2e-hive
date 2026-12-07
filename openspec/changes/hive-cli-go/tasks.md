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

- [x] G1a OpenAPI → 操作投影表 v1（P5 已交付）：65 操作登记 `x-hive-{audience,name,destructive}`，
      `hive gen` 生成表驱动命令表，`gen --check` 字节漂移门 + 覆盖守卫进 CI
- [ ] G1b **OpenAPI → 资源命令全量生成**（Owner 2026-12-07 issue #10 裁决「继续补做 2」，
      不归档本 change；完整生成参数/分页/过滤/输出，迁移现有手写命令）
      - 生成输入：OpenAPI `parameters`（path/query：类型/必填/enum/default/min/max/描述）+
        `requestBody` schema（对象字段→flags；嵌套/数组按 JSON flag 兜底）+ response 形态；
      - 生成输出：cobra 命令树（资源/子命令层级）、flags、分页（`--page/--page-size/--all-pages`）、
        过滤、输出（`--json/--yaml/--table`），危险操作确认与 `--yes` 双向对表；
      - 迁移策略：accounts/endpoints/tokens/audit/invites/settings 等资源命令优先迁入生成器；
        auth/config/skills download 等复杂交互保留手写并由白名单说明；迁移期手写与生成双跑对表；
      - `gen --check` 覆盖全部生成物字节（含参数 flag），服务端新增参数未重生成即红；
      - 验收：给某 GET 操作新增一个 query 参数 → 重跑 `hive gen` 后 CLI 自动出现对应 flag 并可透传；
        删除/改类型/必填变化同样反映；现有 V2 E2E 53 步与覆盖守卫全绿；
      - 现状（2026-12-07）：v1 表只覆盖命令名/audience/destructive；参数、分页、过滤、输出仍手写。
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
- [x] V2 真机 E2E：login→whoami→accounts list→tokens create→audit list→logout（生产/本地各一轮）
      **结果（2026-11-14）**：本地干净 DB 全链 53 步 0 unexpected；生产 PKCE 登录 + 只读链 11 项全 0；
      报告 `https://local-gaubee-hive-cli-admin-ops.fde2e.com/report.html`（79 PASS / 0 FAIL）
- [x] V3 多 profile：两个 origin 切换互不串凭据（单测覆盖）
- [x] V4 发布：CI 产物 + SHA256SUMS + 聚合仓 + 镜像下载页；归档本 change
  **改道（Owner 2026-12-06，issue #9）**：npm 包只做 JS 启动器 + 按需下载器，二进制与
  `SHA256SUMS` 走 GitHub Release，多通路回退下载。验收（`v0.2.0` 已实证）：
  - [x] `cli/npm/package.json` `files` 仅 `bin/hive.js`+`lib/**`+README/LICENSE，版本 `0.2.0`，
        `npm pack --dry-run` 无 `binaries/**`；`bin.hive` 保持
  - [x] 启动器（`lib/launcher.js`）：六平台探测、不支持平台明确报错；缓存
        `~/.hive/bin/v<ver>/<platform>/hive[.exe]`（`HIVE_CLI_CACHE_DIR` 可覆盖），命中校验通过直接 exec
  - [x] 下载源顺序 `HIVE_CLI_BINARY_BASE` → GitHub Release 直链 → gh-proxy 镜像（`HIVE_CLI_MIRRORS`
        逗号列表可配）；每源都取 `SHA256SUMS` 与二进制
  - [x] SHA256 通过才落盘（临时文件 + 原子 rename + chmod 755，win 不 chmod），校验失败换源，
        全失败退出非 0 且给手动下载路径/缓存落位/`HIVE_CLI_BINARY` 用法
  - [x] exec 透传 stdio/退出码/信号；不打印令牌，日志不含 URL 查询串
  - [x] `HIVE_CLI_BINARY` 本地直跑（CI/离线）与 `HIVE_CLI_NO_DOWNLOAD=1` 明确失败
  - [x] `node --test` 套件（本地 mock server，零真实网络）：缓存命中不下载、首次下载+校验+exec、
        首源 404/校验失败回退、全源失败、mismatch 不落盘、原子替换、两个覆盖开关、不支持平台
  - [x] 私有仓凭据：`HIVE_CLI_GITHUB_TOKEN`/`GITHUB_TOKEN`/`GH_TOKEN` 只发给 `github.com`/
        `api.github.com`，镜像与自建基址不带（单测断言请求头）。
        **已解决**：Owner 2026-12-06 决定并已将 `jixoai/fde2e-hive` 转 public，匿名 Release 200。
  - [x] `release.yml`：`dist/cli-binaries/<platform>/hive[.exe]` + `dist/cli-binaries/SHA256SUMS`
        （sha256sum 格式、扁平资产名）；tag push 时 `gh release create/upload`（`contents: write`），
        已有 Release 幂等校验不覆盖；npm 只 pack 启动器，OIDC 与版本门保持
  - [x] 冒烟：`HIVE_CLI_BINARY` 指向刚构建的本平台二进制验证 `version`，不依赖网络
  - [x] 实证：`v0.2.0` run `47678134089` 全绿；GitHub Release 7 资产（六平台 + SHA256SUMS）、
        npm `fde2e-hive@0.2.0` latest；真实 `npm i -g fde2e-hive@0.2.0` 首次运行从 GitHub 下载
        darwin-arm64、SHA256 校验、缓存；二次零下载；`hive mail --help` 含邮件命令。
  **结果（2026-12-06，`5d28a09` + `c8a0f9f`）**：npm 包 5 文件无二进制；公开仓改用
  `ubuntu-latest` hosted runner（原 self-hosted Linux 池无匹配 runner 长期 queued）。
  G1 生成器口径另见 issue #10。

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
- [x] P5 G1 生成器 v1：Go 注册处补 `x-hive-audience/name/destructive` 扩展；生成表驱动命令表
      （不生成 auth/config/一次性凭据/复杂交互命令，白名单化）；`gen --check` 字节漂移门；
      删除旧 `openapi/hive.openapi.json` 双 spec
      **结果（2026-11-14）**：服务端 `cli_operations.go` 为 65 个操作逐一登记
      `x-hive-{audience,name,destructive}`（未登记即 spec check 失败）；CLI `hive gen` 生成
      `internal/cmd/operations_generated.go`，`gen --check` 进 CI；`coverage_test.go` 三条守卫
      （生成物字节新鲜 / 操作全覆盖 / 命令可解析且 --yes 双向对表）。
      **旧 spec 删除未做**：`apps/cli`（TS）的 129 例测试仍消费 `openapi/hive.openapi.json`，
      删除随 P6（TS CLI 退役）执行。
- [x] P6 V4 发布：ldflags 版本注入、6 平台产物、SHA256SUMS、聚合仓 `hive-v<ver>`、镜像下载页；
      消歧 server 二进制同名 `hive`
      **结果（2026-11-15 定稿，Owner 改道）**：交付形态改为**单 npm 包 `fde2e-hive`**
      （包内 `binaries/<os>-<arch>/hive[.exe]` 六平台真实二进制 + 零依赖启动器 `bin/hive.js`），
      发布走 **npm OIDC trusted publishing**（Owner 配置三元组：`jixoai/fde2e-hive` ×
      `release.yml` × `npm-publish`）——无任何长期 token，原聚合仓 PAT 阻塞消解；
      聚合仓 `hive-v<ver>` 路线退役（`release-cli.yml` 已删）。
      - `.github/workflows/release.yml`：单 job（版本门 → 六平台构建 → 本平台冒烟 +
        启动器实跑 → npm pack 预检 → OIDC 发布，E409 同版本幂等）；零 artifact 中转
        （账户 artifact 配额满的绕行，self-hosted 单机池本不需要）。
      - CI（`cli.yml`）与发布全部走 self-hosted 池（仓库变量 `BUILD_POOL`），绕开
        GH-hosted 账户 billing 拦截；`cli.yml` 8/8 job 绿（含 gen 漂移门 + spec check +
        六平台交叉编译）。
      - **首发实证（2026-11-15）**：tag `v0.1.0` → run 43616006976 全绿 → `+ fde2e-hive@0.1.0`
        （OIDC 换票成功、dist-tag latest=0.1.0）；`npm i -g fde2e-hive` → `hive 0.1.0` 实测可用。
      - 后续发版：先 bump `cli/npm/package.json` version，再 `git tag v<ver> && git push origin v<ver>`
        （版本门会拦不一致）；npm 内容不可覆盖，历史版绝不重建。
      - 未做（不属于本 change 收口）：www 下载页对 hive 的静态入口——npm 已是主分发面，
        下载页如需上架，按 fde2e-release skill 在 apps-catalog 铺 catalog 骨架后再接。
- [x] P7 V2 E2E 双轮：本地全链（一次性 PG + 临时 HOME/文件凭据 + CLI token 双模式）＋生产只读链；
      HTML 图文报告；进程/数据清理证据
      **结果（2026-11-14）**：本地 53 步 `unexpected failures=0`；生产部署（schema 14）后
      health/whoami/overview/accounts/invites/settings/endpoints/webrtc/capabilities/skills(74)/tokens
      全 0；admin CLI 令牌可执行 console 操作、自服务 PAT 仍 403；报告
      `https://local-gaubee-hive-cli-admin-ops.fde2e.com/report.html`；
      serve 已停、临时凭据已删、生产验证令牌（cli + self_service 各一）已吊销。
      E2E 复现环境与脚本：`cli/scripts/e2e/`（README + 00-setup + 01-login + 10-chain）。
- [x] P8 契约收口：`--dry-run/--quiet/--debug/config unset` 补齐或显式废弃并改 spec；
      匿名 `hive api --anonymous`；动态 completion；文档删除旧 spec 路径
      **结果（2026-11-14）**：`--dry-run` 在 apiclient 单点拦截（全部 API 调用 + `skills download`
      零网络/零落盘，计划打印后哨兵返回 exit 0，不要求 `--yes`）；`--quiet` 只隐藏 info；
      `--debug` 仅打元数据（方法/路径/状态/字节数，不打印 body/Authorization）；
      `config unset`（幂等，空表剪枝）；`hive api --anonymous` 零凭据且无需登录。
      completion 维持 cobra 静态生成（`hive completion <shell>`），命令树变更后重生成脚本。
      新增测试 `contract_closeout_test.go`（零网络/无凭据/幂等/匿名四组）。
      **旧 spec 路径删除**仍随 P6（TS CLI 退役）执行。
- [x] P9 浏览器会话面白名单：auth login/logout/password/register/registration-policy/
      username-available 明确标注「仅网页会话」，CLI 不提供并给出替代路径
      **结果（2026-11-14）**：六条 browser 端点写入 `hive --help` 根帮助与 CLI README
      「仅网页会话可用的操作」表；覆盖守卫要求每条排除理由，新增 browser 端点先红。
