# api-tokens Specification (delta: feat-hive-tokens-steps)

## ADDED Requirements

### Requirement: 创建令牌对话框的 Steps 步骤语义

`/tokens` 的创建访问令牌对话框 SHALL 使用共享 `Steps`（`variant="dialog"`）：固定 `DialogTitle`「创建访问令牌」、
`DialogDescription` 为 `sr-only`，MUST NOT 出现「创建 API 令牌」「创建含写权限的令牌？」或手写步数文案。步骤 MUST 由当前
作用域动态推导：仅只读作用域时为 1 步 `fill`「填写令牌信息」，页脚直接「创建令牌」（只读令牌不打断流程）；含任一写作用域时
为 2 步 `fill` → `confirm`「确认写权限范围」。步骤条 MUST 以 `ol`/`li` 呈现并带 `aria-current="step"` 与
`done`/`current`/`upcoming`，当前步内容由该步标题命名；已完成步 SHALL 可回跳且保留草稿，提交在途 MUST 禁回跳。

#### Scenario: 只读单步不打断流程

- **WHEN** 打开创建访问令牌对话框并保持默认只读作用域
- **THEN** 步骤条只有 1 步「填写令牌信息」（`aria-current="step"`，无确认步、无进度条/手写步数文案），页脚为「取消 / 创建令牌」；点击「创建令牌」直接 `POST /api/tokens` 并进入一次性明文对话框，不出现确认步

#### Scenario: 选择写作用域变为两步并可回跳保留草稿

- **WHEN** 在填写步应用「部署」预设（含 `tunnels:write`）或勾选任一写作用域，再点击「下一步：确认写权限」
- **THEN** 步骤条由 1 步变为「填写令牌信息」「确认写权限范围」2 步，`confirm` 步 `aria-current="step"`、`fill` 步 `done`；点击已完成步 `fill` 或「上一步」回到填写步且名称/过期天数/作用域草稿保留、`aria-current="step"` 只落在当前步

#### Scenario: 提交在途禁回跳

- **WHEN** 在确认步点击「仍要创建」且创建请求仍在途
- **THEN** 已完成步 `fill` 触发器降级为不可点击标签，「上一步」与「仍要创建」禁用，请求完成后一次性明文对话框出现

### Requirement: 创建令牌的校验、提交与一次性明文

填写步 SHALL 校验名称非空且 ≤64 字符、过期天数为 1–90 整数；失败 MUST 驻留 `fill` 步、就地 `FieldError`、不切换步骤且不发
`POST /api/tokens`。确认步 MUST 展示危险 `Alert` 与令牌名/作用域数/写权限数/过期天数摘要；「仍要创建」MUST 发送既有
`{name, scopes, expiresInDays}`（`scopes` 原样提交）；成功后一次性明文与校验流程 MUST 保持既有语义，关闭后不可再取。

#### Scenario: 校验拦截不前进不提交

- **WHEN** 名称为空或过期天数非法时在只读单步点「创建令牌」，或含写权限时点「下一步：确认写权限」
- **THEN** 不切换步骤、不发 `POST /api/tokens`，当前步就地显示名称/过期天数错误并聚焦名称输入

#### Scenario: 写权限确认步摘要与 payload 精确

- **WHEN** 填写名称「部署令牌」、应用「部署」预设（3 项作用域含 1 项写权限）、进入确认步并点击「仍要创建」
- **THEN** 确认步展示「写权限会改变你的资源」危险警示与含令牌名/作用域数/写权限数/天数摘要；请求体精确为 `{"name":"部署令牌","scopes":["account:read","tunnels:read","tunnels:write"],"expiresInDays":30}`，随后一次性明文对话框展示明文、复制与「仅显示一次」

#### Scenario: 创建失败退回填写步

- **WHEN** 创建请求返回错误
- **THEN** 就地显示「创建失败」`Alert` 与错误信息并退回 `fill` 步，草稿与选择保留，可修改后重试

### Requirement: 创建令牌对话框的取消重置与布局

取消或关闭对话框后重新打开 MUST 重置到 `fill` 步、默认只读作用域、空名称与 30 天，且无残留错误。窄屏（<md）MUST 无横向溢出、
内容区由 `Steps` 独立滚动、页脚按钮与步骤触发器触控高度 ≥44px；1440×900 MUST 保持表单与作用域选择器两栏且选择器列表视口
高度 ≥260px；选择器内置保存动作 MUST 由 `hideSave` 隐藏并由页脚承接。

#### Scenario: 取消后重新打开重置

- **WHEN** 选择写作用域、进入确认步或触发错误后取消/关闭对话框，再重新打开
- **THEN** 回到 `fill` 单步（默认只读 1 步）、名称为空、作用域恢复默认 12 项、过期 30 天、无错误提示

#### Scenario: 390 窄屏与 1440 桌面两栏

- **WHEN** 在 390×844 与 1440×900 打开创建对话框
- **THEN** 390 下页面与对话框无横向溢出、内容区独立滚动、页脚按钮与已完成步骤触发器 ≥44px；1440 下表单与选择器保持两栏且选择器列表滚动视口高度 ≥260px
