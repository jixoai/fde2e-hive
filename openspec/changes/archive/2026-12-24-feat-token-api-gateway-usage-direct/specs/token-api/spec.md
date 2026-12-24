# token-api delta

## MODIFIED Requirements

### Requirement: 配置模板参数化

Hive SHALL 提供账号级 Token API 配置模板 CRUD；模板 body MUST 为 JSON object，支持
`client` 与 `server` 两段：`client` MUST 含非空 `routes` 数组并可含
`listen/apiKey/injectHeaders`（仅此段解析渲染后下发给客户端 WebSocket）；`server` MUST
含 `url`（Magpie Web 的 http/https origin），可含 `webKey`（`{{MAGPIE_WEB_KEY}}`，密文存储，
可选）与 `apiKey`（缺省继承 client.apiKey 或注入头）；`server` 段 MUST NOT 出现在任何客户端
welcome/config 推送中。服务端 MUST 自动识别 body 中全部 `{{name}}` 占位符并形成参数字段
列表（含 label/secret 元数据）。应用模板到授权码或成员 access 时 MUST 要求每个参数字段
非空，否则整体拒绝且不写入任何目标；替换后 MUST 不存在未解析占位符。服务端用量/服务
查询 MUST 按授权码解析出的模板 `server.url` 选择对应 Magpie 实例：配置 `server.webKey`
时经 Web 登录按 caller key 查询，未配置 `server.webKey` 时经该 origin 的 `apiKey` Bearer
网关用量接口 `/v1/magpie/usage/requests` 直接查询；旧扁平模板按线路 `serverName`/host
推断 origin（宿主 `magpie.aiweb.xin` 或未配置 origin 时 fallback 全局
`MAGPIE_WEB_URL/MAGPIE_WEB_KEY`）。模板 `client.routes[*].kind` MUST 仅允许空、
`direct`/`proxy`/`relay`/`service`；`service` 表示经服务方 HTTPS（ALPN HTTP/1.1）直连线路。
默认模板 MUST 提供 FDE2E 双线路（`fde2e-ip-direct` `154.81.12.236:28444`，`kind:"direct"`，
`serverName:"fde2e.aiweb.xin"`；`fde2e-service-direct` `fde2e.aiweb.xin:443`，`kind:"service"`，
`serverName:"fde2e.aiweb.xin"`）并带 `server` 段（`url:"https://fde2e.aiweb.xin"`、
`apiKey:"{{apiKey}}"`）；同时 MUST 保留 Magpie 旧双线路预设
（`ip-direct`/`service-direct` 指向 `magpie.aiweb.xin`，`server.url:"https://magpie.aiweb.xin"`、
`apiKey:"{{apiKey}}"`）供选择创建，默认新建模板预填 FDE2E 预设。

#### Scenario: 自动识别参数字段
- GIVEN 管理员提交 body 含 `"apiKey": "{{apiKey}}"` 与 `"server": "fde2e.aiweb.xin:443"`
- WHEN 保存模板
- THEN 响应 params 包含 `apiKey` 字段（默认 secret=true），不包含 `server`。

#### Scenario: 缺少参数拒绝应用
- GIVEN 模板声明参数 `apiKey`
- WHEN `POST /api/token-api/templates/{id}/apply` 对某授权码或成员 access 未提供 `apiKey` 或为空
- THEN 返回 400，响应指明缺失字段，且该目标模板绑定保持不变。

#### Scenario: 批量应用逐码参数
- GIVEN 同一模板与两个授权码
- WHEN 批量应用请求为两个授权码分别提供不同的 `apiKey`
- THEN 两个授权码均绑定该模板，解析后的配置分别包含各自的 APIKEY；在线设备收到 `config`
  推送。

#### Scenario: 批量应用逐目标参数
- GIVEN 同一模板与两个目标（授权码或成员 access）
- WHEN 批量应用请求为两个目标分别提供不同的 `apiKey`
- THEN 两者均绑定该模板，解析后的配置分别包含各自的 APIKEY；在线设备（含成员设备）收到
  `config` 推送。

#### Scenario: 双线路模板与 service 直连校验
- GIVEN 管理员提交含 `kind:"service"` 线路的模板或打开默认模板
- WHEN 保存模板 / 解析配置
- THEN `service` kind 通过校验（其它未支持 kind 返回 400），默认模板同时包含
  `fde2e-ip-direct`（154.81.12.236:28444，serverName fde2e.aiweb.xin）与
  `fde2e-service-direct`（fde2e.aiweb.xin:443）及 `server` 段（url fde2e.aiweb.xin，
  apiKey 占位）；另有保留的 Magpie 旧预设（`ip-direct` 154.81.12.236:28444 +
  `service-direct` magpie.aiweb.xin:443）。客户端内核将两条线路同池按容量动态分担。

#### Scenario: 模板 server 段按码隔离查询 Magpie
- GIVEN 授权码绑定拆分模板，server.url 指向 Magpie 实例 A；server.webKey 可配置为 A 的 web key（可选）
- WHEN 客户端发送 usage.query/usage.subscribe 或调用 REST 用量接口
- THEN 服务端按 server.url 选择 A：配置 webKey 时登录解析该码 apiKey 的 caller key；未配置
  webKey 时用该码 apiKey 作为 Bearer 调 A 的 `/v1/magpie/usage/requests`；返回请求列表；
  welcome/config 与任何客户端推送中都不出现 server 段、webKey 或 url；全局 MAGPIE_WEB_URL 不生效。

#### Scenario: 旧扁平模板推断网关 origin
- GIVEN 旧扁平模板无 server 段，线路 `serverName` 为 `fde2e.aiweb.xin`
- WHEN 查询该授权码用量
- THEN 服务端推断 origin `https://fde2e.aiweb.xin`，用模板 apiKey 直连网关用量接口返回请求列表；
  宿主 `magpie.aiweb.xin` 线路保持全局 MAGPIE_* Web 登录 fallback。
