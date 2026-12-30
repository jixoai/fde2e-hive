# customer-management Specification (delta: rename-accounts-host)

## MODIFIED Requirements

### Requirement: 外部注册策略

外部注册 SHALL 使用独立于内部员工邀请策略的注册策略（`open` / `invite` / `closed`，可配置）；新外部账号 MUST 落 realm=external、actor_kind=human，默认能力来自「客户默认」模板，MUST NOT 获得 internal 能力或工作邮箱。邀请注册表扩展 `realm`、`template_id`、`org_id` 以支持外部邀请；internal 员工 MUST NOT 通过外部注册入口建号。

#### Scenario: 外部开放注册

- **WHEN** 外部注册策略为 open 且访客在 account.fde2e.com 完成注册
- **THEN** 建号 realm=external、actor_kind=human、createdVia 可审计，默认获得客户模板能力；不自动开通工作邮箱
