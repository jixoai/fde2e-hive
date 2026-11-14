> **2026-11-14 盘点（见 `.agents/reports/hive/next-phase-2026-11-14/RESIDUALS.md`）**：
> Go 重写已生产运行并越过 S1–S6 规划阶段；D3 的 CLI 生成器并入 `hive-cli-go` Phase 2，
> V5/V6/V7 作为后端验证项随下一期执行；I8 SSE 明确不做。其余规划任务标记 superseded，
> 待 Owner 确认后归档。

# Tasks: hive-go-rewrite

> **前提**：greenfield（无迁移、可破坏性更新、全删重来）＋ 大胆重构 ＋ 按前端体验封装 API ＋
> 生态调查先行。前置：`ops-deploy-hardening`（生产机零编译 + 部署锁）。
> 纪律：每块先问「还需要自研吗」；代码量 KPI 手写 ≤6k 行；生成物零手改 + 漂移门；
> `openspec/specs/**` 随新契约同步更新。

## 进度日志（2026-11-11）

- D1 基线 schema（13 表，goose 内嵌，版本表 `hive_schema_migrations`）已落地。
- D2 垂直切片（登录/me/登出/overview + 审计 fail-closed + spec 漂移门）已落地。
- 会话地基：失败封闭路由策略、PAT Bearer/x-api-key 回落、CSRF 源校验、共享分页/管理员/scope 门。
- 查询层全量：71 条查询 / 16 生成文件 / 真库测试全绿（`40fb906`）。
- schema 补齐：`domains.target`（0002）、能力目录 9 组 22 项种子（0003）。
- 数据面：site 反代 + 嵌入式 TURN + frps 插件三合一 `hive-worker dataplane`
  （idle RSS **17.1MiB**；真实 frps v0.62.1 + frpc 联调通过：Login/NewProxy、vhost→frpc→上游、审计落库）。
- 内存实测：`hive serve` idle **11.7MiB** / 两次请求后 14.8MiB；api + dataplane 合计 ≈32MiB（门 ≤50MiB）。
- 部署件：`deploy/hive/Dockerfile.go` + `docker-compose.go.yml`（单镜像双进程，无 node/coturn）。
- 并行切片（独立 worktree）：认证注册 / 账号能力 / 域名通道 TURN / 令牌邀请审计设置 CLI / frps 隧道插件。
- 切换 runbook：`CUTOVER.md`。
- staging（本机真镜像，linux/amd64 distroless 10.7MB）：migrate 5 条 + bootstrap + api/site 健康 +
  healthcheck 命令 + 登录/me/能力目录/插件 readyz **9/9 通过**（docker stats 在 macOS 模拟层含 cache，
  RSS 以宿主 `ps`/生产 amd64 实测为准）。

## S. 生态调查与决策（先行，产出物是决策门）

- [ ] S1 需求重述 `REQUIREMENTS.md`：从 specs 提炼产品要什么（不看现有实现），标注「可删/可简化」
- [ ] S2 `AUTH.md`：账号/认证/授权候选对比（IdP vs 库 vs 薄自研）→ 推荐 + 触发条件
- [ ] S3 `HTTP-DB-CLI.md`：HTTP/契约/DB/迁移/CLI 栈对比 → 推荐组合 + 手写行数估计
- [ ] S4 `EDGE-TUNNEL-TURN.md`：站点网关/frp 集成/TURN 的「替代 vs 自研」结论 + 量化影响
- [ ] S5 `DECISION.md`：一页纸决策表（每块：复用/部分替代/自研 + 触发条件 + 秘密边界检查）
      - 验收：三份报告 + 决策表齐全；**Owner 确认后才进入实现**
- [ ] S6 关键假设 spike（≤2 天）：对决策中风险最高的 1–2 项做最小原型验证
      （如「OpenAPI-first 生成 + handler 实现」链路、或 pion/turn 凭证签发）
      - 验收：spike 结论回写 DECISION.md（成立/否决/换方案）

## D. 设计与契约

- [ ] D1 新基线 schema `0001_baseline.sql`（accounts/credentials/sessions/api_tokens/invites/
      capabilities/domains/tunnels/turn_leases/audit_events），约束与索引按查询形状设计
      - 验收：迁移幂等；`bootstrap-admin` 可建首个管理员；关键查询有 EXPLAIN 依据
- [ ] D2 API 契约（BFF，服务前端体验）：工作台聚合、列表视图模型（人话字段 + `technical` 子对象）、
      统一错误体、SSE 事件流、危险操作 `confirm` 参数、一次性凭据返回形态
      - 验收：契约文档与 `hive-console-ux-v2` §10 接口清单逐条对齐；错误码枚举单源
- [ ] D3 spec-first 管线：OpenAPI 单源 → 生成服务端接口/客户端/CLI 命令树；漂移门进 CI
      - 验收：重跑生成零 diff；`.text` 生成物声明「零手改」
- [ ] D4 领域模型与不变量清单（能力派生/权限矩阵/配额/审计 fail-closed/事务边界）
      - 验收：每条不变量有对应测试用例编号

## I. 实现（按域并行，边界互不重叠）

- [x] I1 平台骨架：config/slog/pgx/迁移/middleware（会话、PAT scope、限流、审计、错误映射、CORS）
- [x] I2 账号域：注册三模式、邀请核销、子账号、能力授予/回收/过期、封禁、强改密、改密
- [x] I3 会话与令牌：登录/登出/me、PAT 创建（一次性明文）/列表/吊销/校验、CLI PKCE 授权
- [x] I4 域名域：申请/释放/冷却/作用域/选项
- [x] I5 通道域：创建/吊销/选项/健康（+ frp 集成按 S4 结论）
- [x] I6 TURN 域：临时凭证签发/配额/ICE 下发（按 S4 结论：自研 vs pion/turn）
- [x] I7 审计域：写入（fail-closed，同事务）/读取（过滤/分页/人话字段）
- [ ] I8 实时：SSE `/api/events`（**本次切换不做**；控制台当前无实时订阅需求）
- [x] I9 站点网关（按 S4 结论：自研 vs Caddy/frp 内建）
- [x] I10 CLI（Go）：认证/产品命令 + 生成命令树；单二进制分发（各平台）
      - 验收：`hive auth login` PKCE 全流程；命令树与契约一致
      - 2026-11-14 关闭：由 change `hive-cli-go` 交付（PKCE 真机跑通 + 65 op 覆盖矩阵 + CI）；
        `apps/cli`（TS）退役随该 change P6 发布/V4 收口执行
- [x] I11 进程拓扑：`hive api` 与 `hive dataplane`（site+TURN+frps 插件三合一）两角色，
      `GOMEMLIMIT=24MiB`/`GOGC=50`/`MaxConns=4`；不再保留 3 个独立 worker 容器

## V. 验证

- [x] V1 契约测试：每个操作（方法/路径/参数/状态码/错误码）对真实二进制 HTTP
- [x] V2 领域单测（真 PG：testcontainers 或隔离库）：能力派生、邀请并发、配额、审计 fail-closed、
      PKCE、令牌 scope
  V3 E2E：web 全流程已完成（13 步 / 39 断言，真前端 + 真 Go；报告
  `.agents/reports/hive/go-cutover/report.html`，公网 https://local-gaubee-hive-go-cutover.fde2e.com/report.html）
  —— 移动 390 走查未做，随 P2/P3 的响应式证据登记为后续
- [ ] V4 CLI E2E：登录→令牌→产品命令→退出
      - 2026-11-14 移交：由 `hive-cli-go` P7 承接（本地全链第一轮已跑通；修复后复跑 + 生产只读链）
- [ ] V5 性能基线：单机压测（控制台读路径 p95、SSE 并发、代理吞吐）并记录
- [ ] V6 代码量核对：手写行数 vs KPI（≤6k）；超标项回看 DECISION.md
- [ ] V7 RSS 硬门：E2E 后 idle 5 分钟采样，api ≤25MiB、dataplane ≤25MiB、合计 ≤50MiB（实测脚本入库）

## C. 切换与清理

- [x] C1 staging：本机真镜像（linux/amd64 distroless）+ compose 起栈 9/9；E2E 13 步/39 断言全 PASS
      （压测与 SSE 断开重连不做：SSE 不在本次范围）
- [x] C2 生产一次性替换（2026-11-11 20:35）：旧栈停用 → 备份 DB/compose → 重建库 → migrate 5 条 →
      bootstrap hiveowner → Go 栈（api/dataplane/frps/pg）全 healthy → Web dist 切换 → 公网 8/8 200
- [x] C3 删除 Node 实现：四个 app 已删除，旧迁移/compose/Dockerfile/Node 工具链归档 `attic/hive-node/`；
      生产 4 个 Node 镜像已清理（仅余 Go 镜像）；`apps/cli`（TS）保留到 Go CLI 交付
- [x] C4 资源基线：镜像 29.2MB（Node api 866MB / worker 各 538MB）；宿主 ps 实测
      api ≈5MiB、dataplane ≈4MiB（本机原生 11.7–14.8 / 17.1MiB）；MemAvailable 由 ≈240MB 升至 ≈394MB
- [x] C5 `deploy/hive/README.md` 已标注 Go 现状；PROJECT-MAP/发布 skill 指针随主仓指针提交跟新
- [x] C6 公网 smoke 8/8 200（home/login/login/me/catalog/accounts/audit/domain options）+ HTML 报告
      + E2E-REPORTS 索引；归档留给 I8/I10 完成后再做（见「剩余」）

## 剩余（本 change 未完成，不归档）

- I8 SSE `/api/events`（控制台当前无实时订阅需求，独立 change 补齐）。
  —— 2026-11-14 收尾口径：SSE 同时承接 `hive-console-ux-v2` 的 C3（通知中心真实事件）。
- V5 压测、V6 手写行数核对、V7 RSS 硬门、移动 390 走查（V4 已移交 `hive-cli-go` P7）。
- 查询层内联 SQL 收敛（C 切片 7 条、D 切片 6 条 `TODO(sqlc)`）与登录限流。
- `apps/cli`（TS）删除：随 `hive-cli-go` P6 发布（六平台产物就绪）后执行。
