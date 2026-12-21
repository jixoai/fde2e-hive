# Token API E2E 证据（2026-12-21，本地联调）

## 环境
- 本地 PostgreSQL 18：`127.0.0.1:15432`，数据库 `hive_e2e_tokenapi`（迁移 0029_token_api.sql 已应用）
- 本地 Hive：`127.0.0.1:18433`，`HIVE_ENV=development`，`MAGPIE_WEB_URL=http://127.0.0.1:18434`，`MAGPIE_WEB_KEY` 为本地假 Magpie 的测试值（非真实密钥）
- 本地假 Magpie：`127.0.0.1:18434`（`e2e/ws_probe.py` 同目录 `magpie_fake.py`，返回 masked key `sk-magpie-key-…e5a63e`、2 行用量、by.callerKey 含异 key 行用于验证过滤）
- 客户端：`fde2e-token-api` 打包后的 `.nsh/out/FDE2E Token API.app`，`FDE2E_TOKEN_API_HIVE_URL=http://127.0.0.1:18433`

## 契约层 WebSocket 全链路（`python3 -I ws_probe.py`）
- PASS welcome：`seats.used=1`，`listen=127.0.0.1:18951`，`injectHeaders.Authorization = Bearer <apiKey>`
- PASS seats 广播：第二台设备连接后 `used=2`，可见两台设备
- PASS usage.query → usage.result：`period=7d`，`callerKeys` 仅含 `key-e2e`，`rows` 仅含 `key-e2e`
- PASS invalid_device_secret：错误设备 secret 被拒
- PASS unbind：解绑设备 2 → `unbound` + seats `used=1`
- PASS 模板更新新增 `{{region}}` → 409 拒绝（不推送坏配置；版本未变）
- PASS 模板更新线路端口 → 版本递增并 `config` 推送 `magpie.aiweb.xin:28445`
- PASS revoke → `revoked` + close 4001；restore 后可重新登录 welcome
- 结论：`ALL_WS_E2E_PASSED`

## 打包应用真实联调（macOS 打包 `.app` + 辅助功能输入）
1. 启动打包应用（`FDE2E_TOKEN_API_HIVE_URL=http://127.0.0.1:18433`），登录界面截图：`login.png`
2. 输入授权码 `TK-...` 点击登录 → 进入「请求统计」界面：`logged-in.png`
   - 界面仅显示设备席位（2/3、本机/已绑定其它设备）与请求统计（2 次请求、Tokens、费用、逐行），无任何配置细节
   - 本机监听 `lsof -nP -iTCP:18951 -sTCP:LISTEN` 显示 `FDE2ETokenAPI` 正在监听 `127.0.0.1:18951`
3. Hive 端注销授权码 → 应用返回登录界面并显示「授权码已注销，连接已断开」：`revoked.png`；同时 `lsof` 显示 18951 端口已无监听（内核立即停止）
4. 恢复授权码并重新登录 → 内核再次监听 18951
5. 停止本地 Hive（模拟 WebSocket 断开）→ 应用显示「已离线」，18951 端口监听立即消失（内核停止）：`offline.png`

## 清理
- 已停止并回收本地 Hive、假 Magpie、FDE2ETokenAPI 进程；无残留 18433/18434/18951 监听


## 第四轮补测（2026-12-21）：/v1/magpie/me 与 service.query

- 本地 E2E 栈（Hive 18433 + 假 Magpie 18434，`hive` 重新编译自 cd7f6f8）：
  - `python3 -I ws_probe.py` 输出 `ALL_WS_E2E_PASSED`（11 项 PASS）：
    welcome/seats/usage.query/usage.subscribe/**service.query**/invalid_device_secret/unbind/
    模板更新 409/config push/revoke 4001/restore；其中
    `PASS service.query: /v1/magpie/me models/limits/usage proxied`。
  - 假 Magpie `/v1/magpie/me` 校验 `Authorization: Bearer sk-magpie-key-1234e5a63e`，
    返回 name/version/models(2)/limits(1, costLimit 300)/usage(today/7d/30d)。
- Go 测试（原命令复跑）：
  - `go test ./internal/magpie -count=1` → `ok ... 0.460s`（含 `TestMeProxiesGatewaySelfEndpoint`）
  - `TEST_DATABASE_URL=postgres://hive:hive@127.0.0.1:15432/hive_go_dev go test ./internal/httpapi -run TestTokenAPI -count=1`
    → `ok ... 6.224s`（含 WS `service.query` + REST `/api/token-api/magpie/me` 断言）
  - `go vet ./...` → 无输出（exit 0）；`pnpm api:spec:check` OK；`pnpm lint:cli` OK
- Web 控制台 token-api 页面单测：`pnpm vitest run src/routes/apps/token-api/token-api-app.test.tsx`
  → 15/15 passed（含 403 权限态）。
- 截图矩阵：`tools/screenshot-token-api.mjs`（四档 375/390/768/1440 × 五态
  loading/empty/error/forbidden/success，共 20 张 + manifest.json，`evidence/web-console/`）。
- 生产核对：`POST https://hive.fde2e.com/api/token-api/magpie/me` → 401（接口已上线，
  未认证拒绝）；`GET /apps/token-api` 200；`GET /healthz` `{"ok":true}`。
