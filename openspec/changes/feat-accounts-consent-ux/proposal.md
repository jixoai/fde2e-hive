# Proposal: feat-accounts-consent-ux —— 第三方 OIDC 授权页企业级版式 + 账号登录密码可见切换 + account 站点图标

## Why

Owner 2026-12-31 三条新要求（原文）：

1. 「这个授权页，需要优化一下，以 cloudflare、Google 等企业的标准去做。比如要展示 FDE2E Chat 这个应用的图标。整体的布局也需要优化改进」
   （截图＝accounts 域 `/oauth/authorize/consent`，现为裸卡片：无应用图标、无账号行、`客户端 chat-web` 直出、按钮「同意授权」）。
3. 「account 的登录页面的密码输入框，需要支持切换可见与否」
4. 「account 的登录页和主页，也要搭配上 account 的图标」

现状：同意页只有客户端名/回跳域名/权限项 + 拒绝/同意授权两个按钮，缺应用图标与
「当前是谁在授权」的账号行，移动端与错误/重试/已允许等状态未覆盖；登录表单密码框没有可见
切换；accounts 登录/主页/守卫壳仍用通用 BrandMark（lucide ShapesIcon），没有账号站点图标。

## What Changes

1. **第三方 OIDC 授权页（`routes/oauth-consent-page.tsx`）企业级改版**：
   - 应用图标：`clientId → appKey`（`chat-web → chat`，`lib/app-icon.ts::appKeyForClientId`）走官方
     图标库名称路由（`AppIcon` / `appIconUrl(key,128)`）；未知 client 渲染 lucide `AppWindowIcon`
     字形 tile（无破图，测试可断言无 `<img>`）。
   - 标题「允许「<应用名>」使用你的 FDE2E 账号？」+ 回跳域名行（`GlobeIcon` + 等宽域名），不再
     直出 `客户端 chat-web`（内部标识移除，不保留技术细节行）。
   - 账号行（`useMe()`）：头像首字母 + 名字 + 主邮箱 + 「当前账号」徽标，让用户确认在授权哪个账号。
   - 权限项（`ItemGroup`，各 scope 配 lucide 图标：openid/shield、profile/user、email/mail、
     offline_access/refresh）；`alreadyApproved` 时给「你之前已允许过该应用」提示（本次仍需确认）。
   - 吸底动作区（`sticky bottom-4` + `bg-surface-card`）：拒绝（outline）/ 允许（主按钮），移动端
     满宽 44px；安全脚注「你的密码不会提供给该应用。若不是你发起的操作，请点击「拒绝」。」
   - 五态：加载（同形骨架 `aria-busy`）/ 可重试错误（`ErrorState` + 重试 + 返回我的账号）/ 无效请求
     （缺参数或 4xx 终态）/ 已允许过提示（alreadyApproved）/ 成功回执（`role=status`「已允许/已拒绝，
     正在返回…」+ 手动继续链接）。
   - 文案消费级白话：无 clientId、OIDC、scope、授权范围等内部术语；按钮「允许 / 拒绝」。
2. **密码可见切换**：新增 `components/blocks/password-input.tsx`（官方 `InputGroup` +
   `InputGroupInput` + `InputGroupAddon` + `InputGroupButton`，lucide `EyeIcon/EyeOffIcon`，
   `aria-label` 显示密码/隐藏密码、`aria-pressed`、`aria-controls`、移动端 44px 热区）。接入
   `LoginForm`（accounts `/login` 主目标）、`RegisterForm`、`ChangePasswordForm`、
   `PasswordStatusCard`、`ForgotPasswordPage` 重置密码两步（取代原文字按钮切换）。
3. **account 站点图标 `AccountBrandMark`**：`components/blocks/account-brand-mark.tsx` 渲染
   `<img src="/account-icon/icon-256.png">`（资产由设计 lane 落在 `apps/web/public/account-icon/`：
   `icon-256.png` 主标、`icon-64.png`、`icon-32.png`、`apple-touch-icon.png`），`onError` 回退既有
   `BrandMark`（ShapesIcon tile）。接入 accounts 入口：`LoginPage` 头部、`AccountsHomePage` 首页
   品牌行、`GuardFrame`（accounts）、`AppSidebar` 品牌头（accounts）、`RegisterPage`、
   `ForgotPasswordPage`、`ChangePasswordPage`、`AuthorizePage`、`CliAuthorizePage`；
   hive 入口（Hive 管理端）继续用 `BrandMark`。
4. **测试**：`oauth-consent-page.test.tsx`（图标/字形回退/账号行/权限项/允许·拒绝 POST/已允许过/
   错误重试/无效请求/骨架/成功回执）、`account-brand-mark.test.tsx`、`password-input.test.tsx`、
   `login-form.test.tsx`（切换 type + aria + 值保留）。

## Capabilities

### Modified Capabilities
- `console-ux`: 品牌与账号站点图标（AccountBrandMark）、密码输入可见切换、第三方授权页企业级版式与五态。
- `oidc-provider`: 同意页呈现（应用图标/账号行/回跳域名/权限项/吸底动作/安全脚注）与「已允许过」提示。

## Impact

- 前端：`routes/oauth-consent-page.tsx`、`components/blocks/{password-input,account-brand-mark,app-icon}.tsx`、
  `lib/app-icon.ts`、`components/blocks/{login-form,register-form,change-password-form,password-status-card}.tsx`、
  `routes/{login-page,register-page,forgot-password-page,change-password-page,authorize-page,cli-authorize-page,guards}.tsx`、
  `routes/accounts/accounts-home-page.tsx`、`components/blocks/app-sidebar.tsx`、`apps/web/public/account-icon/*`。
- 后端：无 Go 改动（复用既有 `GET /api/oauth/consent/{requestId}` 的 `alreadyApproved` 与
  `scopeDTOs` 人类可读标签）。
- 规格：console-ux（MODIFIED 品牌元信息 + ADDED 两需求）、oidc-provider（MODIFIED 同意与撤销）。

## Non-Goals

- 不新增 OIDC 端点/不改服务端 consent 校验与 scope 白名单；不保留 `客户端 <clientId>` 技术行（Alpha 零兼容）。
- 不改 hive 管理端品牌（hive 入口仍用 BrandMark / Hive 管理端）；不做 `authorize-page` 的授权流程改动。
- 不新增应用图标库条目（`account` 图标入库属 center 管理 lane）与不提交图标二进制资产（设计 lane 产出）。
- 不做「记住此设备 / 下次免确认」。
