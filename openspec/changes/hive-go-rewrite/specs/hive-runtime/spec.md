# hive-runtime Specification

## Purpose

hive 服务端的运行形态与交付纪律：静态编译、契约等价、部署安全、可回滚。本能力域约束
「实现换语言」这件事本身——对外行为契约仍由其余各 spec 与 `openapi/hive.openapi.json` 定义。

## ADDED Requirements

### Requirement: 静态编译单二进制

hive 服务端 SHALL 以 Go 静态编译交付：`CGO_ENABLED=0` 构建、单入口多子命令
（`serve api|site|tunnel|webrtc`、`migrate`、`bootstrap-admin`、`spec`、`cli`），
运行时 MUST NOT 依赖 Node/pnpm 或任何解释器。容器镜像 MUST 基于 distroless/scratch。

#### Scenario: 无运行时依赖

- **WHEN** 在干净 Linux 主机上以容器运行 `hive serve api`
- **THEN** 服务正常监听并通过 healthz；镜像内无 node/pnpm 二进制

#### Scenario: 秘密分权不合并

- **WHEN** 检查四个进程的环境
- **THEN** 每个进程只加载自身所需秘密（api 不持有 TURN_SECRET；webrtc 不持有 AUTH_SECRET 等），
  MUST NOT 为省容器把全部秘密装进单一进程

### Requirement: 契约等价与漂移门

Go 实现 MUST 与既有对外契约等价：`openapi/hive.openapi.json` 的操作集合、参数、状态码与
错误码枚举 MUST 保持一致；操作目录 SHALL 单源（Go）并生成同一 JSON；CI MUST 保留
`spec check` 与 CLI 生成物 `generate --check` 双门；两套服务签名（`x-hive-ts/x-hive-sign`、
`x-fde2e-*`）、限流与审计 fail-closed 语义 MUST NOT 放宽。

#### Scenario: 生成物零漂移

- **WHEN** 重跑 `hive spec emit` 后 `git diff --exit-code openapi/`
- **THEN** 无差异；否则 CI 失败并列出漂移文件

#### Scenario: 审计失败即拒绝

- **WHEN** 审计写入失败（模拟 DB 错误）
- **THEN** 对应业务操作返回 5xx 且无业务副作用（fail-closed）

### Requirement: 数据兼容与单向迁移

Go 实现 SHALL 兼容既有 `db/migrations/**` 与 `schema_migrations` 语义（编号升序、单事务、幂等），
MUST NOT 执行破坏性 DDL；同一时刻 MUST 只有一个实现写库（禁双写）。

#### Scenario: 迁移幂等

- **WHEN** 对已迁移的库重复执行 `hive migrate`
- **THEN** 输出 skipped 且库结构不变

#### Scenario: 存量密码可校验

- **WHEN** 存量用户（better-auth Argon2id 哈希）在 Go 实现上登录
- **THEN** 登录成功；新设置/重置的密码以同参数写入

### Requirement: 部署不在生产机构建

生产部署 SHALL 采用「本机构建二进制 → 镜像 → save/ssh/load → 服务器 load+run」；
生产机 MUST NOT 执行镜像构建或依赖构建工具链；部署 MUST 具备内存预检、部署锁与回滚路径。

#### Scenario: 服务器零编译

- **WHEN** 执行一次发布
- **THEN** 服务器侧只出现 `docker load` 与 `compose up -d`；`docker ps` 使用预构建镜像 tag

#### Scenario: 五分钟回滚

- **WHEN** 切换后健康断言失败
- **THEN** 以上一镜像 tag `compose up -d` 恢复，5 分钟内回到旧实现且数据无损

### Requirement: 逐服务切换与对拍

每个服务 SHALL 按 strangler 顺序独立切换（webrtc → site → tunnel → api → cli）；切换前
MUST 完成契约测试与双跑对拍（同一数据库、同一请求集，响应差异为零）；上一版实现镜像
MUST 保留 ≥2 周。

#### Scenario: 对拍零差异

- **WHEN** 对同一请求集分别请求 Node 与 Go 实现
- **THEN** 状态码、错误码、关键响应字段完全一致；差异报告为空才允许切流量
