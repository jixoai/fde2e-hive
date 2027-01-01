# Proposal: feat-hive-bugsink-setup-steps

## Why

`/capabilities`、`/tunnels`、`/oidc-clients`、`/permission-templates` 已用共享 `Steps` 组件完成步骤工作流改造
（PR #65 / #66 / #68 + permission-templates）。Owner 已同意首批改造批次第 5 项：`/apps/bugsink/setup`
接入向导仍以 **3 张手写编号圆圈卡片平铺**呈现：

1. 3 张 `Card` 同屏平铺，标题前手写 `size-6 ... rounded-full` 的 `1` / `2` / `3` 圆圈编号；
2. 没有任何步骤语义（无 `nav`/`ol`/`li`/`aria-current="step"`、无内容区 `aria-labelledby`、无已完成步回跳），
   用户要自己判断当前做到哪一步；
3. 卡片说明句（「事件按项目归档；一个项目对应一份 DSN…」「DSN 只用于事件上报，不含其它凭据…」「Bugsink 兼容
   Sentry 协议…下面只有 init 片段…」）属于说明文字，与其余页面 Steps 迁移后的形态不一致。

本 change 把接入向导重构为共享 `Steps` 页面级（`variant="default"`）三步工作流：
`project`（选择项目）→ `dsn`（复制 DSN）→ `sdk`（写进 SDK 初始化配置），去掉手写 `1`/`2`/`3` 圆圈编号与平铺卡片，
保留全部既有接口、权限门、五态、四语言片段、`?project=` URL 同步与「不编造安装命令」边界。

## What Changes

1. **接入向导迁到 `Steps` 三步（`apps/web/src/routes/apps/bugsink/setup-page.tsx`）**：
   - 页面级 `Steps`（`variant="default"`，`ariaLabel="接入向导步骤"`）：`steps` =
     `project`=选择项目 / `dsn`=复制 DSN / `sdk`=写进 SDK 初始化配置；
   - 步骤状态机由 `BugsinkSetupView` 持有（`step` 受控；已选项目 `project`、已选语言 `language` 为页面状态，
     已完成步可回跳并保留二者）；每步只聚焦一个动作，页脚统一走 `Steps.footer`（`上一步` / `下一步` /
     `去问题列表看看`，窄屏 `max-md:h-11 pointer-coarse:h-11`）；
   - 第 1 步 `project`：项目加载中 skeleton（`role="status" aria-label="项目加载中"`）、加载失败 `ErrorBlock` + 重试、
     空列表 `EmptyState`（沿用既有文案与「刷新项目 / 查看项目列表」动作）、正常显示 `Select`
     （`aria-label="选择要接入的项目"` + slug）与「下一步」；无有效项目时「下一步」禁用且步内拦截；
   - 第 2 步 `dsn`：`useBugsinkSetup` 加载中 skeleton（`role="status" aria-label="DSN 加载中"`）、失败 `ErrorBlock` + 重试、
     成功显示 DSN + `CopyButton` + slug 说明（保留「DSN 会出现在客户端代码里…」）；DSN 未加载成功时「下一步」禁用；
   - 第 3 步 `sdk`：四语言 `Tabs`（保留 `aria-label="SDK 语言"`、`SDK_LANGUAGES`/`snippetFor`、`PlainTextBlock`、
     `CopyButton` label「复制初始化片段」）、「如何确认接入成功」`Alert`；页脚「上一步 / 去问题列表看看」
     （Link 保留 `?project=` 透传）；
   - 去除手写 `1`/`2`/`3` 圆圈编号与平铺 3 张 `Card`；删除卡片说明句（步骤标题与当前步已表达），保留必要边界说明
     （DSN 说明、「安装方式见各 SDK 官方文档；本页不提供安装命令」、「如何确认接入成功」）；
   - 保留两层 `CapabilityGate`（`bugtracker:read` / `bugtracker:manage`）与 fallback 文案/返回按钮原样；无 manage
     能力不挂载 `BugsinkSetupView`、不发 setup 请求；`?project=` 默认选第一项与切换写 URL 行为保留；
     步骤切换为页面本地状态（不引入 `?step=` URL 参数）。
2. **测试**：`bugsink-detail-setup.test.tsx` 保留既有 3 条并更新到三步路径，新增 Steps 语义（`navigation` 名
   「接入向导步骤」、3 个 `data-slot="step"`、`aria-current="step"`、无手写编号圆圈/平铺卡片）、
   前进/后退/回跳保留项目与语言、项目空态/加载失败重试、DSN 加载中/失败重试约束、SDK 步语言切换与复制按钮、
   「去问题列表看看」`?project=` 透传、`?project=` URL 同步与直接打开不崩溃、不存在的 `?project=` 不可前进、
   390 窄屏触控类与关键容器不撑宽。
3. **规格**：`openspec/changes/feat-hive-bugsink-setup-steps/specs/console-ux/spec.md`（ADDED「错误监控接入向导的
   Steps 三步语义」Requirement）。
4. **证据**：`tools/screenshot-bugsink-steps.mjs`（before/after 同 fixture 截图矩阵）+ 主仓
   `.agents/reports/hive/hive-bugsink-steps/`（before/after + manifest + gen-steps + report.html，UNCOVERED=0）。

## Capabilities

### New Capabilities

（无）

### Modified Capabilities

- `console-ux`：`/apps/bugsink/setup` 接入向导迁到共享 `Steps` 页面级三步工作流（`project` → `dsn` → `sdk`），
  保留既有权限门、五态、四语言片段、不编造安装命令与 `?project=` 同步。

## Impact

- Web：`apps/web/src/routes/apps/bugsink/setup-page.tsx`（重构）、
  `apps/web/src/routes/apps/bugsink/bugsink-detail-setup.test.tsx`（更新 + 新增）。
- 工具/证据：`tools/screenshot-bugsink-steps.mjs`（新）、主仓 `.agents/reports/hive/hive-bugsink-steps/**`。
- 规格：`openspec/changes/feat-hive-bugsink-setup-steps/specs/console-ux/spec.md`。
- 后端/接口：无变更（沿用 `GET /api/apps/bugsink/projects`、`GET /api/apps/bugsink/setup/{project}`）。
- 不改 `components/blocks/steps.tsx` 组件本体（只消费现有 API）；不改 `projects-page.tsx` 的「接入指引」入口。

## Non-Goals

- 不新增「发送测试事件 / 验证成功」链路（BFF 未提供测试摄入接口）。
- 不编造安装命令；不改四语言片段内容与 `SDK_LANGUAGES` 清单。
- 不改任何接口、payload、后端、BFF 或权限判定。
- 不改 `/apps/bugsink` 项目列表、问题列表、issue 详情页。
- 不部署生产、不上传 alpha、不合并 main（主代理负责复核/合并/部署）。
