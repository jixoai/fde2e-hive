# console-ux Specification (delta: feat-hive-dialog-layout-standard)

## ADDED Requirements

### Requirement: Dialog 三段标准布局（DialogBody 与 split）

`components/ui/dialog.tsx` SHALL 提供 `DialogContent layout?: "default" | "split"`（默认 `default` 保持官方 `grid gap-4 p-4` 不变）与新增 `DialogBody`。
`layout="split"` 为 `flex flex-col max-h-[calc(100dvh-2rem)] gap-0 overflow-hidden p-0` 限高框，固定 `DialogHeader`、唯一可滚动 `DialogBody`、
固定 `DialogFooter`（官方样式，split 下无 `-mx-4 -mb-4` 负 margin）。`DialogBody` 支持 `scrollable={false}` 与 `padded={false}`（Steps 内嵌）。
可滚动/带页脚对话框 MUST 用 split 三段，MUST NOT 整框覆盖 `overflow-y-auto` 或以 `mx-0 mb-0 p-0` 手工抵消 footer 样式。

#### Scenario: 默认路径不回归

- **WHEN** 渲染未传 `layout` 的 `DialogContent`（小确认/短表单对话框）
- **THEN** `data-layout="default"`，类名保持官方 `grid gap-4 p-4 sm:max-w-sm`；`DialogFooter` 保留官方 `-mx-4 -mb-4 border-t bg-muted/50 p-4`；不渲染 `DialogBody`

#### Scenario: split 三段结构

- **WHEN** 以 `layout="split"` 渲染 `DialogHeader` + `DialogBody` + `DialogFooter`
- **THEN** `DialogContent` 为 `flex flex-col max-h-[calc(100dvh-2rem)] gap-0 overflow-hidden p-0`；`DialogHeader` 固定顶部带 `px-4 pt-4 pb-2`；`DialogBody` 是对话框内唯一 `overflow-y-auto` 容器且带 `px-4 py-2 gap-4`；`DialogFooter` 固定底部带 `shrink-0 border-t bg-muted/50 p-4` 且不带负 margin

#### Scenario: 长内容仅 body 滚动，头脚固定

- **WHEN** 以 split 三段渲染超出 `max-h` 的长内容（列表/表单/JSON 文本）
- **THEN** 滚动只发生在 `DialogBody`；`DialogHeader` 与 `DialogFooter` 始终位于对话框顶部/底部可见；390 窄屏无横向溢出且关闭钮/页脚按钮触控热区 ≥44px

#### Scenario: Steps 内嵌向导的三段结构

- **WHEN** `Steps variant="dialog"` 置于 split 对话框的 `DialogBody scrollable={false} padded={false}` 内
- **THEN** 步骤条位于 body 顶部固定、步骤内容区（`steps-content`）承担唯一纵向滚动、页脚走固定 `DialogFooter`；header 与步骤条之间保留三段内距（`pb-2`）不再贴死

### Requirement: 本轮清单内可滚动对话框迁到三段标准

本轮迁移清单内带滚动内容或底部操作条的 `Dialog` MUST 迁到 split 三段（`DialogHeader` + `DialogBody` + `DialogFooter`），保留宽度上限（`sm:max-w-*`）、原 `max-h-[90vh]` 上限（其余按 split 默认限高）与既有校验/请求/五态语义。
带表单的对话框 MUST 将 `<form>` 作为 `DialogContent` 直接 flex 子级（`min-h-0 flex-1 flex-col`）包裹 body 与 footer。
小确认/短表单、`tokens-page.tsx` 与 `compose-dialog.tsx` 不在本轮清单内（继续默认 layout 或各自形态）。

#### Scenario: 迁移清单与尺寸上限保留

- **WHEN** 打开清单内对话框（权限模板/OIDC/邀请注册/应用目录与中心/AI 员工挂靠/交易渠道与商品/域名通道与记录/阿里云 RAM/短信/Token API/Dive 与 Models 配置档/一次性凭据/头像/**统计卡明细**/邮件标签/快捷键/PAY 帮助）
- **THEN** 均为 `data-layout="split"` 三段；原 `sm:max-w-*` 宽度上限保留；原 `max-h-[90vh]` 对话框保留 `max-h-[90vh]`；原默认 `sm:max-w-sm` 的域名通道对话框不额外放宽宽度

#### Scenario: 表单对话框 header/body/footer 有节奏且仅 body 滚动

- **WHEN** 打开 `permission-templates` 编辑模板、`domains` 新建解析记录、`aliyun-ram` 新增账户或 `sms` 新建通道等长表单对话框
- **THEN** `data-layout="split"`；`dialog-header` 带 `px-4 pt-4 pb-2`；`dialog-body` 为唯一滚动区并带 `px-4 py-2`；`dialog-footer` 固定底部带 `border-t bg-muted/50 p-4`；提交/取消按钮仍触发既有校验与请求且 390 触控 ≥44px

#### Scenario: 只读/长文本对话框仅内容滚动

- **WHEN** 打开 Token API 设备详情、一次性凭据（frpc 配置）、PAY 帮助或统计卡明细对话框
- **THEN** 标题与底部按钮固定可见、仅 `DialogBody` 纵向滚动；长文本（多行凭据/JSON/文档）不把页脚挤出视口

#### Scenario: 邀请注册与能力选择器双栏对话框

- **WHEN** 打开 `/invite-registrations` 创建对话框
- **THEN** 仍为双栏（左表单 / 右 `PermissionPicker variant="dialog"`）且整体处于 split 三段框内；`DialogBody` 在窄屏承担唯一整框滚动、md+ 双栏内 `PermissionPicker` 自身滚动；提交按钮位于选择器底部摘要条内、语义不变

## MODIFIED Requirements

### Requirement: Steps 组件 Sheet 内嵌形态

`Steps` 组件 SHALL 支持可选 `variant?: "default" | "sheet" | "dialog"`（默认 `"default"`），
`variant="sheet"` 供 Sheet 内嵌向导复用、`variant="dialog"` 供 Dialog 内嵌向导复用，均不改变默认页面形态的既有行为与 API。
`dialog` 形态 MUST 保持同一套 `ol`/`li`、`aria-current="step"`、`data-status`、已完成步回跳与焦点归还语义；
步骤条 MUST 为紧凑纵向排列，根布局 MUST 为 `min-h-0 flex-1 flex-col`，内容区 MUST 自带
`min-h-0 flex-1 overflow-y-auto` 纵向滚动，页脚 MUST 仅 `shrink-0`（头部/页脚内距与边框由调用方 Dialog 承接）。
`dialog` 形态的调用方对话框 MUST 使用 `DialogContent layout="split"` + `DialogBody scrollable={false} padded={false}`
三段结构（header 固定 / 步骤区 / 固定页脚），步骤条位于 `DialogBody` 顶部固定，header 与步骤条之间保留
三段内距（`pb-2`），页脚走官方三段 `DialogFooter`（不手工抵消负 margin）。
窄屏（<md）内嵌形态 MUST 无横向溢出且步骤触发器与页脚按钮触控高度 ≥44px。

#### Scenario: 默认页面形态不回归

- **WHEN** 渲染 Steps 且未提供 `variant`（默认 `"default"`）
- **THEN** 根布局、内容区与页脚（flex-col-reverse + 边框 + `sm:flex-row`）与此前一致，`/capabilities` 行为与外观不变

#### Scenario: Sheet 内嵌形态复用同一语义

- **WHEN** 创建隧道 Sheet 以 `Steps variant="sheet"` 渲染 3 步向导
- **THEN** 步骤条纵向紧凑排列、当前步 `aria-current="step"`、已完成步按钮可回跳、内容区独立滚动（`pb-6`）、页脚按钮在 Sheet 底部且不撑出横向滚动

#### Scenario: Dialog 内嵌形态复用同一语义

- **WHEN** 注册 OIDC 应用对话框以 `Steps variant="dialog"` 渲染两步向导
- **THEN** `data-layout="split"`，步骤条位于不滚动的 `DialogBody` 内顶部固定、当前步 `aria-current="step"`、已完成步按钮可回跳、内容区（`steps-content`）独立滚动且 `pb-4`、页脚走 `DialogFooter` 固定底部且工作按钮在对话框底部不撑出横向滚动

### Requirement: Steps 对话框套用流程复用

权限模板套用流程的共用对话框组件（`components/blocks/template-apply-dialog.tsx`）SHALL 以 `Steps variant="dialog"`
承接三处套用入口（模板页套用/批量套用、客户/组织详情共用），复用与注册向导/创建隧道一致的 Dialog 内嵌形态：
固定 `DialogTitle` + `sr-only` `DialogDescription`、纵向紧凑步骤条、独立滚动内容区与 `shrink-0` 页脚（工作按钮走
`DialogFooter`），不使用第三方 stepper、不手写步骤按钮切换。对话框 SHALL 采用 `DialogContent layout="split"` +
`DialogBody scrollable={false} padded={false}` 三段结构（header 固定 / Steps 步骤区 / 固定页脚）。
共用底座 MUST 提供步骤常量/回跳规则、差异列表、
重新预览、错误与失效 Alert 与上一步/下一步按钮。

#### Scenario: 套用流程对话框为 Steps Dialog 内嵌形态

- **WHEN** 打开 `/permission-templates` 的「套用模板」或「批量套用」对话框，或客户/组织详情的「套用权限模板」对话框
- **THEN** 呈现 `data-variant="dialog"` 的三步步骤条（`navigation` 有 `aria-label`、`ol`/`li`、当前步 `aria-current="step"`），当前步内容区由当前步标题命名，页脚工作按钮在对话框底部（`data-layout="split"`、`steps-content` 为唯一滚动区、header 带三段内距）

#### Scenario: 共用差异列表与失败提示

- **WHEN** 预览返回 added/removed/unchanged/skipped 或 previewHash，或确认失败返回错误
- **THEN** 差异以共用列表呈现四类徽章计数与逐项 slug，previewHash 以「预览标识：」展示；失败以就地 `Alert`（套用失败/批量套用失败）或行内错误展示，不静默失败
