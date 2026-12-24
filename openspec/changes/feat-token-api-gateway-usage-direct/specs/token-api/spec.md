# token-api delta

## MODIFIED Requirements

### Requirement: 配置模板参数化

`server` 段 MUST 含 `url`（Magpie Web 的 http/https origin），可含 `webKey`（可选，
`{{MAGPIE_WEB_KEY}}`，密文存储）与 `apiKey`。服务端用量/服务查询 MUST 按授权码解析出的
模板 `server.url` 选择对应 Magpie 实例：配置 `server.webKey` 时登录 Web 按 caller key
查询；未配置 `server.webKey` 时用该码 `apiKey` Bearer 直调
`/v1/magpie/usage/requests`。旧扁平模板无 `server` 段时按线路 `serverName`/host 推断
origin（宿主 `magpie.aiweb.xin` 或未配置时 fallback 全局 `MAGPIE_WEB_URL/MAGPIE_WEB_KEY`）。
默认 FDE2E / Magpie 预设 `server` 段为 `url` + `apiKey:"{{apiKey}}"`，不含
`{{MAGPIE_WEB_KEY}}` 占位符。

#### Scenario: 无 webKey 拆分模板走网关用量接口
- GIVEN 授权码绑定拆分模板，server.url 指向 Magpie 实例 A，无 server.webKey，apiKey 为该实例网关 key
- WHEN 客户端发送 usage.query/usage.subscribe 或调用 REST 用量接口
- THEN 服务端以 apiKey Bearer 调 A 的 `/v1/magpie/usage/requests`，返回按该 key 隔离的请求列表；
  welcome/config 不出现 server 段、url、webKey；全局 MAGPIE_WEB_URL 不生效。

#### Scenario: 旧扁平模板推断网关 origin
- GIVEN 旧扁平模板无 server 段，线路 serverName 为 fde2e.aiweb.xin
- WHEN 查询该授权码用量
- THEN 服务端推断 origin https://fde2e.aiweb.xin 并用 apiKey Bearer 调网关用量接口返回请求列表；
  宿主 magpie.aiweb.xin 线路保持全局 MAGPIE_* Web fallback。
