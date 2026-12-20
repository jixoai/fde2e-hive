# dive-remote-config Specification

## Purpose

为 FDE2E Dive 桌面/CLI 提供 Hive 账号下的远程模型配置能力：管理 shared/device 配置档与加密 API key，绑定设备凭据并追踪在线状态，通过长轮询同步配置到多台设备，并在 Hive Web `/apps/dive` 提供配置档/设备控制台。

## Requirements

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

### Requirement: 设备凭据隔离

Hive SHALL 为每个 `(account_id, device_id)` 绑定独立设备 secret（客户端持有明文，
服务端仅存 `secret_hash = sha256(deviceSecret)`）；所有 device-scoped 机器请求 SHALL 携带
`X-Dive-Device-Secret` 且服务端常量时间比对通过，否则返回 404（不泄露设备存在性）。
浏览器 owner 会话（非 Machine）保持账号全权。

#### Scenario: 同账号另一设备伪造 deviceId
- GIVEN 设备 A 与 B 属于同一账号且各自注册了不同 secretHash
- WHEN B 的账号令牌以 `deviceId=A` 访问 list/get/update/delete/select/save/copy/sync/heartbeat/offline，且不带 secret、带 B 的 secret 或带错误 secret
- THEN 所有请求返回 404，不泄露 A 的配置或密钥。

#### Scenario: 设备自带 secret 与浏览器属主
- GIVEN 设备 A 注册后持有自己的明文 secret
- WHEN A 携带正确的 `X-Dive-Device-Secret` 调用 device-scoped 接口
- THEN 正常返回（list/get/update/delete/select/save/sync/heartbeat/offline 可用）；
  浏览器会话无需 secret 即可全览与操作。

#### Scenario: 机器令牌列表不暴露设备私有档
- GIVEN 账号下存在 shared 档与绑定设备 A 的 device 私有档
- WHEN 机器令牌调用 `GET /api/dive/profiles` 不带 deviceId
- THEN 只返回 shared 档，不包含 device 私有档；带 deviceId 时必须校验该设备 secret。

#### Scenario: 旧无 secret 设备不可冒用
- GIVEN 旧设备行 `secret_hash IS NULL`
- WHEN 任意机器令牌尝试 sync/heartbeat/select/offline 或以相同 deviceId 重新注册
- THEN 返回 404；该设备只能以新 deviceId 重新注册。

#### Scenario: 设备列表不泄露凭据
- GIVEN 账号已注册设备
- WHEN 调用 `GET /api/dive/devices`
- THEN 只返回设备元数据，不包含 secret 或 secret_hash。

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
- WHEN 设备调用 sync（dive:read，且带正确设备 secret）
- THEN `activeProfile.config.api_keys` 为明文；`profiles[]` 中为掩码。

#### Scenario: write-only 保存响应掩码
- GIVEN 令牌仅具备 `dive:write`
- WHEN 调用 `save-profile`（mode=shared 或 copy）
- THEN 响应内嵌 `snapshot.activeProfile.config.api_keys` 为掩码，不返回任何明文 key；
  具备 `dive:read` 的令牌与浏览器会话可拿到明文。

### Requirement: 密钥与审盾

API key SHALL 加密落库（AES-256-GCM，AAD 绑定 profile id）；列表/详情 SHALL 掩码；
审计 SHALL 不包含 config/密钥。`api_keys` 更新语义 SHALL 为：省略＝保持全部；
`api_keys: null`＝清空全部 secrets；对象内 vendor 值为 `null`/空串＝删除该 vendor；
掩码 `••••••••`＝保持；新值＝覆盖。

#### Scenario: 密文落库与掩码
- GIVEN 创建含 api_keys 的配置档
- WHEN 查询数据库与列表 API
- THEN `secrets_sealed` 不含明文 key；列表响应只含掩码。

#### Scenario: api_keys 生命周期语义
- GIVEN 配置档含 vendor 密钥
- WHEN 更新时分别省略 api_keys、传 vendor:null、传 vendor 空串、传掩码、传新值、传 api_keys:null
- THEN 依次保持全部、仅删除该 vendor、仅删除该 vendor、保持该 vendor、覆盖该 vendor、
  清空全部 secrets。

### Requirement: 配置档模型字段接受完整模型规格

Hive Web `/apps/dive` 配置档表单 SHALL 允许 `provider`、`decider`、`live_provider`、`stt`、
`grounder` 使用 `vendor:model` 完整规格（例如 `deepseek:deepseek-v4.1-flash`）以及
`local` / `whisper-local` 等单段值；MUST NOT 对这些字段套用供应商标识正则。
`base_urls` 与 `api_keys` 的键仍 SHALL 保持供应商标识校验（小写字母数字 `._-`）。

#### Scenario: 保存 vendor:model 配置
- GIVEN 用户在新建配置档弹窗填写 `provider=deepseek:deepseek-v4.1-flash`、`decider=local`
- WHEN 提交表单
- THEN 前端校验通过并 POST/PUT 原样发送模型规格；不出现“供应商标识格式不合法”错误

#### Scenario: 仍拒绝非法字符
- GIVEN 用户在模型字段填写空白或控制字符
- WHEN 提交表单
- THEN 前端显示模型格式错误并阻止提交
