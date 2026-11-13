# Design: hive-app-integrations（v0.1，待接口调查回填）

## 0. 决策门

- 接口/认证/Agent 能力面调查：`.agents/reports/hive/app-integration-research/REPORT.md`
- **产品能力报告（重设计前置，2026-11-12 Owner 要求）**：
  `bugsink-product/REPORT.md`（自家实例逐页拆解）与 `skills-product/REPORT.md`（JTBD/功能矩阵/Agent 边界）
- **视觉契约**：`visual-contract/VISUAL-CONTRACT.md`（solid-glass + shadcn 令牌/组件/密度/五态）
- OpenDesign 第一版（`hive-bugsink-skills-b58d`）只保留 IA 结构；视觉语言与两应用页面在
  上述三份输入齐备后重做，**不得**按第一版视觉实现。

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

## 2. Bugsink 集成（产品能力拆解已定稿）

产品报告：`.agents/reports/hive/bugsink-product/REPORT.md`（自家实例 30 个可访问视图、94 条能力矩阵、
61 张截图）。**结论：保留分诊骨架与堆栈体验，砍掉组织/成员/令牌后台。**

**v1 页面（Hive 原生）**：
1. 项目列表：合并 Bugsink 的三 tab 与 Join → 列表 + 最近访问 + 搜索；
2. issue 列表：状态 tab（未处理/已解决/已忽略）+ 排序 + 搜索 + 每行 24h sparkline + `friendly_id`
   + 批量处置；字段 `calculated_type/value`、`digested_event_count`、`first_seen/last_seen`、`events_at`；
3. issue 详情：**堆栈优先**（异常类型/message/culprit + 处置组），左 tab（堆栈/事件/标签/历史）
   右固定 Key Info/Tags；堆栈用 `stacktrace_md` + sourcemap 代码上下文（Show all / in-app / raise、
   帧内搜索、高亮 + 上下 10 行）；处置语义 `resolve` / `resolve in next release` /
   `resolve in latest release` / `mute 1d/1w/1m/3m` / unmute；评论加 `[Hive/<username>]` 前缀；
4. 接入向导：DSN + Sentry SDK 片段（四语言折叠、lucide 单色、无第三方彩色 logo）；
   项目设置只保留 DSN/可见性等 Hive 需要的最小项。
不做：Team/成员/邀请/角色、Tokens 管理页、用户列表、Swagger 外链、独立 release 页面
（release 只作为筛选与详情字段；本实例 UI 无 releases 页，API 有数据）。

**写操作 v1**：resolve 三态、mute/unmute、comment、批量处置；不做 delete/project manage/release create。
**未知项（登记为 spike）**：Custom webhook payload 结构（Hive 秒级实时链路需要实测）、非超管 403 形态、
新项目首接空态、告警配置成功态、删除类二次确认文案。

## 3. Skills 集成（产品能力报告已定稿）

产品报告：`.agents/reports/hive/skills-product/REPORT.md`（92 项功能：47 有 / 15 部分 / 30 无；
5 角色 / 7 JTBD；现状总分判定 STRUCTURAL-REJECT，不能换皮搬入）。

**核心判断**：Skill 是**资产**，不是商品卡片。Version / Install / Rating / Tenant / Actor 在当前
数据模型里都不是对象——Hive 不能为不存在的对象造页面。获取只有三条真实路径：T1 订阅同步、
tar.gz 下载、T2 按需注入；没有 install 原语，不得伪造安装命令。

**v1 页面（5 屏 + 应用内视图）**：
1. 技能库目录 `/apps/skills`（搜索/分类/标签/排序；字段 name/description/version/delivery_class/
   tags/license/state/updated_at）；
2. 技能详情 `/apps/skills/:name`（README/文件树/content_hash/lineage/scan_findings/获取路径；
   不显示版本历史与评分）；
3. 治理收件箱 `/apps/skills?view=inbox`（待发布 / 反馈 / 缺口：scanned、feedback、miss 榜；
   publish/deprecate/revoke(reason)）；
4. 使用记录 `/apps/skills?view=activity`（账本 8 类事件；下载量为 ledger 聚合并标注「基于账本」；
   无 actor 时明确显示「系统」）；
5. 网络与同步 `/apps/skills?view=network`（只读：peer_key/last_seen/policy_configured/node-info 指纹）。
不做：独立 KPI 总览页、Hive 内钥匙管理、共享策略编辑、Agent/MCP 入口。

**治理真相缺口（页面必须如实呈现，不能自造）**：publish/deprecate 不入账本；revoked 仍显示
「已发布」需 UI 以 `state+revoked_at` 纠正；scan findings 未在列表呈现；ledger 无 skill 过滤/
下载聚合/actor——需要 skills 侧小改（BFF 聚合或加过滤）。

**Agent 能力移除（四步，与接口调查一致）**：① 拆 `operate` 旗标（`agent` 作 legacy，保
`fde2e_skills_ops` 只读部署）→ ② Hive 与技能站 UI 移除 → ③ `/mcp` 与 `/api/agent/*` 只读兼容期
（deprecated/410 + 迁移表）→ ④ 删模块、下线 mind 容器、drop `session_pins`。

**v1 默认边界（待 Owner 否决即可改）**：移除范围先止于 Hive UI，skills 独立站按四步单独变更；
Hive 不暴露 skills 钥匙/共享策略/成员；不做「每个 AI 员工装了什么」的 adoption registry
（若要做，须新增对象，不能用下载量冒充使用人数）。

## 4. 凭据与多部署

- 服务端配置（env / Docker secret，**不用明文 settings**）：
  `BUGSINK_URL`、`BUGSINK_TOKEN`；`SKILLS_PUBLIC_URL`、`SKILLS_ADMIN_URL`、`SKILLS_BFF_USER/PASS`、
  `SKILLS_ADMIN_USER/PASS`。Hive 自部署时全部可配；不硬编码域名。
- 部署保持独立：2C4G 宿主已高水位（Hive 288m、Skills 350m+mind 450m、Bugsink 400m）；合并会绑死
  故障域与升级节奏。Hive 不能用宿主回环端口，统一走公网 HTTPS origin。
- 所有外部调用带超时/重试上限；响应不缓存凭据；错误码映射为 Hive 统一错误体。

## 4.1 BFF 契约（实现前定稿，2026-11-11）

**总原则**：Hive 只做「鉴权 → 取数/动作 → 归一化 → 审计」的薄 BFF，不复制上游数据模型。
上游凭据只在服务端 env，浏览器只拿 Hive 会话/PAT；所有响应 `Cache-Control: no-store`（列表可
`private, max-age=3` 做微缓存）；外部调用 3s 连接 / 10s 总超时，读重试 1 次，写不自动重试。

### Bugsink（`/api/apps/bugsink/*`）

Base：`${BUGSINK_URL}/api/canonical/0`，`Authorization: Bearer ${BUGSINK_TOKEN}`（service token，
all projects + issues/events read/triage/comment）。

| Hive BFF | 上游 | 说明 |
|---|---|---|
| `GET /projects` | `GET /projects/` | 只回 id/slug/name/visibility/event 计数（若可得） |
| `GET /issues?project=&status=&q=&sort=&cursor=` | `GET /issues/?project=…` | 归一化 `friendly_id/type/value/counts/first_seen/last_seen/is_muted/is_resolved`；cursor 透传 |
| `GET /issues/{friendlyId}` | `GET /issues/{id}/`（先按 friendly_id 解析） | 含 `stacktrace_md`、tags、grouping 摘要 |
| `GET /issues/{id}/events` | `GET /events/?issue=` | 分页 |
| `GET /events/{id}` | `GET /events/{id}/` | 单事件 raw/stacktrace/tags |
| `GET /issues/{id}/history` | `GET /issue-history/?issue=` | 时间线（service token 写入 `user=null`，UI 标注来源） |
| `POST /issues/{id}/comments` | `POST /issue-comments/` | 正文加 `[Hive/<username>]` 前缀；同事务写 Hive 审计 |
| `POST /issues/{id}/actions/{resolve\|resolve-next\|resolve-latest\|mute\|mute-for\|mute-until\|unmute}` | `POST /issues/{id}/<action>/` | 动作非幂等：重试容忍重复；审计 `bugtracker.issue.*` |
| `POST /issues/batch` | 循环单条动作 | 限 50 条；部分失败返回逐条结果，不整批回滚 |
| `GET /setup/{project}` | `GET /projects/{id}/` | 只回 DSN + slug；DSN 仅管理员/项目设置页可见，不写日志 |

- 不做：项目 create/patch/delete、team/member/token/user/alert 管理（上游无 API 或仅网页会话）。
- 实时：Bugsink Custom webhook → `POST /api/apps/bugsink/hooks/{secret}`（HMAC/固定 secret + IP 白名单），
  Hive 写入事件总线并 SSE 推送；webhook payload 结构仍是 spike，未验证前用 30s 轮询兜底并标注「近实时」。

### Skills（`/api/apps/skills/*`）

双 origin：公开面 `${SKILLS_PUBLIC_URL}`（匿名可读），治理面 `${SKILLS_ADMIN_URL}`
（Basic `${SKILLS_ADMIN_USER/PASS}`，仅 admin 能力可用）。两个上游都只读，Hive 不代存技能内容。

| Hive BFF | 上游 | 说明 |
|---|---|---|
| `GET /catalog?q=&page=&page_size=&tag=` | `GET /api/skills` | 归一化 name/description/version/delivery_class/tags/license/state/updated_at |
| `GET /skills/{name}` | `GET /api/skills/{name}` | 元数据 |
| `GET /skills/{name}/content` | `GET /api/skills/{name}/content` | SKILL.md 原文（渲染在 Hive） |
| `GET /skills/{name}/files` | `GET /api/skills/{name}/files` | 需 `SKILLS_BFF_USER/PASS`；非授权返回 403 并提示「需申请文件浏览能力」 |
| `GET /skills/{name}/download` | `GET /api/skills/{name}/download` | 流式转发，不落盘；审计 `skills.download` |
| `GET /inbox` | 治理面 `GET /admin/api/skills?state=draft` + feedback/miss 聚合 | 仅 admin；聚合失败按块降级 |
| `GET /activity?type=&skill=&page=` | 治理面 `GET /admin/api/ledger` | 账本事件；无 actor 显示「系统」；下载量标注「基于账本」 |
| `GET /network` | `GET /api/node-info` + 治理面 peer 列表 | 只读；不返回密钥 |

- 不做：publish/deprecate/revoke 写操作（治理真相缺口未闭合前只读展示）；钥匙/共享策略/成员；
  Agent/MCP/对话/安装（无 install 原语）。
- 上游 401/403 统一映射为 Hive `E_APP_UPSTREAM_DENIED`（503 带 Retry-After 用于上游不可用），
  页面显示「应用暂时不可用」而非把上游错误原文抛给用户。

### 能力与审计

- 新能力：`bugtracker:read`、`bugtracker:triage`、`bugtracker:manage`、`skills:read`、`skills:manage`；
  子账号按能力门渲染，BFF 每个请求二次校验（不信任前端隐藏）。
- 审计事件：`bugtracker.issue.resolve|mute|comment|batch`、`skills.download|inbox.view`，
  actor＝Hive 账号，meta 含 upstream id/friendly_id，**不含** DSN/token/评论全文（只记长度与摘要 hash）。

## 5. 风险

| 风险 | 缓解 |
|---|---|
| Bugsink API 非完整 Sentry，端点有限 | 以调查表为准，只实现已证实端点 |
| skills Agent 能力下线影响 Hermes 插件 | 先 UI 移除、API 保留；下线单独立项 |
| 跨系统身份不一致 | v1 用服务端凭据 + Hive 能力门，不做 SSO；在页面标注数据来源 |
| 外部应用故障拖垮 Hive | BFF 隔离 + 超时 + 降级态；不加入 Hive 启动依赖 |
