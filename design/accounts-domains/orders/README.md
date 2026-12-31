# FDE2E 账号 — 订单页设计原型（Hive accounts 用户端「订单」）

> 归属：`openspec/changes/feat-account-orders` 的设计物（只产出设计物；**不写生产代码、不改 openspec、不改 `apps/` 与 `server/`**）。
> 产物：本目录 `orders.html`（自包含单文件，file:// 可直接打开）+ `screens/` 截图证据 + 本 README。
> 演示数据：姓名「林晓 / linxiao」、订单、金额、时间、排队文案均为**演示数据**；品牌为 **FDE2E / FDE2E 账号**。
> 所有颜色/材质/尺寸取自 solid-glass 语义令牌镜像（与 `../accounts-portal/portal.html` 同一视觉语言）；生产实现使用 shadcn 官方件 + `apps/web/src/glass.css` 与 `vendor/solid-glass.css` 的真实令牌，**不得复制本目录 CSS 到 `apps/web`**。
> 需求来源：Owner 2026-12-31「在 hive 中有『交易』这个大类，但是在 account 中，得有『订单』这个以及导航。区别在于交易是订单+支付管理（支付渠道+商品管理）；而 account 的订单，特指当前这个用户的订单。支持『取消支付中订单』和『打开支付中的订单完成扫码支付』等动作」。

## 1. 信息架构（IA 变化）

```
account.fde2e.com 用户端壳层（侧栏 288 + 顶栏 56 + 内容区 max 1144；无作用域切换器）
侧栏扁平一级导航（新增「订单」，位于「首页」之后、「我的应用」之前）：
  首页 / 订单（激活）/ 我的应用 / 账号信息 / 登录与安全 / 关联的应用 / 我的组织
顶栏：品牌 FDE2E · 页面标题「订单」· 搜索（命令搜索对话框，含订单）· 主题切换 · 账户菜单（账号信息 / 登录与安全 / 退出登录）
```

- **「订单」＝当前登录用户自己的订单**，只列本人订单（展示为单个用户视角的演示数据）；不出现其他用户订单、不出现管理端「交易」/ 支付渠道 / 商品管理入口（`交易` 是 hive 管理端的订单+支付管理，不在 accounts 侧栏）。
- 新一级项图标：lucide `ReceiptTextIcon`（`receipt-text`，内联 SVG 副本；生产用 `lucide-react`）。
- 导航顺序按 Owner 口径「得有个订单以及导航」；proposal 允许「首页之后或与我的应用相邻」，本稿取首页之后（用户最常回访的账单入口，与 Google/苹果账户首页的消费型入口位置一致）。
- 订单只读本人 + 两个动作：**继续支付**（打开 `https://pay.fde2e.com/checkout/<token>` 收银台完成扫码支付；卡片内**不嵌入二维码**，由收银台页展示）与**取消订单**（确认对话框 → 取消端点 → 刷新 + 回执）。已支付/已取消/已过期无动作。

## 2. 页面清单 / 深链参数

打开 `orders.html` 后的演示栏（可折叠，390 默认收起）可切换：页面 / 五态 / 视图（卡片·表格）/ 主题；深链（`?` 或 `#` 均可，`demo=0` 收起演示栏、`demo=hidden` 隐藏演示栏）：

`?page=<orders|states>&state=<default|loading|empty|error|forbidden|success>&theme=<dark|light>&view=<cards|table>&dialog=<cancel|search>&page_size=<2..7>`

| # | 深链 | 页面 / 状态 | 设计要点 |
|---|---|---|---|
| 1 | `orders.html`（default） | 订单列表（混合状态） | 待支付 / 排队中 / 已支付 / 已取消 / 已过期 五种状态行卡；商品名 + 分类、状态徽标、金额（原价与应付/实付 + 幸运红包/手续费尾数）、创建时间与到账/取消/过期时间、动作 |
| 2 | `?state=loading` | 加载态 | 与订单行同形的 5 行骨架（图标块/两行文本/状态胶囊/时间/金额/按钮位），无 shimmer，`aria-busy` |
| 3 | `?state=empty` | 空态 | 「还没有订单」+ 引导「去看看我的应用」主按钮 + 「返回首页」次按钮（无长段说明） |
| 4 | `?state=error` | 错误态 | 人话「订单加载失败」+ 原因「服务暂时不可用，你的订单没有被修改。」+ 重试主按钮 + 技术详情折叠 |
| 5 | `?state=forbidden` | 权限不足 / 会话过期 | 「此页需要已登录会话」+ 「重新登录」主按钮；未登录由路由守卫处理（见未验证项） |
| 6 | `?state=success` | 成功回执示例 | 待支付订单已取消：顶部绿色回执条「已取消「100 积分」/ 锁定的 ¥9.99 已释放。」+ 该行变「已取消」、动作消失；真实点击流程同时出 Toast |
| 7 | `?dialog=cancel` | 取消确认对话框（AlertDialog 形态） | 标题「取消订单？」、订单摘要（图标+商品名+分类+应付金额）、说明「取消后，锁定的 ¥9.99 会立即释放，收银台链接同时失效。」、按钮「再想想」/「取消订单」（danger） |
| 8 | `?dialog=search` | 搜索对话框（顶栏搜索） | 页面导航搜索（首页/订单/我的应用/…），含「订单」 |
| 9 | `?view=table` | 表格变体（桌面 ≥1180） | 供对比：商品 / 状态 / 金额（右对齐 tabular-nums）/ 创建时间 / 操作；<1180 自动回退为卡片列表（无横向溢出） |
| 10 | `?page=states` | 五态总览（设计证据页） | 加载中 / 空 / 错误 / 权限不足 / 成功 五块总览 |
| 11 | `?theme=light` | 亮色（日光） | 同一套翻转令牌；与暗色仅主题差异 |
| 12 | `?page_size=7` | 全部 7 张演示订单 | 验证「加载更多」出现与消失（默认 5 张 + 加载更多，点一次 +2 后消失） |

## 3. 订单行/卡片字段与文案

| 字段 | 呈现 | 演示值示例 |
|---|---|---|
| 商品名 / 分类 | 图标块（lucide `coins`）+ 名称 + 分类次级文本 | 「100 积分 / Chat 积分」「500 积分 / Chat 积分」 |
| 状态中文标签 | 徽标：待支付 `warning`、排队中 `info`、已支付 `success`、已取消/已过期 `neutral`（无底色 → 中性灰） | 「待支付」「排队中」「已支付」「已取消」「已过期」 |
| 金额 | 「应付」（待支付/排队中/已取消/已过期）或「实付」（已支付）+ 人民币格式 `¥9.99`；次级行「原价 ¥10.00」+ 尾数 | 「幸运红包 −¥0.01」（成功色、原价划线）；「手续费 +¥0.01」（警告色）；无调整时只显示应付 |
| 时间 | 创建时间（全部）；到账时间（已支付）；取消时间（已取消）；过期时间（已过期）；待支付「剩余 04:32」（时钟图标 + warning 色，演示倒计时静态） | `创建 2026-12-31 14:08` |
| 排队提示 | 排队中行显示 info 色短文案（无倒计时/无位置字段时） | 「收银正忙，稍后为你分配」 |
| 动作 | 待支付：「继续支付」主按钮（外链，`external-link` 图标）+「取消订单」次按钮；排队中：「取消订单」单按钮；已支付/已取消/已过期：无动作 | 见下 |

**动作细节**
- **继续支付**：打开 `checkoutUrl`（`https://pay.fde2e.com/checkout/<token>`，由服务端从密文 checkout token 生成并在 pending DTO 下发）；卡片内**不嵌入二维码**——供应商约束下二维码在收银台页展示。原型点击为 info Toast「已打开收银台 / 在新标签页扫码支付 ¥9.99」（演示无真实外跳）。
- **取消订单**：打开确认对话框（标题「取消订单？」+ 订单名/分类/应付金额 + 释放锁定金额与收银台链接失效的简短白话；「再想想」/「取消订单」）。确认后调用取消端点（`POST /api/me/orders/{id}/cancel`），列表即时刷新为「已取消」、动作消失、Toast `订单已取消 / 锁定的 ¥50.01 已释放`。queued 直接取消，pending 关闭 PAY 订单并释放锁定金额（按 spec）。
- **已支付不可取消**：已支付行不渲染取消/继续支付按钮；服务端兜底 409 `E_CONFLICT`（原型无按钮，不触发）。
- **每视图 0–1 个实心主按钮**：列表默认只有第一张待支付订单的「继续支付」用 `btn-primary`；若首屏没有待支付订单则 0 个实心按钮（其余「继续支付」为 outline）；空/错/权限不足各 1 个；加载/成功回执/确认对话框 0 个。
- **分页**：「加载更多」outline 按钮（默认 5 张，演示点击后 +2 张、7 张后消失）；空/错/加载态不渲染。
- **防误触**：取消订单为破坏性动作，按钮始终是 outline（不用危险实底），确认在对话框内用 `btn-danger`；`aria-label` 带订单名（同页多个「取消订单」可区分）。

## 4. 五态与响应式

| 状态 | 形态 | 演示参数 |
|---|---|---|
| 加载 | 与列表同形 5 行骨架（图标块/2 行文本/状态胶囊/2 行时间/金额/按钮位），无 shimmer，`role=status aria-busy` | `?state=loading` |
| 空 | 图标 + 「还没有订单」+ 1 主操作「去看看我的应用」+ 次操作「返回首页」；不写说明长段 | `?state=empty` |
| 错误 | 人话标题 + 原因 + 重试主按钮 + 可展开技术详情（`E_UPSTREAM_TIMEOUT / req_8c21f0 / GET /api/me/orders`） | `?state=error` |
| 权限不足 | 「此页需要已登录会话」+ 「重新登录」主按钮；未登录跳转由守卫负责（见未验证项） | `?state=forbidden` |
| 成功 | 行内回执条 + Toast（`role=status aria-live=polite`）；取消后该行状态/时间/动作即时更新 | `?state=success`、`?dialog=cancel` 确认后 |

- **1440**：侧栏 288 + 顶栏 56 + 内容 1144；订单行卡四列 `minmax(0,1fr) | 184 | 176 | 124`（主信息 / 状态与时间 / 金额 / 动作）。
- **1024**：订单行降为两列（主信息+金额 / 状态时间+动作），动作水平右对齐；表格视图自动回退为卡片；无横向滚动。
- **390**：单列（主信息 / 状态时间 / 金额 / 动作）；动作按钮满宽并排、高 44px；侧栏转抽屉（汉堡 + scrim），触控热区 ≥44px；无横向滚动；金额折行可读不截断。
- **深/亮**：暗色为原态（`html.dark`），亮色为日光翻转；无硬编码色（除 `:root`/`.dark` 令牌镜像）、无渐变/backdrop-blur/外发光。
- **模态**：对话框打开时底层页面 `aria-hidden + inert + visibility:hidden`（单一焦点屏幕，无文本叠印）；Escape 关闭、Tab 循环、遮罩点击关闭。

## 5. 遵循设计圣杯 / 前端标准

- **无 `.eyebrow`、无补零编号、无可见 ` · ` 分隔、无 emoji**：图标全部为 lucide 单色线性内联 SVG；`receipt-text` 为新增内联副本（生产 `lucide-react`）。
- **无说明文字**（删除测试）：页面只有标签/状态/动作/确认/错误/空态引导；无副标题、无卡片说明、无「点击右侧…」旁注；空态只有 1 句人话原因 + 2 个动作按钮；确认对话框说明仅保留「取消后释放金额、收银台链接失效」这一必要警告。
- **消费级白话、无内部术语**：可见文案 grep 无 `realm/actor_kind/human/external/internal/slug/OIDC/交易/支付渠道/商品管理/pay:read`（以脚本校验，见 §6）。
- **徽标只表状态**：五种订单状态用徽标（待支付/排队中/已支付带语义色，已取消/已过期中性）；不展示内部状态枚举。
- **组件映射（生产）**：Sidebar + SidebarInset + Separator + DropdownMenu + Command（壳层）；Card / Badge / Button / Skeleton / Alert / Empty / AlertDialog（订单卡与动作）；`ReceiptText` 图标。订单列表复用既有 `ListPageLayout` 模式，卡片形态为 `Card` + 行级 `grid` 组合（不手写仿制新组件）。
- **数据面（实现口径）**：`GET /api/me/orders?limit=&offset=`（15s 轮询兜底 + 窗口 focus 刷新，操作后 invalidate；或接入 `account:<id>` 事件流——按最小实现 proposal 采用 useQuery refetchInterval）；**成功回执与取消后即时刷新**在原型中由本地状态演示。

## 6. 验收自证（实际执行 + 未验证项）

### 6.1 已执行

- **设计审计**（design skill `scripts/audit.mjs`，Playwright + chromium_headless_shell-1259；`NODE_PATH=/Users/admin/Development/GitHub/jixoai/open-intelligent-nsh/node_modules`）：对 `?theme=dark`、`?theme=light`、`?view=table&theme=dark`、`?view=table&theme=light`、`?state=empty|loading|error|forbidden|success`、`?dialog=cancel`、`?page=states`（暗+亮）、`?page_size=7` 在 **1440×900 / 1024×768 / 390×844** 下审计 —— **全部 must-fix total = 0**（每变体 1440/1024/390 均 0）；无 horizontalOverflow / lowContrast / smallText / truncated / textCollision / cjkBreak / edge / externalResource / brokenImage / smallTarget（390 脚本另核 small targets = `[]`）。剩余 advisory 仅 `echoLabel`（演示栏 `demo-current` 与页面标题重复，属演示栏固有；以及 `账号` 副标题与导航「账号信息」的重名，属既有品牌字标）+ 五态总览的 `loneItem`（2 列网格 5 块的自然落单）。
- **UI 圣杯脚本检查**（Playwright 真实渲染，11 个深链）：`.eyebrow` = 0、每视图 `.btn-primary` ≤ 1（default/light/empty/error/forbidden/table = 1，loading/success/dialog/states = 0）、可见 ` · ` = 0、内部术语 = 0、emoji = 0、`scrollWidth == clientWidth` 全 0 溢出。
- **交互冒烟**（Playwright 真实指针点击，0 console error / 0 pageerror）：取消确认对话框打开 → 关闭；队列中订单确认取消 → Toast「订单已取消 / 锁定的 ¥50.01 已释放」、行变已取消且动作=0；继续支付 → info Toast；加载更多 5→7 行且按钮消失；主题切换；账户菜单开/关（Esc）；搜索输入「订」→ 结果「订单」；390 抽屉开/关、订单动作按钮高 44px、小目标 0；1024 表格回退为卡片且无溢出。
- **截图实际查看**（`Read` 视觉查看，非仅生成）：`01-orders-1440-dark.png`、`02-orders-1440-light.png`、`03-orders-390-dark.png`、`04-orders-390-light.png`、`05-empty-1440-dark.png`、`06-loading-1440-dark.png`、`07-error-1440-dark.png`、`08-cancel-dialog-1440-dark.png`、`09-success-1440-dark.png`、`10-forbidden-1440-dark.png`、`11-orders-table-1440-dark.png`、`12-orders-table-1440-light.png`、`13-orders-390-empty-dark.png`、`14-orders-390-cancel-dialog-dark.png`、`15-orders-390-success-dark.png`、`16-states-1440-dark.png`、`17-orders-full-1440-dark.png`、`18-cancel-dialog-click-1440-dark.png`、`19-cancel-confirm-result-1440-dark.png` —— 全部无 must-fix（已修复的问题：① 五态总览窄列里 5 行骨架横向溢出，改 `skeletonMiniHtml()` 单列骨架；② 五态总览「加载中」卡片骨架行叠印，改单列；③ 表格视图 1024 回退时主按钮计数错乱，回退列表单独 `fallbackRef`；④ 取消成功同时出现行内回执 + Toast 重复，取消后只留 Toast；⑤ 确认对话框里无意义的 `queued ? '应付' : '应付'` 三元清理）。注意：`18/19` 为交互冒烟临时脚本产物（演示栏展开状态，标题为点击后实拍），其余 17 张为 `demo=0` 收起演示栏的构图。
- **自包含**：单文件（内联 CSS/JS/SVG），无外部请求、无 `type=module`、无 fetch/XHR，file:// 可开；`html[lang=zh-CN] data-zcode-design class="dark"`。

### 6.2 未验证 / 已知限制（如实）

- 原型为前端演示数据：未验证真实 `/api/me/orders` 契约字段（`canPay/canCancel` 以状态推导，未接 `checkoutUrl` 真值；15s 轮询 + focus 刷新在实现侧验证，原型不轮询）、未验证 401/403/409/404 的真实错误分型与文案对齐（错误/权限不足文案为原型人话样例，`E_UPSTREAM_TIMEOUT / req_8c21f0` 为演示值）。
- **未登录跳转**：按方案由路由守卫跳登录，原型 `state=forbidden` 只演示会话过期就地态；未模拟真实 401 守卫与回跳 `redirectTo`。
- **继续支付外链**：原型只发 Toast 不真实窗口跳转；未验证无弹窗拦截器、跨域回跳与扫码后轮询/事件刷新把状态变「已支付」的端到端链路。
- **倒计时「剩余 04:32」**为静态演示文本，未做真实计时与到期变「已过期」；「幸运红包 −¥0.01 / 手续费 +¥0.01」文案与 pay 口径按 proposal 直用，未与 pay 后端字段名逐一对表（`discount/fee` 字段由实现线确认）。
- **取消队列中（queued）**：原型 `?dialog=cancel` 默认指向第一张待支付订单（pending）；queued 取消通过交互冒烟脚本验证（真实点击第二行取消 → 确认），未单独出 queued 确认对话框截图（对话框形态与 pending 同构）。
- 亮色仅出订单列表（卡片 1440/390、表格 1440）4 张帧；空/错/加载/成功/对话框/五态总览的亮色未逐页出帧（同一套翻转令牌，审计 `?theme=light` 覆盖卡片与表格列表；`?state=*&theme=light` 未逐一出帧，由令牌翻转保证）。
- 390 未出表格视图（<1180 自动回退卡片列表，脚本验证 1024 回退与 390 无溢出；390 表格变体本就不存在）。
- 搜索对话框只搜「页面/应用」导航（非订单内文本搜索，与 portal 一致）；「加载更多」为演示 +2 张，非真实 limit/offset 分页。
- 图标为 lucide 线性图标的手写内联副本（离线自包含用），生产应直接 `lucide-react`；`receipt-text` 路径取自 lucide 官方形状（手写副本，未从 node_modules 路径核对）。账号头像「林」为首字头像，非真实头像。
- 未做屏幕阅读器实机走查（仅 ARIA 属性 + 键盘 Tab/Escape 脚本）；未验证 `prefers-reduced-motion` 下真实动画（原型无动画，仅有过渡）。
- 演示栏在 390 默认收起；未出演示栏展开态的 390 截图（交互冒烟 19 是 1440 展开态）。

## 7. 文件清单

```
design/accounts-domains/orders/
├─ README.md                          本文件
├─ orders.html                        自包含可交互原型（file:// 打开，深链见 §2）
└─ screens/                           19 张截图
   ├─ 01-orders-1440-dark.png         订单列表混合状态（卡片视图，暗）
   ├─ 02-orders-1440-light.png        订单列表混合状态（亮）
   ├─ 03-orders-390-dark.png         移动订单列表（暗）
   ├─ 04-orders-390-light.png        移动订单列表（亮）
   ├─ 05-empty-1440-dark.png         空态
   ├─ 06-loading-1440-dark.png       加载骨架
   ├─ 07-error-1440-dark.png         错误态（重试 + 技术详情）
   ├─ 08-cancel-dialog-1440-dark.png 取消确认对话框（深链）
   ├─ 09-success-1440-dark.png       成功回执（已取消 + 释放金额）
   ├─ 10-forbidden-1440-dark.png     权限不足 / 会话过期
   ├─ 11-orders-table-1440-dark.png  表格变体（暗）
   ├─ 12-orders-table-1440-light.png 表格变体（亮）
   ├─ 13-orders-390-empty-dark.png   移动空态
   ├─ 14-orders-390-cancel-dialog-dark.png 移动取消确认对话框（底部 sheet）
   ├─ 15-orders-390-success-dark.png 移动成功回执
   ├─ 16-states-1440-dark.png        五态总览
   ├─ 17-orders-full-1440-dark.png   7 张全部订单（加载更多消失）
   ├─ 18-cancel-dialog-click-1440-dark.png 真实点击打开确认对话框（演示栏展开）
   └─ 19-cancel-confirm-result-1440-dark.png 真实点击确认取消后的 Toast + 行更新（演示栏展开）
```

> 复跑审计：`NODE_PATH=/Users/admin/Development/GitHub/jixoai/open-intelligent-nsh/node_modules node <design-skill>/scripts/audit.mjs "file://<绝对路径>/orders.html?theme=dark&demo=0" 1440,1024,390`

## 8. 更新段 · 2026-12-31 vision 评审修复（P1×2 + P2 若干）

> 来源：C 线订单设计原型的独立 vision 评审 NO-PASS（P1×2）。本段记录设计物修复；**生产代码未改**（`apps/`、`server/`、`cli/`、openspec 均未触碰）。
> 修复落在本分支 `design/accounts-domains/orders/orders.html`（该文件继承自 `05d8a446`）；**兄弟工作树 `hive-account-orders` 里同名文件未改** —— 合并时请以本分支（或 cherry-pick 本设计修复 commit）为准，避免覆盖。

### P1（已修 + 已重拍 + 已审计）

| # | 问题 | 修法（design 物） | 证据 |
|---|---|---|---|
| P1-1 | 390 抽屉导航半透明：`.sidebar` 背景带 alpha 且无 backdrop-filter，scrim 0.6 不足，抽屉下文字叠印 | `.app-shell.nav-open .sidebar` 覆写为 `--popover`（暗 0.96 / 亮 0.96）+ `-webkit-backdrop-filter/backdrop-filter: blur(26px) saturate(180%)` + `inset -1px 0 0 var(--glass-edge)` 与 `0 24px 60px -18px var(--glass-shade)` 阴影；scrim 仍 `--overlay`（暗 60%） | 390 打开抽屉截图无叠印；computed `background-color` = `oklch(0.22 0 0 / 0.96)`、`backdrop-filter` = `blur(26px) saturate(1.8)`、`z-index: 50` |
| P1-2 | 表格变体 `th.col-amount` 被 `.orders-table th { text-align:left }` 覆盖（特异度更高），金额列头左对齐而数值右对齐 | 新增 `.table-wrap .col-amount, .col-amount { text-align: right }` 与 `.table-wrap .col-actions, .col-actions { text-align: right; white-space: nowrap }` | `11-orders-table-1440-dark.png` / `12-orders-table-1440-light.png` 重拍：金额列头右对齐（与 `¥9.99` 右边缘对齐） |

### P2（一并修）

- **390 取消对话框孤字成行**：说明文案由「取消后，锁定的 ¥9.99 会立即释放，收银台链接同时失效。」缩短为「取消后释放锁定的 ¥9.99，收银台链接失效。」+ `.dialog p { text-wrap: pretty }`，390 单行不折（`14-orders-390-cancel-dialog-dark.png` 重拍）。
- **焦点回触发按钮**：`openDialog(d, fromEl)` 记录触发元素；`closeDialog()` 在 `document.contains` 时 `focus({preventScroll:true})`；确认取消后行被移除/重渲染时先清空再聚焦 `#main`（脚本实测 Esc 后 `activeElement[data-action]` = `cancel-open`）。
- **骨架几何**：`.sk-order` 与订单行同为 `minmax(0,1fr) 184px 176px 124px` / 1024 两列 / 390 单列，动作位改为 2 个按钮位（`sk-actions` flex 列 → 1024 行 → 390 等宽），padding 与行卡统一为 20px / 16px（`06-loading-1440-dark.png` 重拍）。
- **技术详情 summary 触控 44px**：390 下 `.state-details summary { min-height: 44px }`（实测 52×44）。
- **`#` 深链失效**：`initFromURL()` 同时解析 `location.search` 与 `location.hash`（`#?page=…` 或 `#page=…&…`），实测 `#dialog=cancel&theme=light` 打开对话框且切亮色。
- **五态总览落单 / 文案统一**：成功块改为与列表同源的 `alert-success` 行内回执 + 「查看订单」；网格 `.states-grid > :last-child:nth-child(odd) { grid-column: 1 / -1 }` 让第 5 块跨列（`16-states-1440-dark.png` 重拍）。
- **成功回执两套形态统一**：取消成功只保留行内回执条（去掉 Toast 重复）；静态 `?state=success` 与点击确认后的回执形态一致（`19-cancel-confirm-result-1440-dark.png` 重拍）。
- **对话框保留列表上下文**：维持单焦点模态（底层 `aria-hidden + inert + visibility:hidden` + 不透明页底）；**未采用**「半透明遮罩下仍可见列表」方案——审计将遮罩下的底层文本判为 `textCollision`（4/2 个 must-fix），故保留 01/08 的单一焦点屏幕形态，仅记录为设计取舍。

### 复跑审计（本版修复后）

- 对 `default dark`、`theme=light`、`view=table dark/light`、`dialog=cancel`、`page=states dark/light`、`state=success|loading|empty|error|forbidden` 在 **1440×900 / 1024×768 / 390×844** 逐深链运行 design `audit.mjs`：**must-fix total 全为 0**（`dialog=cancel` 在底层可见方案下曾出现 8 个 textCollision，改回不透明底后 0）；无 `consoleError`、`horizontalOverflow`、`lowContrast`、`smallText`、`truncated`、`smallTarget`。
- 重拍截图：`06-loading-1440-dark.png`、`08-cancel-dialog-1440-dark.png`、`11-orders-table-1440-dark.png`、`12-orders-table-1440-light.png`、`14-orders-390-cancel-dialog-dark.png`、`16-states-1440-dark.png`、`18-cancel-dialog-click-1440-dark.png`、`19-cancel-confirm-result-1440-dark.png`；其余 `01–05/07/09/10/13/15/17` 未受影响（同版重截判断一致）。
- 交互冒烟（Playwright 真实指针）：390 抽屉开 → 点 scrim 关；`#dialog=cancel&theme=light` 深链；Esc 关对话框焦点回 `cancel-open`；技术详情 summary 390 高 44px；0 console error。
