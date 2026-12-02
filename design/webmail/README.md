# Hive Webmail 设计方向（spike）

> 归属：`feat-hive-webmail-v2` / 任务 0.4。本目录是 **设计物**，不是生产 UI 代码。
> OpenDesign brief 已确认：跨平台 · 产品框架 · 精致产品界面（`brief.json`）。

## 1. 信息架构

```
Hive 顶栏（作用域 / 搜索 / 通知 / 主题 / 账户）
├─ 邮箱导航        收件箱 · 星标 · 已发送 · 草稿 · 归档 · 垃圾邮件 · 已删除
│                  标签：产品 / 客户 / 财务 / 招聘
├─ 线程列表        发件人 · 主题 · 摘要 · 时间 · 未读/星标/附件/标签
└─ 阅读窗          主题 · 发件人/收件人 · HTML 正文 · 附件 · 引用折叠 · 回复/转发
                   写信：桌面右下浮层；移动全屏编辑
```

- 桌面 1440：三栏（邮箱 248 / 列表 392 / 阅读自适应）；B、C 方向有密度与上下文栏差异。
- 移动 390：单栏。列表 → 阅读（底部回复条）→ 全屏写信；邮箱导航与筛选走 Sheet。
- 状态：加载 / 空 / 错误 / 权限不足 / 成功；附件超限作为独立错误分支。

## 2. 三个方向

| 方向 | 气质 | 适合 | 主要风险 | 截图 |
|---|---|---|---|---|
| **A · Focus Inbox（推荐）** | 安静、编辑感、阅读优先；teal 只做未读/选中/主操作 | 全公司默认入口；与 Hive 控制台同源但更轻 | 差异度中等，需要靠排版与留白拉开 | `screens/desktop-a.png` / `screens/mobile-a.png` |
| **B · Command Center** | 运维指挥台、密度、键盘优先、批量处理 | Owner/重度用户、客服/运营 | 移动端需大幅降级；首次使用门槛高 | `screens/desktop-b.png` / `screens/mobile-b.png` |
| **C · Thread Canvas** | 会话优先、卡片化、上下文常驻 | 长线程、附件密集、客户沟通 | 容易「卡片汤」；需严格控制卡数 | `screens/desktop-c.png` / `screens/mobile-c.png` |

推荐 **A**：它最贴合 `solid-glass` 与控制台壳层，能把「邮箱是账户内核」讲清楚，同时不牺牲阅读体验。B 的批量/快捷键可以作为 A 的渐进增强；C 的会话卡片可以吸收为长线程的展开形态，而不是默认首页。

## 3. shadcn 官方件映射（实现侧禁手写）

| 区域 | 官方件 | 说明 |
|---|---|---|
| 壳层/侧栏 | `Sidebar`, `SidebarInset`, `SidebarProvider`, `SidebarTrigger`, `Separator` | 复用全站 sidebar-07 形态，不另写导航 |
| 邮箱列表 | `Item`, `Avatar`, `Badge`, `ScrollArea`, `Tabs`, `InputGroup` | 行选中/未读/星标用官方件组合 |
| 阅读窗 | `Card`, `Button`, `DropdownMenu`, `Tooltip`, `Collapsible`, `Separator` | 引用折叠用 `Collapsible`；工具条用 `Button` + `Tooltip` |
| 写信 | `Sheet` / `Dialog`, `Field`, `Input`, `Textarea`, `Button`, `Badge` | 桌面右下浮层用 `Sheet`/`Dialog` 的 non-modal 形态；移动全屏 `Sheet` |
| 搜索 | `Command`（⌘K）、`InputGroup` | 全局搜索与命令面板同源 |
| 批量/筛选 | `Checkbox`, `Tabs`, `DropdownMenu`, `Badge` | B 方向的批量条用官方 `Checkbox` + `Button` |
| 状态 | `Skeleton`, `Empty`, `Alert`, `Sonner`, `Progress`, `Spinner` | 五态见 `states.html` |
| 移动导航 | `Sheet`, `Drawer`（如已收编） | 邮箱侧栏/筛选/写信均走官方 Sheet |
| 图标 | `lucide-react` 单色 | 原型中的 SVG 仅作视觉占位 |

## 4. solid-glass 令牌映射

| 原型用法 | 生产令牌/材质 |
|---|---|
| 顶栏、侧栏、图标栏 | `.glass-panel`（最薄的板） |
| 阅读卡、会话卡、上下文卡 | `bg-card`（60% 亮 / 46% 暗玻璃） |
| 长列表/线程列表 | `data-glass="flat"`（关闭 backdrop-filter） |
| 品牌 teal（未读、选中、主按钮） | `--color-brand-400/500`、`--color-brand-soft` |
| 危险/成功/警告/信息 | `--color-danger*` / `--color-success*` / `--color-warning*` / `--color-info*` |
| 行悬停 | `--row-hover`、`--color-row-hover` |
| 浮层层级 | `--layer-float/dialog/toast` |
| 壳层尺寸 | `--sidebar-width`、`--header-height` |

原型里的 hex/oklch 是 `glass.css` 的视觉近似，仅用于离线截图；实现必须引用语义令牌，禁止复制本目录 CSS 到 `apps/web`。

## 5. 五态与移动端

- `states.html`：加载（Skeleton + Loading 锁）、空（解释 + 下一步）、错误（人话 + 重试 + errorCode/requestId）、权限不足（缺什么 + 如何获取）、成功（Toast + 审计 ID）。
- `mobile.html`：390 × 844 三个画板——列表、阅读/回复、全屏写信。375 宽度沿用同一布局，只收窄内边距；不隐藏主操作。
- 远程图片默认关闭；阅读窗顶部显示「远程图片已拦截」，由用户显式加载。
- 附件超限 50 MB 前置拦截；失败保留草稿与已选附件，可移除或改用链接。

## 6. 文件

```
design/webmail/
├─ brief.json                  OpenDesign 确认的 brief + 产品要求
├─ README.md                   本文件
├─ tokens.css                  设计物共享令牌（勿复制到生产）
├─ prototype.js                离线 lucide 图标注入（设计物）
├─ direction-a-focus.html      方向 A 桌面
├─ direction-b-command.html    方向 B 桌面
├─ direction-c-canvas.html     方向 C 桌面
├─ mobile.html                 390 移动三画板
├─ states.html                 五态 + 附件超限
└─ screens/                    截图（1440 / 390）
```

## 7. 待 Owner 决策（不阻塞实现）

1. 默认方向是否选 A；B 的批量条/快捷键是否进 v1，还是作为 A 的增强。
2. 阅读窗默认密度：舒适（A/C）还是紧凑（B）；是否提供密度切换。
3. 写信形态：桌面右下浮层（A）vs 全屏面板；移动是否强制全屏。
4. 搜索默认范围：当前邮箱还是全部邮件；全文索引有约 2 秒延迟，需要产品文案兜底。
5. 远程图片：默认全禁 + 单封加载；是否提供「信任该发件人」的持久开关。
6. 附件预览：首版是否支持 PDF/图片内联预览，还是只提供下载。
