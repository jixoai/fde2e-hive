# feat-token-api-gateway-usage-direct

## Why

生产 `MAGPIE_WEB_KEY` 只对 `magpie.aiweb.xin` Web 登录成功，对默认 FDE2E 模板的
`fde2e.aiweb.xin` 返回 401，导致客户端请求列表查询失败。实测 Magpie 网关提供
`GET /v1/magpie/usage/requests`，直接用授权码的 API Key 作为 Bearer 即可返回该 key
的请求列表（结构与 Web `/api/usage/requests` 一致，已按 caller key 隔离），不再需要
`fde2e.aiweb.xin` 的 Web 登录 key。

## What Changes

1. `magpie.Client` 支持无 `webKey` 的网关模式：`Usage` 在未配置 `webKey` 时用 API Key
   Bearer 调用 `<server.url>/v1/magpie/usage/requests`，丢弃网关不接受的 `tz` 参数，
   保留 requested-model 脱敏与 callerKey 隔离。
2. `server.webKey` 改为可选；模板 `server` 段只需 `url` 与 `apiKey`（`apiKey` 可继承
   client/apiKey 或注入头）。默认 FDE2E / Magpie 预设移除 `{{MAGPIE_WEB_KEY}}` 占位符。
3. 旧扁平模板无 `server` 段时，若线路 `serverName`/host 不是宿主 `magpie.aiweb.xin`，
   推断该 origin 并走网关用量接口；宿主线路继续走全局 `MAGPIE_*` Web 登录。
4. 更新 Hive 测试、OpenSpec 规格与部署示例注释。

## Non-goals

- 不改变 Magpie Web 协议或请求用量响应转换与 callerKey 隔离语义；
- 不删除可选 `server.webKey` 的 Web 登录路径或全局 `MAGPIE_*` fallback。
