# Design: dive-remote-config

## 决策

- **认证复用现有会话/PAT 中间件**：Dive 设备通过 Hive CLI 浏览器授权获得 PAT（scope
  含 `dive:read`/`dive:write`）；控制台用浏览器会话（HasScope 直接放行）。
- **数据隔离**：所有 SQL 以 `account_id = session.AccountID` 过滤；`dive_profiles` 的
  `scope='device'` 行在机器凭据访问时必须 `device_id` 与请求一致，浏览器属主可全览。
- **设备凭据隔离（安全红队 P0-1 / 迁移 `0024_dive_device_secret.sql`）**：
  - `dive_devices.secret_hash` 存 `sha256(deviceSecret)`（64 位小写 hex，check 形状）；
    客户端在本地生成随机 `deviceSecret`，明文绝不落库。
  - `POST /api/dive/devices/register` 必带 `secretHash`；同 `(account_id, device_id)`
    已存在时 `secretHash` 必须匹配（常量时间比较），否则统一 404（不泄露存在性）；
    匹配则幂等更新 name/platform/app_version。响应不返回 secret/hash。
  - 全部 device-scoped 机器请求必须带 `X-Dive-Device-Secret`（明文 secret；服务端
    sha256 后与 `secret_hash` 常量时间比较）：profiles list/get/update/delete（带
    `deviceId`）、`devices/{deviceId}/active-profile|heartbeat|sync|save-profile|offline`、
    `profiles/{id}/copy`（body.deviceId）。不匹配/缺省/设备无 secret 一律 404，无 403 存在性
    预言；浏览器 owner 会话（非 Machine）保持现有全权、无需 secret。
  - 机器令牌 `GET /api/dive/profiles` 不带 `deviceId` 时只返回 shared 档，不得列 device
    私有档；`GET /api/dive/devices` 只返回元数据，不包含 `secret_hash`。
  - 零兼容（alpha）：旧设备行 `secret_hash IS NULL` 一律拒绝机器请求（不可冒用、不可被
    重新注册接管），需以新 `deviceId` 重新注册。
- **密钥**：`secrets_sealed` 保存 `{vendor: key}` 的 AES-256-GCM 密文；`config` 仅非敏感
  字段。`splitProfileConfig` 统一语义：`api_keys` 省略＝保持全部；`api_keys: null`＝清空
  全部 secrets；对象内 vendor 值为 `null`/空串＝删除该 vendor；掩码 `••••••••`＝保持；
  新值＝覆盖。`save-profile` 内嵌 `snapshot.activeProfile` 仅浏览器会话或具备 `dive:read`
  的令牌明文下发，仅 `dive:write` 令牌时 `api_keys` 掩码（P1-1）。
- **长轮询**：`GET /api/dive/devices/{deviceId}/sync?revision=N&wait=25`；`dive_account_states.revision`
  在每次配置档/选档/保存/删除变更时事务内 +1；`diveHub` 进程内按账号唤醒等待者，超时兜底。
- **在线**：`last_seen_at` 在 register/heartbeat/sync 刷新；`online = now-last_seen_at <= 60s`；
  `offline` 清空 last_seen。
- **保存二选一**：`POST .../save-profile` `{mode:"shared"|"copy"}`：shared 更新原档（version+1，
  设为该设备当前档）；copy 新建 `scope=device` 副本（绑定该设备）并切换当前档。
- **审计**：`dive.profile.create|update|copy|delete`、`dive.device.register|select_profile`；
  meta 只含 id/name/version/deviceId，绝不含 config/密钥。

## 风险

- 多实例部署下长轮询仅本实例唤醒，最坏收敛时间 = wait（25s）。
- `AUTH_SECRET` 缺失时保存 api_keys 返回 503（fail-closed）；无密钥配置档仍可用。
- 设备升级（alpha 零兼容）：旧设备必须换新 `deviceId` 重新注册并保存 secret；不提供
  旧设备无 secret 的兼容绕过。
