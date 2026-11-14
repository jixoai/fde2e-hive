# Tasks: hive-endpoint-unify

## R. 调查与定稿（先行）

- [x] R1 协议选型 + 带宽/吊销/自定义域名调查（`.agents/reports/hive/endpoint-research/REPORT.md`）
- [x] R2 回填：v1=proxy+frp HTTP/TCP(+QUIC transport)，UDP v1.1；frp 带宽 bytes/s + server 模式；TURN 账号共享令牌桶；far-future 2100；自有域名 v2
- [x] R3 OpenDesign 接入点页面设计（列表/创建向导/详情；与「应用」导航并行）
      - 验收：设计稿能映射回 shadcn 官方件；含代理/隧道两模式与五态
      - 2026-11-14 关闭：页面已由 endpoint UI v2 交付并在产（列表/创建向导/详情 + 边界加固 W7）；
        OpenDesign 形式化设计稿未单独立档，以在产实现 + shadcn 收编纪律为准

## D. Schema 与查询

- [x] D1 迁移：`endpoints` 表（含 bandwidth_kbps/expires_at/upstream_path_mode/request_headers/credentials）
      + `accounts.bandwidth_kbps`（默认 20480）+ TURN 凭据表；删除 `domains`/`tunnels`（0004，Wave1 d8b0e6b）
- [x] D2 sqlc 查询：分页/搜索、按 fqdn 解析、按凭据哈希取、额度聚合、吊销、last_seen（Wave1）
- [x] D3 唯一索引：active fqdn 唯一；active label 唯一；账号内协议/端口约束（Wave1）

## A. API

- [x] A1 `GET/POST /api/endpoints`、`GET/PATCH/DELETE /api/endpoints/{id}`、`revoke|release|rotate-token`、
      `GET/PUT /api/endpoints/bandwidth`、`GET /api/endpoints/options`（9 路径，Wave1 d8b0e6b）
- [x] A2 校验：label 规则/保留字、upstream URL（http/https + path）、header 白名单、带宽额度、
      过期时间（NULL=永久）（Wave1）
- [x] A3 凭据下发（tunnel 模式）+ frpc/客户端配置渲染（按协议）；创建响应即返回，密文加密落库后
      可经 `GET /api/endpoints/{id}/credentials` 受控回显（0012 迁移；AAD 命名空间隔离；每次查看审计；
      旧行 409 E_CREDENTIAL_NOT_REVEALABLE 引导轮换）
- [x] A4 审计：`endpoint.create/revoke/rotate` 与业务同事务（Wave1）
- [x] A5 `GET /api/webrtc/ice`：STUN+TURN、长有效期（2100）、带宽额度；`/api/webrtc/usage` 带宽维度
      （2026-11-13：移除 24h 签发次数与并发额度，quota 仅带宽；STUN 默认与 TURN 同端口 3479）
- [x] A6 spec emit + 漂移门；删除旧 domains/tunnels 路径（Wave1：35 路径，spec check OK）

## P. 数据面

- [x] P1 site 网关：消费 endpoints；proxy 模式 path 拼接/剥离 + header 注入（白名单、CRLF 清洗）（Wave1）
- [x] P2 site 缓存：路由 1s；吊销/过期按行判断（Wave1）
- [x] P3 frps 插件：读 endpoints 凭据；`NewProxy.change` 下发带宽限制（bytes/s + server 模式）（Wave1b）
      真实 frps/frpc 实测：800kbps 限速 1MiB≈9.5s；客户端覆写 client 模式无效；吊销经 Ping/NewWorkConn 生效
- [x] P4 TURN：认证回调校验账号状态/吊销/带宽；每账号共享令牌桶；吊销关存量 allocation（Wave1b）
      正缓存 30s / 负缓存 10s / 5s 巡检；UDP 丢包、TCP 背压；`POST /api/webrtc/credentials/revoke` 自助吊销
- [ ] P5 自定义域名：v1 仅 label；自有域名（CNAME + 证书）单独立项
      - 2026-11-14 下一期：列入 `next-phase-2026-11-14` 待 Owner 拍板（可并入
        skills-source-subscription 或单列），不阻塞本 change 归档
- [x] P6 **P0 前置**：site 网关 SSRF/路径穿越/WS 超时修复已上线（hive main `2135cc2`，仅 dataplane）。
      生产实测：内网 target → 403、`%2e%2e` → 400、释放后 → 404、正常公网 target → 200；
      2026-11-11 已补 OpenResty `site.fde2e.com` vhost：Upgrade/Connection 头 + 读写 3600s（nginx -t + reload，公网 404/200 回归）
- [x] P7 TURN relay 端口扩到 200（49310–49510）并同步防火墙/PORT.md
      - 2026-11-14 完成：防火墙放行 49310–49510/udp，生产 `.env` 置 `TURN_RELAY_MAX_PORT=49510`；
        连续 60 次 Allocate 实测分布 49312–49507（旧上限 49350 已被越过），PORT.md 同步扩段
- [x] P8 TCP 隧道生产启用（2026-11-14）：防火墙放行 20000–20999/tcp，`TUNNEL_TCP_ENABLED=true`；
      宿主入口**不逐端口 docker publish**（1201 端口会在小内存 SWAS 起上千 userland-proxy 进程，
      实证内存打满/load 29），改为 iptables DNAT 直转 frps 容器 IP；
      `tcp-dnat.sh` + `fde2e-hive-tcp-dnat.service`（oneshot，`After=docker.service`）开机自愈，
      `deploy-go.sh` 部署时同步并 restart；实测删规则→重启 unit 恢复、连跑 3 次仍各 1 条（幂等）；
      真实 frpc TCP 全链：创建 → 公网 `tunnel.fde2e.com:20000` echo 收发 → 吊销后连接 reset + frpc「通道已停用」

## W. Web

- [x] W1 域名/通道两页合并为「接入点」列表（筛选/搜索/状态/带宽列）（76652a5）
- [x] W2 创建向导：模式（代理/隧道）→ 地址（label 预览）→ 上游/目标 → 协议 → 带宽分配 → 过期
- [x] W3 详情：地址、凭据一次性展示、客户端配置复制、带宽/过期编辑、吊销
- [x] W4 WebRTC 页：STUN/TURN（同端口）、带宽预留、长期凭证文案；短 TTL 兼容展示（2138514）
- [x] W5 before/after 截图审计 UNCOVERED=0（endpoint-web 51 步 / visual-defects 44 步 / 生产 E2E）
- [x] W6 Owner 修正 v2（2026-11-13，main `3216631`；视觉复核修正 `47ab63d`）：凭据默认打码可再查看、
      FQDN 预览/列表统一 label+账号后缀、客户端列 FRPC、固定/弹性带宽选择器与池条、TURN 去签发/并发额度文案；
      独立视觉复核（生产 6.0/10）暴露的桌面截图样式未就绪、FQDN 断行、配置块裁切、标签重名已修复并重拍；
      单测 498/498、typecheck/build/lint/contrast 全绿；报告 `endpoint-ui-v2` + `endpoint-v2-prod-e2e`
- [x] W7 组件边界加固（2026-11-13，`6f26b7d`/`dc8f92e`）：创建/轮换成功弹窗限高滚动（长令牌行不再把
      Dialog 撑出视口）、Sheet 宽度契约恢复 480/576（同 modifier 覆盖 tailwind-merge 基础类）、Textarea
      限高内部滚动、64 字符 header 名截断、31 字符 label 确认框换行、长账号后缀 addon 截断、带宽输入
      失焦归位、TURN 预留超限不再静默钳制、轮换后旧 payload 立即作废、编辑页重名 header 与创建同校验、
      代理成功弹窗弹性带宽不再显示 0 kbps；边界压力矩阵 18 张（长文本/50 条/20 proxies/零份额）
      overflowX=0、无出屏按钮；报告 `endpoint-ui-v2` §6
      追加（`go-202611140057`）：31 字符 label 曾在 1024 把表格撑出 169px 横向滚动——label/目标统一
      `max-w-32 xl:max-w-56` 截断 + title，1024/1440 表格 overflow 归零，390 仍走卡片列表

## V. 验证

- [x] V1 Go 契约/领域测试（真 PG）：额度上限、label 冲突、path 穿越、header 注入、吊销/过期（全绿）
- [x] V2 真实 frps/frpc 联调：HTTP/TCP + 带宽限速实测（800kbps≈110KB/s，client 覆写无效；TCP echo 20001）
- [x] V3 浏览器/生产 E2E：创建代理接入点 → 公网 fqdn 200 → 上游收到 `/anything/headers` 与 `x-hive-probe`；
      隧道创建/一次性凭据/停用 404；真实 frpc HTTP/TCP 在 Wave1b 本地联调通过（生产隧道客户端待实际用户接入）
- [x] V4 带宽实测：账号 20Mbps 内分配，16000kbps 超额创建返回 409 E_BANDWIDTH_EXHAUSTED（生产）
- [x] V5 HTML 报告 + 公网链接：`https://alpha-hive-prod-e2e.fde2e.com/`（17 步，PASS 17 / FAIL 1 首版部署坑已修复）
- [x] V6 生产 v2 验收（2026-11-13，镜像 `go-202611131804`）：迁移 0012/0013；`bing/qaq` → `*-hiveowner`；
      新代理公网 200、旧地址 404；凭据回显 200 且审计 `endpoint.credentials.reveal` 累计 4；
      弹性 1:3 权重实测 2250/6750 kbps、删除后额度回收；TURN expiresAt=2100 且 quota 仅带宽。
      补充（同日）：真实 frpc 0.71.0 生产隧道端到端（公网 200 → 吊销后 404 + frpc「通道已停用」）；
      浏览器点按「查看令牌与配置 → 显示」得 43 字符令牌与 522 字节配置（值未入库）；代理路径拼接/剥离
      与 `x-hive-probe` 头经 `httpbingo.org` 实测（Host 重写、调用方头透传）。
      报告：`https://local-gaubee-hive-endpoint-prod-e2e.fde2e.com/report.html`（24 PASS）

## C. 切换与清理

- [x] C1 生产新 schema（0004/0005，2026-11-13 增至 0012/0013，schema 13）+ 前端同批上线；
      旧域名/通道页与路由已删除（`/domains`、`/tunnels` 302 到 `/endpoints`）
- [x] C2 归档本 change（2026-11-14 执行；specs/endpoints 增量随归档并入正本）；
      更新 specs/console-ux 与 CLI 契约已由 design 期/后续 change 覆盖
