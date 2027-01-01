# chat-app Specification

## Purpose
Hive 托管的 chat.fde2e.com 运行时配置与 chat 站点登录/专属 Magpie Key 下发能力：管理员维护模型/提示词配置，
登录用户通过 chat 专用 Bearer 会话获得本人专属 Magpie gateway key。

## Requirements

### Requirement: Chat 应用运行时配置管理

Hive SHALL 提供仅管理员可调用的 `GET/PUT /api/apps/chat/config` 与 `POST /api/apps/chat/test`。
响应 MUST 只含运行时配置（含 `models: ChatModelConfig[]` 与 `groupOverrides` 空对象非 null），
MUST NOT 含 API Key。保存 MUST 写入 `enabled`、启用 `magpieServiceId`、`showModelSelector`、
normal 的 `model`/`models`、`groupOverrides`（仅 vip/svip）与 `systemPrompt`；模型对象字段
`{id, displayName, thinkingEffort, maxContextTokens, temperature, thinkingBudgetTokens}` 六字段始终序列化
（未设置输出 null）。审计 MUST 不含 Key。测试接口 MUST 按所选/已保存/默认服务 baseUrl 请求 `/v1/models`。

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

### Requirement: Chat 模型参数校验（temperature / thinkingBudgetTokens）

`temperature` 取值 MUST 为 0..1 有限数（0 合法），`thinkingBudgetTokens` MUST 为 1024..1000000 整数；
非法值 MUST 返回 400 `E_VALIDATION` 且 `location` 指向对应字段（含分组覆盖）。

#### Scenario: 非法模型参数返回 400 并定位字段

- GIVEN 管理员提交 `temperature` 非 0..1（如字符串/布尔/1.5）或 `thinkingBudgetTokens` 非 1024..1000000 整数（如 512/1.5）
- WHEN 调用 `PUT /api/apps/chat/config`（含分组覆盖）
- THEN 返回 400 `E_VALIDATION`，`technical.details[].location` 指向对应字段，配置不写入

### Requirement: 公共运行时配置匿名下发

Hive SHALL 提供匿名 `GET /api/chat/public-config` 与 `OPTIONS` 预检，响应 MUST 带
`Cache-Control: no-store`；CORS 仅对 `CHAT_CLIENT_ORIGINS` 白名单来源返回
`Access-Control-Allow-Origin`。启用且存在可用 Magpie 服务时 MUST 返回 `enabled:true`、
派生 `baseUrl`、`showModelSelector`、normal 组解析后的 `model`/`models`（对象数组，空输出 `[]`）、
`systemPrompt` 与 `groupKey:"normal"`，MUST NOT 返回任何共享 API Key 或 VIP/SVIP 覆盖配置；
否则 MUST 返回 `{"enabled":false}`。

#### Scenario: 启用也只下发运行时配置
- GIVEN 管理员已启用 Chat 配置
- WHEN 白名单来源请求 `GET /api/chat/public-config`
- THEN 返回 `enabled:true` 与 `showModelSelector`/模型/提示词，响应不含 `apiKey`。

#### Scenario: 启用后下发完整配置
- GIVEN 管理员已启用配置并绑定启用服务
- WHEN 白名单来源请求 `GET /api/chat/public-config`
- THEN 返回 200 与派生 `baseUrl`/`showModelSelector`/model/models/systemPrompt/`groupKey:"normal"`、ACAO 等于该来源、`Cache-Control: no-store`，不含 `apiKey`。

#### Scenario: 非白名单来源无 CORS 授权
- GIVEN 来源不在白名单
- WHEN 请求 `GET /api/chat/public-config`
- THEN 响应不包含 `Access-Control-Allow-Origin`。

#### Scenario: 未启用或未配置 Key 时关闭
- GIVEN 配置未启用，或无可用 Magpie 服务
- WHEN 请求 `GET /api/chat/public-config`
- THEN 返回 `{"enabled":false}` 且响应不包含 Key、悬空网关地址或 `groupKey`。

#### Scenario: 预检
- GIVEN 白名单来源
- WHEN 请求 `OPTIONS /api/chat/public-config`
- THEN 返回 204，带 ACAO 与 `Access-Control-Allow-Methods: GET, OPTIONS`。

#### Scenario: 匿名只读 normal 组模型
- GIVEN 管理员保存了 normal 组模型对象并配置了 vip/svip 覆盖
- WHEN 匿名请求 `GET /api/chat/public-config`
- THEN 返回 `groupKey:"normal"` 与 normal 组解析后的 `model` 和 `models` 对象数组，不含 vip/svip 的覆盖条目。

### Requirement: 控制台 Chat 应用页与 CLI 配置面

Hive 控制台 SHALL 在 `/apps/chat` 维护启用开关、绑定的启用 Magpie 服务（下拉）、只读派生
网关地址、模型选择器开关、默认模型、normal 模型对象编辑表（ID/展示名/推理强度/最大上下文）
与系统提示词，并提供 VIP/SVIP 分组覆盖区。脏检测、保存载荷与离开确认 MUST 包含 models 与
groupOverrides；页面 MUST NOT 提供共享 API Key 或自定义网关 URL。CLI `hive chat config
get|set|test` MUST 以 `--magpie-service-id`、`--show-model-selector` 取代 `--base-url`。

#### Scenario: 页面与 CLI 不再配置共享 Key
- GIVEN 管理员打开 `/apps/chat`
- WHEN 查看或保存配置
- THEN 表单无共享 API Key 输入与自定义网关 URL 输入，PUT 载荷不含 `apiKey`/`clearApiKey`/`baseUrl`。

#### Scenario: 管理员配置并测试
- GIVEN 管理员登录控制台
- WHEN 打开 `/apps/chat`、选择启用服务、填写临时 API Key 并点击测试连接
- THEN 页面展示连接成功与可用模型数量；填入可选模型保留同 id 已有元数据；保存后界面只显示运行时配置且不回显明文。

#### Scenario: 非管理员不可达
- GIVEN 非管理员账号
- WHEN 调用三个管理接口或访问 `/apps/chat`
- THEN 接口返回 401/403，导航不显示 Chat 应用入口。

#### Scenario: 无可用服务时提示
- GIVEN 没有已启用的 Magpie 服务
- WHEN 管理员打开 `/apps/chat`
- THEN 页面提示前往 Magpie 管理页配置且保存禁用。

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

### Requirement: Chat 站点 OIDC 登录会话

Hive SHALL 提供 `GET /api/chat/auth/me`、`POST /api/chat/auth/logout` 与 `POST /api/chat/auth/oidc/exchange`，并 SHALL NOT 提供 chat 密码直登接口（旧 `POST /api/chat/auth/login` 移除）。exchange MUST 以 `Authorization: Bearer <OIDC access_token>` 接收经统一登录中心 OIDC（issuer `https://account.fde2e.com`，客户端 `chat-web`、`realm_scope=both`）签发的 opaque access token，校验 `client_id=chat-web`、未撤销未过期、scopes 含 `openid`、账号 active 非 banned 非 mustChangePassword；成功 MUST 签发仅作用于 `/api/chat/*` 的 chat Bearer 令牌（`chat_sessions` 存哈希、30 天过期）。

#### Scenario: 登录与令牌隔离
- GIVEN 合法账号（internal 员工或允许的 external 客户）与 chat 站点来源，且用户已通过 accounts OIDC 授权 `chat-web`
- WHEN 调用 `POST /api/chat/auth/oidc/exchange` 成功
- THEN 返回 token 与账号、无 Hive cookie；用该 token 调 `/api/chat/auth/me` 返回账号，
  调 `/api/auth/me` 返回 401；退出后 token 失效。

### Requirement: Chat 登录受众与隔离

internal 员工与 external 客户均 MUST 通过 accounts 域 OIDC 授权 `chat-web` 登录；external 客户仅当 Chat 应用发布状态为 `public_on` 或处于 `beta` 主体/组织名单内时允许登录与访问。Chat MUST NOT 设置或接受 Hive cookie 会话，chat 令牌 MUST NOT 访问 Hive 管理端 `/api/*`。

#### Scenario: 外部客户通过 Chat 登录

- GIVEN external 客户账号已完成 accounts 域 OIDC 授权，且 Chat 应用为 public_on 或 beta 名单允许
- WHEN external 客户调用 `POST /api/chat/auth/oidc/exchange`
- THEN 登录成功并返回 chat Bearer 令牌，不获得 hive 管理会话；若 Chat 应用停止服务或不在名单内则 exchange 被拒并可读提示指向 accounts 域

### Requirement: Chat 登录响应、审计与隔离

exchange 成功响应 MUST 为 `{token, account:{id,username,displayName}, expiresAt}`，且 MUST NOT
设置 Hive cookie 会话。成功审计 `chat.login.ok`（meta 含 `via:"oidc"`、`clientId:"chat-web"`、
`issuer:"accounts"`），失败审计 `chat.login.fail` 并返回统一 401 不泄露原因。CORS MUST 放行
Authorization 并允许预检；chat 令牌 MUST NOT 访问 Hive 控制台 `/api/*`。停止服务或 beta 名单外
external 账号的 exchange MUST 返回可读错误并写失败审计，不得签发 chat 令牌。

#### Scenario: 错误密码与限流
- GIVEN `POST /api/chat/auth/login` 已移除
- WHEN chat 站点调用旧 password 登录路径
- THEN 返回 404/405；OIDC exchange 收到无效/已撤销/过期/非 chat-web 或 issuer 非 accounts 的 access token 时返回统一 401 并写 `chat.login.fail` 审计；停止服务或名单外的 external 账号 exchange 返回可读拒绝并写失败审计。

### Requirement: Chat 会话吊销

改密、邮箱重置、管理员重置初始密码、封禁、OIDC 授权撤销 MUST 同事务吊销该账号全部 chat 会话
（`revoked_at`），封禁后解封 MUST NOT 复活旧令牌；Chat 应用置为 `public_off`（对外部停止服务）时 MUST 立即吊销全部 external 账号 chat 会话并拒绝新 exchange（立即生效，恢复 public_on 后需重新登录）；审计 MUST 记录对应
`revokedChatSessions` 与停止服务吊销计数。

#### Scenario: 凭据变更吊销 chat 会话
- GIVEN 账号存在有效的 chat 站点 Bearer 令牌
- WHEN 该账号修改密码、经邮箱重置密码、被管理员重置初始密码或被封禁
- THEN 事务提交后该账号不再有 `revoked_at IS NULL` 的 `chat_sessions` 记录；解封也不会恢复旧令牌。

#### Scenario: 停止服务吊销外部 chat 会话

- GIVEN 管理员将 Chat 应用置为 `public_off` 且存在 external 账号有效 chat 会话
- WHEN 变更提交
- THEN 该 external 账号 `chat_sessions` 全部 `revoked_at` 非空并写审计；后续 exchange 被拒

### Requirement: Chat 运行时配置与专属 Magpie Key 绑定

Hive SHALL 提供 `GET /api/chat/config` 与 `POST /api/chat/key/ensure`。前者 MUST 返回运行时
配置（绑定服务派生 `baseUrl`、`showModelSelector`、按登录者分组解析的 `model`/`models`/
`groupKey`，不含 Key 明文）与当前登录者专属 Key 的掩码状态；`key.groupKey` MUST 始终出现在
响应 JSON（未绑定默认 `normal`）；`balanceCents`/`concurrency` MUST 始终出现（$0 返回 0）。首次绑定与改绑创建 Magpie Key 时 MUST 调 `quotas-key` 开启「可看额度」，失败按孤儿清理/回滚处理；`balanceCents` 为上限非余额。

#### Scenario: 不同用户互相隔离
- GIVEN 两个 Hive 用户分别登录
- WHEN 各自调用 `/api/chat/key/ensure`
- THEN 两人得到不同的 Magpie Key，数据库只存密文，`/api/chat/config` 只回掩码。

#### Scenario: $0 余额显式返回
- GIVEN 用户已绑定普通组（余额上限 0 分、并发 4）
- WHEN 调用 `GET /api/chat/config` 与 `POST /api/chat/key/ensure`
- THEN 响应 JSON 包含 `"balanceCents":0` 与 `"concurrency":4`，且 Magpie Key 被置为 off。

### Requirement: Chat 按分组解析模型配置

分组解析 MUST 取登录用户 `magpie_user_keys.group_key`（无绑定用 `normal`）：`normal` 用基础
配置，`vip` 在 normal 上应用覆盖，`svip` 在 vip 解析结果上应用覆盖，其他分组键等于 normal。
`inherit` 原样父结果，`append` 按 id 用提供的对象整条替换已有 id 并追加新 id，`overwrite`
完全替代父列表；`model` 显式设置用本组、省略/null 继承父。

#### Scenario: 登录运行时配置按分组解析
- GIVEN 管理员配置了 normal 基础模型与 vip append/svip inherit 覆盖，账号 A 绑定为 vip、账号 B 绑定为 svip
- WHEN 各自调用 `GET /api/chat/config`
- THEN 响应 `config.groupKey` 与 `key.groupKey` 为各自分组；vip 的 `config.models` 为按 id 替换已有并追加新项的结果，
  svip 继承 vip 解析结果，未绑定用户得到 normal 与 `groupKey:"normal"`。

#### Scenario: vip overwrite 后 svip append 基于 vip 结果
- GIVEN vip 覆盖为 overwrite 仅含模型列表 [v/only] 且默认模型 v/only，svip 覆盖为 append 追加 s/plus
- WHEN vip 与 svip 用户分别调用 `GET /api/chat/config`
- THEN vip 返回 `model:"v/only"` 与 `models:[v/only]`；svip 返回 `model:"v/only"` 与 `models:[v/only, s/plus]`。

#### Scenario: 分组覆盖字段校验
- GIVEN 管理员提交 `groupOverrides`
- WHEN 覆盖键不在 vip/svip、mode 非法、overwrite 的 models 为空、append/overwrite 后的默认模型不在该组解析结果中
- THEN 返回 400 `E_VALIDATION`，`technical.details[].location` 分别指向 `body.groupOverrides.<key>` 或 `.mode`/`.models`/`.model`。

### Requirement: 首次使用绑定专属 Magpie Key

首次使用 Magpie 时，未绑定账号 SHALL 在 chat 配置绑定的启用服务（未配置时回退默认启用服务）
上创建专属 gateway key，按普通组默认并发与 `defaultBalanceCents` 设置并加密保存；绑定 MUST
幂等；任一前置步骤失败 MUST 删除刚创建的 Magpie Key。

#### Scenario: 首次使用绑定默认实例
- GIVEN chat 未绑定服务且存在默认启用的 Magpie 服务
- WHEN 用户首次调用 `POST /api/chat/key/ensure`
- THEN 在默认启用服务上创建专属 Magpie Key，返回 `bound:true`、`created:true`、本人 `apiKey` 与 baseUrl；再次调用返回同一 Key 且 `created:false`。

#### Scenario: 首次绑定使用配置服务
- GIVEN chat 配置绑定了服务 A 且 A 已启用
- WHEN 未绑定用户调用 `POST /api/chat/key/ensure`
- THEN 在服务 A 上创建专属 Key，返回本人 `apiKey` 与 A 的 baseUrl。

#### Scenario: 未配置默认服务
- GIVEN 没有绑定服务且没有默认且启用的 Magpie 服务
- WHEN 登录用户首次确保 Key
- THEN 返回可读 503 `E_APP_NOT_CONFIGURED`，提示管理员配置 Magpie 服务。

#### Scenario: 绑定失败不遗留孤儿 Key
- GIVEN 可用 Magpie 服务但任一 Magpie 调用失败
- WHEN 登录用户首次调用 `/api/chat/key/ensure`
- THEN 返回 502，Magpie 侧刚新增的 Key 已被删除，Hive 不持久化绑定。

### Requirement: Chat 改绑服务后迁移用户 Key

管理员把 chat 改绑到另一个启用服务后，`POST /api/chat/key/ensure` MUST 把仍留在旧服务的用户
Key 迁移到当前生效服务：新 Key 继承该绑定的分组并发、余额上限与 on/off 状态（优先读取旧 Key
真实 Off 标记），更新 `magpie_user_keys.service_id` 与密文，旧服务 Key 提交后短超时尽力删除，
审计 `magpie.binding.rebind` 且不含 Key 明文。生效服务 MUST 在每账号 `magpie-binding` 咨询锁
内解析，管理员绑定/批量余额写路径 MUST 持同一锁并锁内重读绑定，使 `/api/chat/config` 的
`config.baseUrl`、`key.baseUrl` 与 `POST /api/chat/key/ensure` 的 `baseUrl` 始终同源；迁移后
再次调用返回新 Key 且 `created:false`。

#### Scenario: 改绑服务后迁移已绑定用户 Key
- GIVEN 用户已在服务 A 上绑定专属 Key，管理员将 chat 配置改绑到启用服务 B
- WHEN 该用户调用 `POST /api/chat/key/ensure`
- THEN 服务 B 上创建继承原分组并发/余额上限/on-off 的新 Key 并写回 `magpie_user_keys`，旧服务 A 的 Key 被删除，
  审计 `magpie.binding.rebind`（含 from/to serviceId，不含 Key 明文）；`created:true`，响应 `baseUrl` 与
  `/api/chat/config` 的 `config.baseUrl`/`key.baseUrl` 均为 B；再次调用返回新 Key 且 `created:false`。

### Requirement: Chat 外部客户开放与停止服务

Chat 应用 SHALL 在应用目录中声明发布状态与可授予能力；仅 `public_on` 或 `beta` 名单内的外部客户可用，internal 员工按内部应用规则使用；外部客户的默认能力与配额 MUST 来自应用权限模板，不得授予 internal 能力。应用停止服务（`public_off`）时 MUST 拒绝外部客户 OIDC exchange 并展示停止服务状态，按既定策略吊销既有外部 chat 会话并审计。

#### Scenario: 外部客户首次使用 Chat

- GIVEN external 客户已登录 accounts 域且 Chat 为 public_on
- WHEN external 客户完成 OIDC 授权并打开 Chat 请求运行时配置
- THEN 可按应用模板获得运行时配置与专属 Magpie Key，且不暴露内部管理配置

#### Scenario: Chat 停止服务

- GIVEN 管理员将 Chat 置为 public_off
- WHEN external 客户请求 Chat 登录（OIDC exchange）或配置
- THEN 返回可读停止服务错误，不继续新会话或下发 Key；既有 external chat 会话按文档化策略吊销并写审计

### Requirement: Chat 积分充值配置与下单

Hive SHALL 提供仅管理员可调的 `GET/PUT /api/apps/chat/recharge-config`（`enabled` 与 `payAppId`；
启用时校验收款交易应用 active、通知回调域与 Hive 同主机、回跳域、启用渠道绑定，写审计
`chat.recharge.config.update`）；`GET /api/chat/config` MUST 在 `config.recharge` 下发 `{enabled}`。
积分包由「上架商品」（`pay_products`，category `chat-points`）取代。登录用户 SHALL 可
`GET /api/chat/products/categories`、`GET /api/chat/products?category=&limit=&offset=`（category 必填，分页）
并 `POST /api/chat/recharge/orders` 创建充值订单。CLI 投影 MUST 暴露 `hive chat recharge get|set`（不含 packs）。

#### Scenario: 配置校验与启用

- **GIVEN** 管理员已创建 active 收款交易应用（回调域 `https://hive.fde2e.com`、回跳域 `https://chat.fde2e.com`、绑定启用渠道）
- **WHEN** 管理员 PUT `{enabled:true, payAppId}`
- **THEN** 200 保存并写审计；应用缺回调域/回跳域/渠道绑定或为 paused 返回 400 `E_VALIDATION` 带字段定位

#### Scenario: 用户下单与幂等

- **GIVEN** Chat 积分充值已启用，商品 `p100`（100 积分 / 1000 分，已上架）
- **WHEN** 登录用户 `POST /api/chat/recharge/orders {productId:"p100", idempotencyKey:"k1"}` 两次
- **THEN** 首次 201 返回充值订单（pending 或 queued）与 `https://pay.fde2e.com/checkout/<token>` 链接（PAY 订单 `notify_url=https://hive.fde2e.com/api/chat/recharge/pay-webhook`、`return_url=https://chat.fde2e.com/?recharge=return`、原价 1000 分）；重复提交 200 返回同一订单且不再创建 PAY 订单

#### Scenario: 未启用与未知积分包

- **WHEN** 充值未启用时下单/列商品，或 `productId` 不存在 / `category` 缺失
- **THEN** 分别返回 503 `E_APP_NOT_CONFIGURED` 与 422 `E_VALIDATION`（`category` 缺失由 huma required query 校验返回 422；商品不存在为 404 `E_NOT_FOUND`）

#### Scenario: 商品列表按分类分页

- **WHEN** 登录用户 `GET /api/chat/products?category=chat-points&limit=10`
- **THEN** 只返回该分类 listed 商品（名称/缩略图/描述/价格/可选积分/`qrPoolCount`/`qrPoolAvailable`）；分类列表返回当前收款应用全部 listed 分类

#### Scenario: 充值订单锁与替换

- **GIVEN** 登录用户已有充值中（pending/queued）订单
- **WHEN** 再次 `POST /api/chat/recharge/orders {productId}` 未带 `replace`，或带 `replace:true`
- **THEN** 前者 409 `E_CONFLICT` 且 `details.activeOrder` 含原订单摘要；后者先取消旧单（释放金额）再新建 201

### Requirement: Chat 积分充值 PAY 回调入账

Hive SHALL 提供匿名端点 `POST /api/chat/recharge/pay-webhook`，以原始请求体做 `perpay:webhook:v1` 验签；
`PAYMENT_CONFIRMED` MUST 校验订单归属应用、商户单号、`CONFIRMED` 状态与金额
（`requested == 商品价格`、`payable ∈ [price-10, price+10]`、`received >= payable`），不符 404（跨应用）/409/422
且不入账；未知订单 503 可重试。通过后在同一事务内提高 Magpie 上限并置 on、更新 `balance_cents`、
`points_ledger(reason='recharge')`、置充值订单 `credited`、写审计与 `account:<id>` 事件；同一订单只入账一次；
成功返回 200 与 4 字段 ACK；`PAYMENT_DISPUTED` 仅记审计并 ACK。

#### Scenario: 有效回调入账一次

- **GIVEN** 充值订单对应 PAY 订单已确认 `CONFIRMED` 且产生 `PAYMENT_CONFIRMED` 事件
- **WHEN** 以应用签名密钥对原始 body 正确签名并 POST 回调
- **THEN** 返回 200 与匹配 `event_id`/`delivery_id` 的 4 字段 ACK；用户 `balance_cents` 增加商品积分，Magpie total cost
  上限提高、Key 置 on，写 `points_ledger(reason='recharge', ref_id=充值订单 id)`、`chat.recharge.credited` 审计与
  `account:<id>` 事件，充值订单 `status='credited'`；重放同一回调返回 200 ACK 且不重复入账

#### Scenario: 验签与金额负例不入账

- **WHEN** 回调签名错误/未知 key_id，或事件金额/商户单号/PAY 订单状态不符
- **THEN** 分别返回 401/404（跨应用）/409/422，不入账、不写充值流水；未知订单返回 503 可重试

### Requirement: Chat 充值订单状态机与调度

Hive SHALL 为充值订单提供状态机 `queued → pending → credited|cancelled|expired`，每账号最多一个充值中
（queued/pending）订单（部分唯一索引兜底）。`pending` 有效期 5 分钟（`expires_at`），`activated_at + 2 分钟`
为可回收点；取消与过期 MUST 关闭 PAY 订单并立即释放金额。`GET /api/chat/recharge/orders/current`、
`GET /api/chat/recharge/orders` 与 `POST /api/chat/recharge/orders/{id}/cancel` SHALL 提供查询与取消。

#### Scenario: 取消与过期

- **WHEN** 用户调用取消 `pending` 或 `queued` 订单，或 `pending` 到达 `expires_at` 无付款
- **THEN** `queued` 直接 `cancelled`；`pending` 关闭 PAY 订单并立即释放金额（冷却归零）；到期置 `expired` 并释放；
  `credited` 订单取消返回 409

### Requirement: 充值队列调度与回收重分配

服务端秒级 sweeper MUST：最早 `pending` 超过 2 分钟且存在 `queued` 订单时回收（`cancelled(reason=recycled)` + 关闭
PAY 订单 + 释放）；每次释放后按 `created_at` 顺序为队列头在可用候选金额上创建 PAY 订单并置 `pending`；候选金额
= 商品绑定启用渠道 `amountQrCodes` 的 `[price-10, price+10]` 中无活跃占用且不在冷却者，按 `-1..-10,0,+1..+10`
顺序选择；候选全部被锁则保持 `queued`。

#### Scenario: 回收重分配

- **WHEN** 商品池仅一个候选金额被用户 A 的 `pending` 订单占用，用户 B 下单得到 201 `status=queued`，到达 A 的 `activated_at+2分钟`
- **THEN** A 置 `cancelled` 且 PAY 订单关闭、金额释放；B 在同一轮获分配并置 `pending` 且返回/推送 `checkoutUrl`

#### Scenario: 已付款释放后分配

- **WHEN** 占用金额的 A 订单被确认入账（`credited`）释放金额而队列非空
- **THEN** 释放后队列头立即获分配（释放优先于 2 分钟回收）

### Requirement: 充值 WebSocket 状态推送

Hive SHALL 提供 `GET /api/chat/recharge/ws`（raw 路由）：首帧 `hello {token}` 以 chat Bearer 校验（失败关闭 4401），
`subscribe {productId}` 后 MUST 推送 `recharge.state`：`phase` ∈ `available|manual_amount|pool_busy|queued|queue_head_soon|order_active`，
含 `order`、`etaAt`、`etaSeconds`、`qrPoolAvailable`、`position`；下单、取消、回收、过期、入账与调度变化时 MUST 再次推送。

#### Scenario: 队首 5 秒临期提示

- **WHEN** 当前用户是队列头且对应最早回收/过期点距现在 ≤5 秒
- **THEN** `phase=queue_head_soon` 且 `etaSeconds=1..5`；非队首等待为 `pool_busy`/`queued`（`etaAt` 为最早可用时刻）；
  分配后推送 `order_active` 与 `checkoutUrl`

#### Scenario: 无效令牌

- **WHEN** `hello` 令牌无效或缺少 `hello`
- **THEN** 连接以 4401 关闭且不推送任何状态

### Requirement: 充值手动金额回退

商品在绑定渠道无任何区间内按金额收款码（池为空）时，下单 MUST 要求显式 `amountCents`（`[price-10, price+10]`）；
缺省 400 且 `details` 带 `minPayableCents`/`maxPayableCents`；金额被占用或冷却时 409 或进入 `queued`；
WS 推送 `phase=manual_amount`。

#### Scenario: 池空手输金额

- **WHEN** 商品无二维码池且用户 `POST /api/chat/recharge/orders {productId}` 无 `amountCents`
- **THEN** 返回 400 且 `details` 含 `minPayableCents=990`、`maxPayableCents=1010`；带合法 `amountCents` 后创建精确金额 PAY 订单

### Requirement: Chat 充值客户端非嵌套界面

chat.fde2e.com 账号弹窗的「充值积分」MUST 以视图切换（不套第二层 Modal）展示：分类筛选、按分类分页加载的商品
列表（名称/缩略图/描述/价格/到账积分）、去支付、充值中订单（金额/二维码或收银台链接/倒计时/取消订单）、最近订单
列表；存在充值中订单时再次去支付 MUST 弹出提示让用户选择「取消旧单并新建」或「继续原订单」；队列时 MUST 显示由
WS 推送的倒计时文案并在分配后自动展示二维码；无池商品回退金额输入。

#### Scenario: 重复充值提示

- **GIVEN** 用户已有充值中订单
- **WHEN** 用户点击某商品「去支付」
- **THEN** 不直接跳收银台，弹出提示选择「取消旧单并新建」（`replace:true`）或「继续原订单」

#### Scenario: 队列倒计时与自动推送

- **WHEN** 下单返回 `queued` 或 WS 推送 `pool_busy`/`queue_head_soon`
- **THEN** 显示「收银正忙，预计 HH:MM 之前给您分配订单」或「请稍等，预计 N 秒内给您分配订单」；推送 `order_active` 后自动展示订单与二维码

### Requirement: 积分接口暴露余额与已用

`GET /api/chat/points/me`、`GET /api/chat/config`（`key`）、`POST /api/chat/key/ensure` 与转账 confirm 的 `points`
MUST 以 `balanceCents` 返回**可花费余额**（分），并返回 `usedCents` 与 `usageSyncedAt`；响应 MUST NOT 再含
`remainingCents` 或任何「上限 / cap」字段或文案。未绑定账号 `balanceCents=0`、`usedCents=0`、`usageSyncedAt=null`。
返回 MUST NOT 含 Key 明文（`/api/chat/key/ensure` 除外）。

#### Scenario: 已绑定用户返回余额
- GIVEN 迁移后用户 `balance_cents=967`（原上限 1000 − 已用 33）、`used_cents=33`
- WHEN 调用 `/api/chat/points/me`
- THEN 返回 `balanceCents=967`、`usedCents=33` 与非空 `usageSyncedAt`，JSON 不含 `remainingCents` 与任何含「上限」的字段说明

#### Scenario: 未绑定用户
- GIVEN 用户尚无 Magpie 绑定
- WHEN 调用 `/api/chat/points/me`
- THEN 返回 `balanceCents=0`、`usedCents=0`、`usageSyncedAt=null`

### Requirement: 积分按需刷新写余额与已用

`POST /api/chat/points/refresh` SHALL 用本人专属 Magpie key 调 `/v1/magpie/me`，取 `period=total`（无则首个，
`costLimit>0`）的 `cost`/`costLeft` 按分四舍五入写 `used_cents`/`balance_cents`，并以调上游前的 DB 快照写
`usage_synced_at`（聊天消耗因此降低余额）。缓存写入 MUST 受 `updated_at < snapshot_at` 与
`usage_synced_at < snapshot_at` 双守卫（见场景）。响应 MUST 同 `/api/chat/points/me` 的 DTO；2 秒内重复请求返回缓存；
未配置/无绑定 503、上游失败 502 且不改缓存。

#### Scenario: 刷新取到新用量
- GIVEN 缓存 `used_cents=33`、余额 967，Magpie 返回 `cost=0.40`、`costLeft=9.60`、`costLimit=10`
- WHEN 调用 `/api/chat/points/refresh`
- THEN 返回 `usedCents=40`、`balanceCents=960`（余额＝costLeft），`usage_synced_at` 更新为快照时间，JSON 不含 `remainingCents`

#### Scenario: 旧快照不覆盖新缓存
- GIVEN 后台同步先取快照 t1、refresh 后取快照 t2 并已按 t2 写缓存
- WHEN 后台同步带着 t1 的结果写入
- THEN 缓存保持 t2 的 `used_cents`/`balance_cents`/`usage_synced_at`，旧写入匹配 0 行被跳过

#### Scenario: 节流与上游失败
- GIVEN 2 秒内已成功刷新一次或 Magpie 不可达
- WHEN 再次调用
- THEN 窗口内返回当前缓存且不发新请求；上游失败返回 502 且 `used_cents`/`usage_synced_at`/`balance_cents` 保持原值

### Requirement: 积分结算按余额

充值回调、转账确认、管理员 grant 与绑定 patch MUST 直接增减 `balance_cents`，且账本/充值订单/审计 MUST 记录操作后的余额
（`balance_after_cents`、`credited_balance_after_cents`、`balanceAfterCents`），不再记录任何「上限」。操作前余额 MUST 取 Magpie
网关最新 `costLeft`（读不到回退本地行），内部派生 limit = 余额 + used，余额 ≤ 0 则 off-key。单账号余额硬顶 100000000 分，
超出返回 `E_POINTS_BALANCE_TOO_LARGE`（文案「超出单账号最大记账值」，不提 Magpie）。

#### Scenario: 已用后不能转出超过余额
- GIVEN 余额 967、已用 33
- WHEN 确认 968 积分转账
- THEN 返回 400 `E_INSUFFICIENT_POINTS`，双方余额/账本/网关不变

#### Scenario: 转账后余额与账本
- GIVEN 发起方余额 967、收款方余额 10
- WHEN 转账 100 成功
- THEN 发起方 `balanceCents=867`、收款方 `balanceCents=110`；发起方账本 `balanceAfterCents=867`、收款方 `balanceAfterCents=110`；confirm 返回 `points.balanceCents=867`、`usedCents` 不变

#### Scenario: 充值只加余额
- GIVEN 用户余额 0、已用 33
- WHEN 充值订单到账 100 积分
- THEN `balance_cents=100`；账本 `reason=recharge` 行 `balance_after_cents=100`；`credited_balance_after_cents=100`；审计 `creditsCents=100`、`balanceAfterCents=100`

#### Scenario: 管理员分发余额
- GIVEN 某用户余额 500
- WHEN 管理员 grant `amountCents=750, mode=add`
- THEN 该用户 `balanceCents=1250`（超过 100000000 的用户返回失败项且不改动）

#### Scenario: 操作前余额取网关 costLeft
- GIVEN 本地行余额 500、已用 0，Magpie 网关 `costLeft=9.30`（930 分）
- WHEN 管理员 grant `amountCents=100, mode=add`
- THEN 该用户 `balanceCents=1030`（930 + 100）、已用不变，内部 limit = 1030 + 0

#### Scenario: 只改分组保留余额
- GIVEN 用户余额 967、已用 33
- WHEN 调用绑定 patch 只改 `groupKey`（或分组带来的并发，未提供 `balanceCents`）
- THEN `balance_cents` 仍为 967，仅分组与并发下发变化
