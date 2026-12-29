# password-reset Specification

## Purpose
让未登录用户通过已绑定邮箱接收 6 位验证码，自助设置新密码；重置成功后服务端吊销该账号全部旧会话与 API 令牌，并要求重新登录。

## Requirements

### Requirement: 邮箱验证码找回密码

未登录用户 SHALL 能在统一登录中心 `accounts.fde2e.com` 的 `/forgot-password` 使用已绑定邮箱
接收 6 位验证码并设置新密码（hive 管理端不提供独立找回页；内部账号找回后跳回 accounts/回跳
hive 由登录流程处理）。发送阶段 MUST 使用反枚举文案，不暴露邮箱是否绑定；新密码 MUST 为
10–128 位并要求二次确认。重置成功 MUST 回到 accounts 登录页，服务端 MUST 吊销该账号旧会话与
API 令牌（含 chat/应用会话）。external 客户无 `@fde2e.com` 邮箱身份时 MUST NOT 走该邮箱验证码
通道，页面 SHALL 引导联系管理员重置；真实邮箱/短信找回由独立 change 承接。

#### Scenario: 邮箱已绑定

- **WHEN** 用户（已绑定 active `account_emails` 的账号）在 accounts 域输入已绑定邮箱并提交
- **THEN** 页面提示“如果该邮箱已绑定账号，验证码已发送”，进入验证码步骤

#### Scenario: 重置成功

- **WHEN** 用户输入正确验证码与符合规则的新密码
- **THEN** 密码更新、旧会话/令牌失效，页面回到 accounts 域 `/login`

#### Scenario: 邮箱未绑定

- **WHEN** 用户输入未绑定邮箱，或 external 客户提交其无邮箱身份的账号
- **THEN** 页面仍显示同一成功文案，不暴露账号不存在；external 客户页面同时提示可联系管理员重置

#### Scenario: 密码不合规

- **WHEN** 新密码少于 10 位或两次输入不一致
- **THEN** 就地提示，不发起 verify 请求
