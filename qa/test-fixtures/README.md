# 测试夹具（Shift-Left）：事务化生成与自动清理

> 归属：change `feat-test-fixture-harness`；Owner 需求（清理生产库 153 个一次性 E2E 测试账号后）：
> 「这方面需要想办法 Shift-Left，比如搞测试的时候，可以封装相关的测试集，方便通过相关的属性配置做相关的账号和账号数据生成（用一种事务的思路来设计接口，并且要支持多账号、多步骤组合的操作），完成后可以自动清理。」

一次性 E2E 脚本直接散调管理 API（`POST /api/admin/accounts`、`POST /api/admin/mailboxes` …）只会留下
没有统一清理路径的账号、Stalwart 引擎账号、令牌、会话与审计噪声。本夹具把「生成 + 清理」做成
第一等能力：

- **声明式场景**：一个 JSON 描述账号与多步骤数据（API 令牌、邮箱、挂靠、挂靠令牌、能力、属性）。
- **事务化生成**：单数据库事务内创建全部账号与步骤数据；任一步失败**整轮回滚**（零残留）。
- **多账号、多步骤组合**：账号有 `key`，后续步骤用 `key` 引用，按序执行。
- **两阶段自动清理**：先软删邮箱并入队 `mail_jobs('delete')`，等邮件 reconciler 销毁 Stalwart 引擎账号，
  确认后才删账号、清审计、写一条汇总审计。
- **自动清理兜底**：`autoCleanup` + TTL → 后台 janitor 定期清扫；JS 助手的 `withFixtures` 始终 `finally` 清理。

## 1. 启用开关（fail-closed）

| 环境变量 | 默认 | 说明 |
|---|---|---|
| `TEST_FIXTURES_ENABLED` | `false` | 关闭时所有 `/api/admin/test-fixtures/*` 对任何调用方（匿名/非管理员/管理员）返回 **404 `E_NOT_FOUND`**（handler 前置 middleware 守卫；路由仍注册以稳定 OpenAPI/CLI 契约）。 |
| `TEST_FIXTURES_ALLOW_PRODUCTION` | `false` | `HIVE_ENV=production` 且 `TEST_FIXTURES_ENABLED=true` 时**必须**同时为 `true`，否则配置校验失败、进程拒绝启动（fail-closed）。 |
| `TEST_FIXTURES_TTL_MINUTES` | `60` | 场景未写 `ttlMinutes` 时的默认寿命（5–1440 分钟，场景 `ttlMinutes` 同范围）；到期由 janitor 清理。 |
| `TEST_FIXTURES_JANITOR_INTERVAL_SECONDS` | `60` | 后台 janitor 扫描间隔（5–86400 秒，可选；compose 未注入时用默认值）。 |

本地/测试库启用示例（`.env` 或进程环境）：

```sh
TEST_FIXTURES_ENABLED=true
TEST_FIXTURES_TTL_MINUTES=30
```

> ⚠️ **安全警告**：生产（`hive.fde2e.com`）启用夹具仅限**有意为之的验收运行**，必须同时设置
> `TEST_FIXTURES_ALLOW_PRODUCTION=true`（否则启动 fail-closed 失败），且必须走自动清理流程
> （`autoCleanup:true` + 合理 TTL，或验收结束显式 `DELETE` 并核对清理输出）。日常 E2E/调试优先使用
> 独立测试库或本地环境，**不要把生产库当测试场**。`deploy/hive/env.example` 与 `deploy/hive/README.md`
> 有同样警示；`scripts/hive-env-check` 会对 `TEST_FIXTURES_ENABLED=true` 的生产 env 提前报错。

## 2. 管理 API（`/api/admin/test-fixtures/*`）

沿用 `/api/admin/*` 的 hive 受众 + internal human admin 门与 `requireAdminConsole`（令牌登录会话 /
自服务 PAT / 外部账号 / 匿名一律拒绝；管理 CLI 令牌按既有语义允许）。响应 `Cache-Control: no-store`。

| 方法/路径 | 说明 |
|---|---|
| `POST /api/admin/test-fixtures/runs` | body＝场景 JSON（严格拒绝未知字段；≤50 账号 / ≤200 步骤 / ≤256KiB）。**201** 返回 `{run, handles}`；`handles` 含一次性密码/令牌明文，仅此一次复现。失败 400 `E_VALIDATION`（含整轮回滚）。 |
| `GET /api/admin/test-fixtures/runs` | 最近 50 条：`{total, items:[{id,name,state,accountCount,autoCleanup,createdAt,expiresAt,cleanedAt,error}]}`，永不含明文。 |
| `GET /api/admin/test-fixtures/runs/{id}` | 详情：run + 非敏感账号/令牌前缀/邮箱/挂靠元数据；永不含密码/令牌明文或哈希。 |
| `DELETE /api/admin/test-fixtures/runs/{id}` | 两阶段清理（幂等）。200 `{runId,state:"cleaned",accountsDeleted,mailboxesDeleted,auditRowsRemoved}`；已清理→ 200 且计数 0；引擎删除未排空→ **409 `E_CONFLICT`**（可重试：run 置 `failed` + `meta.retryable=true`，**不删账号**）。 |
| `POST /api/admin/test-fixtures/cleanup-expired` | 手动 TTL 清扫（与 janitor 同一逻辑）：返回 `{scanned,cleaned,failed,errors?}`。 |

审计：`test_fixture.run.create`、`test_fixture.run.cleanup`（一条汇总）、`test_fixture.run.cleanup.fail`
（非重试失败）；meta 只含 runId/name/计数，**绝不含密码或令牌明文**。

## 3. 场景 Schema

```json
{
  "name": "example-two-accounts",
  "ttlMinutes": 60,
  "autoCleanup": true,
  "accounts": [
    { "key": "a", "displayName": "E2E 账号 A", "capabilities": ["chat.basic", "mail.basic", "tokens:read", "tokens:write"] }
  ],
  "steps": [
    { "op": "create_api_token", "account": "a", "label": "a-token", "scopes": ["account:read", "mail:read"], "expiresInDays": 7 }
  ]
}
```

严格解析：任何未知字段（如 `accuonts`、步骤里不适用于该 op 的字段）都会被拒绝（400 `E_VALIDATION`），
不会静默忽略。

### `AccountSpec`（`accounts[]` 与 `create_account` 步骤共用字段）

| 字段 | 默认 | 说明 |
|---|---|---|
| `key` | 必填 | run 内唯一句柄（`[A-Za-z0-9_-]{1,32}`），后续步骤引用它。 |
| `username` | 自动 | 自动＝`fx` + runId 前 8 位 hex + 净化后的 key（≤30）；显式须满足 `^[a-z0-9]{3,30}$` 且非保留词。 |
| `displayName` | ＝username | ≤64 字符。 |
| `realm` | `internal` | `internal` / `external`。 |
| `actorKind` | `human` | `human` / `agent`（`agent` 仅 `internal`）。 |
| `role` | `user` | `user` / `admin`（`admin` 仅 `internal human`）。 |
| `status` | `active` | `active` / `banned`。 |
| `mustChangePassword` | `false` | true 时按 `settings` TTL 设置初始密码有效期。 |
| `password` | 生成 | 显式须 10–128 字符；缺省生成 16 位高熵密码（argon2id 哈希入库；明文只在 `handles` 出现一次）。 |
| `capabilities` | `[]` | 建号后直接授予的能力 slug（须在目录中存在且符合 realm scope）。 |
| `attributes` | `{}` | 建号后写入 `account_attributes`（key 须匹配 `^[a-z][a-z0-9_.-]{0,63}$`，value JSON ≤4096 字节）。 |
| `email` | 空 | 可选：写 `account_emails`（`manual`、verified、primary；仅 internal）。 |

### `Step`（`steps[]` 按序执行，全部在同一事务内）

| `op` | 字段 | 语义 |
|---|---|---|
| `create_account` | AccountSpec 全部字段（含 `status`） | 步骤中再建账号并注册句柄；`status:"banned"` 可建封禁账号。 |
| `grant_capability` | `account`, `capability`, `expiresInDays?` | 授予能力（幂等 upsert；写审计）。 |
| `revoke_capability` | `account`, `capability` | 撤销直接能力（不存在→400）。 |
| `set_attribute` | `account`, `attributeKey`, `value` | upsert 账号属性（写审计，不记 value）。 |
| `create_api_token` | `account`, `label?`（缺省＝account key）, `name?`, `scopes?`, `expiresInDays?`（1–90，默认 30） | 签发 `hive_` 令牌（`issued_via=self_service`）；`scopes` 为空＝该账号当前有效能力可声明的全部白名单 scope；**不得超出当前能力**（越界 400）；明文只进 `handles.tokens[label]`；写 `token.create` 审计。 |
| `create_mailbox` | `account`, `label?`（缺省＝account key）, `localPart?`（缺省＝username）, `displayName?`, `quotaBytes?`（默认 512MiB，64MiB–2GiB） | 写 `mailboxes`（pending）+ `mail_addresses` + `account_emails` 主邮箱 + `mail_jobs('provision')`，并授 `mail.basic`；镜像 `mail.CreateMailbox`。 |
| `update_mailbox` | `mailbox`（label）, `displayName?`, `quotaBytes?` | 更新展示名/配额（配额变更入队 `update` 作业）。 |
| `set_mailbox_status` | `mailbox`, `status`（`suspended`/`active`） | 停用/恢复（入队 `suspend`/`resume` 作业）。 |
| `attach_agent` | `agent`（须 internal active agent）, `mentor`（internal active，可 human/agent，≠agent）, `expiresInDays?`, `label?` | 写 `agent_attachments`（重复 active 对→409）；写 `agent.attachment.create` 审计。 |
| `issue_attachment_token` | `agent`, `mentor`, `scopes?`, `expiresInDays?`, `label?`（缺省＝挂靠 label） | 按既有挂靠令牌规则签发（排除 `tokens:*`、交集封顶、同一挂靠至多一枚有效）；明文与生产快捷登录同路径确定性派生（`AUTH_SECRET` → HMAC key + tokenId，需管理员 API 注入密钥），只进 `handles.tokens[label]` 与 `handles.attachments[att].token`；写 `agent.attachment.token.issue` 审计。 |
| `reconcile_mail` | `timeoutSeconds?`（默认 30） | 在**事务提交后**用定向接口 `ProcessMailboxJobs` 只驱动本 run 邮箱的 provision 完成（限时）；**不走全量 ReconcileOnce**，不会给无关账号或本 run 无邮箱账号自动开邮箱；需邮件服务启用（否则 Apply 早退 400）。 |
| `revoke_api_token` | `account`, `token`（label） | 吊销本 run 签发的 API 令牌（删其 token-login 会话；写 `token.revoke`）。 |
| `revoke_attachment` | `agent`, `mentor` | 撤销挂靠并吊销其挂靠令牌（写 `agent.attachment.revoke`）。 |

`handles` 形状（`POST /runs` 响应）：

```jsonc
{
  "accounts":    { "<key>": { "key","id","username","displayName","realm","actorKind","role","status","password"? } },
  "tokens":      { "<label>": { "label","plaintext","prefix","id","accountKey","kind":"api|attachment","scopes"?, "expiresAt"? } },
  "attachments": { "<label>": { "label","id","agentKey","mentorKey","expiresAt"?,"token"? } },
  "mailboxes":   { "<label>": { "label","id","accountKey","address","status" } }
}
```

> **明文只出现一次**：`password` / `plaintext` 仅在此响应（以及 CLI `--reveal-secrets`）出现。
> `test_fixture_runs.spec`（场景会先清空显式密码再存）/`meta`/`test_fixture_accounts`/`audit_events`/日志
> **绝不包含明文或哈希**；`meta` 只存 key/username/id/前缀/地址。

## 4. 事务语义

- `Apply` 在**单个数据库事务**内：写 `test_fixture_runs`（`active`）→ 声明账号按序创建 → 步骤按序执行 →
  写非敏感 `meta` + `test_fixture.run.create` 审计 → 提交。任一步骤失败即回滚，**不残留任何账号、授权、
  邮箱、令牌、属性、挂靠或 run 行**，返回可读 400 `E_VALIDATION` / 409 `E_CONFLICT`。
- 密码的 argon2 哈希在**事务外**预先计算（CPU 重），事务保持短小。
- `reconcile_mail` 在提交后执行（reconciler 用自己的连接，看不到未提交行）：若限时内未完成/失败，
  run 置 `failed`（账号保留）并返回 503 可重试；`Cleanup` 可清理它。

## 5. 两阶段清理（邮件引擎安全——关键不变量）

清理由 `DELETE /api/admin/test-fixtures/runs/{id}`、janitor 或 JS 助手触发，幂等且并发安全
状态机（每 run 的 advisory lock 串行化清理）：

```
active ──清理──▶ cleaning ──成功──▶ cleaned（终态）
                    │
                    ├─可重试失败（引擎未排空/邮件服务未启用/删除前复检未过）──▶ failed + meta.retryable=true
                    │        （下一次显式 DELETE 或 janitor 的 CleanupExpired 会重新领取并重试；崩溃遗留的 cleaning 超过 5 分钟也按 stale 重新领取）
                    └─终态失败（FK RESTRICT 等）──▶ failed + meta.terminal=true（janitor 不自动重试；解除引用后显式 DELETE）
```
（可重试失败置 `failed` 而非 `cleaning`，所以 janitor 的 `CleanupExpired` 能按 `failed`+`meta.retryable=true` 领取过期 run；`active|failed|cleaning` 都可由显式 DELETE 重新进入 `cleaning`。每条 run 至多写一条 `test_fixture.run.cleanup.fail` 审计。）

1. **阶段 A（邮箱）**：本 run 账号的**所有**邮箱（含已 deleted 历史里 delete 作业未 `done` 的、以及可能在
   快照后由后台自动开通新建的）：未删的软删 `mailboxes.status='deleted'`、删 `mail_aliases`、入队
   `mail_jobs('delete')`。
2. **阶段 A.2（引擎确认）**：邮件服务启用时，有界循环调用**定向** `mailService.ProcessMailboxJobs(ids, forceRetry=true)`
   （≤30s，250ms 轮询，重新武装被退避推迟或失败的 delete 作业）直到这些邮箱的 delete 作业 `done`。
   **绝不调用全量 `ReconcileOnce`**（其 `scanNewAccounts`/`scanAccountStatus` 会给无关真实账号自动开邮箱）。
   - **规则：在引擎账号销毁未被确认前，绝不删除账号或邮箱行**——否则删账号会级联删掉 `mailboxes` /
     在途 `mail_jobs`，留下孤儿 Stalwart 引擎账号。未确认时返回 **409 `E_CONFLICT`（可重试）**，run 置
     `failed` + `meta.retryable=true`（账号仍在，下次重试/ janitor 接着驱动）。
   - 若邮箱带 `provider_account_id` 但当前邮件服务未启用：同样拒绝并保持可重试（启用邮件后重试）。
   - 若**没有**邮件服务且邮箱**没有** `provider_account_id`（不可能有引擎账号）：直接释放地址并删
     `mailboxes` 行，清理不会挂起。
3. **阶段 B 删除前复检（账号）**：在同一事务内重查本 run 账号下**所有**邮箱，若仍有 live 邮箱或未确认引擎
   销毁（如快照后后台自动开通新建）→ 重新入队 delete 并返回可重试，**不删账号**（防级联造成孤儿引擎账号）。
   复检通过后删除本 run 账号（级联 `credentials`/`api_tokens`/`capability_grants`/`account_attributes`/
   `sessions`/`agent_attachments`/`account_emails`/…）。外键 RESTRICT 引用（`orgs`/`pay_channels`/`pay_apps`）
   不在夹具契约内：以**终态失败**置 `failed` + `meta.terminal=true` 并保留账号（janitor 不自动重试；解除引用
   后显式 DELETE 仍可清理）。
4. **审计**：按 run 账号 IDs + 这些账号名下**全部** mailbox IDs（含 deleted 历史）+ 令牌/挂靠 IDs 删除
   `audit_events`（`account_id` 或 `target_id` 命中），写**一条** `test_fixture.run.cleanup` 汇总
   （`runId/accountsDeleted/mailboxesDeleted/auditRowsRemoved/state`）。
5. **收尾**：run 置 `cleaned`、`cleaned_at=now()`；行保留作历史；再次清理幂等返回 0 计数、不新增审计。

**失败分类**：`retryable`（邮件未排空 / 邮件服务未启用 / 复检未通过）→ `failed` + `meta.retryable=true`，
由 janitor 与显式 DELETE 重试；`terminal`（FK RESTRICT 等）→ `failed` + `meta.terminal=true`，janitor 跳过；
每个 run **至多写一条** `test_fixture.run.cleanup.fail`（重复 tick 不重复写）。

并发：并行 `DELETE` 由 advisory lock 串行化——一方清理，其余等待后返回已清理结果（或等待超时 409 可重试）；
汇总审计永远只有一条。

## 6. TTL janitor

`hive serve` 在夹具启用且 pool 非空时与邮件 reconciler 并行启动 janitor：每
`TEST_FIXTURES_JANITOR_INTERVAL_SECONDS` 调 `CleanupExpired`，以 `FOR UPDATE SKIP LOCKED` 原子领取过期且
`auto_cleanup=true` 的 run：`active`、`failed`+`meta.retryable=true`、以及 stale `cleaning`（超过 5 分钟无进展）；
**终态失败**（`meta.terminal=true`）不自动重试；单个失败记日志并保留可重试状态；**绝不触碰非夹具账号**；
`ctx` 取消即停（无 goroutine 泄漏）。`POST /api/admin/test-fixtures/cleanup-expired` 可手动触发同逻辑。

## 7. Go 测试助手（in-repo）

`server/internal/testfixture` 导出：

```go
run, handles, err := testfixture.AutoCleanup(t, pool, mailSvc, actor, &testfixture.Scenario{
    Name:     "demo",
    Accounts: []testfixture.AccountSpec{{Key: "a", Capabilities: []string{"chat.basic"}}},
}, testfixture.Options{TTLMinutes: 60})
// handles.Accounts["a"].Password 一次性明文；测试结束时 t.Cleanup 自动清理，清理失败会让测试失败。
```

`Apply(ctx, pool, mailSvc, actor, scenario, opts)` 与 `Cleanup(ctx, pool, mailSvc, actor, runID, opts)` 可直接调用；
现有 httpapi 测试未改写（保持改动收敛）。

## 8. QA JS 客户端（旧 E2E 脚本迁移）

`qa/lib/test-fixtures.mjs`（Node 24 内置 fetch，零新 npm 依赖）：

```js
import { withFixtures } from "../lib/test-fixtures.mjs";

await withFixtures(
  {
    name: "attr-trade-e2e",
    ttlMinutes: 30,
    accounts: [
      { key: "a", capabilities: ["chat.basic", "mail.basic", "tokens:write"] },
      { key: "b", capabilities: ["chat.basic", "mail.basic"] },
      { key: "agent", actorKind: "agent", capabilities: ["chat.basic", "mail.basic"] },
    ],
    steps: [
      { op: "create_mailbox", account: "a", label: "a-mail" },
      { op: "attach_agent", agent: "agent", mentor: "a" },
      { op: "issue_attachment_token", agent: "agent", mentor: "a", label: "att-token", scopes: ["mail:read"] },
    ],
  },
  async ({ run, handles }) => {
    const a = handles.accounts.a;        // a.username / a.password（一次性）
    const token = handles.tokens["att-token"].plaintext;
    // …在这里驱动你的 E2E 断言…
  },
  { baseUrl: "http://127.0.0.1:8804", envFile: "/path/to/.env" } // 或不传 envFile，读 HIVE_ADMIN_USERNAME/HIVE_ADMIN_PASSWORD
);
```

- `createRun(scenario, opts)` / `cleanupRun(runId, opts)` / `listRuns(opts)` / `cleanupExpired(opts)` 也可单独用。
- `withFixtures(scenario, fn, opts)`：创建 → 回调 → **`finally` 始终清理**；回调抛错后仍清理并重抛原错；
  清理失败时抛出清理错误（两者都失败时抛带原错信息的清理错误）。
- 凭据来源：`opts.adminUsername/adminPassword` → 环境变量 `HIVE_ADMIN_USERNAME`/`HIVE_ADMIN_PASSWORD` →
  `opts.envFile`（仅当显式提供时读取；**不会默认读仓库外的 .env**）。
- **双 origin（生产）**：`baseUrl` 是 hive 域（默认 `http://127.0.0.1:8804`；生产 `https://hive.fde2e.com`），
  `accountsUrl` 是 accounts 域（默认由 baseUrl 推导：`hive.*`→`account.*`，否则同 baseUrl；可显式传
  `accountsUrl` 或 `HIVE_ACCOUNTS_URL`）。流程：accounts 域 `POST /api/auth/login` → accounts 域
  `POST /api/auth/sso/consent`（用 accounts Cookie）→ hive 域匿名 `POST /api/auth/sso/exchange {code}`
  换 hive host-only 会话 → hive 域 `/api/admin/test-fixtures/*`。Cookie **按 origin 分桶（host-only）**：
  accounts Cookie 绝不发往 hive 域，反之亦然。退出时两个域各自 best-effort `logout`。本地单源
  （`127.0.0.1:8804`）accountsUrl == baseUrl，与原行为一致。
- **脱敏**：助手绝不打印密码/令牌；错误信息经 `redactSecrets` 脱敏（`hive_*` 与 password/plaintext 字段）。
- Node 内置 fetch 默认不走 `HTTP_PROXY`，本地 `127.0.0.1` 直连即可；若你的 shell 全局代理由其他工具处理，请自行放行本机地址。

### 独立 CLI

```sh
# 列出（生产：--base-url https://hive.fde2e.com，--accounts-url 自动推导 https://account.fde2e.com）
node qa/test-fixtures/cli.mjs --list --base-url http://127.0.0.1:8804 --env-file /path/.env
# 显式双域
node qa/test-fixtures/cli.mjs --list --base-url https://hive.fde2e.com --accounts-url https://account.fde2e.com --env-file /path/.env
# 按场景创建（默认自动清理；handles 默认脱敏）
node qa/test-fixtures/cli.mjs --scenario qa/test-fixtures/scenarios/example-two-accounts.json --env-file /path/.env
# 仅调试时显式显示一次性密码/令牌
node qa/test-fixtures/cli.mjs --scenario qa/test-fixtures/scenarios/example-two-accounts.json --reveal-secrets --env-file /path/.env
# 清理指定 run / 手动清扫过期
node qa/test-fixtures/cli.mjs --cleanup <runId> --env-file /path/.env
node qa/test-fixtures/cli.mjs --cleanup-expired --env-file /path/.env
```

默认 `--base-url` 为 `http://127.0.0.1:8804`；生产为 `https://hive.fde2e.com`（需先显式启用双开关；
`--accounts-url` 缺省自动推导为 `https://account.fde2e.com`）。
`--env-file` 只在显式给出时读取；绝不打印凭据。`--scenario` 模式总是创建后自动清理（不存在跳过清理的开关）。

## 9. 旧 ad-hoc 脚本迁移指引

1. 把 `/private/tmp/*.mjs` 里散调 `POST /api/admin/accounts` / `POST /api/admin/mailboxes` /
   `POST /api/admin/agent-attachments` / 签令牌 / 写属性 的片段，改成一段声明式场景 JSON。
2. 用 `withFixtures(scenario, async ({ handles }) => { …原断言… })` 包裹原测试体，删除手写 teardown。
3. 需要「自定义本地 fixture」的字段（如随机 localPart、特定用户名）用场景字段显式给出；其余交给自动生成。
4. 不再手写删账号/删邮箱/等 reconciler 的逻辑——清理只在 `withFixtures` 的 `finally` 里发生。
5. 若要断言「清理后库中无残留」，在 `withFixtures` 之后调用 `listRuns({ ... })` 或直接调用 `DELETE` 两次验证幂等。

## 10. 测试与门禁

- `node --test qa/test-fixtures/*.test.mjs`（15 个用例：脱敏、env 解析、handles 格式化、SSO 会话、
  create/cleanup、`withFixtures` 异常仍清理、清理失败重抛、管理门拒绝、缺凭据、双 origin 生产拓扑
  （hive login 404 / account admin 404 / host-only Cookie 隔离）、accountsUrl 推导）。
- `node --check qa/lib/test-fixtures.mjs qa/test-fixtures/cli.mjs`。
- Go：`server/internal/testfixture`（回滚、多账号多步骤、明文零残留、清理/幂等/并发、引擎未确认不删、
  janitor、AutoCleanup）、`server/internal/httpapi`（404 关闭、管理门、create/list/get/cleanup 流程、
  并发清理、409 可重试）、`server/internal/db`（迁移 0063）。
