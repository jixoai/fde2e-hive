# Proposal: fix-accounts-layout-apps —— accounts 内容容器 / 登录与安全两栏 / 我的应用与首页重做 / 应用图标

## Why

Owner 2026-12-31 两处反馈（带截图）：

1. **account.fde2e.com/account/security 布局「离谱」**：`AppShell` 内容区没有应用容器最大宽度
   （`glass.css` 已定义 `--container-page-wide: 71.5rem` 但全仓未用），卡片与输入框在 1440 视口下被拉满
   至 >1000px 宽、按钮全宽；且该页未按设计原型 `design/accounts-domains/accounts-portal/portal.html`
   的「两栏（通行密钥/令牌 + 密码/工作邮箱）」结构，改密码表单直接常驻为一个巨卡。
2. **account.fde2e.com/apps（我的应用）「令人不适，缺乏设计缺乏美感」**：12 张纯文字卡片（名称+描述+打开），
   无图标；首页同样用纯文字列表。
3. **应用相关的都要有图标**（Chat、Dive、TokenAPI 等已有母图），其余内部模块用原型同款 lucide 单色
   字形 tile 兜底；图标库由主仓 change `feat-app-icon-library` 提供名称路由
   `https://center.fde2e.com/icons/{appId}/{size}.png` + `/icons/index.json`。

## What Changes

1. **内容容器（全站壳层）**：`AppShell` 非 webmail 内容区改为受限宽度容器（`max-w-page-wide` 1144px
   居中，与原型 `.content` 一致），页面不再被拉满；390/768/1440 均保持无页面级横溢。
2. **登录与安全 `/account/security` 重做（按原型）**：
   - 两栏布局（`≥1024px` 并排两列、等宽；`<1024px` 单列且「通行密钥」列在前）：左列＝通行密钥卡 +
     访问令牌卡（仅 `tokens:read`）；右列＝密码状态卡 + 工作邮箱卡（仅确有工作邮箱且 `mail.basic`）。
   - 密码卡改为**状态卡**：显示「上次更新于 <日期>」（来自新字段 `passwordUpdatedAt`）＋「修改密码」
     按钮，点击就地展开当前密码/新密码/确认新密码表单（更新密码/取消）；成功后就地显示「密码已更新」。
     强制改密场景仍用独立 `/change-password` 页（`ChangePasswordForm forced` 不变）。
   - 后端 `GET /api/auth/me` 的 `account` 增 `passwordUpdatedAt`（nullable，credentials 的 password 行
     `updated_at`）；`GetPasswordCredential` 已有该列，`me()` 组装时填充；`go run ./cmd/hive spec emit`
     更新 `server/api/openapi.json`。
   - 通行密钥卡按原型改造：不常驻名称输入框；「添加通行密钥」点击后在卡内展开名称输入 + 开始添加/取消
     （名称为空亦可）；空态仍给「添加通行密钥」按钮；列表行样式对齐原型（图标 tile + 名称 + 备份徽标 +
     元信息 + 重命名/删除）。保留全部五态与可访问名。
3. **我的应用 `/apps` 重做（按原型）**：响应式 3 列状态栅格（`repeat(auto-fit,minmax(280px,1fr))`
   等价类）的应用卡＝图标 tile（40px，母图来自图标库名称路由，加载失败/无图标回退 lucide 单色字形）+
   16px 名称 + 状态行（`public_on`→「可用」状态文本；beta→「尝鲜」info 徽标；`停止服务`→warning 徽标；
   `internal_only` 不显示徽标）+ 底部「打开」/「查看状态」按钮（保持可访问名「打开」「查看状态」，
   保留现有入口解析语义）。不再展示描述长句。加载骨架与原型同形（40px 图标占位 + 标题 + 一行）；空态
   「还没有可用应用 / 开通的应用会出现在这里。」；错误态沿用 ErrorState。
4. **首页 `/` 重做（按原型）**：居中头像（首字母）+ 名字 + 用户名 hero；「我的应用」两列快捷卡（图标 tile +
   名称 + 状态徽标 + 右箭头 chevron，整卡可点：按 `resolveAppEntry` 解析成外链或路由，不可用/未知不渲染）；
   「常用入口」按钮组（修改密码 → `/account/security#password`，通行密钥 → `/account/security#passkey`）。
   保留空态（「还没有可用应用」+ 刷新 + 查看我的应用）与错误态。
5. **应用图标组件 `AppIcon`**：
   - 新建 `apps/web/src/lib/app-icon.ts`：`centerOrigin()`（`VITE_CENTER_ORIGIN`，默认
     `https://center.fde2e.com`）＋ `appIconUrl(key, size)`＝`{center}/icons/{key}/{size}.png`（size ∈
     {32,64,128,256}，容器按 2× 逻辑像素选档）＋ `APP_GLYPHS`（app key → lucide 图标组件：chat
     MessageSquare、dive SlidersHorizontal、tokenapi KeySquare、bugsink Bug、skills Package、magpie
     Database、models Waypoints、contact Inbox、tunnels Globe、domains Network、webrtc RadioTower、
     pay Wallet、tokens KeyRound、mail Mail）。
   - 新建 `apps/web/src/components/blocks/app-icon.tsx`：`AppIcon` 组件渲染 40px 圆角 tile，
     有图标库图时 `<img src=...>`（加载失败 `onError` 回退字形）；无图 key 直接用字形；`aria-hidden`
     （装饰，名称由卡片文本承担）。
   - 用于「我的应用」卡、首页快捷卡；Hive 侧栏/命令面板暂不改（只做 accounts 消费面，范围明确）。
6. **测试**：新增/更新 `app-icon.test.ts`（URL/env/未知 key 回退）、`accounts-pages.test.tsx`
   （图标 img src、回退、卡片可访问名、首页快捷卡链接、空态）、`account-security-page.test.tsx`
   （两栏结构、密码状态卡展开/提交/取消、`passwordUpdatedAt` 文案、工作邮箱/令牌显隐）、
   `change-password-form.test.tsx` 不回归；Go 单测 `TestMePasswordUpdatedAt`。

## Capabilities

### Modified Capabilities
- `console-ux`: MODIFIED「统一全局壳层」补内容容器宽度；ADDED「用户端内容容器与安全页两栏」；
  MODIFIED「主体枚举映射与用户端文案边界」补我的应用/首页图标卡与状态徽标口径。
- `app-catalog`: ADDED「应用图标展示与回退」。
- `accounts`: MODIFIED「功能分配与子账号承载（schema 就绪）」场景 `/me 回显` 补 `passwordUpdatedAt`。

## Impact

- 前端：`apps/web/src/routes/app-shell.tsx`（容器）、`routes/account-security-page.tsx`、
  `components/blocks/change-password-form.tsx`（状态卡/可展开表单，拆出内联组件或改由安全页组合）、
  `components/blocks/passkey-manager.tsx`（不常驻输入框/行样式）、`routes/accounts/my-apps-page.tsx`、
  `routes/accounts/accounts-home-page.tsx`、新 `lib/app-icon.ts`、新 `components/blocks/app-icon.tsx`、
  `lib/api.ts`（Account.passwordUpdatedAt）、相关测试。
- 后端：`server/internal/httpapi/account.go`（AccountDTO.PasswordUpdatedAt）、
  `server/internal/httpapi/auth.go`（me 填充）、`server/api/openapi.json`（spec emit）。
- 不改路由/导航条目/权限模型/现有入口解析；不改其它页面结构（仅共享壳层宽度收益）。

## Non-Goals

- 不做登录设备列表（原型有「登录设备卡」，后端无设备列表 API；本 change 不新增设备管理端点）。
- 不做工作邮箱/访问令牌卡的完整内联管理（保持跳转现有 `/mail/settings`、`/tokens`）。
- 不改管理端（hive）页面布局与侧栏；不改 `AppShell` webmail 分支。
- 不为无母图应用新画图标（lucide 字形 tile 兜底；后续由主仓图标库补母图自动替换为 `<img>`）。
