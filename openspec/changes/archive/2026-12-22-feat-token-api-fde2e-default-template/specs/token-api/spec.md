## MODIFIED Requirements

### Requirement: 配置模板参数化

Hive SHALL 提供账号级 Token API 配置模板 CRUD；模板 body MUST 为 JSON object，服务端
MUST 自动识别 body 中全部 `{{name}}` 占位符并形成参数字段列表（含 label/secret 元数据）。
应用模板到授权码或成员 access 时 MUST 要求每个参数字段非空，否则整体拒绝且不写入任何
目标；替换后 MUST 不存在未解析占位符。模板 `routes[*].kind` MUST 仅允许空、
`direct`/`proxy`/`relay`/`service`；`service` 表示经服务方 HTTPS（ALPN HTTP/1.1）直连
线路，作为 IP 直连等主线路不可用时的兜底（仅当所有非 service 线路均不可用时选用）。
默认模板 MUST 提供 FDE2E 双线路：`fde2e-ip-direct`（`154.81.12.236:28444`，
`kind:"direct"`，`serverName:"fde2e.aiweb.xin"`）与 `fde2e-service-direct`
（`fde2e.aiweb.xin:443`，`kind:"service"`，`serverName:"fde2e.aiweb.xin"`）；同时 MUST
保留 Magpie 旧双线路预设（`ip-direct` `154.81.12.236:28444`/`serverName:"magpie.aiweb.xin"`
与 `service-direct` `magpie.aiweb.xin:443`/`serverName:"magpie.aiweb.xin"`）供选择创建，
默认新建模板预填 FDE2E 预设。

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

#### Scenario: 双线路模板与 service 兜底校验
- GIVEN 管理员提交含 `kind:"service"` 线路的模板或打开默认模板
- WHEN 保存模板 / 解析配置
- THEN `service` kind 通过校验（其它未支持 kind 返回 400），默认模板同时包含
  `fde2e-ip-direct`（154.81.12.236:28444，serverName fde2e.aiweb.xin）与
  `fde2e-service-direct`（fde2e.aiweb.xin:443）；另有保留的 Magpie 旧预设（`ip-direct`
  154.81.12.236:28444 + `service-direct` magpie.aiweb.xin:443）。客户端内核优先使用主线路，
  所有主线路失败时回退到 service 直连线路。
