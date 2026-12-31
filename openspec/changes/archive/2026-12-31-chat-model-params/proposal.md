# chat-model-params — Chat 每模型参数：温度与最大思考量

## 背景（Owner 2026-12-30）

Owner：后端 chat 参数配置太少（没有温度、没有最大思考量）。Hive 现有 `chatModelConfig` 只有
`{id, displayName, thinkingEffort, maxContextTokens}`；本 change 新增两个每模型参数并全链路贯通：

- `temperature`：采样温度（Anthropic Messages API 约定 0..1），null=未设置；0 为合法显式值。
- `thinkingBudgetTokens`：最大思考量＝Anthropic 兼容 `thinking.budget_tokens` 推理预算（1024..1000000 整数），
  null=未设置；与 `thinkingEffort`（`output_config.effort`）独立共存。`max_tokens` 与预算关系由客户端保证
  `max_tokens > budget_tokens`（默认 `max(8192, budget+4096)`；显式 `max_tokens` 不足时省略预算字段）。

**假设**（Owner 原话「最大思考量」有歧义）：取 `thinking.budget_tokens`（推理预算）而非 `max_tokens`；理由：现有
`max_tokens` 已由客户端每轮 `DEFAULT_MAX_TOKENS=8192` 控制为输出上限，`thinkingEffort` 已表达强度档位，
「最大思考量」语义指向思考 token 预算（Anthropic 协议 `thinking.budget_tokens`，参考 Keel 同名字段与约束）。

## 范围

- 服务端配置/API：`chatModelConfig` 增两字段（始终序列化 null），PUT 校验字段定位 400，stored 解码校验，克隆/合并/
  append/overwrite/inherit 自动继承；`GET/PUT /api/apps/chat/config`、`/api/chat/public-config`、`/api/chat/config`
  返回对象数组自动带新字段；审计仅 modelsCount 不变。
- CLI `hive chat config get/set`（`chatModelsFromIDs` 默认元数据带 null 字段），OpenAPI 重生成 + `spec check` +
  `hive gen --check`。
- Web 管理页 `/apps/chat` 模型表新增「温度」「最大思考量」列（输入、就地校验、载荷含两字段），分组覆盖表同样支持。
- 消费端（chat-client，见主仓 change `chat-auto-compact` specs `chat-client-model-config` delta）：归一化解析 +
  `POST /v1/messages` 透传 `temperature` 与 `thinking.budget_tokens`。

## 非目标

- 不代理/不改造 Magpie 网关本身；Hive 只下发配置，客户端直连网关请求体携带字段。
- 不修改既有 `thinkingEffort`/`maxContextTokens` 语义；不做价格/计费相关字段。
