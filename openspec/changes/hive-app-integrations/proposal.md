# Proposal: hive-app-integrations

## Why

Hive 已经是公司的控制面，但两个高频能力还停在独立站点：

- **Bugsink**（错误收集，bugsink.fde2e.com）：排查线上报错要跳站、另有一套账号与界面，
  与「在 Hive 里管公司」的体验断裂。
- **Skills**（技能目录，skills.fde2e.com）：独立双门户，且混入了 Agent 能力；而 Hive 需要的
  是一个可治理的技能库，不是又一个 Agent 产品。

同时，左侧导航的分组已经失真：`管理` 里混着账户相关条目，而 `API 令牌`（可控制整个 Hive 的
所有能力）却放在 `账户` 下。Owner 明确要求重新规划。

## What Changes

1. **导航 IA 重排**：总览 / 接入 / 应用 / 账户 / 管理——按「我用什么、我管什么」划分；
   API 令牌、审计、能力、注册策略、账户管理归 `管理`；我的账户/子账号归 `账户`；
   Bugsink 与 Skills 作为 `应用` 的一等入口。
2. **Bugsink 原生集成**：用 OpenDesign 重新设计错误总览、项目 issue 列表、issue 详情
   （堆栈/事件/release）、接入指引与五态；数据经 Hive BFF 调用 Bugsink canonical API，
   凭据只存在服务端。
3. **Skills 原生集成**：用 OpenDesign 重新设计目录/详情/治理；移除 Agent 能力（不再提供
   对话/任务/MCP 面向 Agent 的入口），保留技能库与账本治理。
4. **统一权限**：Hive 账号/能力决定能看什么；两个应用的写操作（issue 处置、技能上架）
   走 Hive 审计。
5. **多部署可配置**：两个应用的 origin 走服务端配置（Hive 自部署时各客户有自己的域名），
   不得硬编码 `*.fde2e.com`。

## Impact

- 后端：新增 BFF 路径（`/api/apps/bugsink/*`、`/api/apps/skills/*`）+ 服务端凭据配置 + 审计。
- 前端：导航重排；新增应用页面；`/admin/*` 旧路径 308 迁移。
- 依赖：Bugsink/skills 保持独立部署（故障隔离），Hive 只做 BFF 与 UI。
- 规格：新增 `app-integrations` capability；`console-ux` 导航要求更新。

## Non-Goals

- 不合并部署、不迁移 Bugsink 的 SQLite / skills 的账本。
- v1 不做 Bugsink 的全部写操作（先读 + issue 处置 + 评论）。
- 不移除 skills 的公开目录站（skills.fde2e.com 继续存在）；Hive 内是另一个视图。
- 不重写 Bugsink/skills 的后端。
