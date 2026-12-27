# hive-chat-app

## Why

chat.fde2e.com 迁移为基于 deepseek-ai/chat-demo 二开的纯前端聊天站
（jixoai/fde2e-chat-client），访客无需自带 API Key。需要 Hive 作为控制面维护网关
地址、API Key、默认模型与系统提示词，并向聊天站匿名下发运行时配置。API Key 由管理员
在控制台填写并加密保存，公开配置接口仅放行白名单来源。

## What Changes

1. 新增管理员配置接口 `GET/PUT /api/apps/chat/config` 与连通性测试
   `POST /api/apps/chat/test`；配置存于 `settings` 的 `chat.app_config`，API Key 以
   AES-256-GCM 加密（AAD=`chat-app/config`），响应与审计仅含掩码与变更标记。
2. 新增匿名只读接口 `GET /api/chat/public-config`（含 `OPTIONS` 预检），按
   `CHAT_CLIENT_ORIGINS` 白名单输出 CORS；启用且 Key 可解密时返回网关地址/Key/模型/
   提示词，否则返回 `{"enabled":false}`；`Cache-Control: no-store`。
3. 控制台新增「应用 · Chat 应用」页（`/apps/chat`，仅管理员）：维护启用开关、网关
   地址、API Key（留空保持、可清除）、默认模型、可选模型与系统提示词，并支持测试
   连接拉取网关模型列表；写操作全部审计且不含 Key 明文。
4. 更新 OpenAPI 契约、CLI 操作投影（`hive chat config get/set/test`，admin 受众）与
   部署示例（可选 `CHAT_CLIENT_ORIGINS`）。

## Non-goals

- 不代理聊天请求本身；聊天页面直接访问管理员配置的 Anthropic 兼容网关。
- 不管理 Magpie 网关自身的 CORS 或额度配置。
