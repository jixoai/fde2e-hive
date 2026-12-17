# Capability: dive-remote-config

## ADDED Requirements
### Requirement: 配置档管理

Hive SHALL 为已登录账号提供配置档 CRUD 与「另存为设备私有副本」；配置档分
`shared`（账号共享）与 `device`（绑定单设备）两种 scope。

#### Scenario: 共享保存同步多设备
- GIVEN 设备 A 与 B 使用同一 shared 配置档
- WHEN 设备 A 以 `mode=shared` 保存新 config
- THEN 配置档 version + 1，账号 revision + 1；设备 B 下一次 sync 返回新配置。

#### Scenario: 另存副本只给当前设备
- GIVEN 设备 A 与 B 都在 shared 档 P
- WHEN 设备 A 以 `mode=copy` 保存
- THEN 新建 device 档 P'（deviceId=A）并设为 A 的 activeProfile；B 仍使用 P。

#### Scenario: 跨账号/跨设备隔离
- GIVEN 账号 X 的 device 档绑定设备 A
- WHEN 账号 Y 或同账号的设备 B 读取/选择/更新该档
- THEN 返回 404，不泄露配置或密钥。

### Requirement: 设备在线与同步

Hive SHALL 按 `(account_id, device_id)` 绑定设备，并以 `last_seen_at` 60 秒窗口判定在线；
`sync` SHALL 支持按 `revision` 长轮询等待（≤25 秒）。

#### Scenario: 在线判定
- GIVEN 设备在 60 秒内调用过 sync/heartbeat/register
- WHEN 账号查询设备列表
- THEN 该设备 `online=true`；超过 60 秒或调用 offline 后 `online=false`。

#### Scenario: 长轮询推送变更
- GIVEN 设备以当前 revision 发起 `sync?wait=25`
- WHEN 账号更新任一配置档或切换设备选档
- THEN 请求在变更后迅速返回 `changed=true` 与新 revision。

#### Scenario: activeProfile 明文下发
- GIVEN 设备已选择配置档且配置含 api_keys
- WHEN 设备调用 sync（dive:read）
- THEN `activeProfile.config.api_keys` 为明文；`profiles[]` 中为掩码。

### Requirement: 密钥与审盾

API key SHALL 加密落库（AES-256-GCM，AAD 绑定 profile id）；列表/详情 SHALL 掩码；
审计 SHALL 不包含 config/密钥。

#### Scenario: 密文落库与掩码
- GIVEN 创建含 api_keys 的配置档
- WHEN 查询数据库与列表 API
- THEN `secrets_sealed` 不含明文 key；列表响应只含掩码。
