# account-avatars Specification (delta: feat-account-avatar-upload)

## Purpose

Hive 账号头像能力：客户端圆形遮罩裁剪并统一输出 256×256 WebP（≤50 KiB）；服务端校验尺寸与体积、
把非 WebP 输入转码并派生 64/128/256 三档存储，通过带 ETag 的只读端点与 `/api/auth/me` 的
`avatarUrl`/`avatarUpdatedAt` 下发给账户菜单、首页与账号信息页。

## ADDED Requirements

### Requirement: 客户端遮罩裁剪与 WebP 转换

账号信息页 MUST 提供头像上传入口（选择图片 → 官方 Dialog 内的圆形遮罩裁剪舞台）；用户 MUST 能拖拽
平移并缩放（1–3×）图片，裁剪始终为正方形且不露出画面外空白。保存前客户端 MUST 将裁剪结果绘制为
256×256 并编码为 WebP，MUST 将体积压到 **≤ 50 KiB**（质量阶梯），否则 MUST 给出可读错误并阻止发送。
非图片文件或解码失败 MUST 给出可读提示且不发起请求。上传成功后 MUST 立即刷新 `/api/auth/me` 缓存使
账号信息页、账户菜单与首页头像同步更新；移除头像 MUST 经确认/直接调用删除端点后回退首字母占位。

#### Scenario: 选图、裁剪、保存成功

- **WHEN** 用户点击「更换头像」选择一张 800×600 PNG，拖动平移并放大后点击「保存头像」
- **THEN** 客户端输出 256×256 的 `image/webp` Blob（≤51200 字节）并 `PUT /api/me/avatar`；成功后弹窗关闭、toast 提示「头像已更新」，账号信息页与账户菜单/首页立即显示新头像

#### Scenario: 客户端体积超限被压缩到 50 KiB 以内

- **WHEN** 图片内容复杂导致最高质量档输出超过 50 KiB
- **THEN** 编码器按质量阶梯降档直到 Blob ≤ 51200 字节；若所有档位仍超限则显示可读错误且不发送请求

#### Scenario: 非图片文件被拒

- **WHEN** 用户选择 `.txt` 或损坏图片
- **THEN** 弹窗显示可读错误（如「请选择图片文件」/「图片无法读取」），不发请求

### Requirement: 服务端体积与尺寸校验

服务端 MUST 对 `PUT /api/me/avatar` 的原始请求体执行硬校验：请求体 > **51200 字节** MUST 返回 413
`E_AVATAR_TOO_LARGE`；按内容嗅探（不信任 Content-Type）解码图片配置后，宽或高 **> 256px** MUST 返回
400 `E_VALIDATION`（不写库、不分配像素缓冲）；空请求体、非图片、损坏图片 MUST 返回 400 `E_VALIDATION`。
所有失败 MUST NOT 写入或覆盖 `account_avatars`，且不得修改既有头像。

#### Scenario: 超 50 KiB 拒绝

- **WHEN** 上传 60 KiB 图片（即使尺寸为 128×128）
- **THEN** 返回 413 `E_AVATAR_TOO_LARGE`，`account_avatars` 不变

#### Scenario: 尺寸超 256px 拒绝

- **WHEN** 上传 300×300 的 PNG（≤50 KiB）
- **THEN** 返回 400 `E_VALIDATION` 并提示尺寸超过 256×256，不写库

#### Scenario: 非图片拒绝

- **WHEN** 上传 `"hello"` 文本字节
- **THEN** 返回 400 `E_VALIDATION`（无法识别的图片），不写库

### Requirement: 服务端转码与三档派生

服务端 MUST 支持 WebP、PNG、JPEG、GIF（首帧）输入；输入不是 WebP 时 MUST 解码并重新编码为 WebP。
服务端 MUST 将任意输入中心裁为正方形并生成 **64×64、128×128、256×256** 三档 WebP 字节存入
`account_avatars`（image_64/image_128/image_256）；256 档 MUST ≤ 50 KiB（质量阶梯保证）。上传成功 MUST
返回 `avatarUrl` 基础路径（`/api/avatars/{accountId}`）与 `avatarUpdatedAt`，并写 `avatar.update` 审计
（无凭据材料）。`/api/auth/me` 的 `account.avatarUrl`/`avatarUpdatedAt` MUST 反映当前头像（无头像为 null）。

#### Scenario: PNG 转为 WebP 并派生三档

- **WHEN** 上传 200×200 PNG（≤50 KiB）
- **THEN** 200 `{ ok: true, avatarUrl: "/api/avatars/{id}", avatarUpdatedAt }`；库中三档均为 WebP 且尺寸分别 64/128/256；`GET /api/avatars/{id}/256` 返回 200 `image/webp` 且字节等于 image_256

#### Scenario: 非正方形输入中心裁切

- **WHEN** 上传 256×128 宽幅 WebP
- **THEN** 生成的 256 档为 256×256 正方形（中心裁切原图 128×128 再放大）

#### Scenario: /me 下发头像字段

- **WHEN** 已上传头像后请求 `GET /api/auth/me`
- **THEN** `account.avatarUrl` 为 `/api/avatars/{id}`、`account.avatarUpdatedAt` 为最新时间；移除头像后两者为 null

### Requirement: 头像读取、缓存与权限

`GET /api/avatars/{accountId}/{size}`（size ∈ `64|128|256`）MUST 要求登录会话（accounts 与 hive 双受众
均可读取），响应 `Content-Type: image/webp`、`Cache-Control: private, max-age=300`、`ETag`（内容版本）
与 `X-Content-Type-Options: nosniff`；`If-None-Match` 命中 MUST 返回 304 无正文。未登录 MUST 401；非法
size（非 64/128/256）、非法账号 id、未设置头像或未知账号 MUST 一律 404（不区分、不泄露账号存在性）。
`PUT/DELETE /api/me/avatar` MUST 只操作当前会话账号（不接受客户端指定账号 id），机器凭据 MUST 被拒
（403），并受首登强改密门与 per-account 速率限制（429 + `Retry-After`）。

#### Scenario: 登录用户读取头像

- **WHEN** 已登录账号请求 `GET /api/avatars/{id}/128`
- **THEN** 200 `image/webp`，带 `ETag`、`Cache-Control: private, max-age=300`、`X-Content-Type-Options: nosniff`；带 `If-None-Match` 重放返回 304

#### Scenario: 非法请求与未设置头像一律 404

- **WHEN** 请求 `/api/avatars/{id}/32`、`/api/avatars/not-a-uuid/64`、未设置头像的账号 `/api/avatars/{id}/64` 或未知账号
- **THEN** 均返回 404 `E_NOT_FOUND`（不返回其他信息）

#### Scenario: 未登录 401 与机器凭据 403

- **WHEN** 匿名请求头像端点，或持个人访问令牌调用 `PUT /api/me/avatar`
- **THEN** 匿名 401 `E_UNAUTHENTICATED`；机器凭据 403 `E_FORBIDDEN`（浏览器安全面，CLI 不代持）

### Requirement: 移除头像

`DELETE /api/me/avatar` MUST 幂等删除当前账号头像并写 `avatar.remove` 审计；成功返回 `{ ok: true,
avatarUrl: null, avatarUpdatedAt: null }`。删除后 `GET /api/avatars/{id}/{size}` MUST 404，`/api/auth/me`
的 `avatarUrl`/`avatarUpdatedAt` MUST 为 null；界面 MUST 回退首字母占位。

#### Scenario: 移除后回退占位

- **WHEN** 用户点击「移除头像」
- **THEN** 调用 `DELETE /api/me/avatar` 成功；随后 `GET /api/auth/me` 的 `avatarUrl` 为 null，账号菜单/首页/账号信息页显示首字母占位；再次调用 DELETE 仍返回 200 ok
