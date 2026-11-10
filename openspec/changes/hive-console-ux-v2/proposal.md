# Proposal: hive-console-ux-v2（控制台产品体验打磨 — OpenDesign 主导）

> **范围校准（Owner 2026-11-11 第二轮走查）**：「产品截图质量比想象中好，参考 Cloudflare 已经有
> 不错的效果，已有 70–80% 满意度」→ 本 change 定位为**细节与效果打磨（polish）**，不是大改版：
> 保留现有壳层/IA/材质与组件基座；design.md 中的「IA 重排」降级为**顺带修正项**（导航命名与
> 标题口径），主战场＝语义色彩、状态/空/错模板、表格决策列、危险护栏、数据可读化、微交互、
> 移动端修复。新增「打磨」工单见 tasks.md §P（P0 问题清单，按 FINDINGS.md 证据逐条）。

## Why

Owner 2026-11-11 走查裁决（逐字口径）：「现在这种程序员写的界面设计，所有功能和数据在裸奔」。
上一轮 `hive-console-redesign`（已归档）解决了「有没有统一壳层/家族材质/组件纪律」，但控制台的
**信息架构与产品体验**仍是数据库管理工具形态：

- **数据裸奔**：原始 user id（审计操作者列第二行）、原始枚举（`角色：admin`）、原始错误码
  （`E_UNAVAILABLE` 整页空白）、原始 IP、`meta` JSON 原样 `<pre>`；术语 `fqdn/frpc/PKCE/scope`
  只给英文原文。
- **页面无产品叙事**：没有「这页替用户完成什么任务」，没有下一步动作；指标、配额、身份、活动
  平铺成等权卡片；筛选表单比内容更抢眼；表格是唯一表达形式。
- **重复手搓导致漂移**：6 份 `StatusBadge`、5 份 `formatTime`、7 份 `copyText`、5 套一次性凭据
  对话框、3 套分页、3 套搜索防抖（`INVENTORY.md` §4.2 共 15 类）。
- **能力/权限未产品化**：`capabilities` 只展示不驱动 UI；403 被误述为「暂时无法加载」；通知
  中心是静态空壳；全站无实时通道（无 SSE，全靠手动刷新）。
- **失败态不体面**：除 `/webrtc` 外错误码全部折叠成一句话；无 ErrorBoundary；危险操作确认
  覆盖面不齐（解禁账户、整套能力保存、登出、领取 TURN 无分级确认）。

基线证据：`.agents/reports/hive/console-baseline-2026-11-11/INVENTORY.md`（654 行，24 路由 =
17 真实页面、36 个 shadcn 收编件、五态横向表、术语清单）与同目录 17 页截图。

## What Changes

1. **设计方法改为 OpenDesign 先行**（Owner 指令 2026-11-11，已入主仓 AGENTS.md）：先出设计
   方向与信息架构原型，评审选向后落实现；shadcn 官方件 + solid-glass 材质基座不变，
   OpenDesign 只负责布局/层级/引导/状态/文案，产出必须 1:1 映射回 36 个收编件。
2. **IA 重排**：侧栏从「平台/账户/管理」改为按用户任务分组；每页统一产品骨架——
   目的陈述 → 主操作 → 关键指标带（有解释的数字）→ 内容区（分组/主次/渐进披露）→ 教学与下一步。
3. **数据可读化**：术语字典（serviceSlug/fqdn/frpc/TURN/PKCE/scope 全人话 + 帮助入口）、
   `CopyableId`（默认打码、点击复制）、`StatusBadge` 语义单源、相对/绝对时间统一、
   审计事件人话摘要（actorName/targetLabel/severity）。
4. **共享契约收编**：`ListPageLayout`、`StatusBadge`、`lib/format`、`CopyButton`、
   `OneTimeSecretDialog`（5 套合一）、`DangerConfirm`（补齐覆盖面）、`EmptyState/ErrorState`
   使用纪律；移动端统一「卡片列表」一种策略。
5. **错误与权限产品化**：错误码 → 原因 + 影响面 + 自助动作；403 → 「缺乏 X 能力」+ 申请路径；
   能力驱动 UI（`can(x)` Provider 模式，禁身份枚举）；通知中心接真实事件。
6. **实时性**：审计/通道状态/通知走 SSE（hive API 自身或复用 fde2e-core），断线降级轮询。
7. **与后端重写共享一份契约**（Owner 2026-11-11 纠偏：hive 未投入使用，可破坏性重构）：
   服务端正由 `hive-go-rewrite` greenfield 重写，API 允许**按体验重新设计**——本 change 的
   §10 接口清单即后端契约的设计输入（页面级聚合、可直接渲染的视图模型、SSE、错误即产品、
   危险动作强校验），不做「只增不改」的迁就；两份 change 同一批上线。
8. **before/after 审计**：每个改动文件在覆盖表中有页面/状态，成对截图，UNCOVERED=0。

## Impact

- 代码：主要 `apps/web/src/**`；后端新增只读端点与审计返回字段（`apps/api/src/http/routes/*`、
  `openapi/hive.openapi.json` 重新生成，`spec:check` 与 CLI `generate --check` 保持绿）。
- 规格：`console-ux` 增/改 requirements（IA、产品骨架、数据可读化、能力门、实时性）；
  `audit-log` 增可读字段与过滤契约。
- 不变量：`vendor/solid-glass.css` 字节级零手改；shadcn 官方件；暗色为设计原态；
  44 操作 OpenAPI 与 `openspec/specs/**` 仍是行为正本；价格不入 schema。
- 交付：OpenDesign 3 方向预览 + 选定方向 Design Spec + 实现 + HTML 报告（公网链接）。
