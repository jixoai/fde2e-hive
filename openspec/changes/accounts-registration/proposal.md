# Change: accounts-registration

## Why

Owner 2026-11-09 指令：hive（总后台，`hive.fde2e.com`）需要提供**三种注册方式**——

1. **开放注册**：任何人可注册。基础是账号密码（必须填）；邮箱、手机、第三方认证
   （Google/GitHub/WeChat/…）等按情况实现，**前期从简（甚至不做任何验证）**，但
   **数据库必须一次设计完整**（后续升级代价高）。开放注册是邀请注册与内部注册的基础。
2. **邀请注册**：必须填写邀请码才能注册成功。
3. **内部注册**：不对外开放。内部直接开账号，用户用初始账号密码登录后，
   **第一次登录必须修改初始密码**。

本 change 是 hive 首个生产功能（此前本仓只有 stateless-loop spike）。账户与注册体系是
总后台一切能力（功能分配、子账号/域名、worker 互联互认）的地基，因此 **schema 完备性
优先于实现面**：一期只实装账号密码路径，邮箱/手机/第三方认证的表结构、接口形状与升级
路径一次到位。

## What Changes

- **hive 生产代码骨架（首次）**：`apps/api`（Node 22 + TS + Hono，PostgreSQL）＋
  `apps/web`（Vite + React + TW4 + shadcn 官方收编件）＋ `db/migrations`（编号全量 SQL）
  ＋ 开发档 compose（postgres）。
- **完整账户 schema（0001 一次性建齐，此后仅 additive）**：`accounts`（含
  `kind`/`parent_account_id` 子账号预留）／`account_passwords`（含 `must_change` 与
  初始密码有效期）／`account_emails`／`account_phones`／`account_identities`
  （第三方登录，provider 无关）／`sessions`／`api_tokens`（worker 互认预留）／
  `invites`＋`invite_redemptions`／`account_capabilities`（功能分配，无价格字段）／
  `auth_events`（审计）／`settings`（注册策略等）。
- **三种注册模式**：开放（username+password 即注册）；邀请（邀请码校验＋原子核销＋
  防重放＋可选预置功能分配）；内部（管理员代开＋一次性初始密码＋**首登强改密硬门**）。
- **登录/会话**：cookie 会话（httpOnly/Secure/SameSite=Lax）、登出、改密、登录限流、
  auth_events 全事件审计。
- **管理面（最小）**：内部开号（一次性展示初始密码）、邀请码创建/吊销/列表、
  账户列表与禁用、功能分配 grant/revoke、注册策略读写。
- **UI（最小可用）**：`/register`（按策略呈现开放表单或邀请码+表单）、`/login`、
  强制改密页、`/admin`（账户/邀请码两页最小集）。

## Impact

- 仅 `fde2e-hive-v0`（本仓首次生产代码）。不改其他仓、不改任何线上服务。
- 新依赖：PostgreSQL（开发档 docker compose 一条命令起）。
- 用户名为总后台域名体系（`*.site.fde2e.com` 的 `<service>-<username>`）的取值来源，
  本 change 落地的 username 规则即为该体系的准入约束（site.worker 后续 change 消费）。

## Non-Goals

- 邮箱/手机验证与第三方认证的**实装**（schema 与接口形状就绪；一期仅账号密码，不启用任何
  验证步骤）；`account_identities` 一期仅建表。
- 跨 worker SSO 与 `auth.worker` 抽取（本 change 内 `auth` 模块保持独立边界，抽取另立）。
- 子账号开通域名流程（site.worker 对接）、功能分配的产品化界面（本期仅 schema＋最小 grant
  API＋能力清单回声）。
- 部署上线 `hive.fde2e.com`（另立 deployment change；本 change 以本地/预览形态验收）。
- 计费/套餐/价格（永不入 schema；计量在转发路径另立）。
- 找回密码（邮件/短信通道未启用前不做；管理员可重置）。
