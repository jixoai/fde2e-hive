# /apps/token-api 设计审查与交付报告（2026-12-21）

对象：FDE2E Hive Web 控制台 `/apps/token-api`（新增企业成员账号管理 + 重设计）。
审查基于真实实现构建后的截图矩阵（32 张 = 8 态 × 375/390/768/1440，暗色），逐张 vision 判读 + 关键区域裁剪复核。
设计前分析见 `design-notes.md`，基线截图见 `baseline/`，裁剪复核图见 `inspect/`。

## 1. 设计方向

- **Preserved**：FDE2E Hive 品牌与全站壳层（侧栏「应用 → Token API」、面包屑、作用域切换器、solid-glass 暗色）；
  `glass.css` 语义令牌与 Geist/CJK 字体；既有访客授权码与配置模板全部功能；已修 P2（按钮网格、骨架子头部、
  错误 Alert 图标 + muted 技术详情、空态仅一个 primary CTA、reveal 可反复查看）。
- **Open to change**：页头目的陈述、双入口概览、Tabs（成员账号 / 访客授权码 / 配置模板，成员账号默认首屏）、
  主体卡身份头与参数 chips、成员管理全流程（启用/编辑/注销/恢复/删除/设备/应用模板）。
- **Weakness**：原页只按两张 CRUD 面板组织，缺少「企业成员账号直接登录 vs 访客授权码」的双入口心智与真实
  数据概览；卡片动作墙同权平铺、身份/状态/模板/参数层级扁平。
- **Direction**：「启用概览 + 主体卡片」工作台式分层——单一 Card 内两列（不嵌套）展示由真实 API 列表计算的
  有效数/总数/在线数/席位占用，加载出骨架、单侧失败显示「暂时无法加载」、双侧失败整体隐藏；未编造任何数字。

## 2. 改动文件

数据层与 hooks：
- `apps/web/src/lib/api.ts`：`TokenAPICode` 增加 `kind`/`member`，新增 `TokenAPICodeKind`、`TokenAPIMemberRef`、
  `TokenAPICreateMemberInput`、`TokenAPIUpdateMemberInput`；新增 `tokenApiMembers` / `tokenApiMember` /
  `createTokenApiMember` / `updateTokenApiMember` / `revokeTokenApiMember` / `restoreTokenApiMember` /
  `deleteTokenApiMember` / `unbindTokenApiMemberDevice`。
- `apps/web/src/routes/apps/token-api/token-api-hooks.ts`：成员 queries/mutations（写操作失效 `["token-api"]`）、
  按主体的设备解绑 mutation、名下子账号候选 query（`/api/accounts/sub`，失败静默降级）。
- `apps/web/src/routes/apps/token-api/token-api-model.ts`：主体类型/标题/用户名/副标识/显示名辅助、成员表单校验。

页面与组件：
- `apps/web/src/routes/apps/token-api-app.tsx`：PageHeader（按 Tab 切换主操作）→ 概览 → 三 Tabs。
- `apps/web/src/routes/apps/token-api/token-api-overview.tsx`（新）：双入口概览（真实数据 KPI、可点击切换 Tab）。
- `apps/web/src/routes/apps/token-api/token-api-members-panel.tsx`（新）：成员卡片/列表/五态/全部动作（无 reveal）。
- `apps/web/src/routes/apps/token-api/token-api-member-dialogs.tsx`（新）：启用成员（子账号 chips 快捷填入）、
  修改名称与席位、启用成功提示（Hive 账号密码直接登录；无密码/无授权码/无复制）。
- `apps/web/src/routes/apps/token-api/token-api-subject.tsx`（新）：主体身份头（图标容器/标题/副标识/状态）与参数 chips。
- `apps/web/src/routes/apps/token-api/token-api-devices-dialog.tsx`：改造为 guest/member 通用（按 kind 调详情与解绑端点）。
- `apps/web/src/routes/apps/token-api/token-api-apply-dialog.tsx`：支持 `lockSelection`（成员单对象定向填参）、
  候选同时包含成员与访客、成员副标识 `@username`、toast 名词按主体类型。
- `apps/web/src/routes/apps/token-api/token-api-codes-panel.tsx`：改用共用身份头/参数 chips；保留原有全部动作与网格。
- `apps/web/src/routes/apps/token-api/token-api-templates-panel.tsx`：批量应用候选合并 `[...members, ...codes]`。
- `apps/web/src/routes/apps/token-api/token-api-app.test.tsx`：30 个用例（原 17 个保留/适配 + 成员 13 个新增，含空/错/403/加载）。

截图与证据：
- `tools/screenshot-token-api.mjs`：mock 新 members API 与 `/api/accounts/sub`；8 态 × 4 视口 + manifest
  `horizontalOverflow` 断言；默认输出到主仓 `openspec/changes/archive/2026-12-21-feat-token-api/evidence/web-console-member/`。

## 3. 成员 UI 交互与测试结果

- 启用成员：可点击名下子账号 chips 填入用户名与名称；提交 `POST /api/token-api/members` body
  `{ username, name?, maxDevices? }`；成功弹「成员账号已启用」提示 Hive 账号密码直接登录；409/用户名错误在弹窗内可读；
  客户端空用户名/非法席位拦截不发请求。
- 列表：显示启用名称（空时回退显示名/用户名）、`@username`、显示名（与标题不同时）、状态、席位、在线、模板版本、
  应用参数 chips、创建时间；**没有**「查看授权码」/复制授权码/明文展示，也不含 `TK-` 文本。
- 修改名称与席位：`PATCH /api/token-api/members/{id}`，列表反映新值与 `设备席位 1/4`，成功 toast；冲突错误在弹窗内可读。
- 注销/恢复：注销经 ConfirmDestructive → `POST .../revoke`，恢复直接 `POST .../restore`，状态徽章反映；成功 toast。
- 删除：确认后 `DELETE /api/token-api/members/{id}`，从列表移除并回到空态；成功 toast。
- 设备：复用设备弹窗，查看走 `GET /members/{id}`，解绑确认后 `DELETE /members/{id}/devices/{deviceId}`。
- 应用模板：成员卡片入口为单对象 `lockSelection` 弹窗，提交 `POST /templates/{id}/apply` 的 `codeId` 为成员 access id；
  批量应用候选同时含成员与访客，提交各 id 与各自参数。

命令与结果：
- `pnpm --filter @fde2e-hive/web typecheck` → 通过（tsc --noEmit，无输出）。
- `pnpm --filter @fde2e-hive/web exec vitest run src/routes/apps/token-api/token-api-app.test.tsx src/lib/token-scopes.test.ts`
  → `Test Files 2 passed (2)`, `Tests 36 passed (36)`（token-api-app 30 + token-scopes 6）。
- `pnpm --filter @fde2e-hive/web build` → `✓ built`（vite build 成功；仅有既有 chunk size 提示）。
- `pnpm audit:contrast` → 40 项断言全部 PASS（`glass.css` 语义色令牌）。
- 全量 `pnpm --filter @fde2e-hive/web test`：`639 passed / 11 failed`，失败均在未触碰的既有测试文件
  （`command-palette.test.tsx` 复制、`admin/accounts-page.test.tsx` 一次性密码、`admin/invite-registrations-page.test.tsx`、
  `apps/bugsink/*`、`apps/skills-app.test.tsx`、`mail-page.test.tsx`），与本次改动无关。

## 4. 截图与证据路径

- 截图矩阵（32 张 + `manifest.json`）：
  `/Users/kzf/Dev/GitHub/jixoai/fde2e/openspec/changes/archive/2026-12-21-feat-token-api/evidence/web-console-member/`
  - 五态：`token-api-{loading,empty,error,forbidden,success}__{375,390,768,1440}.png`
    （`success` 为成员账号成功态）
  - 追加态：`token-api-codes-success__*`（访客授权码）、`token-api-templates-success__*`（配置模板）、
    `token-api-member-create__*`（启用成员对话框）
  - `manifest.json` 中 32 张图 `horizontalOverflow` 均为 false（脚本每次 `scrollWidth > clientWidth` 实测）。
- 设计前分析：`fde2e-hive-v0/evidence/design/2026-12-21-token-api-member-console/design-notes.md`
- 基线快照：`.../baseline/`；裁剪复核图：`.../inspect/`。
- preview 进程回收：启动 PID 记录于 `/tmp/token-api-preview.pid`；完成后经 `kill` + 端口持有进程清理，
  验证 `lsof -nP -iTCP:15446 -sTCP:LISTEN` 无输出、无 `vite preview --port 15446` 进程（端口空闲）。

## 5. 设计审查结论与遗留

- 总体：**通过**。五态齐全且成员/访客/模板各有明确空态、加载骨架、错误 Alert（图标 + muted 技术详情 + 重试）、
  权限不足（403 独立态，不白屏）；窄屏 375/390 无横向溢出；卡片操作 2 列（sm+ 3 列）等宽网格，成员与访客动作层级一致；
  成员无任何明文入口；概览数字全部由真实列表计算且单侧失败不伪造。
- 对照 design skill check：真实项目无独立 HTML 原型，未运行 `audit.mjs`（不适用）；采用真实构建截图逐张 vision
  判读 + 裁剪复核 + 脚本 overflow 断言；对比度依赖 `audit:contrast`（40/40 PASS）与截图抽样（卡片 muted 字 ≈6.7:1，
  正文 ≈13.4:1，卡片底与页面底可辨）。
- 遗留（非本页范围）：全局壳层侧栏「管理」分组在 900px 高度下溢出与顶边 1px 线（backlog，旧报告 W-V4-01/09）；
  后端成员 API 与前端契约已对齐（DTO、路由、输入结构与联调态见 `server/internal/httpapi/tokenapi.go` + `tokenapi_members.go`），
  本报告前端结论基于 mock 契约测试，待主会话合入后做真实联调回归。
- 未 commit/push（按要求由主会话统一整合提交）。
