# hive-runtime Specification

## Purpose

hive 服务端的运行形态与交付纪律：**greenfield 重写**（无存量迁移义务）、静态编译、
按前端体验封装的契约、部署安全与可回滚。对外行为由新契约（OpenAPI 单源）与
`openspec/specs/**` 定义。

## ADDED Requirements

### Requirement: 静态编译单二进制

hive 服务端 SHALL 以 Go 静态编译交付：`CGO_ENABLED=0`、单入口多子命令
（`serve …`、`migrate`、`bootstrap-admin`、`spec`、`cli`），运行时 MUST NOT 依赖
Node/pnpm 或任何解释器；容器镜像 MUST 基于 distroless/scratch。

#### Scenario: 无运行时依赖

- **WHEN** 在干净 Linux 主机以容器运行服务
- **THEN** 服务正常监听并通过 healthz；镜像内无 node/pnpm

#### Scenario: 秘密分权不合并

- **WHEN** 检查各进程环境
- **THEN** 每个进程只加载自身所需秘密；MUST NOT 为省容器把全部秘密装进单一进程

### Requirement: 需求先行的生态复用决策

实现前 MUST 完成生态调查与决策记录：每块（账号/HTTP/DB/CLI/边缘/隧道/TURN）SHALL 在
「复用现成件 / 部分替代 / 最小自研」中给出结论、理由与触发条件；手写 Go 代码量
SHALL 满足 KPI（≤6k 行，生成代码不计）并有量化对比；MUST NOT 逐行移植既有 TS 实现。

#### Scenario: 决策先于实现

- **WHEN** 开始任一域的实现
- **THEN** 决策记录中该域有明确结论与理由；缺失则不得开工

#### Scenario: 代码量可核对

- **WHEN** 实现完成
- **THEN** 统计手写行数并与 KPI 对比；超标项有回看记录

### Requirement: 全新基线数据模型

数据库 SHALL 采用全新基线 schema（greenfield），MUST NOT 保留 better-auth 引擎表或
为兼容旧实现让路；迁移 SHALL 编号升序、幂等、单事务；同一时刻只有一个实现写库。

#### Scenario: 无迁移脚本

- **WHEN** 检索仓库
- **THEN** 不存在「从旧 schema 迁移到新 schema」的数据迁移脚本；新库由基线迁移直接建立

### Requirement: 按前端体验封装的契约

API SHALL 以使用它的界面/CLI 体验为中心设计：页面级聚合端点、可直接渲染的视图模型
（人话字段 + `technical` 子对象）、统一错误体（含人话消息与可执行动作）、SSE 事件流、
危险操作的显式确认参数、一次性凭据的返回形态。契约 SHALL 单源生成（服务端接口/客户端/
CLI 命令树）并有漂移门；MUST NOT 让前端并发多请求自行拼装页面首屏数据。

#### Scenario: 首屏一次取数

- **WHEN** 工作台页面加载
- **THEN** 首屏所需身份/配额/风险/近期活动由单个聚合端点返回

#### Scenario: 错误可执行

- **WHEN** 任一操作失败
- **THEN** 响应错误体包含人话消息与建议动作（重试/申请能力/联系管理员等），
  原始错误码在 `technical` 中

### Requirement: 审计 fail-closed 与危险操作强校验

业务写操作与其审计事件 MUST 同事务：审计写入失败 MUST 使业务操作失败（5xx）且无副作用；
不可逆操作 MUST 在契约层要求显式确认参数并由服务端校验（MUST NOT 依赖前端自觉）。

#### Scenario: 审计失败即拒绝

- **WHEN** 模拟审计写入失败
- **THEN** 业务操作返回 5xx 且数据无变化

#### Scenario: 缺确认参数被拒

- **WHEN** 以缺失/错误的 `confirm` 调用不可逆操作
- **THEN** 返回 4xx 且无副作用

### Requirement: 部署不在生产机构建

生产部署 SHALL 采用「本机构建二进制 → 镜像 → save/ssh/load → 服务器 load+run」；
生产机 MUST NOT 执行镜像构建；发布 MUST 具备内存预检、部署锁与回滚路径。

#### Scenario: 服务器零编译

- **WHEN** 执行一次发布
- **THEN** 服务器侧只有 `docker load` 与 `compose up -d`

#### Scenario: 可回滚

- **WHEN** 切换后健康断言失败
- **THEN** 以保留的上一版镜像回滚，数据无损（旧库快照保留一周）
