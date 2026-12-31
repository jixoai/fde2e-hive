# Proposal: feat-hive-center-management —— Hive 管理端新增「应用中心（Center）」管理面

## Why

Owner 需求 6：「hive 中也要包含 center 站点的管理」。同时 Owner 定调：account 站点图标等
**应用公开信息（名称/简介/描述/分类/关键词/图标）都将上传到 center.fde2e.com**，成为项目标准；
center.fde2e.com（FDE2E 应用中心）正在从「安装/更新目录」扩展为全部 FDE2E 应用的公开信息与图标
注册表。

现状：Hive 管理端只有「应用目录」/apps（Hive 自己的应用发布状态/授权），没有任何 center.fde2e.com
的管理入口；center 站点是 CI 从主仓 apps-catalog 生成的静态站（/api/v1/manifest、/icons/<key>/<size>.png、
/icons/index.json），没有运行时写 API；Hive 配置也没有 CENTER_* 项。

## What Changes

1. **Hive 管理端「应用中心」页** `/apps/center`（应用分组，admin-only，`requireAdminConsole`）：
   - **应用目录视图**：合并读取 center `/api/v1/manifest` 与 `/icons/index.json`，叠加 Hive 本地登记
     （公开信息覆盖层 `center_apps`、图标母图登记 `center_icons`）；每个应用展示图标（本地 128px 预览
     或 center 图标库 64px 路由）、发布状态（未登记/待发布/已发布/有更新待发布）、分类/类型中文映射、
     是否在中心目录/图标库、最新版本；提供「编辑信息」「发布信息」「上传图标」「发布图标」操作。
   - **图标库视图**：列出 center 图标库条目（名称、尺寸阶梯、哈希）并叠加本地图标登记与发布状态，支持发布。
   - 五态：加载骨架、空态、可重试错误、权限不足（路由 AdminOnly）、成功 Toast；center 读取失败时
     页面降级展示（degraded 提示）并保留本地登记；未挂载发布目录时显示只读提示。
2. **后端 BFF（`server/internal/httpapi/center_admin.go`，`/api/admin/center/*`）**：
   - `GET /api/admin/center/apps`、`GET /api/admin/center/icons`：center 静态数据 + Hive 本地登记合并；
     `degraded` 列出读取失败的块；`CENTER_ORIGIN` 未配置返回 503 `E_APP_NOT_CONFIGURED`。
   - `PUT /api/admin/center/apps/{key}`：登记/修改应用公开信息（与主仓 catalog 校验同规则：
     名称≤64、简介≤40、描述≤800、关键词≤16×32、分类/类型枚举、key slug 且非 64 位 hex）。
   - `POST /api/admin/center/apps/{key}/publish`：把登记行写入 `CENTER_PUBLISH_DIR/api/v1/app-public/<key>.json`
     并重建 `index.json`，回写 `published_at`；未配置发布目录 503 `E_CENTER_PUBLISH_UNCONFIGURED`。
   - `POST /api/admin/center/icons/{key}`：原始 PNG 母图上传（正方形 512..1024 px、≤8 MiB，按 PNG 魔数
     与解码校验），服务端按与主仓 gen-api 相同规则派生 16/32/64/128/256/512/1024 七档 PNG 与图标集
     哈希（sha256 链，只取 IHDR/PLTE/IDAT/IEND 关键块），保存母图与 128px 预览到 `center_icons`。
   - `POST /api/admin/center/icons/{key}/publish`：从登记母图重新派生阶梯，写入
     `CENTER_PUBLISH_DIR/icons/<key>/<size>.png`（名称路由，no-cache）与
     `CENTER_PUBLISH_DIR/icons/<sha256>/<size>.png`（内容寻址，immutable），并合并
     `icons/index.json`（保留 CI 生成的 catalog 图标条目）。
   - `GET /api/admin/center/icons/{key}/preview`：读取本地 128px 预览 PNG（no-store、nosniff）。
   - 所有写操作与审计同事务：`center.app.update` / `center.app.publish` / `center.icon.update` /
     `center.icon.publish`；审计 allowlist 补 `iconSha256`/`masterSha256`/`publishPath`/`bytes`/
     `pixelWidth`/`pixelHeight`。
3. **数据模型**：迁移 `0060_center_registry.sql` 建 `center_apps`（公开信息覆盖层，主键 key，带
   key 格式/非 64hex/summary 长度/分类枚举/关键词数 CHECK 与 `published_at`）与 `center_icons`
   （母图 bytea、128px 预览、母图/图标集哈希、宽高 512..1024 正方形 CHECK、尺寸数组固定七档、
   `published_at`/`published_sha256`）；Down 删表（Alpha 零兼容）。
4. **配置**：`CENTER_ORIGIN`（默认 `https://center.fde2e.com`，只接受 bare origin，非 development
   必须 https）、`CENTER_PUBLISH_DIR`（可选，已存在的绝对路径目录）；compose/env.example/
   `hive-env-check` 同步。发布目录为空时管理面只读可用（发布 503 带可读提示）。
5. **静态发布协议**：center 仍由 CI 生成 manifest 与 catalog 图标；Hive 只写增量静态包
   （`api/v1/app-public/**`、`icons/<key>/**`、`icons/<sha256>/**`、合并 `icons/index.json`），
   由 center nginx 既有 `/api/`（静态 JSON）与 `/icons/` 名称/哈希路由直接服务，无需新 nginx 路由。
6. **CLI 投影**：`/api/admin/center/*` 7 个操作均标 browser-only（控制台图像与表单面，理由入
   `cli_operations.go` + `// hive-cli:ignore:` 注释）；OpenAPI emit + CLI `gen` 表更新。

## Impact

- 后端：新增 `internal/center`（client/图标管线/publish 适配器/校验）、`center_admin.go` 切片、
  迁移 0060 + sqlc 查询、`apierr` 新码、配置字段与校验、审计/humanize 新事件。
- 前端：`routes/admin/center-page.tsx`、`api.ts` 类型与方法、`nav-items.ts` 导航/面包屑、
  `router.tsx` 懒加载路由；单测。
- 依赖：`golang.org/x/image` 未使用（自实现 box 降采样，保持内存可控）；无新增第三方依赖。
- 规格：`app-catalog` ADDED 应用中心公开信息与图标登记 Requirement；`console-ux` ADDED 管理端
  导航含「应用中心」Requirement。
- 运维（部署后续）：要让发布真正落到 center.fde2e.com，需在服务器把中心静态根（或增量目录 +
  同步脚本）rw 挂载到 hive api 容器并设置 `CENTER_PUBLISH_DIR`；当前 `docker-compose.go.yml` 仅有
  注释示例，未启用挂载。未配置时管理面仍可用（只读登记 + 503 提示）。

## Non-Goals

- 不提供中心站点 manifest/catalog 版本信息（版本、安装包、更新通道）的写入：仍由主仓 apps-catalog
  CI 生成，Hive 只管理公开信息与图标增量。
- 不新增 center 运行时写 API / 不直接改服务器 `/www/center` 的 CI 产物树（只写增量路径，不触碰
  `api/v1/manifest`、`center-feed.json`、`center-shell/`）。
- 不实现 CLI 命令面（图像上传/预览为浏览器交互面）。
- 不做发布到公网的自动化（GITHUB 工作流分发）——留待运维挂载决策。
