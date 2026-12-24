# feat-token-api-template-server-config

## Why

Token API 客户端查询不到请求列表。根因：模板只描述客户端 config（`listen/apiKey/injectHeaders/routes`），服务端用量查询却硬绑定全局 `MAGPIE_WEB_URL`（默认 `magpie.aiweb.xin`）与单一 `MAGPIE_WEB_KEY`；而默认 FDE2E 模板指向 `fde2e.aiweb.xin`，两个 Magpie 实例的 Web key 不同（实测生产 `MAGPIE_WEB_KEY` 对 `magpie.aiweb.xin` 登录 200，对 `fde2e.aiweb.xin` 401），导致解析 caller key 失败、请求列表为空/报错。

Owner 2026-12-24 要求：配置模板需要同时包含客户端与服务端两部分；服务端也需要这个 `apiKey`、正确的服务器地址和 `MAGPIE_WEB_KEY`。

## What Changes

- 模板 body 扩展为两段（保持向后兼容读取旧模板无法用，alpha 零兼容，但需迁移默认模板）：
  - `client`：客户端内核所需配置（`listen`、`apiKey`、`injectHeaders`、`routes` 等）；下发给客户端 WebSocket 仅渲染/下发 client 段，绝不把服务端 key 下发客户端；
  - `server`：服务端查询配置，含 `url`（Magpie Web 地址，如 `https://fde2e.aiweb.xin` / `https://magpie.aiweb.xin`）、`webKey`（`{{MAGPIE_WEB_KEY}}` 参数，密文存储）、可选 `apiKey`（`{{apiKey}}` 或继承 client apiKey）。
- 模板校验/参数识别：识别整个 body（含 client/server）里的 `{{param}}`；校验 client.routes 非空且合法、server.url 是合法 http/https origin、server.webKey/apiKey 为字符串；禁止把 server 段写入任何客户端 payload。
- 服务端按模板解析 `usageTarget`：从 code 绑定模板渲染后取 `server.url/webKey/apiKey`，构造按模板的 Magpie client（带缓存）；WS `usage.query`/`usage.subscribe`/`service.query` 与 REST `/magpie/usage`、`/magpie/me` 都优先用模板服务端配置；缺省时沿用全局 env 作为 fallback（仅旧模板/测试）。
- 模板参数与应用：默认 FDE2E 模板包含 `server.url=https://fde2e.aiweb.xin` 与 `server.webKey={{MAGPIE_WEB_KEY}}`；Magpie 预设包含 `server.url=https://magpie.aiweb.xin` 与 `webKey={{MAGPIE_WEB_KEY}}`；批量应用需要为每个授权码填写 apiKey 与 MAGPIE_WEB_KEY（敏感）；详情返回掩码。
- 客户端下发 config：`tokenAPIResolveConfig` 返回 client 段（或兼容合并旧扁平模板的 client 字段），不包含 server 段。
- `tokenAPICodeUsageKey` 支持从 server.apiKey / client.apiKey / injectHeaders 解析（服务端调用 /v1/magpie/me 用 client 的 API key）。
- 更新 Hive Web 默认模板/预设/模板编辑说明/测试、README/deploy/env 文档、OpenSpec specs。
- 更新 token-api 客户端/文档若需要（客户端仍只消费 routes/listen/apiKey/injectHeaders；确保服务端不下发 server 段；默认行为不变）。

## Non-goals

- 不改变 Magpie Web API 协议、不改变请求用量响应转换与 callerKey 隔离语义；
- 不把 `MAGPIE_WEB_KEY` 下发给客户端或写入日志；
- 不删除全局 env fallback（测试/单环境兼容）。
