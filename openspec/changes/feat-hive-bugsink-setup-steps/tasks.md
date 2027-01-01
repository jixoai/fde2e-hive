# Tasks: feat-hive-bugsink-setup-steps

> 本 change 由 Hive 前端实现子代理自主闭环（worktree `hive-bugsink-steps`）；独立复核 / 合并 / 部署由主代理承接。

## S. 规格与基线

- [x] S1 盘点现状：`apps/web/src/routes/apps/bugsink/setup-page.tsx`（3 张手写编号圆圈 Card 平铺）与既有 3 条向导单测；
  对齐 `Steps` 现有 API（`steps`/`current`/`onStepChange`/`ariaLabel`/`footer`/`variant="default"`，只消费不改本体）。
- [x] S2 `openspec validate feat-hive-bugsink-setup-steps --strict` 通过（WARNING 视为失败）；delta 为
  `console-ux` ADDED「错误监控接入向导的 Steps 三步语义」「约束与五态」「SDK 步与 URL 同步」，未改其它 open change。

## C. 实现

- [x] C1 `setup-page.tsx` 迁到页面级 `Steps` 三步：`project`（选择项目）→ `dsn`（复制 DSN）→ `sdk`（写进 SDK 初始化配置），
  `ariaLabel="接入向导步骤"`；去掉手写 `1`/`2`/`3` 编号圆圈与平铺 3 张 `Card`。
- [x] C2 步骤状态机由 `BugsinkSetupView` 持有；`project`/`language` 页面状态回跳保留；`currentStep` 可达性推导
  （项目未就绪/DSN 未就绪回落），页脚「下一步」禁用 + `goStep` 步内拦截双保险。
- [x] C3 `project` 步五态：加载 `role="status" aria-label="项目加载中"` 骨架 / 失败 `ErrorBlock` + 重试 / 空态 `EmptyState`
  （沿用「刷新项目 / 查看项目列表」动作）/ 正常 `Select`（`aria-label="选择要接入的项目"` + slug）。
- [x] C4 `dsn` 步：加载 `role="status" aria-label="DSN 加载中"` / 失败 `ErrorBlock` + 重试 / 成功 DSN + `CopyButton` +
  slug 说明（保留「DSN 会出现在客户端代码里…」）。
- [x] C5 `sdk` 步：四语言 `Tabs`（`aria-label="SDK 语言"`、`SDK_LANGUAGES`/`snippetFor`、`PlainTextBlock`、
  `CopyButton` label「复制初始化片段」）、「如何确认接入成功」`Alert`；页脚「上一步 / 去问题列表看看」（`?project=` 透传）。
- [x] C6 两层 `CapabilityGate` 与 fallback 原样；无 manage 不请求 setup；`?project=` 默认选第一项与切换写 URL 保留；
  步骤为本地 state（不引入 `?step=`，理由见 design Decision 3）。
- [x] C7 窄屏 44px：页头操作条与权限门 fallback 的「返回项目列表」、空态「刷新项目/查看项目列表」、错误态「重试」、
  页脚按钮、DSN `CopyButton`、SDK `TabsTrigger`、SDK 片段 `CopyButton` 均带 `max-md:h-11 pointer-coarse:h-11`（`TabsList`
  窄屏 `max-md:h-12 max-md:w-full max-md:justify-start`）；`Select` 触发器由官方件带 `max-md:min-h-11 pointer-coarse:min-h-11`；
  步骤触发器由 `Steps` 内建 `max-md:min-h-11 pointer-coarse:min-h-11`；DSN `break-all` 不撑宽。
  豁免：`ErrorBlock` 的「技术详情」内联展开触发器属共享块内联披露，不改共享组件、不纳入 44px 口径。
- [x] C8 文案纪律（删除测试）：删除 3 张卡片说明句；保留 DSN 说明、安装方式见官方文档、如何确认接入成功。

## T. 测试与门禁

- [x] T1 `bugsink-detail-setup.test.tsx` 保留既有 3 条并更新到三步路径；向导用例 3 → 14 条（文件 10 → 21；本轮复核补 1 条 390 空态/错误态/无 manage 权限态触控用例）：Steps 语义（无手写编号圆圈/无卡片）、
  前进/后退/回跳保留项目与语言、项目空态/加载失败重试、DSN 加载中/失败重试约束、SDK 步语言切换/复制按钮/链接透传、
  `?project=` 同步与直开、不存在项目不可前进、390 窄屏触控类（含页头返回 `44px`；去掉类名该断言即红）与关键容器类名。
- [x] T2 `pnpm --filter @fde2e-hive/web test` 全量绿（记录文件/测试数）。
- [x] T3 `pnpm --filter @fde2e-hive/web typecheck` 0 错；改动文件 `vp lint --deny-warnings` 0 诊断；
  `pnpm audit:contrast` 40/40 PASS。
- [x] T4 `openspec validate feat-hive-bugsink-setup-steps --strict` valid。

## E. 证据与交付

- [x] E1 `tools/screenshot-bugsink-steps.mjs`：before（`origin/main` @ `974c9e80`，与 after 的 base 一致）/
  after（本分支）同 fixture 真浏览器截图矩阵（1440 + 390 × dark/light × project / dsn / sdk(browser) / sdk(go|node) /
  无项目空态 / projects 错 / setup 错 / 无 manage 权限态），采样 DOM 几何与语义字段；390 断言「页面业务按钮 + 表单控件
  （页头返回、重试/刷新、步骤页脚与触发器、Select 触发器、DSN CopyButton、SDK Tabs 触发器、问题列表链接）≥44px」，
  ErrorBlock「技术详情」内联披露豁免。
- [x] E2 主仓 `.agents/reports/hive/hive-bugsink-steps/`：`before/`、`after/`、`manifest.json`、`gen-steps.mjs`
  （读 manifest 真实采样 + 真跑全量 vitest + `git diff --name-only <base>..HEAD` 逐文件覆盖表，UNCOVERED=0）、
  `steps.json`、`report.html`/`index.html`（由 `apps-catalog/scripts/e2e-report-gen.mjs` 生成），绑定最终 head 与 base。
- [x] E3 显式路径 `git add` 提交并推送 `origin feat/bugsink-steps`（commit trailer `🤖jixoai/fde2e-hive@tide73⌨️`），
  no amend/force push；before 临时 worktree 用后 `git worktree remove`；dev server 按 pid 回收并确认端口无监听。

## R. 审查门禁（由主代理另派独立子代理执行，实现方不兼任、不勾选）

- [ ] **R-A 安全红队**：无新增输入/注入面；能力门（`bugtracker:read`/`bugtracker:manage`）未绕过，无 manage 不发 setup；
  未把 DSN 写入日志或暴露给无权限账号；无新增后端接口/payload；未改其他 lane 拥有的文件。
  - 证据：主代理复核报告
- [ ] **R-B 功能与链路红队**：三步前进/后退/回跳保留状态、项目/DSN 约束拦截与重试恢复、四语言片段与链接透传、
  `?project=` 同步与直开、五态不退化、不编造安装命令/不新增测试事件。
  - 证据：主代理复核报告
- [ ] **R-C 视觉与设备红队**：1440×1000 / 390×844 亮暗截图；Steps 默认形态横排/窄屏纵向、无手写编号圆圈与平铺卡片、
  无横向溢出、页脚与步骤触发器 ≥44px、before/after 审计。
  - 证据：主仓 `.agents/reports/hive/hive-bugsink-steps/report.html` + 主代理复核报告
- [ ] **R-D 缺陷分级**：P0/P1 清零；P2 已进 backlog 并标注去向；缺陷分级表已回填。
