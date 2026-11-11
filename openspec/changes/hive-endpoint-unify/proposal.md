# Proposal: hive-endpoint-unify

## Why

Hive 的「域名」与「通道」现在是两个资源、两套流程、两种心智：

- 域名只能从预设 `serviceSlug` 里选，fqdn 由 `<serviceSlug>-<username>.site.fde2e.com` 派生，
  用户无法自定义地址；upstream 模式只有一个裸 target，不支持 PATH 与自定义 HEADERS。
- 通道是另一条流程（frps + 每通道 token），默认 30 天过期、默认 5 个上限，与域名互不感知。
- WebRTC 凭证默认 1 小时 TTL、无带宽模型——与「给了通道就该给全，只限制带宽」的产品意图相反。

结果是：用户看不懂「域名」拿来做什么，也不知道怎样把自己的本地 omni 暴露到公网——这与
「域名服务=自定义穿透入口」的初衷偏离。

## What Changes

1. **合并为「接入点 Endpoint」**：一个资源同时拥有地址（子域/自有域名）、模式、协议、凭据、
   带宽额度与过期策略；域名与通道两页合并为一页。
2. **两种模式**：
   - `proxy`：上游是一个可访问的公网 URL，支持 PATH 前缀/剥离与自定义请求头白名单；
   - `tunnel`：用户运行客户端，把本地服务经 Hive 数据面暴露；协议集合见调查结论
     （候选：HTTP/WS、TCP、UDP、QUIC；v1 范围由 `design.md` 决策表拍板）。
3. **带宽是唯一硬限制**：账号默认 **20 Mbps** 上限，用户在自己的接入点/凭据之间分配；
   超额拒绝新分配（不静默降速）。
4. **过期默认不过期**：接入点与 TURN 凭证默认长期有效、用户可改；安全由「可吊销 + 账号状态
   实时校验 + 带宽额度」承担，而不是短 TTL。
5. **TURN/ICE**：凭证不再默认 1 小时（默认长有效期、可改）；`/api/webrtc/ice` 同时返回
   STUN 与 TURN 服务器；可复制配置包含两者。
6. **地址自定义**：v1 支持用户自定义子域 label（`<label>.site.fde2e.com`，校验/保留字/唯一）；
   完整自有域名（CNAME + 按需证书）列入 v2，可行性由调查结论确认。
7. **数据面收敛**：site 网关直接消费 Endpoint 行（1s 缓存），frps 插件按接入点校验凭据与
   带宽；旧 `domains`/`tunnels` 表破坏性重建（生产刚切换到 Go，数据可丢弃）。

## Impact

- 后端：schema（`endpoints` 取代 `domains`+`tunnels`；带宽额度/分配；TURN 租赁），
  API（`/api/endpoints*`、`/api/webrtc/ice` 变更），数据面（site/frps/TURN）。
- 前端：域名/通道两页合并为接入点列表 + 创建向导；WebRTC 页显示 STUN/TURN 与带宽分配。
- CLI：`hive endpoints ...`（Go CLI change 同步）。
- 规格：新增 `endpoints` capability；`console-ux` 的「域名/通道」页面要求被替换。

## Non-Goals

- 计价/结算（价格永在合同层）。
- v1 不做多地域数据面与按流量计费。
- 不保留旧 `/api/domains`、`/api/tunnels` 兼容层（破坏性更新，前端同批上线）。
