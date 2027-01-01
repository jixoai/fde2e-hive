# permission-templates Specification

## Purpose
提供持久化的权限模板（能力包）：管理员维护模板、向主体或组织一次性套用并审计；模板可被邀请/应用引用，不引入实时权限组。

## Requirements

### Requirement: 权限模板模型与 CRUD

系统 SHALL 持久化 `permission_templates`（id、name、description、scope internal|external|both、slugs、builtin、created_by/at、updated_at）；slugs MUST 存在于能力目录且不超过 scope 可授予范围。管理员 SHALL 可 CRUD；种子模板 MUST 存在（客户默认、企业席位、内部员工默认、管理员）且不可删除，其中「管理员」MUST NOT 套用给非 admin。编辑模板 MUST NOT 追溯改变已套用主体/组织的既有 grants；被邀请或应用引用的模板禁止删除（409）。

#### Scenario: 编辑模板不追溯改授权

- **WHEN** 管理员修改某模板的能力列表
- **THEN** 之前套用过该模板的主体或组织的 grants 保持不变，只有后续套用使用新内容，并记录模板变更审计

#### Scenario: 删除内置或引用中模板被拒

- **WHEN** 管理员尝试删除种子模板或被邀请/应用引用的模板
- **THEN** 返回 409，模板保留，写失败审计

### Requirement: 模板套用（主体与组织）

管理员 SHALL 能把模板套用到单个或多个主体，或套用到组织：主体套用默认整套替换其直接 `capability_grants`，套用前 MUST 返回差异预览（added/removed）并经确认，另提供显式「合并追加」；组织套用 MUST 写入 `org_capability_grants` 且 MUST NOT 覆盖成员自身 grants。套用 MUST 只授予目标 realm 可授予的能力，幂等写入并写 `permission-template.apply` 审计（templateId、diff、逐项结果）。

#### Scenario: 模板套用整套替换

- **WHEN** 管理员预览确认后将模板整套套用到某主体
- **THEN** 该主体直接 grants 与模板一致，原有超出模板的直接授权按预览回收，写审计

#### Scenario: 组织套用不覆盖成员自身授权

- **WHEN** 管理员将「企业席位」模板套用到组织
- **THEN** 模板能力写入 `org_capability_grants`；成员既有自身直接 grants 保持不变，有效能力取并集

#### Scenario: 合并追加

- **WHEN** 管理员显式选择「合并追加」套用模板
- **THEN** 模板能力追加到既有 grants，原有未列出能力不被回收

### Requirement: 模板与邀请/应用关系

邀请注册 SHALL 可引用模板 id（`invite_registrations` 增 `realm`、`template_id`、`org_id`）；组织邀请可携带模板与 org 写入组织 grants。应用 SHALL 声明默认权限模板。兑换或开通时 MUST 以套用语义（默认整替、组织落 org grants）落地并在审计记录模板 id；应用授权只追加/回收本应用白名单能力，不冲掉模板或组织基线。

#### Scenario: 邀请预置模板

- **WHEN** 邀请注册选择权限模板并兑换
- **THEN** 新账号或组织成员按模板获得能力，审计记录模板 id 与兑换事件

#### Scenario: 组织邀请引用模板

- **WHEN** 组织邀请携带模板 id 且受邀成员兑换
- **THEN** 模板能力写入该组织 `org_capability_grants`，成员继承生效

### Requirement: 权限模板管理边界

权限模板管理 API MUST 仅 `realm='internal'` 且 `role='admin'` 可用（普通账号与 external 不可用），且模板内 MUST NOT 包含操作者自身没有的能力（创建/编辑校验拒绝越权 slug）；模板管理页 SHALL 放管理组公共区，覆盖五态、移动端与 `can(...)` 能力门。

#### Scenario: 非管理员不可见

- **WHEN** 非 admin 或 external 用户访问权限模板页或 API
- **THEN** 页面显示权限不足态，API 返回 403

#### Scenario: 模板不能包含操作者没有的能力

- **WHEN** 管理员创建或编辑模板，slugs 含其自身未持有的能力
- **THEN** 返回 400/403，不保存，写失败审计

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
