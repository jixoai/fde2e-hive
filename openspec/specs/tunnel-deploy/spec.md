# tunnel-deploy Specification

## Purpose
TBD - created by archiving change tunnel-worker-service. Update Purpose after archive.

## Requirements

### Requirement: 独立生产 frps 栈

`deploy/tunnel/` SHALL 提供独立于既有 dev frps（13600/13601）的生产 frps 栈：
单独 compose 项目/容器、`subdomainHost=site.fde2e.com`、vhost HTTP 口仅
回环、控制口按需公网；frps MUST 启用 TLS 强制与 server plugin（Login/NewProxy）
做每通道令牌认证；frps MUST NOT 配置全局 `auth.token`（frp 的 auth.token 同时是
控制连接加密密钥，与 per-channel 令牌不兼容）；配置 MUST 用环境变量模板，
真实 token/秘密 MUST NOT 入库。

#### Scenario: 端口隔离

- **WHEN** 生产 frps 栈启动
- **THEN** 控制口为 13790（待登记）、vhost 口 18080 仅 127.0.0.1，且不占用/不影响
  dev frps 的 13600/13601

#### Scenario: 令牌不落库

- **WHEN** 部署配置与仓库文件被检查
- **THEN** 只有占位符/环境变量引用，没有真实 frps token 或通道令牌明文

### Requirement: 网关链路

`*.site.fde2e.com` SHALL 经 OpenResty 443 → site.worker → frps vhost（Host 透传）→
frpc → 用户本地服务；文档 MUST 给出 DNS 通配/证书（DNS-01）、防火墙、上线、回滚与
对账步骤；vhost 口 MUST NOT 直接暴露公网。

#### Scenario: 公网请求到达本地服务

- **WHEN** 用户访问已开通的 `https://<slug>-<username>.site.fde2e.com/path`
- **THEN** 请求经边缘 OpenResty、site.worker、frps、frpc 到达用户本地服务并返回其响应

#### Scenario: vhost 口不直连公网

- **WHEN** 从公网直接访问 18080
- **THEN** 连接不可达（仅回环监听）

### Requirement: frpc 客户端模板

`deploy/tunnel/frpc.template.toml` SHALL 提供可直接粘贴/生成的 frpc 配置模板：
`serverAddr/serverPort/transport.tls.enable/metadatas.channelId/
metadatas.channelToken/[[proxies]] name/type/localIP/localPort/subdomain`；
模板 MUST 说明 `subdomain` 与 `subdomainHost` 的对应关系，并且 MUST 说明 frps 不设
全局 token（认证在 metadatas）。

#### Scenario: 模板可直接使用

- **WHEN** 用户把创建响应中的 token/channelId/域名/本地端口填入模板
- **THEN** frpc 能登录生产 frps 并经 vhost 域名访问本地服务

### Requirement: omni 官方通道集成契约

design SHALL 给出 omni「官方通道」一键领取的精确 diff 建议（frpc 渲染器支持
`subdomain`/`metadatas`；setup 表单回填 serverAddr/serverPort/tls/customDomain/
channelId/channelToken）；本期 MUST NOT 修改 omni 仓；未配置通道字段时 omni 既有
customDomain/remotePort 行为 MUST 保持不变。

#### Scenario: 回填即用

- **WHEN** omni 按契约领取官方通道并保存
- **THEN** 生成的 frpc.toml 使用通道令牌与 subdomain，能通过 tunnel 全链路访问本地服务

#### Scenario: 老路径兼容

- **WHEN** 未配置官方通道字段
- **THEN** omni 仍按既有 customDomain/remotePort 渲染，行为与现状一致
