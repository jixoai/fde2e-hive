# Design: hive-app-integrations（v0.1，待接口调查回填）

## 0. 决策门

- 接口/认证/Agent 能力面调查：`.agents/reports/hive/app-integration-research/REPORT.md`
- OpenDesign：项目 `hive-bugsink-skills-b58d`（导航 IA + Bugsink + Skills + 接入点页面概念）

## 1. 导航 IA（提议）

```text
总览
接入            -- 接入点（域名+通道合并）、WebRTC
应用            -- 错误追踪（Bugsink）、技能库（Skills）
账户            -- 我的账户、子账号
管理 (admin)    -- 账户管理、API 令牌、能力分配、邀请码、审计日志、注册策略/设置
```

迁移映射：

| 旧位置 | 新位置 |
|---|---|
| 平台 / 域名 + 平台 / 通道 | 接入 / 接入点 |
| 平台 / WebRTC | 接入 / WebRTC |
| 账户 / API 令牌 | 管理 / API 令牌 |
| 账户 / 审计日志 | 管理 / 审计日志 |
| 账户 / 子账号 | 账户 / 子账号 |
| 管理 / 账户管理 | 管理 / 账户管理 |
| — | 应用 / 错误追踪、应用 / 技能库 |

理由：`接入` 是「我对外暴露什么」，`应用` 是「我使用什么内部能力」，`账户` 是「我是谁」，
`管理` 是「我对整个 Hive 做什么」（令牌/能力/审计/策略）。子账号属于账号关系，留 `账户`；
账户管理是对他人账号的治理，留 `管理`。

## 2. Bugsink 集成

架构（待调查确认）：

```text
Hive Web ── /api/apps/bugsink/* ──> Hive Go BFF ──Bearer(service token)──> Bugsink canonical API
```

- 凭据：Bugsink token 只存服务端（DB settings / env），按 capability 最小化（v1 只读 + issue 处置）；
- 页面：总览（项目卡片/趋势/最近异常）、项目 issue 列表、issue 详情（堆栈/事件/release）、
  接入指引（DSN 展示）。
- 权限：Hive `bugtracker:read` / `bugtracker:triage` 能力门；写操作进审计。
- 降级：Bugsink 不可达时页面显示「应用暂不可用」与重试，不阻塞其它页面。

## 3. Skills 集成

- 架构同上（BFF）；公开目录读取用 skills 公开 API，治理读取/写入用 admin API（服务端凭据）。
- Agent 能力移除：调查确认 `agentModule` 与 `/mcp` 的消费方；Hive 内不提供任何 Agent 入口，
  并把「是否下线 skills 的 agent API」作为兼容决策（先只从 Hive IA 移除，API 保留给既有消费方）。
- 页面：目录（搜索/分类/排序）、详情（README/版本/安装/统计）、治理（上架/同步/下架/账本）。
- 权限：`skills:read` / `skills:manage`。

## 4. 凭据与多部署

- 服务端配置项（env or settings）：`BUGSINK_URL`、`BUGSINK_TOKEN`；`SKILLS_URL`、`SKILLS_ADMIN_USER/PASS`
  或 bearer。Hive 自部署时全部可配；不硬编码域名。
- 所有外部调用带超时/重试上限；响应不缓存凭据；错误码映射为 Hive 统一错误体。

## 5. 风险

| 风险 | 缓解 |
|---|---|
| Bugsink API 非完整 Sentry，端点有限 | 以调查表为准，只实现已证实端点 |
| skills Agent 能力下线影响 Hermes 插件 | 先 UI 移除、API 保留；下线单独立项 |
| 跨系统身份不一致 | v1 用服务端凭据 + Hive 能力门，不做 SSO；在页面标注数据来源 |
| 外部应用故障拖垮 Hive | BFF 隔离 + 超时 + 降级态；不加入 Hive 启动依赖 |
