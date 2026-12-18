## ADDED Requirements

### Requirement: 异步服务任务必须支持 Webhook 与 Hive Tunnel 两种回调通知

调用端创建服务任务时 MUST 支持注册异步完成回调，涵盖公网 HTTPS Webhook（含 GitHub `repository_dispatch`）与同账号有效 HTTP/HTTPS Hive Tunnel 两种形态。回调自定义头与签名密钥 MUST 绑定任务与账号 AAD 加密存储且不回传明文，出站投递 MUST 经 `netguard.DialControl` 阻断私网地址并禁用重定向。任务进入终态时 MUST 按有限次退避投递签名 JSON 载荷并记录脱敏状态与审计事件。

#### Scenario: 任务完成后向 GitHub repository_dispatch 投递签名回调

- **GIVEN** 调用端创建任务时指定了公网 HTTPS 回调地址、`callbackEventType`、`callbackHeaders` 与 `callbackSecret`
- **WHEN** 提供端报告任务 `succeeded`
- **THEN** Hive 异步向目标地址发送包含 `event_type` 与 `client_payload` 的 JSON 请求，携带用户自定义头与正确的 `X-Hive-Signature-256` 签名，并将任务回调状态更新为 `delivered`

#### Scenario: 使用本账号活跃 Hive Tunnel 作为回调目标

- **GIVEN** 账号名下存在一条活跃 HTTP/HTTPS 隧道 `cb-alice.example.com`
- **WHEN** 调用端使用 `--callback-tunnel <tunnel-id>` 或该隧道的 HTTPS 地址创建任务
- **THEN** Hive 校验归属有效并登记 `callbackKind=hive_tunnel`，拒绝其他账号或已撤销/TCP 隧道的登记请求

#### Scenario: 回调目标指向私网或回环地址被拦截

- **GIVEN** 服务端处于标准生产网络防护模式
- **WHEN** 调用端提交指向内网 IP、localhost 或解析到私网地址的 `callbackUrl`
- **THEN** Hive 拒绝登记或在拨号阶段通过 `netguard.DialControl` 阻断请求，不向私网发出 HTTP 请求

### Requirement: 签名密钥必须支持 Hive 服务端加密托管与授权拉取

Hive MUST 在保留 `local_only` 元数据模式的基础上支持 `hive_encrypted` 服务端加密托管。Android 密钥库与 Apple PKCS#12 证书材料及解锁信息 MUST 使用绑定账号、分组、密钥 ID、类型与指纹 AAD 的 AES-256-GCM 密文存储；仅同账号同组持有效 `services:manage` 凭据的提供端可受审计拉取，CLI 落盘前 MUST 复核指纹与有效期，密钥或设备撤销时 MUST 在同一事务清除托管密文。

#### Scenario: Android 密钥生成并加密托管后可被同组设备安全拉取

- **GIVEN** 提供端执行 `hive service key generate android release-key --alias release` 并完成托管上传
- **WHEN** 数据库中检查密文字段不包含明文口令或证书材料，随后同组授权提供端执行 `hive service key pull <key-id>`
- **THEN** 拉取成功并落盘到 `0600` 受限目录，指纹校验通过且 `hive service key verify <key-id>` 验证成功

#### Scenario: 新提供端使用拉取的密钥注册签名服务

- **GIVEN** 密钥已在 Hive 使用 `hive_encrypted` 托管，另一台同账号同组提供端持有 `services:manage` 凭据
- **WHEN** 该提供端执行 `hive service key pull <key-id>` 并用该密钥注册签名服务
- **THEN** 服务可绑定原密钥 ID，数据库继续校验账号与分组归属，且只有密钥保持有效加密托管时才允许跨提供端使用

#### Scenario: Apple PKCS#12 证书支持加密托管与指纹核验

- **GIVEN** 提供端拥有受口令保护的 Apple 代码签名 `.p12` 证书文件
- **WHEN** 提供端执行 `hive service key import apple dev-id --p12 ./dev.p12 --p12-password-file ./dev.pass`
- **THEN** CLI 校验 `.p12` 私钥与证书指纹，向 Hive 登记元数据并上传加密托管载荷，随后可通过 `hive service key pull <key-id>` 恢复并核验指纹

#### Scenario: 撤销密钥立即清除托管密文并阻止后续拉取

- **GIVEN** 某签名密钥已在 Hive 启用 `hive_encrypted` 托管
- **WHEN** 操作者撤销该密钥
- **THEN** Hive 在同一事务中清空 `custody_blob_enc` 与 `custody_meta_enc`，后续任何 `GET /api/service-keys/{id}/custody` 请求均返回拒绝错误

## MODIFIED Requirements

### Requirement: 提供端签名密钥公开元数据清单

Hive 必须（MUST）提供按账号与分组隔离的提供端签名身份清单。清单包含公开元数据及托管模式，包括密钥类型、证书指纹、提供设备、有效期和生命周期状态。密钥材料不得进入普通元数据接口、审计记录或日志。启用 `hive_encrypted` 时，受口令保护的 PKCS#12 密钥库与解锁口令可通过专用托管接口进入 Hive，并必须以 AES-256-GCM 和绑定账号、分组、key ID、类型及指纹的 AAD 加密持久化，仅同账号同组持 `services:manage` 的设备可审计拉取。

#### Scenario: 列出提供端签名密钥

- **GIVEN** 提供端已登记 Android 和 Apple 签名身份
- **WHEN** 同账号、同分组且已授权的管理员查看密钥清单
- **THEN** Hive 返回身份元数据、托管模式和状态，普通清单不返回密钥材料、口令、公证凭据或本地路径

#### Scenario: 隔离不同账号与分组的密钥清单

- **WHEN** 另一账号或无权访问该分组的设备请求密钥记录
- **THEN** Hive 拒绝请求且不泄露 key ID 是否存在

### Requirement: 提供端本地密钥材料和服务绑定

签名密钥材料必须（MUST）保存在提供端的受保护目录，或以 `hive_encrypted` 模式加密托管在 Hive。Apple 身份必须解析到提供端 macOS 钥匙串，或从托管 PKCS#12 导入该钥匙串；Android 密钥库必须保存在提供端受保护目录。签名服务必须引用活动 key ID，并在签名前验证本地身份与 Hive 登记指纹一致。托管密钥可由同账号同组的新提供端拉取并绑定到签名服务，服务提供端与密钥最初登记设备可不同。

#### Scenario: 新提供端使用托管密钥

- **GIVEN** 同组密钥已在 Hive 加密托管
- **WHEN** 新提供端执行 `hive service key pull <key-id>` 并使用该 key ID 注册签名服务
- **THEN** Hive 验证账号与分组关联，允许服务提供端与密钥登记设备不同；CLI 在本地复核原始 PKCS#12 摘要、证书指纹与有效期后才安装材料

#### Scenario: 登记本地 Apple 身份

- **WHEN** 提供端登记已安装的 Apple 签名身份和本地公证 profile
- **THEN** Hive 只保存公开证书指纹和 profile 已配置状态，身份和公证凭据留在提供端钥匙串

#### Scenario: 生成或导入 Android 密钥库

- **WHEN** 提供端生成新密钥或导入已有密钥库
- **THEN** 密钥库和解锁口令保存在权限受限的本地目录，并默认使用 `hive_encrypted` 托管，或由 `--local-only` 选择仅本地模式；签名服务绑定返回的 key ID

#### Scenario: 拒绝不匹配或不可用的密钥

- **WHEN** 本地密钥缺失、指纹与登记记录不一致、密钥已撤销或证书已过期
- **THEN** 提供端拒绝签名，报告终态签名失败，且不发布签名产物

### Requirement: 签名密钥轮换与撤销

轮换必须（MUST）创建新的密钥版本，并显式更新签名服务引用。被替换的密钥版本必须保留并可检查，直到管理员撤销。撤销必须阻止该密钥被新任务使用，并产生不记录密钥材料的审计事件。Android 密钥轮换不得静默破坏现有应用的签名 lineage。

#### Scenario: 轮换 Android 发布密钥

- **WHEN** 管理员轮换已有 Android 应用的签名密钥
- **THEN** Hive 要求明确提供兼容 signing lineage，或明确声明新应用包身份后才允许新密钥用于该服务

#### Scenario: 首次建立 Android signing lineage

- **GIVEN** 服务尚无已登记的 Android lineage 历史
- **WHEN** 管理员以 lineage 方式将当前密钥轮换到新密钥
- **THEN** lineage 必须从当前已绑定密钥开始，历史 key ID 列表只包含该当前密钥，并且新密钥作为 lineage 的下一版本

#### Scenario: 延续 Android signing lineage

- **GIVEN** 服务已有 Android lineage 根密钥和完整历史 key ID 列表
- **WHEN** 管理员继续轮换密钥
- **THEN** 新请求必须保留此前全部历史 key ID，按原顺序追加当前密钥；历史密钥须保持有效且属于同一提供端，或已启用 `hive_encrypted` 托管

#### Scenario: 有未完成任务时拒绝轮换

- **GIVEN** 签名服务存在尚未完成的任务
- **WHEN** 管理员尝试轮换服务密钥
- **THEN** Hive 拒绝轮换并指出需要先完成或取消任务，保留原有服务密钥绑定

#### Scenario: 撤销签名密钥

- **WHEN** 管理员撤销密钥
- **THEN** Hive 拒绝新任务使用该密钥，审计只记录 key ID 和公开元数据，本地密钥材料留给管理员按组织流程清理；撤销时同步清除托管密文

#### Scenario: 拒绝撤销活动服务引用的密钥

- **GIVEN** 密钥仍被活动签名服务或其 Android lineage 历史引用
- **WHEN** 管理员尝试撤销该密钥
- **THEN** Hive 拒绝撤销并保持密钥状态不变
