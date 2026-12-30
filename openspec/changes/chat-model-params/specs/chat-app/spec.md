# chat-model-params — delta

## MODIFIED Requirements

### Requirement: Chat 应用运行时配置管理

Hive SHALL 提供仅管理员可调用的 `GET/PUT /api/apps/chat/config` 与 `POST /api/apps/chat/test`。
响应 MUST 只含运行时配置（含 `models: ChatModelConfig[]` 与 `groupOverrides` 空对象非 null），
MUST NOT 含 API Key。保存 MUST 写入 `enabled`、启用 `magpieServiceId`、`showModelSelector`、
normal 的 `model`/`models`、`groupOverrides`（仅 vip/svip）与 `systemPrompt`；模型对象字段
`{id, displayName, thinkingEffort, maxContextTokens, temperature, thinkingBudgetTokens}` 六字段始终序列化
（未设置输出 null）。`temperature` 取值 MUST 为 0..1 有限数（0 合法），`thinkingBudgetTokens` MUST 为
1024..1000000 整数；非法值返回 400 `E_VALIDATION` 且 `location` 指向对应字段。非法输入 MUST 返回 400
`E_VALIDATION` 并带字段定位；审计 MUST 不含 Key。测试接口 MUST 按所选/已保存/默认服务 baseUrl 请求 `/v1/models`。

#### Scenario: 配置不含共享 Key
- GIVEN 管理员调用 `GET`/`PUT /api/apps/chat/config`
- WHEN 读取响应、数据库存储与审计事件
- THEN 均不含任何共享 API Key，响应无 `apiKey` 字段。

#### Scenario: 读取只回显掩码
- GIVEN 管理员已保存含 `magpieServiceId` 与模型的 Chat 配置
- WHEN 调用 `GET /api/apps/chat/config`
- THEN 返回 `magpieServiceId`/`magpieServiceName`/派生只读 `baseUrl`/`showModelSelector`/
  `model`/`models`/`groupOverrides`，不含任何共享 Key。

#### Scenario: 启用校验与清除 Key
- GIVEN 管理员提交 `enabled`、已启用 `magpieServiceId` 与合法模型配置
- WHEN 调用 `PUT /api/apps/chat/config`
- THEN 校验通过并写入配置（启用不要求共享 API Key）；`magpieServiceId` 为空/非法/不存在/停用返回 400 且不写入。

#### Scenario: 加密入库与审计脱敏
- GIVEN 管理员保存 Chat 配置
- WHEN 读取 settings 与最新审计事件
- THEN settings 只含运行时配置字段（`magpieServiceId`/`showModelSelector`/model/models/groupOverrides/systemPrompt），
  审计 meta 含 enabled/magpieServiceId/magpieServiceName/baseUrl/showModelSelector/model/modelsCount/groupOverrides/systemPromptSize，不含 Key。

#### Scenario: 连通性测试
- GIVEN 管理员提供 `magpieServiceId`（可空）与临时 `apiKey`
- WHEN 调用 `POST /api/apps/chat/test`
- THEN 用所选/已保存/默认服务 baseUrl 请求 `/v1/models` 并返回模型列表；未提供 Key 返回 400；PUT 不携带该 Key。

#### Scenario: 保存模型配置对象与字段校验
- GIVEN 管理员提交 `models: [{id, displayName, thinkingEffort, maxContextTokens, temperature, thinkingBudgetTokens}]`
- WHEN 调用 `PUT /api/apps/chat/config`
- THEN 合法对象原样存储与回显（未设置或传 0 的 `thinkingEffort`/`maxContextTokens`/`thinkingBudgetTokens` 及缺省
  `temperature` 存为 null）；id 非法或重复、displayName 为空/超 64 字/含控制字符、thinkingEffort 不在 five 档、
  maxContextTokens <0 或 >10000000、temperature 非 0..1、thinkingBudgetTokens 非 1024..1000000 整数、
  顶层 model 不在非空 models 中，均返回 400 `E_VALIDATION` 且 `technical.details[].location` 指向对应字段。

#### Scenario: 保存模型选择器开关
- GIVEN 管理员提交 `showModelSelector:false` 与已启用服务
- WHEN 调用 `PUT /api/apps/chat/config`
- THEN 存储与响应均为 `showModelSelector:false`；提交缺省时保存为 true；旧 stored JSON 缺字段按 true 读取。

#### Scenario: 旧 stored 模型列表升级
- GIVEN settings 中 `chat.app_config` 的 `models` 为旧字符串数组（及缺失 `groupOverrides`）
- WHEN 管理员调用 `GET /api/apps/chat/config` 或访问运行时接口
- THEN `models` 自动升级为 `[{id, displayName:id, thinkingEffort:null, maxContextTokens:null, temperature:null, thinkingBudgetTokens:null}]`，
  `groupOverrides` 为 `{}`，旧 `baseUrl` 字段忽略。

#### Scenario: 禁用绑定服务被拒
- GIVEN Chat 配置绑定了某 Magpie 服务
- WHEN 管理员停用或删除该服务
- THEN 返回 409，服务保持原状态。

#### Scenario: 无可用服务时回退默认服务或失败
- GIVEN 绑定服务不存在或停用，但存在默认启用服务
- WHEN 解析 chat 网关
- THEN 回退默认启用服务；两者都不可用时返回 503 `E_APP_NOT_CONFIGURED`。

### Requirement: 控制台模型与分组覆盖编辑

Hive 控制台 MUST 以表格渲染并编辑每个模型的 displayName/thinkingEffort/maxContextTokens/temperature/thinkingBudgetTokens，
允许增删模型行。分组覆盖区 MUST 支持 inherit/append/overwrite：inherit 隐藏编辑区并说明继承
父组；append/overwrite 显示该组默认模型与模型表。overwrite 未提供非空模型、显式默认模型不在
本组可选模型、模型行非法/重复/上下文越界/温度或思考量非法时页面 MUST 就地报错并禁用保存；保存载荷 MUST 含完整
models 对象数组与明确的 groupOverrides（vip/svip 至少发送 `{mode:"inherit"}`）。

#### Scenario: 管理页选择服务并开关选择器
- GIVEN 管理员打开 `/apps/chat`
- WHEN 选择启用服务、关闭模型选择器开关并保存
- THEN PUT 载荷含 `magpieServiceId` 与 `showModelSelector:false`。

#### Scenario: 管理页编辑模型元数据并保存
- GIVEN 管理员打开 `/apps/chat` 且配置含模型对象列表
- WHEN 修改某模型 displayName/thinkingEffort/maxContextTokens/temperature/thinkingBudgetTokens 或增删行并保存
- THEN 表格渲染 `displayName`/推理强度/最大上下文/温度/最大思考量；PUT 载荷含完整 `models` 对象数组
  （清空温度/思考量/上下文为 null，温度 0 合法保留）与明确的 `groupOverrides`（vip/svip 至少发送 `{mode:"inherit"}`）；
  旧空 `models` 配置渲染空列表提示并可保存。

#### Scenario: 管理页切换分组覆盖模式
- GIVEN 管理员打开 `/apps/chat`
- WHEN 将 VIP 切到 append 并添加模型，或将 SVIP 切到 overwrite
- THEN append 发送 `{mode:"append", model, models:[追加条目]}`（SVIP 仍为 inherit）；overwrite 未提供非空模型、
  显式默认模型不在本组可选模型、模型行非法/重复/上下文越界/温度或思考量非法时页面就地报错并禁用保存。

### Requirement: CLI chat 配置投影

CLI `hive chat config get` MUST 输出 MODELS（`id(displayName)`）与 GROUPS
（`vip:mode/svip:mode`）摘要。`set` 未改模型时 MUST 原样回写当前 models 与 groupOverrides；
`--models` MUST 保留同 id 元数据并为新 id 补默认元数据（含 `temperature:null`、`thinkingBudgetTokens:null`），
并支持 `--models-json` 与 `--group-overrides-json`（接受字面量/文件/stdin，非法为用法错误）；未带 `--yes` MUST 拒绝写入。

#### Scenario: CLI 投影
- GIVEN 管理员登录 CLI
- WHEN 运行 `hive chat config get` / `set --models ...` / `set --models-json ... --group-overrides-json ...` / `test --magpie-service-id ... --api-key ...`
- THEN `get` 输出 MODELS/GROUPS 摘要；`set` 未改模型时保留当前 models 对象与 groupOverrides 原样，`--models`
  保留同 id 元数据并为新 id 补默认元数据，JSON 标志接受字面量/文件/stdin 且非法为用法错误；未带 `--yes` 拒绝写入。
