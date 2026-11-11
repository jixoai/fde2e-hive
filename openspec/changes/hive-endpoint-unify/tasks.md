# Tasks: hive-endpoint-unify

## R. 调查与定稿（先行）

- [ ] R1 协议选型 + 带宽/吊销/自定义域名调查（`.agents/reports/hive/endpoint-research/REPORT.md`）
- [ ] R2 把调查结论回填 `design.md`：v1 协议集合、frp 带宽单位与下发方式、TURN 限速 hook、
      far-future TTL 取值、自定义域名是否 v1
- [ ] R3 OpenDesign 接入点页面设计（列表/创建向导/详情；与「应用」导航并行）
      - 验收：设计稿能映射回 shadcn 官方件；含代理/隧道两模式与五态

## D. Schema 与查询

- [ ] D1 迁移：`endpoints` 表（含 bandwidth_kbps/expires_at/upstream_path_mode/request_headers/credentials）
      + `accounts.bandwidth_limit_kbps`（默认 20480）+ TURN 分配记录；删除 `domains`/`tunnels`
- [ ] D2 sqlc 查询：分页/搜索、按 fqdn 解析、按凭据哈希取、额度聚合、吊销、last_seen
- [ ] D3 唯一索引：active fqdn 唯一；active label 唯一；账号内协议/端口约束

## A. API

- [ ] A1 `GET/POST /api/endpoints`、`GET/DELETE /api/endpoints/{id}`、`POST /api/endpoints/{id}/rotate`
- [ ] A2 校验：label 规则/保留字、upstream URL（http/https + path）、header 白名单、带宽额度、
      过期时间（NULL=永久）
- [ ] A3 一次性凭据下发（tunnel 模式）+ frpc/客户端配置渲染（按协议）
- [ ] A4 审计：`endpoint.create/revoke/rotate` 与业务同事务
- [ ] A5 `GET /api/webrtc/ice`：STUN+TURN、长有效期、带宽额度；`/api/webrtc/usage` 加带宽维度
- [ ] A6 spec emit + 漂移门；删除旧 domains/tunnels 路径

## P. 数据面

- [ ] P1 site 网关：消费 endpoints；proxy 模式 path 拼接/剥离 + header 注入（白名单、CRLF 清洗）
- [ ] P2 site 缓存：revoke/rotate 立即失效；过期按行判断
- [ ] P3 frps 插件：读 endpoints 凭据；`NewProxy.change` 下发带宽限制（单位按调查）
- [ ] P4 TURN：认证回调校验账号状态/吊销/带宽；限速 hook（按调查结论实现或登记为 v1.1）
- [ ] P5 自定义域名：v1 仅 label；自有域名（CNAME + 证书）单独立项

## W. Web

- [ ] W1 域名/通道两页合并为「接入点」列表（筛选/搜索/状态/带宽列）
- [ ] W2 创建向导：模式（代理/隧道）→ 地址（label 预览）→ 上游/目标 → 协议 → 带宽分配 → 过期
- [ ] W3 详情：地址、凭据一次性展示、客户端配置复制（含 STUN 时）、带宽/过期编辑、吊销
- [ ] W4 WebRTC 页：STUN/TURN 列表、带宽额度、凭证有效期可改
- [ ] W5 before/after 截图审计 UNCOVERED=0

## V. 验证

- [ ] V1 Go 契约/领域测试（真 PG）：额度上限、label 冲突、path 穿越、header 注入、吊销/过期
- [ ] V2 真实 frps/frpc 联调：HTTP/TCP/UDP（按 v1 协议集合）+ 带宽限速实测
- [ ] V3 浏览器 E2E：创建代理接入点 → 访问 fqdn → 上游收到 path/header；隧道接入点 → 客户端连通
- [ ] V4 带宽实测：账号 20Mbps 内分配，超额创建被拒
- [ ] V5 HTML 报告 + 公网链接

## C. 切换与清理

- [ ] C1 生产新 schema（破坏性）+ 前端同批上线；旧页面流量归零后删除路由
- [ ] C2 归档本 change；更新 specs/console-ux 与 CLI 契约
