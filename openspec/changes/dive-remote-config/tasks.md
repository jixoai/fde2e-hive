# dive-remote-config — Tasks

## 0. 规格与契约

- [x] 0.1 proposal / design / specs 增量落盘
- [x] 0.2 CLI 元数据与 scope 白名单登记（`cli_operations.go` / `security.go`）

## 1. 后端

- [x] 1.1 迁移 `0023_dive.sql`
- [x] 1.2 `httpapi/dive.go`：profiles/device/sync/save/offline 全部操作
- [x] 1.3 密钥 AES-256-GCM 加密 + 掩码/明文规则
- [x] 1.4 长轮询 revision 广播 + 在线窗口
- [x] 1.5 OpenAPI `spec emit` + CLI `gen` + `spec check`
- [x] 1.6 Go 契约测试 `dive_test.go`（含跨账号/跨设备隔离、密文、长轮询）

## 2. Web

- [x] 2.1 `/apps/dive` 页面（配置档 / 设备 / 编辑 / 另存副本）
- [x] 2.2 页面单测与 typecheck

## 3. 验证

- [x] 3.1 `TEST_DATABASE_URL=... go test ./... -count=1`（全绿）
- [x] 3.2 `pnpm test` / `pnpm typecheck`
- [x] 3.3 `pnpm lint:cli`（Go spec lint-cli + CLI tests）

## 4. 安全红队修复（P0/P1 清零；主代理复核后提交）

- [x] 4.1 **P0-1 设备凭据隔离**：迁移 `0024_dive_device_secret.sql` 增 `dive_devices.secret_hash`
  （sha256 hex check）；`register` 必填 `secretHash`（64 hex），冲突不匹配/旧设备无 secret 404；
  新增 `X-Dive-Device-Secret`，所有 device-scoped 机器请求（profiles list/get/update/delete 带
  deviceId、active-profile/heartbeat/sync/save-profile/offline、copy）强制 sha256 常量时间比对，
  失败统一 404；机器 list 不带 deviceId 只返回 shared；devices 列表不泄露 hash；旧无 secret 设备
  不可冒用/接管（alpha 零兼容）。
- [x] 4.2 **P1-1 write-only scope 掩码**：`save-profile` 内嵌 `snapshot.activeProfile` 仅浏览器
  会话或带 `dive:read` 令牌明文；仅 `dive:write` 时 api_keys 掩码；write-only shared/copy 回归测试。
- [x] 4.3 **P2-1 api_keys 语义**：省略＝保持；`api_keys:null`＝清空全部；vendor null/空串＝删除该
  vendor；掩码＝保持；新值＝覆盖；生命周期测试 + OpenAPI/openspec 对齐。
- [x] 4.4 Go 测试覆盖：同账号 A/B 设备伪造矩阵（无/B secret/错 secret 全 404）、A 自有 secret 与
  浏览器属主正常、旧设备不可冒用、write-only save-profile、api_keys 生命周期。
- [x] 4.5 契约再生：`go run ./cmd/hive spec emit`、`go run . gen --check`（CLI 生成表无漂移）。
- [x] 4.6 独立复核与提交/推送：已提交 510fe87 并推送 main；独立复核确认无剩余 P0/P1。
- [x] 4.7 B 链路复核 P2 收口：create profile 响应补 `api_keys` 掩码；掩码识别统一为任意以 `•` 开头即保持
  （对齐 Dive `materialize` 的 `startswith("•")`）；`platform`/`appVersion` 按 rune 安全截断，消除多字节
  截断导致的非法 UTF-8 500；OpenAPI 描述再生 + 回归测试（`TestDiveRegisterDeviceMultibyteTruncation`）。
- [x] 4.8 C 轴视觉/设备门禁修复（独立 C 基线复核发现 2 P1，提交 `4b4581f`）：
  - C-P1-1 新建/编辑配置档弹窗 375/390 横向溢出：`Textarea` 基类 `min-w-0` + `DialogContent grid-cols-1` +
    `form`/字段 `grid min-w-0`，阻断 `field-sizing-content` + 长 placeholder 撑开 grid 轨道；四档探针 375/390
    `sw==cw`（343/343、358/358），按钮在视口内且可点击，textarea 自动高度/placeholder 保留。
  - C-P1-2 destructive 按钮对比度：`bg-destructive/5 hover:/7 dark:bg-/7 dark:hover:/9` 并补 `data-variant` 保留
    solid-glass 描边/内高光；暗 4.84/4.70、亮 4.88/4.71（normal/hover），同页最小文本 ≥4.75。

## 审查门禁（交付前必须全勾）

- [x] **A 安全红队**（独立子代理）：未登录/错 scope/跨账号/跨设备/密钥泄露/长轮询越权
  — 首轮发现 P0-1/P1-1/P2-1 已修复并回归（见 §4），独立复核确认无剩余 P0/P1
- [x] **B 功能与链路红队**（独立子代理）：Dive 设备注册→选档→同步→共享保存→另存副本
  — 独立 B 复核确认通过（2026-12-18）：Hive `TestDive` 7 项 + `-race`（11.647s）+ `spec check` +
  `cli gen --check` 全过；Dive `tests/test_dive_*.py` 51 passed + config/CLI 49 passed + OpenSpec valid。
  复核发现的 Dive 同步容错 P1-1/P1-2 与 on_error 回调 P1 已由 `dive-sync-resilience`（`3237672` + `279d853`）
  修复并复核清零；Hive P2-1/2/3 已由 `0c977af` 修复并复核。残余 P2 进 backlog（见下）。
- [x] **C 视觉与设备红队**（独立子代理）：Web 页四档截图与五态
  — 2026-12-18 两轮独立 C 复核闭环：基线 51 张真实浏览器截图（375/390/768/1440 × loading/empty/error/
  forbidden/success，暗/亮 + 设备页签）991 checks，gate 798 中 21 失败，P0=0/P1=2；修复 `4b4581f` 后独立重跑
  51 张截图 + 9 张补充证据，gate **798/798 全过**，P0=0/P1=0，P2=6 类 backlog（768 顶栏折行、移动端热区、
  文字 alpha 修饰、aria-modal/背景 live、CardTitle 语义、sr-only 英文）。报告本地
  `.agents/reports/hive/dive-web-2026-12-18{,-rerun}/report.html`（不入库）；进程/端口已回收。
- [x] **P0/P1 清零**；P2 进 backlog
  — P0-1/P1-1（设备凭据隔离、write-only 掩码）、P2-1（api_keys 语义/创建掩码/掩码前缀/UTF-8 截断）已清零；
  独立 B 复核无剩余 P0/P1。P2 backlog：Hive/Dive `base_urls` 校验契约未统一（Hive 接受但 Dive 物化拒绝，
  已不杀循环/保留本地文件，可恢复）；停止中在途长轮询 3s join / ~40s HTTP timeout 有界尾部；
  shared 保存无 version/If-Match 乐观并发；多实例长轮询仅进程内广播；无设备解绑/secret reset；
  未注册设备 `profile list/show` 仍 404；删除 active 后本地旧物化文件保留（离线策略待产品语义确认）；
  `docs/hive-api.md` 仍有 `active-config`/平台示例漂移。
