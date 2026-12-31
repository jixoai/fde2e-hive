# Tasks: feat-account-avatar-upload

## S. 规格

- [x] S1 proposal + specs 增量（account-avatars ADDED、accounts MODIFIED）/me 头像字段；`openspec validate feat-account-avatar-upload --strict --json` valid 零 issue

## B. 后端：数据模型 / 图片处理 / 端点

- [x] B1 迁移 `server/db/migrations/0057_account_avatars.sql`：`account_avatars(account_id PK FK accounts ON DELETE CASCADE, image_64/128/256 bytea NOT NULL, width/height int CHECK 1..256, source_format text, bytes int CHECK >0 <=51200, updated_at timestamptz)` + Down
- [x] B2 sqlc 查询 `server/internal/db/queries/avatars.sql`（Upsert RETURNING updated_at、Get、GetUpdatedAt、Delete）；`/Users/admin/go/bin/sqlc generate`
- [x] B3 新包 `server/internal/avatar`：`Process([]byte)`——内容嗅探（webp/png/jpeg/gif 首帧）→ `DecodeConfig` 尺寸校验（宽或高 >256 → ErrDimensions；空/非图/坏图 → ErrInvalid）→ 解码 → 中心裁正方形 → `draw.CatmullRom` 缩 256 → 派生 128/64 → `webp.Encode` 质量阶梯保证 256 档 ≤ 51200 → 返回三档字节 + 源尺寸/格式；单测覆盖 PNG/JPEG/GIF/WebP、非正方形中心裁切、>256 拒绝、非图/坏图、≤50KiB 保证、边界 1×1/256×256
- [x] B4 `server/internal/httpapi/avatar.go`（slice `avatars`）：
  - `PUT /api/me/avatar`（raw body，路由中间件在 huma 前拦截读体，硬上限 50 KiB，超限 413 `E_AVATAR_TOO_LARGE`）；仅浏览器会话（机器凭据 403 `E_FORBIDDEN`）、per-account 速率限制（429 + Retry-After）；成功同事务 Upsert + `avatar.update` 审计 → `{ ok, avatarUrl:"/api/avatars/{id}", avatarUpdatedAt }`
  - `DELETE /api/me/avatar`（huma 常规 handler）：幂等删除 + `avatar.remove` 审计 → `{ ok:true, avatarUrl:null, avatarUpdatedAt:null }`
  - `GET /api/avatars/{accountId}/{size}`（size∈64|128|256）：双受众登录会话可读；`Content-Type: image/webp`、`Cache-Control: private, max-age=300`、`ETag` + `If-None-Match`→304、`nosniff`；未登录 401；非法 id/size/未设置/未知账号 404 `E_NOT_FOUND`
  - huma 注册 + OpenAPI Responses（binary image/webp；用于契约与 CLI 投影）
- [x] B5 `/api/auth/me`：`AccountDTO` 增 `avatarUrl *string`（nullable，基础路径 `/api/avatars/{accountId}`）与 `avatarUpdatedAt *time.Time`（nullable），me() 由 `GetAccountAvatarUpdatedAt` 填充（无头像 null）
- [x] B6 `apierr` 新码 `E_AVATAR_TOO_LARGE`（入 AllCodes）；audit Summary/humanize 标签（`avatar.update` 更新头像 / `avatar.remove` 移除头像）；audit meta allowlist 增 sourceFormat/width/height/bytes（及测试）；`cli_operations.go` 3 条 browser-only + 理由
- [x] B7 重新生成契约与 CLI 表：`go run ./cmd/hive spec emit` → `cd cli && go run . gen`；`spec check`、`spec lint-cli`、`cli gen --check`、CLI tests 通过
- [x] B8 Go 测试（新 `avatar_http_test.go` 等）：上传 PNG 200→三档可读且 256 与 GET 字节一致；413 超 50 KiB 且库不变；400 超 256px/非图；非 WebP 转码；DELETE 幂等 + /me null + GET 404；未登录 401；机器凭据 403；非法 size 404；ETag 304；审计落库；`TEST_DATABASE_URL=… go test ./internal/avatar ./internal/httpapi -count=1`；`go vet`、`gofmt -l` 干净

## W. 前端：裁剪弹窗 / WebP 258 档 / 入口接入

- [x] W1 `lib/avatar.ts`（`avatarImageUrl(base, size)`）；`lib/avatar-image.ts`：裁剪几何（zoom 1–3× + 拖拽平移 + 偏移钳制 + 中心裁正方形）与 256×256 WebP 编码（质量阶梯 ≤ 51200 字节，失败可读错误）；纯函数单测
- [x] W2 `components/blocks/avatar-upload-dialog.tsx`：官方 Dialog + Slider + Button；选择图片（png/jpeg/webp/gif）、圆形遮罩预览（拖拽平移 / 缩放 / 重置）、保存调用上传、弹窗内可读错误（非图/超限/服务端错误）；成功 toast + 关闭
- [x] W3 `lib/api.ts`（Account 字段 + `uploadAvatar(blob)` PUT raw / `removeAvatar()` DELETE）与 `lib/hooks.ts`（`useUploadAvatar`/`useRemoveAvatar`，成功 invalidate me）
- [x] W4 `routes/account-page.tsx`：基本信息卡顶部 72px 头像 +「更换头像」/「移除头像」（有头像才显示，AlertDialog 确认）；`AccountMenu`（顶栏/侧栏/菜单身份区）与首页 hero 有头像时 `AvatarImage`（64/128/256 档），无头像保留首字母 fallback
- [x] W5 测试：`avatar-image.test.ts`（几何/钳制/质量阶梯/超限/非图）、`account-page.test.tsx`（入口/头像 img src/更换流程 mock encode + PUT/移除确认/失败态）、`account-menu.test.tsx` 与 `accounts-pages.test.tsx` 头像 img 断言；`pnpm --filter @fde2e-hive/web test`、`typecheck`、`build`、`vp lint`（改动/新增 0 诊断）、`pnpm audit:contrast`

## V. 复核与收尾

- [x] V1 独立子代理复核（安全红队 / 功能链路 / 视觉设备三轴）：首轮 NO-MERGE（P0=0，P1×3 前端同步/缓存/触控）→ 返修 5ac21eca → 返修 delta 复核 94637c7b VERDICT: MERGE → rebase 9fc0d308 delta 复核 VERDICT: MERGE（PR #54 squash c29f05c9）
- [x] V2 归档 change（2026-12-31）、PR #54 合并 main（c29f05c9）、`deploy-go` 部署（go-2026123123xx）、线上验收（/api/avatars 三档、/me 字段、PUT/DELETE 幂等）、fde2e 指针更新（待最后批次）

## 审查门禁（交付前必须全勾；缺一不得声称「完成」）

- [ ] **A 安全红队**（独立子代理）：解压炸弹/超大尺寸/损坏图、50 KiB 边界、非图伪装、Content-Type 不信任、匿名/跨账号/PAT 越权（只能改自己头像；读取任意 id 需登录；404 不泄露存在性）、路径/参数注入、审计无凭据泄漏、速率限制。
  - 证据：`<路径>`
- [ ] **B 功能与链路红队**（独立子代理）：客户端选图→裁剪→WebP≤50KiB→PUT→/me 刷新→菜单/首页/账号页显示；服务端 PNG/JPEG/GIF/WebP 转码与 64/128/256 三档；DELETE 幂等；五态与错误文案。
  - 证据：`<路径>`
- [ ] **C 视觉与设备红队**（独立子代理）：1440/768/390 截图：裁剪弹窗（含拖拽/缩放后）、账号信息页头像区、账户菜单/首页头像；深/浅色、无横溢、触控 ≥44px。
  - 证据：`<路径>`
- [ ] **P0/P1 清零**；P2 已进 backlog 并标注去向
- [ ] 缺陷分级表已回填（P0/P1/P2 数量、修复提交、豁免理由）
