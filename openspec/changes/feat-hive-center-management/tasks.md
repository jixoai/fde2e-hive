# feat-hive-center-management — Tasks

- [x] 1.1 迁移 `0060_center_registry.sql`：`center_apps`（公开信息覆盖层，key 格式/非 64hex/summary≤40/分类枚举/关键词≤16 CHECK + published_at）与 `center_icons`（母图/预览 bytea、母图与图标集哈希、宽高 512..1024 正方形 CHECK、固定七档尺寸 + published_at/published_sha256）；Down 删表
- [x] 1.2 sqlc 查询 `center.sql`（List/Get/Upsert center_apps、List/GetMaster/GetPreview/Upsert center_icons、SetCenterAppsPublished、SetCenterIconPublished）+ `sqlc generate` 生成物
- [x] 1.3 `internal/center`：`registry.go`（key/public info/icon name 校验，镜像主仓 catalog 规则）、`client.go`（manifest + icons/index.json 读取，404/不可达分类，不泄漏上游正文）、`icons.go`（PNG 校验、box 降采样七档、IconSet 哈希 = 关键块拼接 sha256）、`publish.go`（原子写 app-public JSON/index、icons 名称/哈希路由、合并 icons/index.json）
- [x] 1.4 `internal/center` 单测：图标阶梯/确定性/坏输入、校验、发布增量包（保留既有 index 条目）、client（404/不可达/nil）
- [x] 1.5 配置 `CENTER_ORIGIN`（默认 https://center.fde2e.com，bare origin/生产 https 校验）与 `CENTER_PUBLISH_DIR`（可选绝对路径）；`config_test.go` 新用例；compose/env.example/`hive-env-check` 同步
- [x] 1.6 `httpapi/center_admin.go` 7 端点（apps list / icons list / app put / app publish / icon upload / icon publish / icon preview）+ apierr `E_CENTER_PUBLISH_UNCONFIGURED` + 审计事件与 allowlist 键 + humanize 标签
- [x] 1.7 CLI 投影：7 个操作标 browser-only（`cli_operations.go` + `// hive-cli:ignore:` 注释）；`spec emit` + `spec lint-cli` + CLI `gen`
- [x] 1.8 Go 集成测试 `center_admin_test.go`（临时隔离库建/迁/DROP）：admin 门、合并视图、降级、公开信息校验、PUT/发布/审计、stale 状态、图标上传/预览/发布七档/合并 index、未配置 503、非法输入 400/404；迁移测试 `TestMigration0060CenterRegistry`
- [x] 1.9 前端：`routes/admin/center-page.tsx`（应用目录/图标库两视图、编辑弹窗、上传/发布、只读提示、五态）、`api.ts` 类型与 7 方法、`nav-items.ts`（StoreIcon 入口 + ROUTE_META）、`router.tsx`（`apps/center` AdminOnly）
- [x] 1.10 前端单测 `center-page.test.tsx`（加载/空/错/降级/只读/编辑校验/发布/上传拦截超限/图标库）+ nav/router 断言更新
- [x] 1.11 OpenSpec change `feat-hive-center-management`：proposal + app-catalog/console-ux 增量 + tasks；`openspec validate --strict` 0 issue
