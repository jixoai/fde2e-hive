# tunnels Specification

## Purpose

以单一「隧道（Tunnel）」资源表达用户把本机或线上服务暴露到公网的完整意图：地址、形态
（HTTP 隧道/代理 或 客户端隧道）、协议、凭据、带宽额度与生命周期；并提供一条命令完成
端口转发的 CLI 直连路径（参考 Cloudflare Tunnel 的用户心智）。

## ADDED Requirements

### Requirement: 统一隧道资源与命名

系统 SHALL 以单一「隧道（Tunnel）」资源表达用户对公网暴露服务的全部意图：地址、形态
（HTTP 隧道/代理、客户端隧道）、协议、凭据、带宽额度、过期策略。用户面与机器面 MUST 使用
同一词汇：API 路径 `/api/tunnels`、operationId `tunnels-*`、CLI `hive tunnels ...`、
控制台路由 `/tunnels`、能力/令牌作用域 `tunnels:*`。系统 MUST NOT 在同一交付内同时保留
「接入点 / endpoint / tunnels」并行的第二套对外命名（Alpha 零兼容）。

客户端隧道 MUST 由官方 frp 协议在服务端 frps v0.62.x 终结；系统 MUST NOT 对隧道流量做内容
改写或注入。

#### Scenario: 一次创建即可用

- **WHEN** 用户创建隧道（自定义 label、选择客户端隧道、分配 5 Mbps、选择 HTTP 协议）
- **THEN** 创建响应 SHALL 返回地址、凭据与可复制的客户端配置；隧道令牌 MUST 加密落库，
  之后 SHALL 能经 `GET /api/tunnels/{id}/credentials` 再次查看（默认打码、每次成功查看写审计）

#### Scenario: 命名一次到底

- **WHEN** 用户查看 API 文档、CLI 帮助、控制台导航或审计事件
- **THEN** 均使用「隧道 / tunnel / tunnels」；`/api/endpoints`、`hive endpoints`、`/endpoints`
  与「接入点」文案不再存在

#### Scenario: 公网地址带账号后缀

- **WHEN** 用户 `hiveowner` 以 label `bing` 创建隧道
- **THEN** 公网地址为 `bing-hiveowner.site.fde2e.com`（`label + "-" + username + "." + siteDomain`）；
  创建向导预览、创建结果、列表与 frpc 配置使用同一地址

### Requirement: 两种隧道形态的呈现区分

隧道 SHALL 明确区分两种形态：**HTTP 隧道（代理）**——Hive 直接把公网请求转发到用户填写的
上游 http(s) 地址，没有客户端；**客户端隧道**——用户本机通过 frp 客户端主动连接 Hive。
列表与详情 MUST 以形态/客户端（FRPC）呈现，MUST NOT 把 `protocol`（http/https/tcp，仅 frp
代理类型）当作客户端类型。

#### Scenario: 无客户端形态

- **WHEN** 用户查看一条代理形态的隧道
- **THEN** 界面显示「HTTP 隧道」并说明「无客户端，Hive 直接转发」，不提示安装 frpc

#### Scenario: 客户端形态

- **WHEN** 用户查看一条客户端隧道
- **THEN** 界面显示客户端「FRPC」，并提供连接命令与 frpc 备用配置两条路径

### Requirement: 一条命令完成端口转发

`hive tunnels connect <id>` SHALL 在 CLI 进程内启动官方 frp 客户端完成端口转发，用户 MUST NOT
需要另行安装或运行外部 frpc。命令 SHALL：

- 从 `GET /api/tunnels/{id}/credentials` 获取令牌与 frpc 配置，MUST NOT 把令牌打印到
  stdout/stderr，MUST NOT 写入临时文件（显式 `--config-out` 的 frpc 备用路径除外，且 0600）；
- 支持 `--local-host` / `--local-port` 覆盖本机目标（默认使用隧道登记的目标）；
- 运行到用户 Ctrl-C 为止，并 SHALL 打印公网地址与连接状态；
- 断线 SHALL 自动重连并给出状态变化提示；令牌轮换、隧道停用/过期、账号停用、目标不可达
  时 MUST 给出可执行的人话错误（含下一步命令），MUST NOT 只回显原始协议错误。

#### Scenario: 一条命令连通

- **WHEN** 用户运行 `hive tunnels connect <id>`
- **THEN** CLI 打印公网地址，随后本机目标端口即可经公网访问；Ctrl-C 断开并正常退出（退出码 0）

#### Scenario: 代理形态不适用

- **WHEN** 用户对 HTTP 隧道（代理形态）运行 `connect`
- **THEN** 命令拒绝并说明「HTTP 隧道没有客户端」，给查看上游的下一步，不发起 frp 连接

#### Scenario: 令牌失效与停用

- **WHEN** 隧道令牌已被轮换，或隧道已被停用/过期
- **THEN** 命令以人话说明原因并给出修复命令（重新取凭据 / 恢复或新建隧道），退出码非 0

#### Scenario: 目标未监听

- **WHEN** 本机目标端口没有服务在监听
- **THEN** 命令提示目标不可达并建议用 `--local-port` 覆盖或先启动服务

### Requirement: 隧道列表与详情（控制台）

控制台 SHALL 提供 `/tunnels` 页面：列表（名称/地址/形态/客户端/带宽/到期/状态/操作）、
状态与形态筛选、搜索；详情 MUST 展示公网地址、目标、带宽分配、连接信息，并提供
**复制连接命令**（`hive tunnels connect <id>`，不含令牌）与 **frpc 备用**说明。
页面 MUST 覆盖加载、空、错误、权限不足与成功五态，并在 390 与 1280 宽度可用。

#### Scenario: 复制连接命令不含令牌

- **WHEN** 用户点击「复制连接命令」
- **THEN** 剪贴板内容为 `hive tunnels connect <id>`，不含令牌或凭据

#### Scenario: 空态引导

- **WHEN** 当前作用域没有隧道
- **THEN** 呈现空态说明「隧道把本机端口或线上服务接到公网」并提供创建入口

#### Scenario: 权限不足

- **WHEN** 请求返回 403
- **THEN** 就地展示权限说明，不渲染创建主操作，也不出现无限骨架

### Requirement: 带宽额度与分配

每个账号 SHALL 有默认 20 Mbps 的隧道带宽上限，用户 SHALL 能在自己的隧道与 TURN 凭据之间
分配额度。带宽分配 SHALL 支持两种模式：固定（fixed，预留额度、生效带宽等于预留值）与
弹性（elastic，不占固定额度，按权重共享「总额度 − TURN 预留 − 固定预留」的剩余池：
`份额 = 池 × 权重 ÷ 生效弹性权重之和`）。系统 MUST 在创建/修改时校验固定预留之和不超过
可用额度，超额 MUST 拒绝并给出剩余额度；带宽是本服务的唯一计量性限制。

#### Scenario: 超额被拒

- **WHEN** 账号上限 20 Mbps，已固定分配 18 Mbps，用户再创建 5 Mbps 固定隧道
- **THEN** 请求被 409 拒绝，提示「剩余 2 Mbps」；不产生半成品资源

#### Scenario: 固定与弹性并存

- **WHEN** 共享池为 9 Mbps，两条弹性隧道权重为 1 与 3
- **THEN** 两者生效带宽分别为 2.25 Mbps 与 6.75 Mbps；份额随其它弹性隧道增减而重算，
  数据面在客户端重连后按新份额生效

### Requirement: 过期默认永久且可改，吊销立即生效

隧道 SHALL 默认不过期（`expires_at = NULL`），用户 MAY 设置任意未来过期时间。吊销 MUST
立即生效：路由缓存失效、新连接拒绝、新登录拒绝；已建立连接按 frp 协议在下次心跳/新数据
连接时被拒。凭据读取本身不因停用失效，但成功读取仍写审计。

#### Scenario: 永久隧道

- **WHEN** 用户创建隧道且不填过期时间
- **THEN** 详情显示「永不过期」；一个月后仍可用

#### Scenario: 吊销立即生效

- **WHEN** 用户吊销一条正在使用的隧道
- **THEN** 既有客户端在心跳窗口内被断开并拒绝重登；审计记录吊销者与时间

### Requirement: 委托代理（HTTP 隧道）的路径与请求头

HTTP 隧道（代理形态）SHALL 接受一个可访问的公网 URL（http/https，可含 path），请求经 Hive
转发到该上游；用户 SHALL 能配置路径拼接/剥离策略与一组自定义请求头。系统 MUST 拒绝路径
穿越、CR/LF 注入，并 MUST NOT 允许覆盖 `Host`、`Authorization`、`Cookie`、`X-Forwarded-*`
等敏感头。

#### Scenario: 带 path 与 header 的上游

- **WHEN** 隧道上游为 `https://api.example.com/v1`，并配置请求头 `X-Tenant: acme`
- **THEN** 访问 `https://foo.site.fde2e.com/users` 时，上游收到 `GET /v1/users` 且带 `X-Tenant: acme`

#### Scenario: 非法输入被拒

- **WHEN** 用户提交含 `..` 的上游 path，或自定义头里出现 `\r\n`、或试图设置 `Authorization`
- **THEN** 请求被 400 拒绝并给字段级原因；不创建隧道

### Requirement: 地址自定义

v1 SHALL 允许用户自定义 `site.fde2e.com` 下的子域 label（规则校验、保留字、全局唯一），
并 MUST 在创建前给出可用性反馈。完整自有域名（CNAME + 自动证书）列入 v2。

#### Scenario: label 冲突

- **WHEN** 用户输入已被占用的 label
- **THEN** 创建向导即时提示不可用并建议替代；提交时服务端以唯一索引兜底拒绝
