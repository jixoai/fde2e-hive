# /apps/token-api 重设计前分析（2026-12-21）

对象：FDE2E Hive Web 控制台 `/apps/token-api`（React 19 + Tailwind v4 + shadcn/base-ui + solid-glass）。
基线截图：`./baseline/baseline-success-1440.png`、`./baseline/baseline-success-390.png`、
`./baseline/baseline-empty-390.png`（复制自 `openspec/changes/archive/2026-12-21-token-api-service/evidence/web-console/`）。

## 读取范围

- 入口与路由：`apps/web/src/routes/apps/token-api-app.tsx`、`apps/web/src/router.tsx`、
  `apps/web/src/routes/app-shell.tsx`、`apps/web/src/components/blocks/nav-items.ts`
- 目标页组件：`apps/web/src/routes/apps/token-api/*`（授权码面板/模板面板/弹窗/状态/hooks/model）
- 数据层：`apps/web/src/lib/api.ts` 的 Token API 区、`apps/web/src/lib/errors.ts`、`apps/web/src/lib/format.ts`
- 视觉系统：`apps/web/src/index.css`、`apps/web/src/glass.css`、
  `apps/web/src/components/ui/*`、`apps/web/src/components/blocks/*`（PageHeader / EmptyState / StatusBadge / ConfirmDestructive）
- 既有规格与审查：`openspec/changes/archive/2026-12-21-token-api-service/design.md`、
  `evidence/review-web.md`、主仓 `openspec/changes/feat-token-api-member-login/`

## 1. Boundaries

### Preserved（保留）

- 品牌与壳层：FDE2E Hive 标识、侧栏分组「应用 → Token API」、面包屑、顶栏作用域切换器、暗色 solid-glass 材质。
- 设计系统：`glass.css` 的语义令牌（brand teal / success / warning / danger / info / neutral）、
  Geist + CJK 字体栈、既有 shadcn/base-ui 组件；不引入新依赖、不硬编码深灰。
- 现有功能与文案契约：访客授权码（生成、查看/复制明文、reveal 可反复查看、修改席位、
  设备详情/逐设备解绑、应用模板、解除模板、注销/恢复、删除）与配置模板（新建/编辑/删除、
  `{{param}}` 参数识别、批量应用）全部保留；`tokenapi:read/write/reveal` 权限态保留。
- 之前已修的 P2：卡片操作按钮网格一致、加载骨架带子头部、错误 Alert 带警示图标且「技术详情」muted、
  空态只保留一个 primary CTA（页头 primary，空态卡片内为 outline）。
- 品牌身份：产品名 `Token API`、路由 `/apps/token-api`、导航标题与 ROUTE_META 不变。

### Open to change（可改）

- 信息架构：页头目的陈述、双入口概览、Tabs 顺序与命名、面板工具栏、卡片内部信息层级。
- 视觉系统应用方式：概览 KPI 带、入口标识（图标容器/头像）、成员卡与授权码卡的身份头、
  席位/在线/模板/参数的扫读层级、窄屏布局与按钮网格列数。
- 新增成员管理界面：成员列表/卡片、启用成员对话框（含名下子账号快捷填入）、修改名称与席位、
  注销/恢复/删除、成员设备弹窗（复用）、成员应用模板（复用批量应用并单对象填参）、
  成员成功提示（明确无密码/无授权码明文，不出现 reveal）。
- 数据层：`TokenAPICode` 增加 `kind`/`member`，新增 `tokenApiMembers*` 方法与 hooks。
- 截图与证据脚本：扩展 mock 新成员 API、新增成员/访客成功态与成员创建对话框截图。

### Weakness（现状为何显得通用/未完成）

1. **产品心智缺失**：页面只按「授权码 / 配置模板」两个 CRUD 面板组织，没有表达 Token API 的核心
   双入口——企业成员账号直接登录 vs 访客授权码绑定设备。新用户看不出两种启用方式的关系
   （共享设备席位/模板），也没有任何由真实数据计算的概览。
2. **动作墙与同权按钮**：每张卡把 5–7 个同级 outline 按钮铺成网格（查看授权码/设备详情/修改席位/
   应用模板/解除模板/注销/删除），主次不分，卡片视觉重心落在按钮区而非「这个主体当前状态」。
3. **信息层级扁平**：标题、掩码、状态、席位、在线、模板、创建时间几乎同一字号/灰度平铺，
   缺少身份头（谁/哪种主体）与扫读锚点；模板参数（应用参数）完全不可见。
4. **全局壳层遗留**（非本页范围）：侧栏「管理」分组在 900px 高度下溢出、顶边 1px 线为全局壳层 backlog。

### Directions（方向，1 个完整方案）

**「双入口概览 + 主体卡片」的工作台式分层**，沿用既有令牌与组件，不新增依赖：

- **页头**：保留 PageHeader（eyebrow「应用」+ h1 Token API + 一句话说明两种启用方式），
  右上主操作按当前 Tab 切换（启用成员账号 / 生成授权码 / 新建模板）。
- **启用概览带**（单一 Card，内部两列分隔，不嵌套卡片）：左「企业成员账号 · 账号密码登录」、
  右「访客授权码 · TK 码登录」；每列含图标容器、一句说明、由真实列表计算的「有效数」大数字、
  「共 N 个 · 在线设备 M 台」次级信息、ghost「管理成员/管理授权码」切 Tab；卡片顶栏显示
  「启用概览」h2 与合计「在线设备 N 台」。加载显示骨架，单侧失败显示「—」，双侧失败整体隐藏，
  不编造数据。
- **Tabs**：`成员账号 / 访客授权码 / 配置模板`（成员账号为默认首屏，突出新的企业账号直接登录）；
  面板保持五态（加载骨架/空态/错误 Alert+重试/权限不足/成功），空态卡片内 CTA 仍为 outline。
- **主体卡片**：
  - 身份头：左侧 36px 图标容器（成员 UserRound / 访客 KeySquare），标题（成员为启用名，
    副标题 `@username` 及不同时的显示名；访客为授权码名称 + 等宽掩码），右侧 StatusBadge。
  - 状态带：`设备席位 x/y` 与 `在线 n` 保留精确文本与 tabular-nums；模板行显示 `名称 vN` 或
    「未应用模板」；已应用模板时展示参数 chips（key + 后端掩码值）；成员卡显示账号用户名/显示名。
  - 操作区：等宽按钮网格（窄屏 2 列、sm+ 3 列；访客保持 lg 4 列），w-full；成员 5 个动作：
    查看设备 / 应用模板 / 修改名称与席位 / 注销或恢复 / 删除；**无**查看授权码、无明文复制。
- **成员交互**：启用对话框（用户名 + 可选名称 + 席位上限默认 3；`/api/accounts/sub` 可用时显示
  可点击填入的名下子账号 chips，失败静默降级为纯文本输入 + hint）；成功弹默认提示对话框
  「成员可在 Token API 客户端使用 Hive 账号密码直接登录」（无密码、无授权码明文）；
  修改名称/席位 PATCH；注销/恢复/删除经确认或直接调用并 toast；设备弹窗复用并按 kind 切换
  `/api/token-api/members/{id}` 与解绑端点；应用模板复用批量应用，单对象模式标题「应用模板」。
- **模板面板**：批量应用候选合并「访客授权码 + 成员账号」，勾选与参数卡按 kind 显示掩码或 `@username`；
  模板卡保留参数 chips/敏感/版本/使用数文案与按钮。

## 2. Audit notes

- 无 HTML 原型交付（真实项目内实现）；使用真实实现截图矩阵做视觉检查（见 `design-review.md`）。
- 真实渲染核验视口：375×667 / 390×844 / 768×1024 / 1440×900，暗色（项目默认），五态 + 成员成功/访客成功/成员创建对话框。
