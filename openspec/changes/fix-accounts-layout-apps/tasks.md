# Tasks: fix-accounts-layout-apps

## S. 规格与基线

- [x] S1 proposal + specs delta（console-ux / app-catalog / accounts）与验收口径对齐；`openspec validate fix-accounts-layout-apps --strict --json` valid 零 issue
- [x] S2 受影响文件/部署面盘点（before/after 审计清单，UNCOVERED=0）：app-shell、account-security-page、change-password-form、passkey-manager、my-apps-page、accounts-home-page、api.ts、app-icon、后端 account.go/auth.go/openapi.json

## B. 后端 passwordUpdatedAt

- [x] B1 `AccountDTO` 增 `PasswordUpdatedAt *time.Time`（`json:"passwordUpdatedAt" nullable:"true"`）；`/api/auth/me` 读取 `GetPasswordCredential`（无密码凭证 ErrNoRows → nil）填入
- [x] B2 Go 单测 `TestMePasswordUpdatedAt`（有无密码凭证/改密后更新）；`go run ./cmd/hive spec emit` 更新 `server/api/openapi.json`；`go test ./internal/httpapi` 相关用例通过

## W. 前端布局与组件

- [x] W1 `AppShell` 非 webmail 内容区限制宽度并居中（`max-w-page-wide mx-auto w-full` 或令牌等价类；先确认 Tailwind v4 由 `--container-page-wide` 生成工具类，否则 `max-w-[var(--container-page-wide)]` + disable 注释带 `-- 原因`）；`app-shell.test.tsx` 补容器断言；复核修复：hash 锚点（`#password`/`#passkey`）挂载与变化时 `scrollIntoView`，并用 `ResizeObserver` 观察 `document.body` 在异步布局增长（通行密钥列表到达）时继续重滚，布局稳定约 300ms 后断开观察器（非仅滚一次；忽略 observe 首次同高回调，避免误断开）；`contact-page.tsx` `WORKSPACE_FRAME` 去负横向外边距（工作区收在 1144 容器内）
- [x] W2 `AppIcon`：新建 `lib/app-icon.ts`（`centerOrigin`/`appIconUrl`/`APP_GLYPHS`）＋ `components/blocks/app-icon.tsx`（40px tile、img onError 回退字形、aria-hidden）；单测 `app-icon.test.ts`（URL/env 去尾斜杠/字体映射/未知 key 默认字形）；复核修复：移除未使用的 `size` prop
- [x] W3 `/apps` 我的应用重做：图标 tile + 名称 + 状态行（可用文本/尝鲜 info 徽标/停止服务 warning 徽标）+ 打开/查看状态；3 列响应式栅格；骨架/空态/错误态；更新 `accounts-pages.test.tsx`；复核修复：delta spec 明确用户端短标签口径（`我的应用` public_on→「可用」普通文本；首页快捷卡 public_on/internal_only 不显示状态徽标；管理端枚举标签不变）
- [x] W4 首页重做：hero（头像/名字/用户名）+ 我的应用两列快捷卡（图标 tile + 名称 + 状态徽标 + chevron，整卡链接）+ 常用入口（修改密码、通行密钥 → 安全页锚点）；保留空态/错误态；更新测试；复核修复：`Avatar` 官方件新增 `xl` 变体（72px）用于 hero、长显示名/用户名断行（`break-words`/`max-w-full`/`min-w-0`）
- [x] W5 登录与安全两栏：`sec-columns`（≥1024 两列、<1024 单列且通行密钥列在前；左列＝通行密钥/访问令牌、右列＝密码/工作邮箱）；密码状态卡（上次更新于 + 修改密码展开内联表单 → 提交/取消/成功态；refetch 期间保留最近已知时间戳防闪空，新 /me 为 null 时如实清空为「上次更新于 —」）；工作邮箱卡（地址 + 打开 Webmail/查看设置）；访问令牌卡（仅 tokens:read）；更新 `account-security-page.test.tsx` + 新增 `password-status-card.test.tsx`（日期刷新/500 失败文案/提交中禁用/null 返回清空）
- [x] W6 通行密钥卡：移除常驻名称输入；点击「添加通行密钥」展开名称输入 + 开始添加/取消；空态给添加按钮；行样式对齐原型（36px glass tile + 名称 + 徽标 + 元信息 + 重命名/删除；Escape 在注册进行中不收起表单）；保留五态与可访问名；更新 `passkey-manager.test.tsx`（旧用例「添加通行密钥：begin → create → finish」按新交互改：先点添加展开再填名提交）
- [x] W7 `ChangePasswordForm`：`forced` 场景与 redirectTo SSO 流程不回归；非 forced 内联场景供安全页使用（成功态「密码已更新」就地展示）

## T. 测试与门禁

- [x] T1 `pnpm --filter @fde2e-hive/web test` 全绿；`pnpm --filter @fde2e-hive/web typecheck`；`pnpm --filter @fde2e-hive/web build`；`pnpm exec vp lint --ignore-pattern 'attic/**'`（改动/新增文件 0 诊断；基线既有 7 errors / 22 warnings 位于未触碰文件 chat-app.tsx / token-api-apply-dialog.tsx / magpie-manage-page.tsx）
- [x] T2 `git diff --check` 干净；`gofmt -l` / `go vet` 干净

## V. 复核与收尾

- [ ] V1 独立子代理复核（安全 / 功能链路 / 视觉设备三轴），P0/P1 清零
- [ ] V2 归档 change、PR 合并 main、部署 + 线上浏览器截图验证（1440/390 dark：/account/security 两栏 + /apps 图标卡 + 首页）、fde2e 指针更新

## 审查门禁（交付前必须全勾；缺一不得声称「完成」）

- [ ] **A 安全红队**（独立子代理）：/api/auth/me 仅本人 passwordUpdatedAt（无跨账号泄漏）、无密码凭证 nil、图标 URL 仅官方 center origin（env 覆盖不引入 javascript: 等）、AppIcon 不引入外链注入。
  - 证据：`<路径>`
- [ ] **B 功能与链路红队**（独立子代理）：密码状态卡展开→提交→成功→`passwordUpdatedAt` 更新；通行密钥添加展开/取消/提交；我的应用各状态与入口解析（外链/路由/hive/停止/未知）不回归；首页快捷卡链接；图标 img src 与 onError 回退。
  - 证据：`<路径>`
- [ ] **C 视觉与设备红队**（独立子代理）：1440×900 / 768×1024 / 390×844 截图：内容容器 ≤1144 居中、安全页两栏与窄屏顺序、我的应用图标卡、首页 hero/快捷卡；无横溢；深/浅色可读。
  - 证据：`<路径>`
- [ ] **P0/P1 清零**；P2 已进 backlog 并标注去向
- [ ] 缺陷分级表已回填（P0/P1/P2 数量、修复提交、豁免理由）
