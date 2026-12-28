# tenant-accounts Specification (delta: hive-account-domains)

## MODIFIED Requirements

### Requirement: 子账号开通

系统 SHALL 支持企业主账号开通子账号（企业席位）：子账号以 `account_kind='sub'`＋`parentAccountId` 归属父账号，
父账号 MUST 为 `realm='external'` 且 `account_kind='personal'`、`actor_kind='human'` 的主账号；子账号 MUST 继承 `realm='external'`；
用户名规则与主账号完全一致（小写归一、`^[a-z0-9]{3,30}$`、保留字拒绝、不可改），
SHALL 使用一次性初始密码并强制首登改密。子账号 SHALL NOT 再开子账号（不嵌套）。
内部员工账号 MUST NOT 作为客户席位的父账号，MUST NOT 开通此类子账号。

#### Scenario: 主账号给自己开子账号

- **WHEN** 已登录 external 企业主账号提交合法用户名到 `POST /api/accounts/sub`
- **THEN** 子账号创建成功（`realm='external'`、`account_kind='sub'`、`parentAccountId`=主账号 id）、返回一次性初始密码、
  `mustChangePassword=true`，并写 `account.sub.create` 审计

#### Scenario: 越权与嵌套拒绝

- **WHEN** 非 admin 账号指定他人为父账号、子账号尝试开通子账号、或父账号不是 external 主账号
- **THEN** 返回 403/400，不建号，不产生审计成功事件

#### Scenario: 配置上限

- **WHEN** 父账号的子账号数量已达到 `SUB_ACCOUNT_LIMIT`
- **THEN** 开通被拒（409，响应含上限），不得因并发请求突破上限
