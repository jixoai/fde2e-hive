# endpoints Specification

## Purpose
TBD - created by archiving change hive-endpoint-unify. Update Purpose after archive.

## Requirements

### Requirement: 统一接入点资源

系统 SHALL 以单一「接入点（Endpoint）」资源表达用户对公网暴露服务的全部意图：地址、模式
（代理/隧道）、协议、凭据、带宽额度、过期策略。MUST NOT 要求用户先申请域名、再单独创建通道。

#### Scenario: 一次创建即可用

- **WHEN** 用户创建接入点（自定义 label、选择隧道模式、分配 5 Mbps、选择 HTTP 协议）
- **THEN** 系统在创建响应中返回地址、凭据与可复制的客户端配置；隧道凭据 MUST 加密落库，
  之后 SHALL 能经凭据接口再次查看（默认打码、点「显示」展开，每次成功查看写审计）

#### Scenario: 公网地址带账号后缀

- **WHEN** 用户 `hiveowner` 以 label `bing` 创建接入点
- **THEN** 公网地址为 `bing-hiveowner.site.fde2e.com`（`label + "-" + username + "." + siteDomain`）；
  创建向导预览、创建结果、列表与 frpc 配置使用同一地址

#### Scenario: 旧资源不再出现

- **WHEN** 用户打开控制台导航
- **THEN** 只存在「接入点」入口；`/domains`、`/tunnels` 旧路径 308 到新入口，旧 API 路径不再提供

### Requirement: 代理模式支持 PATH 与自定义请求头

代理模式 SHALL 接受一个可访问的公网 URL（http/https，可含 path），请求经 Hive 转发到该上游；
用户 SHALL 能配置路径拼接/剥离策略与一组自定义请求头。系统 MUST 拒绝路径穿越、CR/LF 注入，
并 MUST NOT 允许覆盖 `Host`、`Authorization`、`Cookie`、`X-Forwarded-*` 等敏感头。

#### Scenario: 带 path 与 header 的上游

- **WHEN** 接入点上游为 `https://api.example.com/v1`，并配置请求头 `X-Tenant: acme`
- **THEN** 访问 `https://foo.site.fde2e.com/users` 时，上游收到 `GET /v1/users` 且带 `X-Tenant: acme`；
  `Host` 由系统按上游语义重写，客户端无法注入

#### Scenario: 非法输入被拒

- **WHEN** 用户提交含 `..` 的上游 path，或自定义头里出现 `\r\n`、或试图设置 `Authorization`
- **THEN** 请求被 400 拒绝并给字段级原因；不创建接入点

### Requirement: 隧道模式与协议

隧道模式 SHALL 提供一组经过选型的「高性能、无副作用、安全」转发协议（HTTP/WS、TCP、UDP 等，
最终集合以设计决策表为准），并要求客户端凭据认证。系统 MUST NOT 对隧道流量做内容改写或注入。

#### Scenario: 本地服务暴露

- **WHEN** 用户创建 TCP 隧道接入点并按其配置启动客户端
- **THEN** 公网地址的 TCP 连接被转发到用户本地目标；断开/过期/吊销后连接被拒

#### Scenario: 客户端口径

- **WHEN** 用户在列表或详情查看隧道接入点
- **THEN** 客户端显示为「FRPC」；`protocol`（http/https/tcp）只作为 frp 代理类型展示，
  MUST NOT 被当成客户端类型或协议误标

### Requirement: 带宽额度与分配

每个账号 SHALL 有默认 20 Mbps 的接入带宽上限，用户 SHALL 能在自己的接入点与 TURN 凭据之间
分配额度。带宽分配 SHALL 支持两种模式：

- **固定（fixed）**：从账号额度中预留一段带宽，接入点的生效带宽等于预留值，不随其它接入点变化；
- **弹性（elastic）**：不占固定额度，从「总额度 − TURN 预留 − 固定预留」的共享池里按权重
  （1–100）分配当前份额：`份额 = 池 × 权重 ÷ 生效弹性权重之和`。

系统 MUST 在创建/修改时校验固定预留之和不超过可用额度，超额 MUST 拒绝并给出剩余额度。
带宽是系统对本服务的唯一计量性限制；MUST NOT 另设按时间或并发的 TURN 签发门槛。

#### Scenario: 超额被拒

- **WHEN** 账号上限 20 Mbps，已固定分配 18 Mbps，用户再创建 5 Mbps 固定接入点
- **THEN** 请求被 409 拒绝，提示「剩余 2 Mbps」；不产生半成品资源

#### Scenario: 固定与弹性并存

- **WHEN** 账号池扣除 TURN 预留与固定预留后共享池为 9 Mbps，两条弹性接入点权重为 1 与 3
- **THEN** 两者生效带宽分别为 2.25 Mbps 与 6.75 Mbps；份额随其它弹性接入点增减而重新计算，
  数据面在 frpc 重连后按新份额生效

#### Scenario: 用户自行调配

- **WHEN** 用户把一个接入点从 10 Mbps 改为 4 Mbps
- **THEN** 释放的额度立即可用于创建/调整其它资源；数据面在下次连接建立时按新额度生效

### Requirement: 过期默认永久且可改，吊销立即生效

接入点与 TURN 凭据 SHALL 默认不过期（`expires_at = NULL`），用户 MAY 设置任意未来过期时间。
吊销 MUST 立即生效：路由缓存失效、新连接拒绝、TURN 认证拒绝；已建立连接按协议在下次握手/
分配时被拒。

#### Scenario: 永久接入点

- **WHEN** 用户创建接入点且不填过期时间
- **THEN** 详情显示「永不过期」；一个月后仍可用

#### Scenario: 吊销立即生效

- **WHEN** 用户吊销一个正在使用的接入点
- **THEN** 1 秒内新的公网请求不再到达上游；审计记录吊销者与时间

### Requirement: TURN/ICE 默认长期有效并返回 STUN

`/api/webrtc/ice` SHALL 返回 STUN 与 TURN 两类服务器、凭据、有效期与带宽配额信息；凭据默认
不含 1 小时限制（默认长有效期、用户可改）。可复制配置 MUST 同时包含 STUN URL。配额 SHALL
只包含带宽维度，MUST NOT 引入 24 小时签发次数或并发连接数限制。

#### Scenario: 复制配置含 STUN

- **WHEN** 用户在 WebRTC 页点「复制配置」
- **THEN** 剪贴板内容包含至少一条 `stun:` 与一条 `turn:`（含 transport），以及用户名/凭据与过期说明

#### Scenario: 默认不因一小时失效

- **WHEN** 用户领取凭证后不做任何修改
- **THEN** 页面不显示「1 小时后过期」；凭证在默认有效期内可持续使用

#### Scenario: 只有带宽限制

- **WHEN** 用户查看或领取 TURN 凭证
- **THEN** 页面与 `/api/webrtc/ice` 的 quota 只呈现带宽账号额度/已用/可用；不存在 24 小时签发
  额度或并发连接额度，也不会因此拒绝签发

### Requirement: 地址自定义

v1 SHALL 允许用户自定义 `site.fde2e.com` 下的子域 label（规则校验、保留字、全局唯一），
并 MUST 在创建前给出可用性反馈。完整自有域名（CNAME + 自动证书）列入 v2，不在 v1 承诺。

#### Scenario: label 冲突

- **WHEN** 用户输入已被占用的 label
- **THEN** 创建向导即时提示不可用并建议替代；提交时服务端以唯一索引兜底拒绝
