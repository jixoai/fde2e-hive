# email-identity Specification (delta: hive-account-domains)

## MODIFIED Requirements

### Requirement: 账号邮箱身份

系统 SHALL 以 `account_emails` 维护账号的邮箱身份：地址大小写不敏感、active 集合内全局
唯一；每个账号 SHOULD 有一个 primary 邮箱；邮箱身份 MUST 独立于 mailbox 生命周期，
删除 mailbox 不得自动删除登录身份。内部注册时 SHALL 立即写入主邮箱；external 客户注册 MUST NOT 自动写入 `@fde2e.com` 工作邮箱作为登录身份（可保留无邮箱登录/管理员重置路径，后续 additive 真实邮箱验证）。

#### Scenario: 回填已有账号

- **WHEN** 迁移执行且账号已有 active mailbox
- **THEN** 该 mailbox 地址成为账号 primary 邮箱；重复执行不产生重复行

#### Scenario: 删除邮箱后仍可登录

- **WHEN** 管理员删除某账号的 mailbox，但 account_emails 仍为 active
- **THEN** 该邮箱仍可用于登录 Hive；邮件收发不可用直到重建 mailbox

#### Scenario: 外部客户注册不绑工作邮箱

- **WHEN** external 客户在 accounts 域完成注册
- **THEN** 不自动创建 `@fde2e.com` 的 account_emails 记录，不自动开通工作邮箱

### Requirement: 邮箱密码跟随 Hive 密码

系统 MUST NOT 让邮箱密码跟随或自动同步 Hive 登录密码，SHALL 彻底移除
`password_follows_hive` 行为：邮箱凭据 SHALL 为每邮箱独立的随机 app password，创建或重置时
一次性展示明文，库内不保存明文，Stalwart 侧保存认证凭据。Hive 登录或改密 MUST NOT 向邮件
引擎同步密码，MUST NOT 因邮件引擎失败影响账号侧。自助重置邮箱密码 SHALL 校验当前 Hive
密码或会话并生成新随机邮箱密码（一次性展示）；不再提供 follow_hive 模式。
（标题保留历史名，语义以本段为准：独立 app password。）

#### Scenario: 首次登录即可用同一密码登录 Webmail

- **WHEN** 历史账号存在 `password_follows_hive=true` 且未重置为独立密码
- **THEN** 迁移后该字段移除/视为 false；首次登录不再自动同步 Hive 密码到 Stalwart

#### Scenario: 同步失败不阻塞登录

- **WHEN** 登录流程遇到邮件引擎不可用
- **THEN** 登录不受影响且不再发生密码同步；不写密码同步审计

#### Scenario: 独立邮箱密码不被覆盖

- **WHEN** 用户以 manual/random 模式设置邮箱密码后修改 Hive 密码
- **THEN** 邮箱密码保持不变；不存在 follow_hive 恢复路径

#### Scenario: 重置邮箱密码为独立随机串

- **WHEN** 用户以正确 Hive 密码请求重置邮箱密码
- **THEN** 生成新的随机邮箱 app password 并只在本次响应展示一次；旧邮箱密码失效；Hive 密码不变

#### Scenario: 旧 follow 行为不再存在

- **WHEN** 管理员或用户请求 `mode=follow_hive` 或检查设置
- **THEN** 返回 400/不支持或该字段已移除，不执行同步

### Requirement: 邮箱密码模式与管理员重置

自助 `POST /api/mail/me/password` SHALL 只支持 `mode=random|manual`（移除 `follow_hive`）：
random 生成一次性密码并明文只返回一次；manual 校验两次一致与策略后不返回明文；缺省等价
random。管理员重置 SHALL 只允许 random|manual；任何模式明文 MUST NOT 落库、写日志或写审计。

#### Scenario: manual 校验

- **WHEN** manual 模式两次密码不一致或不足 10 位
- **THEN** 返回 400 E_VALIDATION，邮箱密码不变；响应不回显明文
