# Design: feat-hive-turn-selfservice

## 1. 单一签发点与信任边界

```
Browser (Hive 登录态 cookie)
  → GET /api/webrtc/ice          [hive API：会话 + 强改密门]
      → POST /v1/turn-credentials [webrtc-worker：服务令牌 HMAC]
          → 配额/封禁/审计/铸造（既有事务）→ iceServers + quota
  ← { iceServers, ttl, expiresAt, quota }   [no-store]
```

- **Hive 不铸造凭证**：TURN 数学、配额、封禁、审计仍在 webrtc-worker（S4 已交付）；
  Hive 只把「登录用户」转换为可信的服务调用，避免第二条签发路径与第二套配额。
- **只签自己**：路由不接受 `account`/`sub`/`ttlSeconds` 请求参数；`account` 取会话用户
  username，`sub = hive-<username>`（`^[A-Za-z0-9._-]{1,64}$`），`via = "hive"`。
  防止任意登录用户为他人账号消耗配额。
- **密钥**：`SERVICE_SECRET` 只在 api/webrtc-worker 容器 env（生产同一值）；浏览器永不接触。
  `TURN_SECRET` 只在 webrtc-worker/coturn；Hive API 不读取。

## 2. 服务令牌签名（与 webrtc-worker 逐字一致）

canonical string（LF 连接）：

```
METHOD\nPATH_WITH_QUERY\nTIMESTAMP_SECONDS\nNONCE\nBODY_SHA256_HEX\nSERVICE_ID
signature = hex(HMAC-SHA256(SERVICE_SECRET, canonical))
```

请求头：`X-FDE2E-Service` / `X-FDE2E-Timestamp` / `X-FDE2E-Nonce` / `X-FDE2E-Signature`。
`packages/shared/src/webrtc-service-auth.ts` 是**客户端唯一实现**；API 测试用固定向量与
`apps/webrtc-worker/src/auth/serviceToken.ts` 对拍，防止两端漂移。

## 3. API 契约

### 3.1 成功（200）

```json
{
  "iceServers": [
    { "urls": ["stun:webrtc.fde2e.com:3478"] },
    {
      "urls": [
        "turn:webrtc.fde2e.com:3479?transport=udp",
        "turn:webrtc.fde2e.com:3479?transport=tcp"
      ],
      "username": "<expiry>:hive-<username>",
      "credential": "<base64-hmac>"
    }
  ],
  "ttl": 3600,
  "expiresAt": "2026-11-09T09:00:00.000Z",
  "quota": { "used": 3, "limit": 200, "concurrentUsed": 1, "concurrentLimit": 8 }
}
```

- `Cache-Control: no-store`；不返回 `TURN_SECRET`/签名原文。
- `quota.used`/`limit` = 24h 滚动日额度（今日配额）；`concurrent*` 为活跃凭证数。

### 3.2 错误

| 场景 | HTTP | code | 头 |
|---|---|---|---|
| 未登录 | 401 | `E_UNAUTHENTICATED` | — |
| 强改密门 | 403 | `E_PASSWORD_CHANGE_REQUIRED` | — |
| worker 并发额度耗尽 | 429 | `E_TURN_CONCURRENT_QUOTA` | `Retry-After` = worker 建议秒数 |
| worker 日额度耗尽 | 429 | `E_TURN_DAILY_QUOTA` | 同上 |
| worker 封禁 | 403 | `E_TURN_BANNED` | — |
| worker 5xx / 网络 / 签名失效 | 503 | `E_UNAVAILABLE` | `Retry-After: 5` |
| 未配置 `SERVICE_SECRET` | 503 | `E_UNAVAILABLE` | `Retry-After: 5` |

worker 的 401 **不**透传为 401（否则浏览器误判登录失效）；按依赖不可用处理并记录服务端日志。

## 4. 审计

成功签发后写 `auth_events`：`type='webrtc.credential.issue'`，`user_id`=会话用户，
`meta = { sub, ttlSeconds, expiresAt, dailyUsed, dailyLimit, concurrentUsed, concurrentLimit }`。
**不含** `credential`、`username`、密码或签名。审计写入失败 → 返回 500 `E_INTERNAL`
（与既有 fail-closed 语义一致；worker 侧 `turn.credential.issue` 仍是签发事实的权威行）。

## 5. 前端

- 路由 `/webrtc`（懒加载）；账户中心按钮 + 顶栏菜单入口。
- 状态机：`idle → loading → success | error`；`success` 内按 `expiresAt` 倒计时，归零显示
  「已过期，请重新获取」并允许重新领取。
- 今日配额：`Progress` + `used/limit`；并发额度以文字提示（`concurrentUsed/concurrentLimit`）。
- JSON 展示用只读 `Textarea`（等宽、可选中、复制按钮），复制内容即 `iceServers` 数组。
- 错误映射：429 显示建议等待秒数（`Retry-After`）；403 显示封禁说明；503 显示重试；
  全程只用 shadcn 官方底座件（Card/Button/Alert/Progress/Textarea/Badge/Empty/Spinner）。

## 6. 部署

- `deploy/hive/docker-compose.yml` api 服务新增：
  `WEBRTC_WORKER_BASE_URL: http://webrtc-worker:8806`、`WEBRTC_WORKER_TIMEOUT_MS: "5000"`；
  `SERVICE_SECRET` 已存在且与 webrtc-worker 同值（`${SERVICE_SECRET:?}`）。
- 生产为仓库外动作：重建 api 镜像（新 tag）→ `up -d api` → 冒烟
  `GET /api/webrtc/ice`（登录态）。任何生产 env 改动由主线程执行；本 change 只留待办。

## 7. 验证

- API 集成测试（真 PG `hive_test` + fake webrtc 客户端）：401、成功、429+Retry-After、
  403、5xx→503、审计无明文、忽略客户端 account。
- 签名漂移锁：shared 客户端签名 vs worker 验签器固定向量。
- Web：API 客户端单测 + 页面渲染/交互单测；typecheck/lint/build。
- 截图矩阵：390/1280 × light/dark × {idle, success, expired, quota-error, service-error}。
