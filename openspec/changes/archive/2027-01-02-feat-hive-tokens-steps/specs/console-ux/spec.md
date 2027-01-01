# console-ux Specification (delta: feat-hive-tokens-steps)

## ADDED Requirements

### Requirement: Steps 对话框可变步数流程复用

`/tokens` 创建访问令牌对话框 SHALL 以共享 `Steps`（`variant="dialog"`）承接可变步数工作流（只读 1 步 / 含写权限 2 步）：
固定 `DialogTitle` + `sr-only` `DialogDescription`、纵向紧凑步骤条、独立滚动内容区与 `shrink-0` 页脚（工作按钮走
`DialogFooter`），不使用第三方 stepper、不手写步骤按钮切换。`PermissionPicker` 在 `dialog` 形态传 `hideSave` 时 MUST
隐藏内置取消/保存动作与危险授予门，由外层步骤页脚承接主操作，并保留统计、已选 chips 与未保存提示；默认（未传 `hideSave`）
的 dialog 形态与 page 形态 MUST 不回归。

#### Scenario: 创建令牌对话框为 Steps Dialog 内嵌形态

- **WHEN** 打开 `/tokens` 的创建访问令牌对话框（只读默认或选择写作用域）
- **THEN** 呈现 `data-variant="dialog"` 的步骤条（`navigation` 有 `aria-label`、`ol`/`li`、当前步 `aria-current="step"`），当前步内容区由当前步标题命名，页脚工作按钮在对话框底部且选择器自带动作行已隐藏

#### Scenario: PermissionPicker dialog hideSave 交由外层页脚

- **WHEN** 渲染 dialog 形态 `PermissionPicker` 并传入 `hideSave`
- **THEN** 底部摘要保留已选统计、chips 与未保存提示，不渲染内置取消/保存按钮与危险授予确认；未传 `hideSave` 的 dialog 形态仍渲染内置保存动作
