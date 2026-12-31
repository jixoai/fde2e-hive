# app-catalog Specification (delta: feat-hive-center-management)

## ADDED Requirements

### Requirement: 应用中心公开信息登记

Hive 管理端 SHALL 提供 center.fde2e.com 的公开信息登记与发布：管理员可登记应用名称/简介/描述/
分类/类型/发布者/关键词，并发布为 `api/v1/app-public/<key>.json` 与 `index.json` 增量包。
字段约束 MUST 与主仓 catalog 一致（名称≤64、简介≤40、描述≤800、关键词≤16×32、分类与类型枚举、
key slug 且非 64 位 hex）。登记与发布 MUST 写审计且同事务；未配置 `CENTER_PUBLISH_DIR` 时发布
MUST 返回 503 `E_CENTER_PUBLISH_UNCONFIGURED` 且登记行仍可保存；未配置 `CENTER_ORIGIN` 时列表
MUST 返回 503 `E_APP_NOT_CONFIGURED`。

#### Scenario: 登记并发布应用公开信息

- **WHEN** 管理员在「应用中心」页编辑 `account` 的公开信息并保存，然后点击「发布信息」
- **THEN** `PUT /api/admin/center/apps/account` 校验通过并写入 `center_apps` 与 `center.app.update`
  审计；`POST /api/admin/center/apps/account/publish` 写出 `api/v1/app-public/account.json` 与
  `index.json`，回写 `published_at` 并写 `center.app.publish` 审计；列表发布状态变为「已发布」，
  再次编辑后变为「有更新待发布」

### Requirement: 应用中心图标母图登记与七档发布

Hive 管理端 SHALL 支持图标母图登记与发布：上传非隔行 8-bit `image/png` 母图（正方形 512..1536 px、
≤8 MiB）后校验并派生 16..1024 七档与 Hive 命名空间图标集哈希（`hive-local-v1`），保存母图与 128px
预览；发布写 `icons/<key>/<size>.png`、`icons/<sha256>/<size>.png` 并合并 `icons/index.json`。登记
与发布写审计；未配置发布目录 503。

#### Scenario: 上传图标母图并发布七档阶梯

- **WHEN** 管理员上传 1024×1024 PNG 母图到 `POST /api/admin/center/icons/account` 后点击「发布图标」
- **THEN** 上传校验 PNG 与尺寸，派生七档并计算图标集哈希，保存母图与 128px 预览
  （`GET /api/admin/center/icons/account/preview` 返回 `image/png`、no-store、nosniff）；发布写出
  `icons/account/<size>.png` 与 `icons/<sha256>/<size>.png`（名称路由与哈希路由字节一致），并在
  `icons/index.json` 中合并 `account` 条目（带 `namespace:hive-local-v1`；保留既有 `chat` 等 CI 条目）

### Requirement: 图标管线并发门与上传边界

图标派生 MUST 以 capacity-1 门串行化（上传读体前占门、发布重派生时占门，占用中 429
`E_RATE_LIMITED` + Retry-After）；上传（20/分 burst 10）与发布（30/分 burst 10）按管理员限流。
上传体 MUST 只读一次且 ≤8 MiB、60s 读截止，Content-Type 须为 `image/png`。

#### Scenario: 图标管线并发与上传限制

- **WHEN** 第一个图标派生占用 capacity-1 门时第二个上传到达；或同一管理员超过上传预算；或上传体
  超过 8 MiB / 读超时；或 Content-Type 不是 image/png
- **THEN** 并发第二请求与超预算 429 `E_RATE_LIMITED`（带 Retry-After）；超 8 MiB 413
  `E_CENTER_ICON_TOO_LARGE`；读超时 408 `E_CENTER_ICON_TIMEOUT`；非 image/png 400 `E_VALIDATION`

### Requirement: 图标母图为非隔行 8-bit 且内存有界

图标输入 MUST 为非隔行 8-bit PNG 正方形 512..1536 px、≤8 MiB；16-bit 与 Adam7 隔行母图 MUST 在
解码前拒绝（400 `E_VALIDATION`，提示导出 8-bit）。图标处理 MUST 在 48 MiB api 容器
（`GOMEMLIMIT=24MiB`、`GOGC=50`）内以有界内存完成：上传体落临时文件、按行流式解码（palette 条目
按 stdlib 合并路径舍入以与参考解码逐字节一致）、非保留阶梯流式过滤哈希、上传只保留 128px 预览、
母图分块写库/分块读回、发布逐档编码直写文件且不保留整批阶梯字节；截断 PNG 与坏 CRC MUST 拒绝。

#### Scenario: 16-bit 拒绝与 8-bit 噪声有界内存

- **WHEN** 管理员上传 1536² 16-bit PNG（~7-8 MiB），或上传 1536² 8-bit 随机噪声 PNG（~7 MiB）
  后立即在同一进程发布图标
- **THEN** 16-bit 返回 400 `E_VALIDATION`（「图标母图须为 8-bit PNG」）且服务不 OOM；8-bit 噪声
  上传 200、立即发布 200，四十八兆容器 `memory.events` max/oom 为 0；上传体落临时文件、发布按
  1 MiB SQL 分块流式读母图、逐档编码直写文件（不保留整批阶梯字节）；截断 PNG（无 IEND）与
  16-bit 均被拒绝

### Requirement: 拒绝覆盖中心 CI 生成的图标

中心 `/icons/index.json` 中已有 CI 生成条目（无 Hive namespace）的 key，其发布 MUST 返回 409
`E_CENTER_ICON_OWNED_BY_CI` 且不改动 index/名称路由文件；`icons/index.json` 已存在但不可解析时
发布 MUST fail-closed 不覆盖。

#### Scenario: 拒绝覆盖中心 CI 生成的图标

- **WHEN** 管理员对中心 `/icons/index.json` 已有 CI 条目（无 namespace，如 `chat`）的 key 点击「发布图标」
- **THEN** 返回 409 `E_CENTER_ICON_OWNED_BY_CI`，`icons/index.json` 与 `icons/<key>/` 不被改动；
  页面显示「中心 CI 生成」并禁用上传/发布按钮，提示在主仓 `apps-catalog/icons/<key>/master.png` 更新

### Requirement: 应用中心管理面合并读取与权限边界

Hive 管理端列表 SHALL 合并 center manifest、`/icons/index.json` 与 Hive 本地登记，并在管理页
提供「登记新应用」入口（输入 key → `PUT /api/admin/center/apps/{key}` 建初始登记行，随后可编辑/发布）；
center 读取失败 MUST 以 `degraded` 体现并仍返回本地登记，不返回 500。管理面端点 MUST 仅 internal
admin 可用（非 admin 403、未登录 401；self-service PAT 403）；非法输入与未登记对象 MUST 分别返回
400 `E_VALIDATION` 与 404；写入的文本含 NUL/非 UTF-8、关键词为空数组或空白项、publisherId 非
`fde2e`、名称/简介/描述/关键词超长 MUST 400。

#### Scenario: 非法输入与权限边界

- **WHEN** 非管理员调用任一 `/api/admin/center/*` 端点；或上传非 PNG / 256×256 / 非正方形母图；
  或提交名称/简介/描述为空的公开信息；或发布未在 Hive 登记的应用/图标
- **THEN** 非管理员 403（未登录 401）；非法公开信息/图标 400 `E_VALIDATION`；未登记 404；均不落库、
  不改动中心静态文件

#### Scenario: 中心站点不可达时降级展示

- **WHEN** center.fde2e.com 的 manifest 或 icons/index.json 读取失败
- **THEN** `GET /api/admin/center/apps` 返回 200，`degraded` 列出失败块（`manifest`/`icons`），
  页面显示「部分中心数据读取失败」提示并继续展示 Hive 本地登记；仅 `CENTER_ORIGIN` 未配置时返回
  503 `E_APP_NOT_CONFIGURED`
