# console-ux Specification (delta: feat-hive-tunnels-steps)

## ADDED Requirements

### Requirement: Steps 组件 Sheet 内嵌形态

`Steps` 组件 SHALL 支持可选的 Sheet 内嵌形态（独立布局槽），供创建向导类 Sheet 复用而不改变
默认页面形态的既有行为与 API。内嵌形态 MUST 保持同一套 `ol`/`li`、`aria-current="step"`、
`data-status`、已完成步回跳与焦点归还语义；步骤条 MUST 采用紧凑纵向排列以适配 Sheet 宽度，
内容区 SHALL 可由调用方接管纵向滚动，页脚 SHALL 可由调用方作为 Sheet 页脚（边框/内距独立）。
窄屏（<sm）内嵌形态 MUST 无横向溢出且步骤触发器与页脚按钮触控高度 ≥44px。

#### Scenario: 默认页面形态不回归

- WHEN 渲染 Steps 且未提供内嵌形态槽位
- THEN 根布局、内容区与页脚（flex-col-reverse + 边框 + `sm:flex-row`）与此前一致，`/capabilities` 行为与外观不变

#### Scenario: Sheet 内嵌形态复用同一语义

- WHEN 创建隧道 Sheet 以 Steps 内嵌形态渲染 3 步向导
- THEN 步骤条纵向紧凑排列、当前步 `aria-current="step"`、已完成步按钮可回跳、内容区独立滚动、页脚按钮在 Sheet 底部且不撑出横向滚动
