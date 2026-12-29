# email-identity Specification (delta: hive-account-domains)

## MODIFIED Requirements

### Requirement: 账号邮箱身份

系统 SHALL 以 `account_emails` 维护账号的邮箱身份：地址大小写不敏感、active 集合内全局
唯一；每个账号 SHOULD 有一个 primary 邮箱；邮箱身份 MUST 独立于 mailbox 生命周期，
删除 mailbox 不得自动删除登录身份。内部员工（含 AI 员工账号）注册或开通时 SHALL 立即写入
主邮箱；external 外部客户 MUST NOT 自动写入 `@fde2e.com` 工作邮箱作为 `account_emails`
登录身份，也不自动开通工作邮箱。外部客户找回密码首版 SHALL 走管理员重置（UI 给出明确引导），
真实邮箱/短信自助找回由独立 change 承接，本 change MUST NOT 实现外部自助找回。

#### Scenario: 回填已有账号

- **WHEN** 迁移执行且账号已有 active mailbox
- **THEN** 该 mailbox 地址成为账号 primary 邮箱；重复执行不产生重复行

#### Scenario: 删除邮箱后仍可登录

- **WHEN** 管理员删除某账号的 mailbox，但 account_emails 仍为 active
- **THEN** 该邮箱仍可用于登录账号中心/Hive；邮件收发不可用直到重建 mailbox

#### Scenario: 外部客户注册不绑工作邮箱

- **WHEN** external 客户在 accounts 域完成注册
- **THEN** 不自动创建 `@fde2e.com` 的 `account_emails` 记录，不自动开通工作邮箱

#### Scenario: 外部客户找回走管理员重置

- **WHEN** external 客户忘记密码并请求找回
- **THEN** 页面引导联系管理员重置，不发起 `@fde2e.com` 邮箱验证码找回；
  本 change 不提供外部自助找回

### Requirement: 邮箱密码跟随 Hive 密码

系统 MUST NOT 让邮箱密码跟随或自动同步 Hive 登录密码，SHALL 移除
`mailboxes.password_follows_hive` 行为：邮箱凭据 SHALL 为每邮箱独立的随机 app password，
创建或重置时一次性展示明文，库内不保存明文，Stalwart 侧保存认证凭据。Hive 登录成功、
改密成功 MUST NOT 向邮件引擎同步密码，MUST NOT 因邮件引擎失败影响账号侧。自助重置邮箱密码
SHALL 校验当前 Hive 密码或会话并生成新随机邮箱 app password（一次性展示）；不再提供
`mode=follow_hive`。（标题保留历史名，语义以本段为准：独立 app password。）

#### Scenario: 首次登录即可用同一密码登录 Webmail

- **WHEN** 历史账号存在 `password_follows_hive=true` 且未重置为独立密码
- **THEN** 迁移后该字段移除/视为 false；首次 Hive 密码登录不再自动同步 Hive 密码到 Stalwart；
  Webmail/IMAP 需使用单独重置得到的 app password

#### Scenario: 同步失败不阻塞登录

- **WHEN** Hive 密码登录成功但邮件引擎不可用
- **THEN** 登录仍返回 200 并建立会话；不再尝试密码同步，不写密码同步审计

#### Scenario: 独立邮箱密码不被覆盖

- **WHEN** 用户以 manual/random 模式设置邮箱密码后修改 Hive 密码
- **THEN** 邮箱密码保持不变；不存在 follow_hive 恢复同步路径

#### Scenario: 重置邮箱密码为独立随机串

- **WHEN** 用户以正确 Hive 密码请求重置邮箱密码
- **THEN** 生成新的随机邮箱 app password 并只在本次响应展示一次；旧邮箱密码失效；Hive 密码不变

#### Scenario: 旧 follow 行为不再存在

- **WHEN** 管理员或用户请求 `mode=follow_hive` 或检查设置
- **THEN** 返回 400 `E_VALIDATION` 或该字段已移除，不执行同步

### Requirement: 邮箱密码模式与管理员重置

自助 `POST /api/mail/me/password` SHALL 只支持 `mode=random|manual`（MUST NOT 接受
`follow_hive`）：random 生成一次性随机 app password 并明文只返回一次；manual 校验两次一致
与策略后设置且不返回明文；缺省等价 random。管理员重置 SHALL 只允许 `random|manual`，
MUST NOT 使用 `follow_hive`；任何模式明文 MUST NOT 落库、写日志或写审计，且重置邮箱密码
MUST NOT 改变 Hive 登录密码。

#### Scenario: manual 校验

- **WHEN** manual 模式两次密码不一致或不足 10 位
- **THEN** 返回 400 E_VALIDATION，邮箱密码不变；响应不回显明文

#### Scenario: follow_hive 被拒绝

- **WHEN** 自助或管理员请求提交 `mode=follow_hive`
- **THEN** 返回 400，邮箱密码不变，不产生同步或成功审计
