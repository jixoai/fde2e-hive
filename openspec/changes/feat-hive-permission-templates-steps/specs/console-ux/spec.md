# console-ux Specification (delta: feat-hive-permission-templates-steps)

## ADDED Requirements

### Requirement: Steps 对话框套用流程复用

权限模板套用流程的共用对话框组件（`components/blocks/template-apply-dialog.tsx`）SHALL 以 `Steps variant="dialog"`
承接三处套用入口（模板页套用/批量套用、客户/组织详情共用），复用与注册向导/创建隧道一致的 Dialog 内嵌形态：
固定 `DialogTitle` + `sr-only` `DialogDescription`、纵向紧凑步骤条、独立滚动内容区与 `shrink-0` 页脚（工作按钮走
`DialogFooter`），不使用第三方 stepper、不手写步骤按钮切换。共用底座 MUST 提供步骤常量/回跳规则、差异列表、
重新预览、错误与失效 Alert 与上一步/下一步按钮。

#### Scenario: 套用流程对话框为 Steps Dialog 内嵌形态

- **WHEN** 打开 `/permission-templates` 的「套用模板」或「批量套用」对话框，或客户/组织详情的「套用权限模板」对话框
- **THEN** 呈现 `data-variant="dialog"` 的三步步骤条（`navigation` 有 `aria-label`、`ol`/`li`、当前步 `aria-current="step"`），当前步内容区由当前步标题命名，页脚工作按钮在对话框底部

#### Scenario: 共用差异列表与失败提示

- **WHEN** 预览返回 added/removed/unchanged/skipped 或 previewHash，或确认失败返回错误
- **THEN** 差异以共用列表呈现四类徽章计数与逐项 slug，previewHash 以「预览标识：」展示；失败以就地 `Alert`（套用失败/批量套用失败）或行内错误展示，不静默失败
