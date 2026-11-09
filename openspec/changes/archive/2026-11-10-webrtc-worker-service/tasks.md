# Tasks: webrtc-worker-service

> 工作流：COMPACT-WORKFLOW + 子代理交叉复核（本项目禁用 Codex）。
> 规格单源＝design.md；一切产出走 openspec 验收。禁止 commit（本次任务纪律）。

## T1 · 控制面骨架与迁移

- [x] **T1.1 工作区骨架**：新增 `apps/webrtc-worker`（Node 24+TS+Hono、同 workspace、
  tsconfig/vitest/package scripts），根脚本接入 typecheck/test。
  - 验收：`pnpm --filter @fde2e-hive/webrtc-worker typecheck` 0 错；可起进程。
- [x] **T1.2 迁移 0004**：`db/migrations/0004_webrtc_worker.sql`（`turn_credentials` /
  `usage_quotas` / `webrtc_events` + 索引；无价格字段）。
  - 验收：空库 0001→0004 一次成功、重跑幂等；hive 既有测试不受影响。
- [x] **T1.3 配置与 DB 层**：env 解析（必填/范围/夹逼）、连接池、迁移 CLI、配置告警。
  - 验收：缺 `SERVICE_SECRET`/`TURN_SECRET` 拒绝启动；非法 TTL/配额回退并告警。

## T2 · 服务令牌与凭证数学

- [x] **T2.1 签名规范实现**：`X-FDE2E-Service/Timestamp/Nonce/Signature`、
  canonical string、HMAC-SHA256、常量时间比较、时间窗、nonce 重放缓存。
  - 验收：design §2.4 测试向量逐字通过；缺失/篡改/过期/重放均 401。
- [x] **T2.2 凭证铸造**：`username=expiry:sub`、`password=base64(HMAC-SHA1(
  TURN_SECRET, username))`；TTL 范围 300..86400。
  - 验收：独立 HMAC 对拍 + 冻结向量；与 coturn 真实 Allocate 对拍（T5.3）。

## T3 · 凭证签发 / ICE / 健康

- [x] **T3.1 `POST /v1/turn-credentials`**：事务化签发（行锁串行、封禁/并发/日额度、
  审计同事务 fail-closed、`429 Retry-After`）。
  - 验收：并发绕额不可行；拒绝落 `turn.credential.denied`；审计无明文。
- [x] **T3.2 `GET /v1/ice`**：匿名仅 STUN（一期形态/缓存）；签名 + account 返回 TURN；
  部分签名头 → 401 不降级。
  - 验收：匿名响应与一期逐字一致；签名路径签发入库。
- [x] **T3.3 `GET /healthz`**：DB 检查 + UDP STUN Binding 探针（可注入）；200/503 语义。
  - 验收：探针成功/超时两态；响应无 secret。

## T4 · 管理 API 与观测

- [x] **T4.1 配额读写**：`GET/PUT /v1/admin/quotas/:account`。
- [x] **T4.2 封禁/解封**：`POST /v1/admin/accounts/:account/ban|unban`（审计）。
- [x] **T4.3 用量统计**：`GET /v1/admin/usage`（聚合 + 按天 + 最近事件）、
  `GET /v1/admin/credentials`（活跃凭证，无密码）。
  - 验收：全部事件可查询；无服务令牌 401；管理动作有审计。

## T5 · coturn 数据面部署资产

- [x] **T5.1 `deploy/webrtc-worker/`**：compose（3479/udp+tcp、49310-49350/udp、
  `--use-auth-secret`、独立栈）、`.env.example`、`Dockerfile`/镜像说明、README
  （上线/防火墙/证书/PORT.md 待登记/回滚）。
  - 验收：`docker compose config` 通过；与 3478/3480 栈隔离。
- [x] **T5.2 健康探针**：容器 healthcheck 走 `turn-healthcheck` TURN 模式；
  README 给出 `STUN_ONLY=1` 与 TURN 两档本地验证命令。
- [x] **T5.3 本地真实栈验证**：起 coturn（宿主 34790→3479、relay 49310-49350）→
  签名调用 worker 取凭证 → TURN Allocate 成功且 relay 端口在段内 → 释放；
  `STUN_ONLY` 与 TURN 探针各自 PASS。
  - 验收：证据（命令输出）入报告；进程全部回收。

## T6 · OpenResty / 域名

- [x] **T6.1 `webrtc.worker.fde2e.com.conf`**：TLS（独立证书路径）、反代 15450、
  仅 `/v1/` + `/healthz`，其余 404。
- [x] **T6.2 `webrtc.fde2e.com.conf` 升级**：`/v1/ice` 反代 + worker 故障回退静态
  STUN；追加 `/v1/turn-credentials` 兼容入口；保持 `/healthz` 静态。
  - 验收：`nginx -t`（或配置静态审读）通过；回退分支保留一期形态。

## T7 · 集成契约、测试与交付

- [x] **T7.1 omni 集成契约**：design §8 精确 diff 建议（向导选项/默认值/服务端
  provider/env/存量迁移/测试项）；不改 omni 仓。
- [x] **T7.2 hive 集成契约**：account/sub 语义、迁移链、未来 `GET /api/webrtc/credentials`
  落点（另立 change）。
- [x] **T7.3 测试矩阵**：单测（签名/凭证数学/探针）+ 集成（独立库 `hive_test_webrtc`：
  签发/配额/过期/封禁/ICE/管理/健康）+ E2E（`E2E_TURN_*`）。
  - 验收：`pnpm typecheck` 0 错；`pnpm test` 全绿（原 78 项不回归）。
- [x] **T7.4 交付报告**：change 名、交付物、绿门原文、测试数、端口/进程 PID、
  待登记端口、部署/合并项（≤40 行）。
