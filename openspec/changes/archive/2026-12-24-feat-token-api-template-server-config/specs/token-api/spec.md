# token-api delta

### Requirement: 配置模板分客户端/服务端两段

Token API 模板 body SHALL 支持 `client` 与 `server` 两段 JSON：
- `client` MUST 含 `routes`（非空数组）并可含 `listen`/`apiKey`/`injectHeaders`；此段解析渲染后下发给客户端 WebSocket。
- `server` MUST 含 `url`（Magpie Web origin，http/https）与 `webKey`（`{{MAGPIE_WEB_KEY}}`，密文存储），可含 `apiKey`（缺省继承 client.apiKey 或 injectHeaders 的凭据）。
- 模板参数自动识别 MUST 覆盖两段里的 `{{param}}` 占位符；批量应用 MUST 为每个目标收集所有参数（apiKey、MAGPIE_WEB_KEY 等敏感字段密文存储/掩码返回）。
- 服务端用量/服务查询 MUST 按授权码解析出的模板 `server.url` 与 `server.webKey` 登录对应 Magpie Web；`server` 段 MUST NOT 出现在任何客户端 welcome/config/推送 payload 中。
- 服务端在模板缺 server 段（旧模板）或未配置时 MAY 使用全局 `MAGPIE_WEB_URL/MAGPIE_WEB_KEY` fallback；缺 key 时返回可读 503 `E_APP_NOT_CONFIGURED`。

#### Scenario: 客户端与服务端配置隔离
- GIVEN 模板同时含 client.routes 与 server.webKey
- WHEN 客户端连接收到 welcome/config
- THEN payload 的 config 只含 client 段（routes/listen/injectHeaders/apiKey 等），不含 server、不含 MAGPIE_WEB_KEY/webKey；客户端可启动内核。

#### Scenario: 按模板服务端查询用量
- GIVEN 授权码应用了模板，模板 server.url 指向 Magpie Web A、server.webKey 为 A 的 web key
- WHEN 客户端发送 usage.query / usage.subscribe 或 REST 调用
- THEN 服务端用 A 的 webKey 登录 A 并解析该授权码 API key，返回对应请求列表；不会再去登录默认 magpie.aiweb.xin。

#### Scenario: 缺服务端 webKey
- GIVEN 模板 server 缺 webKey 且全局未配置 MAGPIE_WEB_KEY
- WHEN 查询用量
- THEN 返回 503 E_APP_NOT_CONFIGURED，不泄露内部细节。
