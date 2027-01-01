# tunnel-ui Specification (delta: feat-hive-tunnels-steps)

## MODIFIED Requirements

### Requirement: 创建向导与一次性配置

隧道创建 Sheet SHALL 以 3 步 `Steps` 步骤工作流组织「选择模式 → 填写目标 → 命名与额度」，
MUST NOT 手写「第 N 步 / 共 M 步」文案或 `Progress` 进度条替代步骤条；步骤条 MUST 呈现
`ol`/`li` 语义、当前步 `aria-current="step"` 与 `data-status`，已完成步 SHALL 可回跳修改且不丢草稿。
创建向导 SHALL 保留既有校验与提交：`wizardStepIssues` 逐步拦截并在当前步就地列出问题，
有阻塞项时 MUST NOT 前进或提交；配额耗尽时固定模式创建按钮 MUST 禁用并就地说明；
提交 payload MUST 与 `buildCreateInput` 一致；创建成功后 MUST 展示可复制的 frpc TOML 与令牌回显路径，
不得在列表或后续页面回显令牌。

#### Scenario: 创建成功展示配置

- **WHEN** 用户提交合法的创建表单
- **THEN** 展示完整 frpc 配置与复制按钮，关闭后列表只显示脱敏通道信息

#### Scenario: 配额超限

- **WHEN** 创建触发配额上限
- **THEN** 对话框展示配额错误与上限值，不关闭表单，不产生通道

#### Scenario: 三步前进与回退

- **WHEN** 用户打开创建隧道 Sheet，依次点「下一步」通过模式、目标进入命名与额度步
- **THEN** 步骤条当前步随步骤切换且 `aria-current="step"` 只落在当前步；已完成步可通过步骤条或「上一步」返回且已填内容保留

#### Scenario: 校验拦截不前进

- **WHEN** 在填写目标步未填上游地址点「下一步」，或在命名与额度步 label 为空点「创建隧道」
- **THEN** 不切换/不提交，当前步就地显示「还有 N 项需要处理」与逐条问题

#### Scenario: 额度耗尽禁用创建

- **WHEN** 服务端返回的剩余可固定预留低于单隧道下限且用户使用固定带宽模式
- **THEN** 命名与额度步显示「固定带宽已无余量」并关联说明，创建按钮禁用

#### Scenario: 窄屏步骤条与触控

- **WHEN** 390 宽度打开创建隧道 Sheet
- **THEN** 页面与 Sheet 均无横向溢出，步骤条纵向排列，步骤触发器与页脚按钮高度 ≥44px
