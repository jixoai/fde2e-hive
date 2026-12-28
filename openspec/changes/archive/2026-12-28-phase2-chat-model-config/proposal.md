# phase2-chat-model-config

## Why

Chat 前端第二阶段确认的模型配置契约需要把「可选模型列表」从纯 id 字符串升级为带元数据的
模型配置对象（展示名、推理强度、最大上下文），并支持按 Magpie 用户分组（normal / vip / svip）
继承/追加/覆盖不同的模型集合与默认模型。现有 stored config 的 `models: []string` 无法承载
元数据，运行时也只下发统一的 normal 配置，VIP/SVIP 用户看到的模型集合无法差异化。

## What Changes

1. **模型配置对象 `ChatModelConfig`**：`{id, displayName, thinkingEffort, maxContextTokens}`；
   四字段始终 JSON 序列化（未设置输出 null）。id 同 `chatModelPattern`、同列表唯一；displayName
   缺省＝id，trim 后 1..64 字且无控制字符；thinkingEffort 为 null 或 low/medium/high/xhigh/max；
   maxContextTokens 为 null 或正整数 1..10000000（请求传 0 按 null 存）。
2. **分组继承链**：`normal` 基础；`vip` 父 `normal`；`svip` 父 `vip`；其余分组键解析结果＝normal。
   每组覆盖 `{mode: inherit|append|overwrite（默认 inherit）, model?, models?}`；`inherit` 原样父结果；
   `append` 按 id upsert（已有 id 整条替换为提供的对象，新 id 追加末尾）；`overwrite` 完全替代父列表
   （models 必须非空）。`model` 显式设置用本组、省略/null 继承父；顶层 model 必须在非空顶层 models 中，
   组显式/overwrite model 必须在最终解析出的该组 models（若非空）中。
3. **管理端 GET/PUT `/api/apps/chat/config`**：顶层替换为 `models: ChatModelConfig[]` 与
   `groupOverrides`（仅允许键 vip/svip，未知键 400）。全部校验为 400 `E_VALIDATION` + 字段定位；
   审计 meta 增加 `groupOverrides` 组键列表，`modelsCount` 按 normal 计数、仍不含任何 Key。
4. **存储升级**：继续使用 settings `chat.app_config` 的 JSON（加 `models` 对象数组 +
   `groupOverrides`，无新表/新迁移）；读取旧 stored `models: []string` 自动升级为
   `[{id, displayName:id, thinkingEffort:null, maxContextTokens:null}]`，仅此一种升级。
5. **运行时解析**：新增 `chatResolveGroupModels(cfg, groupKey)` 纯函数；`GET /api/chat/public-config`
   走 normal 解析结果并输出 `models` 对象数组 + `groupKey:"normal"`（`enabled:false` 仍只输出
   `{"enabled":false}`）；`GET /api/chat/config` 按登录用户 `GetMagpieUserKeyDetailByAccount` 的
   `group_key`（无绑定用 `normal`）解析并输出 `config.groupKey`、`config.models` 与始终存在的
   `key.groupKey`；`POST /api/chat/key/ensure` 响应不变。
6. **管理页 `/apps/chat` 与 CLI**：基础模型对象编辑表（displayName/推理强度 Select/最大上下文 Input、
   增删行）与 VIP/SVIP 覆盖区（mode Select、inherit 隐藏编辑区、append/overwrite 显示默认模型与模型表）；
   脏检测/保存载荷/blocker 包含 models 与 groupOverrides。CLI `chat config get` 输出 MODELS 摘要
   （`id(displayName)`）与 GROUPS 摘要；`set` 原样回写当前 models/groupOverrides，`--models` 保留同 id
   元数据，新增 `--models-json`、`--group-overrides-json`（字面量/文件路径/stdin）。

## Non-goals

- 不新增数据库表或迁移；不改变 `chatEnsureUserKey` / Magpie 绑定与余额逻辑。
- 不改动 auth / chat 会话逻辑（由并发 auth 子代理负责）。
- 不为旧 stored 数据写迁移脚本；除 `models: []string` 升级外无兼容层。

## Notes（已裁决、不阻塞的边界项）

- 改绑 Magpie 服务时新 Key 的 total cost 上限按绑定的 `balance_cents` 设置，不扣减旧 Key 已消耗的
  `Used.Cost`（rebind 不继承已消耗额度）；审计含 `fromServiceId`/`fromMagpieKeyId`/`toServiceId`/`balanceCents`/`keyOff`。
- 已绑定用户在 chat 运行时配置无可用服务（`E_APP_NOT_CONFIGURED`）时，`POST /api/chat/key/ensure` 返回其
  既有绑定（保持可用）；公开/运行时配置此时仍按 fail-closed 返回 `enabled:false`。首次绑定（无既有绑定）
  仍返回 503 `E_APP_NOT_CONFIGURED`。配置读取/解码等内部错误（5xx）对两者同样暴露，不降级。
- 同一 OIDC access token 可重复 exchange（每次签发新 chat Bearer）；`chat.app_config` 的
  `enabled` 不影响既有绑定 Key 的取回；父账号封禁不级联子账号；0033 的 `chat-web` 客户端 seed 使用
  `ON CONFLICT DO NOTHING` 且 Down 不删除该客户端。
