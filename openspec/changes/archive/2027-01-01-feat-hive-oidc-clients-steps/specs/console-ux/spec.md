# console-ux Specification (delta: feat-hive-oidc-clients-steps)

## MODIFIED Requirements

### Requirement: Steps 组件 Sheet 内嵌形态

`Steps` 组件 SHALL 支持可选 `variant?: "default" | "sheet" | "dialog"`（默认 `"default"`），
`variant="sheet"` 供 Sheet 内嵌向导复用、`variant="dialog"` 供 Dialog 内嵌向导复用，均不改变默认页面形态的既有行为与 API。
`dialog` 形态 MUST 保持同一套 `ol`/`li`、`aria-current="step"`、`data-status`、已完成步回跳与焦点归还语义；
步骤条 MUST 为紧凑纵向排列，根布局 MUST 为 `min-h-0 flex-1 flex-col`，内容区 MUST 自带
`min-h-0 flex-1 overflow-y-auto` 纵向滚动，页脚 MUST 仅 `shrink-0`（头部/页脚内距与边框由调用方 Dialog 承接）。
窄屏（<md）内嵌形态 MUST 无横向溢出且步骤触发器与页脚按钮触控高度 ≥44px。

#### Scenario: 默认页面形态不回归

- **WHEN** 渲染 Steps 且未提供 `variant`（默认 `"default"`）
- **THEN** 根布局、内容区与页脚（flex-col-reverse + 边框 + `sm:flex-row`）与此前一致，`/capabilities` 行为与外观不变

#### Scenario: Sheet 内嵌形态复用同一语义

- **WHEN** 创建隧道 Sheet 以 `Steps variant="sheet"` 渲染 3 步向导
- **THEN** 步骤条纵向紧凑排列、当前步 `aria-current="step"`、已完成步按钮可回跳、内容区独立滚动（`pb-6`）、页脚按钮在 Sheet 底部且不撑出横向滚动

#### Scenario: Dialog 内嵌形态复用同一语义

- **WHEN** 注册 OIDC 应用对话框以 `Steps variant="dialog"` 渲染两步向导
- **THEN** `data-variant="dialog"`，步骤条纵向紧凑、当前步 `aria-current="step"`、已完成步按钮可回跳、内容区独立滚动且 `pb-4`、页脚只占 `shrink-0` 且工作按钮在对话框底部不撑出横向滚动
