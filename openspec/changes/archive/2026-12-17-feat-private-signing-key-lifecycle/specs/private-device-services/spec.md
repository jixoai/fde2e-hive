## ADDED Requirements

### Requirement: 提供端签名密钥公开元数据清单

Hive 必须（MUST）提供按账号与分组隔离的提供端签名身份清单。清单仅包含公开元数据，包括密钥类型、证书指纹、提供设备、有效期和生命周期状态。私钥、密钥库口令、公证凭据及提供端本地文件路径不得进入 Hive API 请求、持久化数据、审计记录或响应。

#### Scenario: 列出提供端签名密钥

- **GIVEN** 提供端已登记 Android 和 Apple 签名身份
- **WHEN** 同账号、同分组且已授权的管理员查看密钥清单
- **THEN** Hive 返回身份元数据和状态，不返回密钥材料、口令、公证凭据或本地路径

#### Scenario: 隔离不同账号与分组的密钥清单

- **WHEN** 另一账号或无权访问该分组的设备请求密钥记录
- **THEN** Hive 拒绝请求且不泄露 key ID 是否存在

### Requirement: 提供端本地密钥材料和服务绑定

签名密钥材料必须（MUST）留在提供端的受保护存储中。Apple 身份必须解析到提供端 macOS 钥匙串，Android 密钥库必须保存在提供端受保护的本地密钥目录。签名服务必须引用活动 key ID，并在签名前验证本地身份与 Hive 登记指纹一致。

#### Scenario: 登记本地 Apple 身份

- **WHEN** 提供端登记已安装的 Apple 签名身份和本地公证 profile
- **THEN** Hive 只保存公开证书指纹和 profile 已配置状态，身份和公证凭据留在提供端钥匙串

#### Scenario: 生成或导入 Android 密钥库

- **WHEN** 提供端生成新密钥或导入已有密钥库
- **THEN** 密钥库和解锁口令保存在权限受限的本地目录，Hive 只收到公开身份元数据，签名服务绑定返回的 key ID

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
- **THEN** 新请求必须保留此前全部历史 key ID，按原顺序追加当前密钥，且所有历史密钥均属于同一提供端并保持有效

#### Scenario: 有未完成任务时拒绝轮换

- **GIVEN** 签名服务存在尚未完成的任务
- **WHEN** 管理员尝试轮换服务密钥
- **THEN** Hive 拒绝轮换并指出需要先完成或取消任务，保留原有服务密钥绑定

#### Scenario: 撤销签名密钥

- **WHEN** 管理员撤销密钥
- **THEN** Hive 拒绝新任务使用该密钥，审计只记录 key ID 和公开元数据，本地密钥材料留给管理员按组织流程清理

#### Scenario: 拒绝撤销活动服务引用的密钥

- **GIVEN** 密钥仍被活动签名服务或其 Android lineage 历史引用
- **WHEN** 管理员尝试撤销该密钥
- **THEN** Hive 拒绝撤销并保持密钥状态不变
