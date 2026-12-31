# feat-hive-center-management — Tasks

- [x] 1.1 迁移 `0060_center_registry.sql`：`center_apps`（公开信息覆盖层，key 格式/非 64hex/summary≤40/分类枚举/关键词≤16 CHECK + published_at）与 `center_icons`（母图/预览 bytea、母图与图标集哈希、宽高 512..1536 正方形 CHECK、固定七档尺寸 + published_at/published_sha256）；Down 删表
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

## 复核返修（PR #58 复核 NO-MERGE → 返修）

- [x] R1 P1-1 图标管线内存门禁：`api.centerIconGate` capacity-1 门（占用 429 `E_RATE_LIMITED` + Retry-After 1s，等待上限 2s）包住上传与发布重派生；上传中间件 `centerIconUploadMiddleware` 在 huma 读体前执行 admin 门/每管理员 20/分（burst 10）限流/仅 `image/png`/8 MiB → 413 `E_CENTER_ICON_TOO_LARGE`/60s 读截止；发布 30/分；`ProcessIcon` 改 8-bit 直接采样 + DefaultCompression（16-bit/1536 母图 ~0.2s、heapDelta ~10–18MB）；`server/docs/contract.md` §5.3 记预算；测试 `TestCenterIconGateAndRateLimit`（并发 429 + 限流 429）
- [x] R2 P1-2 图标哈希命名空间：`HiveIconHashNamespace = "hive-local-v1"`，`icons/index.json` 条目带 `namespace`；`Publisher.PublishIcon` 拒绝覆盖无 namespace 的 CI 条目（`ErrIconOwnedByCI` → 409 `E_CENTER_ICON_OWNED_BY_CI`），D TO 钩子 `ensureIconNotCIFlag`（中心 index/manifest 判定）；列表 DTO `iconOwnedByCi`；chunk-filter golden-vector 单测 `TestPNGChunkFilterGoldenVector`（固定输入/固定 sha + 附属 tEXt 不影响）
- [x] R3 P1-3 UI 登记新应用：页头 + 空态「登记新应用」按钮 → `CenterAppCreateDialog`（key 校验/重复拒绝 → PUT → 打开编辑弹窗）；测试 3 例（新建→编辑、空态 CTA、CI 图标禁用）
- [x] R4 P2 发布索引 fail-closed + 进程内 mutex（`loadIconIndex` 解析失败 `ErrCorruptPublishState` 不覆盖；`lockForDir` 串行化读-改-写）；并发 8 路 publish 测试 `TestPublisherFailClosedAndConcurrency`
- [x] R5 P2 写文件/DB 顺序与 heal：静态包先写、同 tx 内 heal + published 标 + audit（`healed` 审计键入 allowlist）；heal 测试（篡改 `icon_sha256` 后 publish 自愈且 `meta.healed=true`）
- [x] R6 P2 上传体：中间件自限 8 MiB（typed 413 可达）、强制 `Content-Type: image/png`（octet-stream 400）、>1 MiB 体不被 huma 默认拦；NUL/非 UTF-8/空关键词列表/空白关键词/publisherId 非 fde2e 400；`centerValidationError` path.key 位置；母图放宽 512..1536（对齐主仓 1024/1536 母图，迁移 CHECK 同步）；测试补齐
- [x] R7 P2 上游与配置：`fetchCenter` 5s 短缓存（degraded 不缓存）+ `invalidateCenterCache`；`publisher.Usable()` 可写探测（列表 `publishConfigured` 反映真实可写）；`hive-env-check` `CENTER_ORIGIN` 必须 https
- [x] R8 P2 前端：`iconSource`/`iconLibrarySource` 无预览不再回退 preview、`centerOrigin()`（VITE_CENTER_ORIGIN 可覆盖）、只读 banner 不覆盖错误态、只读禁用全部发布按钮、icons tab degraded 合并、创建对话框 key 校验；测试修正 read-only + mock 顺序
- [x] R9 P2 测试补强：7 端点 admin 门禁遍历（含 self-service PAT 403）、8MiB 413、1MiB+ 体、nosniff、summary>40/description>800、迁移 Down 走 goose `DownTo` + 重新 Up

## 第二轮复核返修（PR #58 @6f68c79d NO-MERGE → 返修，P1-1 内存预算）

- [x] R10 P1-1 拒绝 16-bit/隔行母图：`ProcessIcon` 先 `png.DecodeConfig` 判定 `is16BitPNGModel`（RGBA64/NRGBA64/Gray16）→ `ErrIconBitDepth`；流式解码器 `parsePNGHeader` 拒绝深度 16 → `ErrIconBitDepth`、interlace=1 → `ErrIconInterlaced`；HTTP 映射 400 `E_VALIDATION`（文案「图标母图须为 8-bit PNG」+ 导出 8-bit 提示）；测试 `TestProcessIconRejectsBadInputs`（16bit rgba64/gray16/interlaced/2048 dims）+ HTTP 上传 16-bit 400/8-bit 1024 200
- [x] R11 P1-1 去掉整请求体副本（方案 a）：`centerIconUploadMiddleware` 在占住 capacity-1 门后按 Content-Length 定容读一次请求体（LimitReader ≤8 MiB+1，60s read deadline），字节放 `centerIconBodyKey{}` 上下文；`centerIconUploadInput` 不再含 `RawBody`（huma 不读体），OpenAPI requestBody 在注册后显式 attach（image/png binary required，`spec emit` 产物保持）；超限 413 `E_CENTER_ICON_TOO_LARGE`、读超时 408 `E_CENTER_ICON_TIMEOUT`
- [x] R12 P1-1 流式解码+盒式滤波+流式哈希（`internal/center/pngstream.go`）：非隔行 8-bit 逐行过滤重建（5 种 filter、全部 8-bit 色型：grayscale 1/2/4/8+gray、truecolor+tRNS、palette+tRNS、gray+alpha、RGBA）直接输出 NRGBA；>1024 母图解码时即按 `resizeSquare` 精确权重盒式滤波到 1024 基图（不分配 1536² RGBA）；非保留阶梯（upload 只留 128px 预览，`ProcessIconForUpload`）经 `pngFilterHashWriter` 直接流式过滤哈希，不物化 PNG 字节；`encodePNG` 缓冲按最坏扫描线预分配、非保留尺寸释放引用
- [x] R13 P1-1 母图分块写库：`UpsertCenterIconMeta`（首块 ≥1B 满足 CHECK）+ `AppendCenterIconMaster`（1 MiB 分块）避免单个 ≤8 MiB bytea 参数把 pgx 扩展查询缓冲撑到 16 MiB；`GetCenterIconMaster` 读回全量；upload tx 先 `ProcessIconForUpload`（只留 128px）再分块写，publish/heal 复用同一分块路径
- [x] R14 P1-1 实测自证（48m 容器 arm64 真实 `hive serve`，`GOMEMLIMIT=24MiB GOGC=50`）：1536² 8-bit 噪声 7.08 MiB → 200，cgroup peak anon 33.1~35.3 MB（idle ~18MB，delta ~15-17MB）、VmHWM 63~66 MB（含 ~25MB 文件页）；1536² 8-bit 真实母图 2.75 MiB → 200，peak anon 27.4~29.0 MB、VmHWM 56~58 MB；1536² 16-bit 8.1 MiB → 400，peak anon 25.8~26.7 MB、无 OOM；publish 噪声母图七档（`icons/index.json` 合并）→ 200，peak anon 40.4~41.2 MB、ca 48m 不 OOM；`ProcessIcon` 单测内存用例 `TestProcessIconMemoryBudgetWorstCase`（`debug.SetMemoryLimit(24MiB)` + GOGC=50，HeapAlloc ≤40 MiB 断言）
- [x] R15 P1-1 文档更正：`server/docs/contract.md` §5.3 改写为实测数字（8-bit/非隔行、容量 1 门+20/分+30/分+8MiB+60s 读截止、流式管线、三例实测）；`deploy/hive/docker-compose.go.yml` 注释与 README §2.1 `CENTER_ORIGIN`/`CENTER_PUBLISH_DIR`（挂载建议、publishConfigured/503、CI 整份重写与增量目录持久化边界）
- [x] R16 P2 三项：`center-page.tsx:7` 注释 512..1536；`publisher.Usable()` 单测 `TestPublisherUsable`（nil/未配置/不存在/非目录/只读/可写且不残留 probe）；`fetchCenter` 5s 缓存+不缓存 degraded+发布失效 测试 `TestCenterFetchCacheAndInvalidate`；前端 `publishConfigured` 按 tab 各取 `appsQuery`/`iconsQuery`，banner 仅在两者都未配置时显示，测试 2 例（apps false/icons true 图标发布可用；icons 查询失败不影响 apps 发布）
- [x] R17 P2 测试与清理：16-bit/8-bit 色型参考路径逐字节对比（`TestProcessIconAccepts8BitColorTypes`）、1536→1024 盒式滤波与 `resizeSquare` 参考对比（含 alpha，`TestProcessIconBoxFilterMatchesReference`）、`ProcessIconForUpload` 仅留 128px 且哈希一致（`TestProcessIconUploadRetainsOnlyPreview`）；删除临时 probe 代码与容器/网络；`server/go.mod`/`go.sum` 未变
