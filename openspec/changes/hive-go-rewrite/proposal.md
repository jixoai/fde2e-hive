# Proposal: hive-go-rewrite（服务端 Go 静态编译重写）

## Why

Owner 2026-11-11 裁决：「hive 理论上用 golang 开发就行，如果有需要用 Rust，就和我讲，你先出一份计划」。
现状是 4 个 Node/TS 服务（api / site-worker / tunnel-worker / webrtc-worker，源码 14.7k 行）＋
4 个 Node 运行时基线；生产机（2C，3.56GB，可用 0.70GB）上执行 `docker build` 是 2026-11-11
全局 OOM 的直接诱因。目标是用 **Go 静态编译**替换服务端实现，获得：

- 单镜像、无 Node 运行时（镜像 ~400MB → ~20MB），冷启动 <100ms；
- 常驻内存 ≈247MB → 目标 60–90MB；
- 生产机永不编译（本机构建 → save/ssh/load）；
- 客户自托管只需一个二进制（产品宇宙「开源 + 自托管」同构）；
- tunnel-worker 的 frps server plugin 协议天然是 Go（frp 本身 Go 实现）。

**语言结论：Go 足够，不需要 Rust**。触发 Rust 的条件（与 fde2e-core 共享领域逻辑、包级/线速
数据面、常驻 <10MB 硬约束）当前均不成立。

## What Changes

1. 新增 `server/`（Go module）：单入口多子命令 `hive serve api|site|tunnel|webrtc`、
   `hive migrate`、`hive bootstrap-admin`、`hive spec emit|check`、`hive cli ...`。
2. 按 strangler 顺序替换：webrtc-worker → site-worker → tunnel-worker → api → CLI。
3. **契约不变**：`openapi/hive.openapi.json`（44 操作）与 `openspec/specs/**` 是行为正本；
   Go 侧生成同一份 OpenAPI，漂移门保留并双跑一个发布周期。
4. **数据不变**：`db/migrations/0001–0006` 幂等；Go 迁移 runner 兼容 `schema_migrations`；
   只增不改、无破坏性 DDL。
5. **auth 自建**：Go 实现 session/PAT/Argon2id/邀请核销/子账号/能力/审计 fail-closed/CLI PKCE；
   现有密码哈希（PHC，Argon2id m=19456/t=2/p=1）直接兼容；会话切换一次性重登；
   PAT 若哈希算法不可复刻则一次性重发（见 design §5）。
6. **部署形态**：一镜像四进程（保留秘密分权与网络暴露面）；本机构建 + `docker save|ssh|load`。
7. **前端零改动**：web 只依赖本仓 `/api/*` 薄封装，不直连 better-auth SDK。

## Impact

- 新增 `server/**`；迁移期 `apps/api|site-worker|tunnel-worker|webrtc-worker` 保留为对照实现，
  下线后删除；`apps/web` 不变；`apps/cli` 建议随 B5 Go 化。
- 规格：新增 `hive-runtime` 能力域（静态二进制/契约等价/部署纪律/双跑回滚/秘密分权）。
- 运维：`deploy/hive/**` 改造；容器数不变或按需收敛；CI 增加 Go 构建与契约测试。
- 风险：auth 切换、frps plugin 协议细节、代理缓存语义；均以双跑对拍与保留 Node 镜像回滚缓解。
