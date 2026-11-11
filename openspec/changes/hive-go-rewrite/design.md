# Design: hive-go-rewrite

> **前提（Owner 2026-11-11 两次纠偏）**：
> ①「不需要做任何迁移工作，因 hive 根本就没放出来用，直接破坏性更新全部删掉」——**greenfield**，
> 无存量数据/无兼容义务/无迁移窗口；
> ②「可以大胆重构，配合前端的优秀设计去做好后端接口的封装」——API 按**前端体验**设计
> （BFF 形态），不是把现有 44 操作逐条翻译。
> ③「要基于原始需求做技术调查，给出最优实现路径」——**生态调查先行**，能复用现成件就不自研。

## 0. 方法论：需求 → 生态 → 最小自研边界

```
① 需求重述（REQUIREMENTS.md）        —— 从 specs 提炼「产品要什么」，不看现有实现
② 生态调查（三份 SURVEY 报告）        —— AUTH / HTTP-DB-CLI / EDGE-TUNNEL-TURN
③ 决策记录（DECISION.md）            —— 每块：复用现成件 / 部分替代 / 最小自研（含触发条件）
④ API 设计（BFF，与 hive-console-ux-v2 对齐）—— 按页面与交互设计端点，不按表结构
⑤ 实现与验收                          —— 代码量 KPI + 契约测试 + 全量 E2E
```

**代码量 KPI（本 change 的核心指标）**：现状 4 个 Node 服务 14.7k 行（不含测试）。
目标：**手写 Go ≤ 6k 行**（生成代码不计），并给出「相比逐行移植节省 X%」的量化对比。
若某个自研块超过该域生态方案的 2 倍行数，回退到调查结论重选。

## 1. 目标形态（待生态调查后定稿）

```
server/                      # Go module
├─ cmd/hive/                 # 单入口多子命令（serve/api|site|tunnel|webrtc、migrate、spec、cli）
├─ internal/{config,db,auth,domain,http,worker/*,spec}/
└─ db/                       # 新基线 schema（0001 起，greenfield）
```

- 单镜像多进程或按需合并（**以生态调查结论为准**：若 site/tunnel/webrtc 可用现成件替代，
  进程数进一步下降）。
- 前端 `apps/web`：**UI 由 hive-console-ux-v2 重构，API 同步按其体验设计**。

## 2. 数据库：全新基线（无迁移包袱）

- **删除** `db/migrations/0001–0006`（better-auth 引擎表与适配痕迹）；**新增** 全新基线
  `0001_baseline.sql`，按需求重述的领域模型设计：
  - `accounts`（含 kind/parent/状态/角色/强改密标记）＋ `credentials`（密码哈希/来源/有效期）
    ＋ `sessions`（不透明令牌哈希/过期/审计字段）＋ `api_tokens`（前缀/哈希/scope/过期/最后使用）
    ＋ `invites`/`invite_redemptions` ＋ `capabilities`/`grants` ＋ `domains` ＋ `tunnels`
    ＋ `turn_leases`（配额）＋ `audit_events`。
  - 约束与索引按**查询形状**设计（控制台列表/过滤/分页 + 审计 range 查询），不为兼容让步。
- 迁移工具：生态调查结论（goose/atlas/自研 runner）；纪律不变——编号升序、幂等、单事务。
- 数据初始化：`hive bootstrap-admin` 建首个管理员（沿用现有 CLI 交互与首个管理员语义）。
- **不写任何数据迁移脚本**；生产切换时旧库直接废弃重建（Owner 已授权破坏性更新）。

## 3. API：按前端体验封装（BFF 形态）

原则：**API 是产品体验的一部分**，不是表的投影。

1. **页面即端点**：工作台要的一屏数据 → `GET /api/overview`（一次返回身份/配额/风险/最近活动），
   而不是让前端并发 6 个 CRUD。
2. **视图模型优于裸资源**：列表返回**可直接渲染**的字段（人话状态、人话摘要、相对时间、
   可复制标识），后端完成「id → 名称」「枚举 → 语义」「事件 → 摘要」的翻译；原始值放
   `technical` 子对象（前端折叠展示）。
3. **错误即产品**：统一错误体 `{code, message(人话), hint, action, technical}`；错误码枚举
   单源生成到前端类型与 CLI（禁自由字符串）。
4. **实时**：审计/通道状态/通知提供 SSE（`GET /api/events`），断线语义在协议层定义（Last-Event-ID
   或游标），前端只需订阅。
5. **一次事务一件事**：创建类操作返回「完成态 + 需要一次性展示的凭据」；危险操作在契约层要求
   显式确认参数（如 `confirm: "subdomain-label"`），由后端强校验（不依赖前端自觉）。
6. **契约单源**：spec-first（生态调查定 ogen/oapi-codegen 流程）→ 生成服务端接口/客户端/CLI 命令树，
   生成物零手改 + 漂移门；`openspec/specs/**` 同步更新为**新契约**的行为正本。

> 与 `hive-console-ux-v2` 的接口清单（overview/审计可读化/通道健康/用量/令牌分页/能力目录/SSE）
> 由本 change 发明并实现，两份 change 共享同一份契约文档（本仓 `openapi/hive.openapi.json`）。

## 4. 生态调查范围与决策门

| 域 | 调查对象（详见 `.agents/reports/hive/go-ecosystem-survey/`） | 决策门 |
|---|---|---|
| 账号/认证/授权 | 完整 IdP（Zitadel/Kratos/authentik/Casdoor…）vs Go 库（scs/argon2/…）vs 薄自研 | 能力模型/子账号/邀请/PAT/CLI PKCE/审计 fail-closed 覆盖度 + 自研行数 |
| HTTP/契约/DB/CLI | ogen vs oapi-codegen vs huma；sqlc vs ent/bun/pgx；goose/atlas；cobra/kong | 生成覆盖度 + 手写行数 + 许可/成熟度 |
| 边缘/TUNNEL/TURN | Caddy/Traefik/OpenResty/frp 内建 vs 自研；pion/turn vs coturn | 「这块还需要自研吗」：替代/部分替代/保留（含回滚） |
| 结果 | DECISION.md（一页纸决策表 + 每块的触发条件） | Owner 确认后进入实现 |

## 5. Auth 重新实现（greenfield；不再有迁移问题）

- 表与模型全新（见 §2）；密码：Argon2id（PHC 自描述，参数基线照 OWASP 档）；会话：不透明令牌
  **哈希存储**（比现状更安全）+ HttpOnly/Secure/SameSite cookie。
- 能力模型＝一等公民（`capability` 定义 + `grant` 授予/过期/来源），服务端派生有效能力集下发；
  前端走 `can(x)`。
- PAT/CLI PKCE/邀请核销（行锁 + 唯一索引 + 同事务 grants/审计）/强改密/封禁：按需求重述实现，
  **不受现有实现约束**；审计 fail-closed（业务与审计同事务）。
- 生态结论若推荐成熟 IdP（如 Zitadel/Kratos），则改为「IdP + 我们的能力层」组合；本 change
  的决策门以 AUTH 调查报告为准。

## 6. 切换方式（greenfield 下的最简路径）

- **不做双跑对拍**（无存量流量与数据）；改为：
  1. 全量契约测试 + 领域单测（真 PG）；
  2. staging（本机/隔离 compose）跑全量 E2E（web + CLI）＋ 压测基线；
  3. 生产**一次性替换**（compose 换镜像 + 新库初始化 + bootstrap admin），旧的 Node 服务与
     镜像直接删除；
  4. 回滚＝回滚 compose 到旧镜像 + 旧库（保留一周快照，仅作保险，不作业务依赖）。
- 前端同步上线（同一 change 系列）；CLI 同步发布新版本（走 fde2e-release 管线）。

## 7. 部署与资源目标

```
本机:  go build（CGO_ENABLED=0）→ 镜像（distroless）→ docker save | ssh | docker load
服务器: docker compose up -d（零编译；无 node/pnpm）
```

**进程拓扑（2026-11-11 定稿，回应 Owner「纯数据库应用占 10MB 都嫌多」）**：单一 Go 二进制、两种角色，
不再保留 3 个独立 worker 容器：

- `hive api`：HTTP API（会话/账户/令牌/审计/SSE）；
- `hive dataplane`：site 反代 + TURN + frps 隧道插件**三合一**，各服务独立监听端口，共享一个 PG 连接池；
- 约束：`GOMEMLIMIT=24MiB`、`GOGC=50`（软限触发 GC，不 OOM）；连接池 `MaxConns=4/进程`。

| 指标 | 现状 | 目标 |
|---|---|---|
| hive 常驻内存 | ≈247MB（7 容器） | **整套后端 ≤50MB**（api ≤25 + dataplane ≤25） |
| 镜像 | 4×≈400MB | 1×≈20MB |
| 冷启动 | 秒级 | <100ms |
| 生产机编译 | 是 | 否 |

**RSS 硬门（验收断言，不是口号）**：staging 全流程 E2E 后 idle 5 分钟采样，
`RSS(api) ≤ 25MiB`、`RSS(dataplane) ≤ 25MiB`、两进程合计 ≤50MiB；超门即判不达标（不以「比 Node 省」交差）。
实测依据：静态二进制 12.2MB；D2 垂直切片 idle RSS **16.3MiB**（含登录/me/登出/overview + 审计同事务）；
Node 基线对照：site 44、tunnel 46、webrtc 48、api 76 MiB，裸 Node hello 53.3MiB。Postgres 为独立进程（≈25MB），不计入本门。

## 8. 风险与缓解

| 风险 | 缓解 |
|---|---|
| 「大胆重构」导致需求漂移 | 需求重述文档 + specs 同步更新为行为正本；每域对照验收 |
| 生态选型踩坑（IdP 过重/库不成器） | 三份调查报告 + 决策表 + 触发条件；先做 2 天原型验证关键假设（spike） |
| 一次性替换放大故障半径 | staging 全量 E2E + 压测 + 旧镜像/旧库一周保险 + 发布窗口 |
| 复用现成件引入不可控依赖（许可/维护） | 决策表强制列许可与维护度；AGPL/SSPL 直接否决 |
| 进程/容器重排影响秘密分权 | 决策表单列「秘密边界」检查项 |
