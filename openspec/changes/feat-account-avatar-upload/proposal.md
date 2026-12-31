# Proposal: feat-account-avatar-upload —— 账号头像上传（客户端遮罩裁剪→WebP 256px/50KB，服务端校验/转码与 64/128/256 三档派生）

## Why

Owner 2026-12-31：「加一个功能：头像上传。注意：1. 客户端要支持遮罩裁剪，并统一转化格式成 webp，并统一限制尺寸在 256px & 50kb 以内，否则服务端会拒绝；2. 服务端要检测尺寸，如果不是 webp 那么要处理；并且要生成 64px、128px、256px 这几个尺寸」。

现状：Hive 账号只有首字母 fallback 头像（`Avatar` + `AvatarFallback`），没有头像存储、上传、裁剪或按尺寸派生；`/api/auth/me` 不下发头像字段。

## What Changes

- **数据模型**：迁移 `0054_account_avatars.sql` 新增表 `account_avatars(account_id PK → accounts(id) ON DELETE CASCADE, image_256/128/64 bytea NOT NULL, width, height, source_format, updated_at)`；sqlc 查询 Upsert/Get/GetMeta/Delete。
- **服务端图片处理**（新包 `server/internal/avatar`，纯 Go 无 cgo：`github.com/gen2brain/webp` 编解码 + `golang.org/x/image/draw` 缩放）：
  - 上传字节硬上限 **50 KiB**（51200 bytes）；超限 413 `E_AVATAR_TOO_LARGE`。
  - 先 `DecodeConfig` 检测真实格式与尺寸（WebP/PNG/JPEG/GIF，按内容嗅探不信任 Content-Type）：宽或高 **> 256px 拒绝**（400 `E_VALIDATION`，不写库、不解码像素，防解压炸弹）；非法/空/非图片 400。
  - 非 WebP 输入自动转码；所有输入中心裁成正方形（min 边居中裁切）、重采样到 256×256，并派生 64×64、128×128 两档；256 档质量循环递减确保 ≤ 50 KiB；三档统一 WebP 存库。
- **端点**（`server/internal/httpapi/avatar.go` slice，hive-cli browser-only 三项，含理由注释）：
  - `PUT /api/me/avatar`：原始二进制请求体（`RawBody []byte`，`MaxBodyBytes = 50KiB+1`），仅 accounts 受众浏览器会话（machine token 403；须先过首登强改密门）；成功同事务写 `avatar.update` 审计并返回 `{ ok, avatarUrl, avatarUpdatedAt }`。
  - `DELETE /api/me/avatar`：幂等移除头像 + `avatar.remove` 审计。
  - `GET /api/avatars/{accountId}/{size}`（size ∈ 64|128|256）：登录会话（accounts/hive 双受众）可读任意账号头像；`Content-Type: image/webp`、`ETag` + `If-None-Match`→304、`Cache-Control: private, max-age=300`、`X-Content-Type-Options: nosniff`；未登录 401、非法 id/size 或未设头像 404（不探测账号存在性）。
  - `GET /api/auth/me` 的 `account` 增 `avatarUrl`（nullable，基础路径 `/api/avatars/{accountId}`）与 `avatarUpdatedAt`（nullable RFC3339）。
- **客户端**（web）：
  - `lib/avatar-image.ts`：圆形遮罩裁剪几何（cover + zoom 1–3 + 拖拽平移、偏移钳制不出画面）与编码管线（256×256 canvas → `toBlob("image/webp")`，质量阶梯确保 ≤ 50 KiB；非图片/读取失败可读报错）。
  - `components/blocks/avatar-upload-dialog.tsx`：官方 Dialog + Slider，选图（png/jpeg/webp/gif）→ 圆形遮罩预览舞台（拖拽平移/滑杆缩放/重置）→ 保存调用 `PUT /api/me/avatar`；失败在弹窗内可读展示（含服务端 413/400 文案）。
  - `AccountPage` 账号信息卡顶部展示 72px 头像 +「更换头像」/「移除头像」；`AccountMenu`（顶栏/侧栏/菜单身份区）与首页 hero 有头像时用 `AvatarImage`（64/256 档）否则保留首字母 fallback；store 成功即时刷新 me 缓存（`avatarUrl/avatarUpdatedAt`）。
  - `api.ts`：`Account.avatarUrl/avatarUpdatedAt` 类型 + `api.uploadAvatar(blob)` / `api.removeAvatar()`；hooks 增 `useUploadAvatar`/`useRemoveAvatar`。
- **审计**：`avatar.update` / `avatar.remove` 事件 + humanize 标签 + audit meta allowlist 新键（`sourceFormat`/`width`/`height`/`bytes`，无凭据材料）。

## Capabilities

### Added Capabilities
- `account-avatars`: 账号头像上传、客户端遮罩裁剪与 WebP 转换、服务端尺寸校验/转码与 64/128/256 三档派生、头像读取缓存与权限、移除头像。

### Modified Capabilities
- `accounts`: MODIFIED「功能分配与子账号承载（schema 就绪）」的 `/me 回显` 场景补 `avatarUrl`/`avatarUpdatedAt`（nullable）。

## Impact

- 迁移 `server/db/migrations/0054_account_avatars.sql`；sqlc `internal/db/queries/avatars.sql` + 生成物。
- 新包 `server/internal/avatar/`（processor + 单测）；`server/internal/httpapi/avatar.go` + 单测；`account.go`/`auth.go`（/me 字段）；`apierr` 新码 `E_AVATAR_TOO_LARGE`；`audit.go`/`humanize.go`/`security_audit.go` allowlist；`cli_operations.go`；`server/api/openapi.json` + `cli/internal/cmd/operations_generated.go`。
- 依赖：`github.com/gen2brain/webp v0.6.4`（wasm2go 纯 Go 编解码，CGO_ENABLED=0 可构建；有系统 libwebp 时 purego 自动加速，无则回退纯 Go）+ `golang.org/x/image` 直接依赖。
- Web：`lib/api.ts`、`lib/hooks.ts`、`lib/avatar.ts`、`lib/avatar-image.ts`、`components/blocks/avatar-upload-dialog.tsx`、`components/blocks/account-menu.tsx`、`routes/account-page.tsx`、`routes/accounts/accounts-home-page.tsx` 与测试。

## Non-Goals

- 不做管理员代改他人头像 / 头像审核；不做头像历史版本（只存当前三档）。
- 不做 96/192/512 等额外档位；不做动图（GIF 取首帧，WebP 动图取首帧，其余忽略）。
- 不做头像 CDN/对象存储（存 DB bytea，256 档 ≤ 50KB 三档合计 ≤ ~80KB/账号）。
- 不做 EXIF 方向自动旋转（浏览器 canvas 与客户端裁剪切图已归正）。
