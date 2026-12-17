# Design: dive-remote-config

## 决策

- **认证复用现有会话/PAT 中间件**：Dive 设备通过 Hive CLI 浏览器授权获得 PAT（scope
  含 `dive:read`/`dive:write`）；控制台用浏览器会话（HasScope 直接放行）。
- **数据隔离**：所有 SQL 以 `account_id = session.AccountID` 过滤；`dive_profiles` 的
  `scope='device'` 行在机器凭据访问时必须 `device_id` 与请求一致，浏览器属主可全览。
- **密钥**：`secrets_sealed` 保存 `{vendor: key}` 的 AES-256-GCM 密文；`config` 仅非敏感
  字段。`splitProfileConfig` 处理掩码（保持）、null/空串（删除）、新值（覆盖）。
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
