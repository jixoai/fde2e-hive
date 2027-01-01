# Design: feat-hive-bugsink-setup-steps

## Context

`Steps` 组件已在 `feat-hive-capabilities-steps`（`default` 页面级）、`feat-hive-tunnels-steps`（`sheet`）、
`feat-hive-oidc-clients-steps`（`dialog`）、`feat-hive-permission-templates-steps`（对话框套用流程）成型。
`/apps/bugsink/setup`（`apps/web/src/routes/apps/bugsink/setup-page.tsx`）目前是两层 `CapabilityGate`
（`bugtracker:read` / `bugtracker:manage`）→ `BugsinkSetupView`：项目列表 `useBugsinkProjects`、
`useBugsinkSetup(project, true)`、`?project=` URL 同步、默认选第一个项目；3 张 `Card` 同屏平铺
（1 选择项目、2 复制 DSN、3 写进 SDK 初始化配置），标题前手写 `size-6 ... rounded-full` 的编号圆圈，
四语言 `Tabs`（`SDK_LANGUAGES` / `snippetFor`）、Alert「如何确认接入成功」、「去问题列表看看」Link。

## Goals / Non-Goals

**Goals:**
- 接入向导迁到共享 `Steps`（页面级 `variant="default"`）三步：`project` → `dsn` → `sdk`。
- 去掉手写 `1`/`2`/`3` 编号圆圈与平铺 3 张 Card；每步只聚焦一个动作，页脚统一上一步/下一步/主操作。
- 保留全部既有逻辑：两层能力门与 fallback、四语言片段、不编造安装命令、`?project=` 同步、五态、错误重试。
- 窄屏 44px 触控类与无横向溢出。

**Non-Goals:**
- 不改 `steps.tsx` 组件本体与 `variant` API（其他 lane 正在改）。
- 不改后端/接口/payload；不新增「发送测试事件」；不改 `/apps/bugsink` 其余页面。
- 不引入 `?step=` URL 参数（见 Decision 3）。

## Decisions

1. **步骤定义与状态机**：
   - 常量 `STEP_PROJECT = "project"`、`STEP_DSN = "dsn"`、`STEP_SDK = "sdk"`；`STEPS` =
     `选择项目` / `复制 DSN` / `写进 SDK 初始化配置`；`ariaLabel="接入向导步骤"`。
   - `step`（`useState<StepId>(STEP_PROJECT)`）由 `BugsinkSetupView` 持有；`project`、`language` 仍是页面受控
     state，回跳（点击已完成步）只改 `step`，因此已选项目与已选语言天然保留，不重发请求（React Query 缓存键不变）。
   - 回跳只允许已完成步：`Steps` 的 `onStepChange` 仅在目标 `status === "done"` 时触发（组件内建），`goStep`
     仍按可达性二次校验。

2. **可达性约束（禁用 + 步内拦截双保险）**：
   - `selectedProject = projectList.find(String(item.id) === project)`；
     `projectReady = !projects.isPending && !projects.isError && Boolean(selectedProject)`；
     `dsnReady = !setup.isPending && !setup.isError && setup.data !== undefined`；
     `canEnterDsn = projectReady`、`canEnterSdk = canEnterDsn && dsnReady`。
   - 渲染时推导 `currentStep`：若目标步不可达（例如空态/错误/加载中）回落 `project`；`sdk` 在 DSN 未就绪时回落 `dsn`。
     这样即使异步状态回退（项目切换触发 setup 重新 pending）也不会停在不可达步。
   - 页脚「下一步」按钮 `disabled={!canEnterDsn | !canEnterSdk}`，`goStep` 同样拒绝不可达跳转。
   - 选择「禁用」而非弹错提示：无额外说明文字负担，且可从按钮可点性直接判断是否可前进。

3. **步骤状态不写 URL（仅保留 `?project=`）**：
   - 既有 `?project=` 同步行为原样保留（默认选第一项写 `replace`，切换项目写 `replace`）。
   - 步骤 `step` 为页面本地 state，不引入 `?step=`。理由：向导的 `dsn`/`sdk` 步依赖 `project` 与 `setup` 数据，
     可分享的深链语义是「针对哪个项目」（`?project=7`）；把步骤也放进 URL 会让「直接打开 `?step=sdk` 但 DSN 未加载」
     等非法组合需要额外回落规则。直接打开 `?project=7` 正常落在 `project` 步，用户按「下一步 → 下一步」即可到达 SDK；
     刷新回到 `project` 步是向导的自然重启（`goStep` 对非法输入回落 `project` 作为防御）。
   - 浏览器后退不参与步骤回退（与页面内向导一致）；若未来需要 `?step=`，可在此状态机上直接映射，不影响测试口径。

4. **每步内容与五态落点**：
   - `project` 步是唯一数据入口（`useBugsinkProjects`）：`isError` → 原有 `ErrorBlock`（标题「项目列表暂时无法加载」+
     重试）；`isPending` → `role="status" aria-label="项目加载中"` 的骨架（与 Select 同形）；空列表 → 原有
     `EmptyState`（「还没有可接入的项目」+ 刷新项目 + 查看项目列表）；正常 → `Select`（`aria-label="选择要接入的项目"`
     + slug 文本）；`?project=` 指向不存在项目时 Select 为空、slug 空、「下一步」禁用。
   - `dsn` 步（`useBugsinkSetup`）：`isError` → 原有 `ErrorBlock`（「DSN 暂时读不到」+ 重试，不吐上游原文）；
     `isPending || !setup.data` → 原有加载骨架（`role="status" aria-label="DSN 加载中"`）；成功 → DSN 等宽块 +
     `CopyButton`（label「复制 DSN」）+ slug 说明（保留「DSN 会出现在客户端代码里…」）。重试走 `setup.refetch()`。
   - `sdk` 步：仅在 `setup.data` 存在时渲染（到达该步已由 `canEnterSdk` 保证）；四语言 `Tabs` 保留
     `aria-label="SDK 语言"`、`SDK_LANGUAGES`/`snippetFor`、`PlainTextBlock maxHeight="md"`、`CopyButton`
     （label「复制初始化片段」）；保留「如何确认接入成功」`Alert`；页脚「上一步」+「去问题列表看看」Link
     （`/apps/bugsink/issues?project=<id>` 透传，缺 `project` 时落 `/apps/bugsink/issues`）。
   - 无 manage 能力不挂载 `BugsinkSetupView`（两层 `CapabilityGate` 原样），不请求 setup；「返回项目列表」
     保留在 `PageHeader.actions` 与 manage 门 fallback 中。

5. **文案纪律（删除测试）**：
   - 删除 3 张卡片的 `CardDescription` 说明句（「事件按项目归档…」「DSN 只用于事件上报…」「Bugsink 兼容 Sentry 协议…」）
     ——步骤标题与当前步已表达任务，删除后用户仍能完成向导。
   - 保留必要边界说明：DSN 下方的 slug + 「DSN 会出现在客户端代码里…」、SDK 步「安装方式见各 SDK 官方文档；本页不提供
     安装命令。」（防止用户误以为页面缺步骤/编造安装命令）、「如何确认接入成功」Alert（说明真实观察路径且不造假事件）。
   - `PageHeader` 仅注册标题「接入向导」+ 内容区操作条（返回项目列表），无说明句。

6. **窄屏与可访问性**：
   - 页头操作条与权限门 fallback 的「返回项目列表」、空态「刷新项目/查看项目列表」、错误态「重试」、页脚按钮、DSN
     `CopyButton`、SDK `TabsTrigger`、SDK 片段 `CopyButton` 均加 `max-md:h-11 pointer-coarse:h-11`（与 `/capabilities`、
     `/tunnels` 同口径）；`TabsList` 窄屏 `max-md:h-12 max-md:w-full max-md:justify-start`；
     `Steps` 步骤触发器/标签自带 `max-md:min-h-11 pointer-coarse:min-h-11`，默认形态 `sm` 以下纵向步骤列表。
   - `Select` 官方触发器具 `max-md:min-h-11 pointer-coarse:min-h-11`，`w-full sm:w-72`；DSN 串 `min-w-0 flex-1 break-all`。
   - 口径：390 断言「页面业务按钮 + 表单控件 ≥44px」；`ErrorBlock` 的「技术详情」内联展开触发器属共享块内联披露，
     不改共享组件、不纳入 44px 口径（豁免原因写入 tasks.md 与报告 env）。
   - 可访问性由 `Steps` 提供：`nav[aria-label="接入向导步骤"] > ol > li[data-slot="step"][data-step]`，
     当前步 `aria-current="step"`；当前步内容区 `role="region"` 由 `aria-labelledby` 指向当前步标题；
     切步后焦点交回当前步标签（`Steps` 内建）。

7. **测试**：`bugsink-detail-setup.test.tsx` 保留既有 3 条（更新为三步路径）并新增：Steps 语义（无手写编号圆圈、
   无 `data-slot="card"`）、前进/后退/回跳保留项目与语言、空态/加载失败重试、DSN 加载中/失败重试约束、SDK 步语言切换
   与复制按钮、`?project=` 透传与切换、`?project=` 直开与不存在项目、390 窄屏触控类与关键容器类名（jsdom 无几何，
   类名断言 + 真浏览器 manifest 几何断言）。

## Risks / Trade-offs

- [删除卡片说明句可能让用户不知「项目在上游建」] → 空态仍保留「项目在上游错误监控里创建（Hive 不代建项目）…」；
  有项目时 `Select` 本身可解释。若后续负评可只保留空态说明。
- [步骤为本地 state：刷新/深链回 `project` 步] → 与向导任务一致（选项目是入口）；`?project=` 仍把项目带过去，
  两步「下一步」即可看到 DSN/SDK。
- [切换项目触发 `useBugsinkSetup` 重新 pending，若停在 `dsn`/`sdk` 可能显示骨架] → `currentStep` 推导在 DSN 未就绪时
  回落 `dsn`，且 `dsn` 步有加载骨架 + 「下一步」禁用；不出现 SDK 步显示未加载状态。
- [jsdom 无布局几何，390 触控只能类名断言] → 真浏览器截图脚本 manifest 采样 `footerButtonHeights`、`touchOk`、
  `overflowOk` 覆盖。
- [不引入 `?step=` 与既有 `/capabilities` 深链能力不一致] → `/capabilities` 的 `?step=` 是为「保存确认步深链」；
  本页无提交动作，深链需求仅为 `?project=`，在 design 中显式记录选择。

## Migration Plan

- 单批交付：重写 `setup-page.tsx` → 更新/新增测试 → before/after 截图 + 报告。
- 回滚：回退本次提交即可恢复 3 卡平铺；无数据/接口迁移。

## Open Questions

无。
