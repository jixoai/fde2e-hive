# permission-templates Specification (delta: feat-hive-permission-templates-steps)

## ADDED Requirements

### Requirement: 权限模板套用对话框的 Steps 三步语义

权限模板的三处套用入口（`/permission-templates` 的「套用模板」与「批量套用」对话框、客户/组织详情共用的
`TemplateApplyDialog`）SHALL 使用共享 `Steps`（`variant="dialog"`）的三步工作流：`select`（选择目标/模板与方式）→
`preview`（预览差异，dryRun）→ `confirm`（确认写入/套用）。步骤条 MUST 以 `ol`/`li` 呈现并带 `aria-current="step"`、
`done`/`current`/`upcoming` 状态与内容区 `aria-labelledby`；对话框标题 MUST 固定且 MUST NOT 出现「第 N 步 / N/M」
式手写步数文案，`DialogDescription` MUST 为 `sr-only`。三处 MUST NOT 再以手写按钮切换步骤或把「预览」与「确认」
按钮同屏堆叠。

#### Scenario: 模板页套用走三步

- **WHEN** 管理员在 `/permission-templates` 某模板的「套用模板」中选择账号、点「预览差异」再进入「确认写入」并点击确认
- **THEN** 步骤条三步为「选择目标与方式」「预览差异」「确认写入」，`select` 步发 `dryRun: true` 后进入 `preview` 步展示差异，确认步点击后发 `confirmed: true` 请求成功关闭并提交 Toast

#### Scenario: 批量套用三步与取消重开重置

- **WHEN** 管理员打开「批量套用权限模板」，勾选账号与组织后预览并确认；或预览后关闭再重新打开
- **THEN** 步骤条三步为「选择模板与目标」「预览差异」「确认写入」；预览发批量 `dryRun: true` 后进入 `preview` 步展示逐项结果，确认发 `confirmed: true`（`mode`、`accountIds`、`orgIds`）；重开回到 `select` 步且勾选与预览清空

#### Scenario: 客户或组织套用模板走三步

- **WHEN** 管理员在客户详情或组织详情点击「套用模板」，选择外部/通用模板并依次预览、确认套用
- **THEN** 内部模板不可见；步骤条为「选择模板与方式」「预览变更」「确认套用」；预览发 `dryRun: true` 并进入 `preview` 步，确认发 `confirmed: true` 且带 `previewHash`，成功后由调用方关闭并刷新

### Requirement: 套用流程的确认校验与 previewHash 失效回退

确认写入 MUST 位于 `confirm` 步；模板页套用与客户/组织套用在确认时 MUST 带预览返回的 `previewHash`（有效结果唯一/
首个带 hash 时）；批量套用 MUST 保持既有请求体（`mode`、`accountIds`、`orgIds`、`confirmed`，不新增字段）。
预览结果含阻断错误或未选目标/模板时 MUST 禁用前进与确认按钮。确认失败（含 `previewHash` 不一致 409）时 MUST
清掉/标记旧预览并退回 `preview` 步，重新预览成功前 MUST 禁用「下一步」与确认按钮；模板页 409 MUST 显示「授权已变化，
需要重新预览」提示。

#### Scenario: 预览差异与确认 payload 带 previewHash

- **WHEN** 批准预览后的确认写入（模板页套用单目标，或客户/组织套用）
- **THEN** 预览请求为 `{ dryRun: true, mode, ...目标 }`，确认请求为 `{ mode, ...目标, confirmed: true, previewHash }`（批量套用不含 previewHash 字段）

#### Scenario: 409 回退预览步并禁用确认

- **WHEN** 管理员在 confirm 步点击确认，服务端返回 409「套用预览已变化，请重新预览确认」或 previewHash 不一致
- **THEN** 对话框退回 `preview` 步并就地报错；模板页/批量套用显示「授权已变化，需要重新预览」且「下一步」禁用；客户/组织套用清掉旧预览，「下一步」禁用；重新预览成功后才恢复可确认

#### Scenario: 未选目标或阻断错误时禁用前进

- **WHEN** 套用模板未勾选目标/未选模板，或预览结果某项含 `error`
- **THEN** 「预览差异」或「下一步：确认写入」/「下一步：确认套用」按钮禁用，不发起后续请求

### Requirement: 套用流程的回跳、在途、五态与窄屏

已完成步 SHALL 可经 `Steps` 官方按钮回跳且保留草稿与预览结果，回跳后焦点交给当前步标签；请求在途 MUST 禁用
回跳（已完成步降级为不可点击标签）、禁用上一步/取消/确认与表单控件并禁止关闭对话框（Esc/遮罩/关闭按钮）。
流程 MUST 覆盖加载骨架、空态、错误就地 Alert、提交中 Spinner + 禁用、成功回调；窄屏（<md）内嵌形态 MUST
无横向溢出且步骤触发器与页脚按钮触控高度 ≥44px、内容区独立滚动。

#### Scenario: 已完成步回跳保留草稿

- **WHEN** 在 `confirm` 步点击步骤条中的已完成步 `preview`（或 `select`）
- **THEN** 切到目标步骤、`aria-current="step"` 只落在当前步、已选目标/模板与预览结果保留，焦点落到当前步标签

#### Scenario: 在途禁回跳禁关闭

- **WHEN** 预览或确认请求仍在途
- **THEN** 已完成步触发器降级为标签（不可点击），上一步/取消/确认按钮禁用，Esc 与遮罩不关闭对话框

#### Scenario: 窄屏三步对话框无溢出且触控 44px

- **WHEN** 390 宽度打开任一权限模板套用对话框
- **THEN** `data-variant="dialog"` 步骤条纵向紧凑、内容区独立滚动、对话框无横向溢出，步骤触发器与页脚按钮高度 ≥44px
