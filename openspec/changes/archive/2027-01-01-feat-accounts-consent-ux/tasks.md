# Tasks: feat-accounts-consent-ux

## S. 规格

- [x] S1 proposal + specs（console-ux MODIFIED 品牌元信息 + ADDED 密码输入可见切换 / 账号站点图标 / 第三方授权同意页企业级版式；oidc-provider MODIFIED 同意与撤销）；`openspec validate feat-accounts-consent-ux --type change --strict --json` valid 0 issues

## C. 第三方授权同意页（Owner 需求 1）

- [x] C1 `routes/oauth-consent-page.tsx` 企业级改版：应用图标（`appKeyForClientId`：`chat-web → chat`，`AppIcon` 128 档母图；未知 client 走 `AppWindowIcon` 字形 tile）+ 标题「允许「<应用名>」使用你的 FDE2E 账号？」+ 回跳域名行（GlobeIcon + 等宽域名，移除 `客户端 <clientId>`）；账号行（`useMe()`：Avatar 首字母 + 名字 + 主邮箱 +「当前账号」徽标）；带图标权限项（openid/profile/email/offline_access，`offline_access` 改 `RefreshCcwIcon`）；`alreadyApproved` 提示；吸底动作区（拒绝 outline / 允许主按钮，移动端满宽 44px）+ 安全脚注；成功回执（`role=status` + 手动继续链接）。
- [x] C2 五态：加载同形骨架（`aria-busy`，动作区禁用）/ 可重试错误（`ErrorState` + 重试）/ 无效请求（缺 `request` 或 4xx 终态）/ 已允许过 / 成功回执；文案消费级白话（无 clientId/OIDC/scope/授权范围/客户端）。
- [x] C3 `components/blocks/app-icon.tsx`：`glyph` 兜底字形覆盖 + `iconSize`（64/128）参数 + `data-slot="app-icon"`；`lib/app-icon.ts` 增 `appKeyForClientId`（chat-web→chat、dive-web→dive、tokenapi-web→tokenapi）。
- [x] C4 测试 `routes/oauth-consent-page.test.tsx`：chat-web 图标 img/账号行/权限项/术语缺席、未知 client 字形回退、允许/拒绝 POST 与回跳、决定失败 409、alreadyApproved、骨架、5xx 重试恢复、缺参数无效态、404 终态。

## L. 密码可见切换（Owner 需求 3）

- [x] L1 `components/blocks/password-input.tsx`：官方 `InputGroup` + `InputGroupInput` + `InputGroupAddon(inline-end)` + `InputGroupButton`，lucide `EyeIcon/EyeOffIcon`，`type` password/text 切换，`aria-label` 显示密码/隐藏密码、`aria-pressed`、`aria-controls`，移动端 `size-11` 热区；不透传 `type`。
- [x] L2 接入：`LoginForm`（accounts `/login` 主目标）、`RegisterForm`（密码/确认密码，补 `autoComplete=new-password`）、`ChangePasswordForm`、`PasswordStatusCard`、`ForgotPasswordPage`（取代原文字按钮切换）。
- [x] L3 测试：`password-input.test.tsx`（type 切换/属性透传/受控 onChange + `max-md:size-11`/`pointer-coarse:size-11` 44px 热区类断言）；`login-form.test.tsx` 增「显示密码/隐藏密码」切换 + aria-pressed + `aria-controls` + `max-md:size-11` 热区 + 保留值。

## A. AccountBrandMark 与接入（Owner 需求 4）

- [x] A1 `components/blocks/account-brand-mark.tsx`：`ACCOUNT_ICON_SRC = "/account-icon/icon-256.png"`，`<img data-slot="account-brand-mark">`，`onError` 回退 `BrandMark`；测试 `account-brand-mark.test.tsx`（img/alt/回退）。
- [x] A2 接入 accounts 入口：`LoginPage` 头部、`AccountsHomePage` 首页品牌行（size-9）、`GuardFrame`（accounts 分支）、`AppSidebar` 品牌头（accounts 分支）、`RegisterPage`、`ForgotPasswordPage`、`ChangePasswordPage`、`AuthorizePage`、`CliAuthorizePage`、`OAuthConsentPage` 品牌头；hive 入口保持 `BrandMark`。
- [x] A3 设计 lane 产出已复制到 `apps/web/public/account-icon/{icon-256,icon-64,icon-32,apple-touch-icon}.png`（来源 design/accounts-domains/account-icon/web/，设计 PR #60 合 4727e8）；`EntryProvider` 按入口切换 favicon/apple-touch-icon（accounts → `/account-icon/icon-32.png` + `/account-icon/apple-touch-icon.png`；hive → `/favicon.svg`）+ `index.html` 首帧内联脚本按 hostname/VITE_ENTRY 注入 icon（无静态 link[rel=icon]，避免首帧闪烁）+ `entry-context.test.tsx`；`AccountBrandMark` 以 `srcset`（icon-64/icon-256）引用小档；`apple-touch-icon.png` 转 8-bit sRGB（76.6KB → 25.8KB，像素一致）

## G. 门禁

- [x] G1 `cd apps/web && pnpm typecheck` 0 错
- [x] G2 目标 vitest（consent/brand-mark/password-input/login-form/…）+ 全量 `pnpm test`
- [x] G3 `vp lint --ignore-pattern 'attic/**'`：基线 7 errors/22 warnings 不变，改动文件 0 新诊断
- [x] G4 `pnpm audit:contrast` 40 PASS
- [x] G5 `pnpm build` ok；`git diff --check` clean
- [x] G6 commit（显式 `git add <path>`；trailer 末行 `🤖jixoai/fde2e-hive@loch38⌨️`）

## R. 复核

- [x] R1 独立子代理复核（VERDICT: MERGE @ faf47cb8，P0/P1 清零；P2 收尾项已修：a11y role/aria-live、终态 decide 转无效请求、移动端按钮顺序、spec favicon 场景与去重、icon-64 引用、apple-touch 8-bit）
