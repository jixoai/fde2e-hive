# CLI 平价（API-first 默认暴露）

Hive 的 HTTP operation 是单一信源：服务端在 `server/internal/httpapi/cli_operations.go`
为每个 operation 声明 CLI audience 与命令名，`hive spec emit` 把它们写成 OpenAPI 的
`x-hive-*`，`hive gen` 再生成 `cli/internal/cmd/operations_generated.go`。

## 规则

1. **默认暴露**：新增业务 operation MUST 标 `user` 或 `admin` 并提供 `hive ...` 命令名。
   新路由没有元数据时，`hive spec check` / `pnpm lint:cli` 会失败。
2. **浏览器例外**：只有必须依赖浏览器会话的操作才允许 `browser`，且必须给出
   `Reason`（≥20 字，不能是 `browser` / `ui only` / `控制台优先` 这类模板词）。
   理由写入 OpenAPI `x-hive-reason`，`hive spec lint-cli` 会打印完整例外清单。
3. **单一信源**：CLI 覆盖测试只读 OpenAPI 的 `x-hive-reason`，不再维护第二份
   `excludedOperations` 表。
4. **生成漂移**：改 audience/name 后必须运行 `hive gen` 并提交生成表；
   `hive gen --check` 是 CI 门禁。

## 新增一个 API 的流程

```go
// server/internal/httpapi/example.go
huma.Register(humaAPI, huma.Operation{
    OperationID: "example-list",
    Method:      http.MethodGet,
    Path:        "/api/examples",
    // ...
}, a.exampleList)
```

在 `cli_operations.go` 加投影：

```go
"example-list": {Name: "hive examples list", Audience: cliAudienceUser},
```

若确定只适合浏览器：

```go
"example-consent": browser("同意页必须由用户在浏览器交互完成，CLI 无法展示授权上下文"),
```

然后：

```bash
pnpm api:spec            # 重生成 OpenAPI（含 x-hive-reason）
cd cli && go run . gen   # 重生成命令表
pnpm lint:cli            # 结构 + 理由 + 生成漂移
```

## 门禁命令

```bash
pnpm lint:cli
# = hive spec lint-cli
# + cli TestGeneratedTableFresh / TestOpenAPICoverage
```

CI `.github/workflows/cli.yml` 已把 `hive spec lint-cli` 作为独立 step；本地也可以直接
运行 `hive spec lint-cli` 查看所有 browser-only 例外及理由。

## 例外评审标准

- 登录/注册/改密/邮箱验证码/OAuth 同意等安全会话面：合法。
- SSE/WebSocket 等浏览器实时通道：合法，但需给出 CLI 的替代查询方式。
- 业务读写（邮件、Webmail、账号管理）：默认应暴露；确需延后时必须写明阶段
  （例如 L5 对等）与前置条件，不能只写“控制台优先”。

## 邮件与 Webmail 的 token 授权矩阵

Webmail BFF 现在对机器凭据开放，但按操作要求显式 scope；浏览器会话完全不变
（cookie + CSRF origin guard + 能力门）。PAT 永远只读写自己账号的邮箱：
`accountId` 查询参数一律 400，BFF 从凭据行解析账号。

| 操作 | HTTP | token scope | 说明 |
|---|---|---|---|
| session / mailboxes 列表 / list / read / attachment / images / contacts / identities / recipients | GET | `mail:read` | 只读 |
| `GET /api/mail/me`（控制面邮箱信息） | GET | `mail:read` | 只读 |
| mailbox 增改删、邮件标签/已读/移动、草稿、联系人、附件上传、身份签名 | POST/PATCH/DELETE | `mail:write` | 写邮箱数据 |
| `POST /api/mail/webmail/send` | POST | `mail:send` | 外发；与 `mail:write` 分开，避免“能存草稿就能发信” |
| `GET /api/mail/webmail/events` | GET | —（browser） | SSE 只给浏览器；CLI 用 `hive mail list` 轮询 |
| `POST /api/mail/me/password` | POST | —（browser） | 需要证明当前 Hive 密码 |
| `/api/admin/mail*` | 全部 | `mail:read`（读）/ `mail:admin`（写） + 管理员账号 | 新增 scope 不放宽管理面 |

审计：机器凭据的每次写操作记 `mail.webmail.token.write`（actor＝令牌所属账号，
meta 含 method/path/scope/issuedVia），发信另有 `mail.webmail.send`；读操作不逐条写审计，
依赖 `api_tokens.last_used_at`。

> 默认 scope 提醒：`POST /api/tokens` 显式传 `scopes` 才按最小权限签发；省略时仍按既有契约
> 发全量白名单（现在包含 `mail:send`）。Web UI 与 `hive tokens create` 都应显式选择 scope；
> 脚本直接调用 API 时不要省略，否则令牌会同时获得发信权。

## 短信服务的 token 授权矩阵

短信服务（`/api/sms/*`）权限只按独立能力 `sms:read|send|write|admin`（admin 直通）判定，不存在分组
成员/角色系统；对机器凭据还要求显式 scope；浏览器会话以能力为准。

| 操作 | HTTP | token scope | 说明 |
|---|---|---|---|
| groups list/get、ram-accounts list、channels list/get、signatures list、templates list/get、messages list/get、usage | GET | `sms:read` | 只读；能力 `sms:read` 即可见全部短信分组；`ram-accounts` 仅回 id/name/description/掩码/status（通用凭据，不含区域/端点/密钥），权限为 admin 或 `sms:admin` |
| `POST /api/sms/send`、`POST /api/sms/messages/{id}/sync` | POST | `sms:send` | 发送/同步（`sms:send`、`sms:admin` 或 admin；`sms:write` 仅为编辑模板，不含发送） |
| groups 创建/删除 | POST/DELETE | `sms:write` | 需 admin 或 `sms:admin` 能力 |
| groups 更新、channels 写操作、`POST /api/sms/channels/{id}/test` | PUT/PATCH/DELETE/POST | `sms:write` | 需 `sms:admin` 或 admin；通道密钥走绑定 RAM 账户（`ramAccountId` 必填、须 active）；通道自带 `region`/`endpoint`（默认 `cn-hangzhou` / `https://dysmsapi.aliyuncs.com/`；生产仅允许 https `dysmsapi.*.aliyuncs.com`） |
| signatures/templates 创建/更新/删除 | POST/PUT/DELETE | `sms:write` | 需 `sms:write`、`sms:admin` 或 admin；审核归阿里云，本地没有「审核通过」动作（`templates/{id}/approve` 已删除，`signatures/{id}` 只接受 name/notes） |
| `POST /api/sms/signatures/{id}/submit`、`/sync`、`POST /api/sms/templates/{id}/submit`、`/sync` | POST | `sms:write` | 签名/模板上游申请与审核同步（draft 走阿里云 CreateSmsSign/CreateSmsTemplate，rejected 重提走 UpdateSmsSign/UpdateSmsTemplate，状态查询 GetSmsSign/GetSmsTemplate；用分组 active 通道绑定的 RAM 凭据）；权限需 `sms:write`、`sms:admin` 或 admin；写审计 `sms.signature.submit\|sync`、`sms.template.submit\|sync`；状态 `draft\|submitted\|approved\|rejected\|disabled`（映射 0/1/2/10）；sync 以上游为准可覆盖/降级本地 approved，draft 模板 sync 409；内容编辑清旧 templateCode 并重置 draft；上游错误 502 `E_SMS_PROVIDER` 固定文案不回显 RejectInfo/Message（hint 仅已知白名单 Code）；分组停用/无 active 通道 409、绑定账户停用 409、缺凭据 503；上游已接受后的本地落库/审计脱离请求取消并重试一次。CLI：`hive sms signatures submit\|sync`、`hive sms templates submit\|sync`（submit 需 `--yes`，sync 非破坏） |
| `POST /api/sms/groups/{groupId}/templates/sync-remote`、`/signatures/sync-remote` | POST | `sms:write` | 从阿里云翻页拉取模板/签名全量列表（QuerySmsTemplateList/QuerySmsSignList）并在事务内对账：同 code / 同名更新状态、缺失自动导入、本地草稿保留、本地有而阿里云无的不自动删除、不合格/撞名行 skipped；响应 `{imported,updated,unchanged,skipped,items[{key,name,status,action}]}`；写审计 `sms.template.sync_remote`/`sms.signature.sync_remote`；错误语义同 submit/sync。CLI：`hive sms templates sync-remote <groupId>`、`hive sms signatures sync-remote <groupId>`（需 `--yes`） |

访问范围不再由成员表决定（`sms_group_members` 已在迁移 0052 删除）：持有任一 `sms:*` 能力即可见全部
短信分组；`/api/auth/me` 只为已存储的全局 `sms:send|write|admin` 补齐蕴含条目的发布
（`sms:admin` ⇒ `sms:write` + `sms:send` + `sms:read`；`sms:write`/`sms:send` ⇒ `sms:read`；
`sms:write` 不蕴含发送），使控制台 `can()` 与服务端排序一致。
审计只记事实行，号码/正文/模板参数/通道密钥永不进审计。

## 阿里云 RAM 管理（aliyun-ram，管理员）

RAM 账户是**通用云凭据实体**（AccessKeyId/AccessKeySecret 加密落库、只写不读、只回掩码），
不绑定任何云服务：账户本身不含 region/endpoint，各服务（短信通道、域名通道）自己保存区域/端点
等业务参数并用 `ramAccountId` 引用。管理面全部为 admin 会话（`requireAdminConsole`，不接受非 CLI
授权的 API 令牌），不走短信 `sms:*` 能力。

| 操作 | HTTP | token scope | 说明 |
|---|---|---|---|
| `aliyun-ram accounts list` | GET `/api/aliyun-ram/accounts` | admin 会话 | 只回 `accessKeyIdMask`/`secretsConfigured`/`usedBy`/`usageCount`/`lastCheckOk` 等（无 region/endpoint） |
| `aliyun-ram accounts get <id>` | GET `/api/aliyun-ram/accounts/{id}` | admin 会话 | 详情（含 `usedBy`/`usageCount`） |
| `aliyun-ram accounts create` | POST `/api/aliyun-ram/accounts` | admin 会话 | `--name --access-key-id* --access-key-secret*` 必填（成对）；`--description --status`；破坏性确认（`--yes`） |
| `aliyun-ram accounts update <id>` | PUT `/api/aliyun-ram/accounts/{id}` | admin 会话 | 部分更新；AK/SK 成对；破坏性确认（`--yes`） |
| `aliyun-ram accounts delete <id>` | DELETE `/api/aliyun-ram/accounts/{id}` | admin 会话 | 仍被任一服务（短信/域名通道）绑定 → 409 `E_CONFLICT`（`ON DELETE RESTRICT`）；破坏性确认（`--yes`） |
| `aliyun-ram accounts test <id>` | POST `/api/aliyun-ram/accounts/{id}/test` | admin 会话 | 通用探针（STS GetCallerIdentity，无 RegionId），返回 `ok/provider`（`aliyun-sts`）`/latencyMs/checkedAt` 并持久化 `lastCheckOk`/`lastCheckedAt`；失败 502 `E_ALIYUN_PROVIDER` |
| `sms ram-accounts list` | GET `/api/sms/ram-accounts` | `sms:read` | 建通道时可选 RAM 账户（id/name/description/accessKeyIdMask/status），需 admin 或 `sms:admin` |

短信通道的 `ramAccountId` 必须指向存在且 `active` 的 RAM 账户（否则 400 `E_VALIDATION`）；
账户停用后绑定它的通道发送/测试/同步返回 409；删除被绑定账户 409。通道 CLI 以
`--ram-account-id` 引用凭据，并以 `--region`（默认 `cn-hangzhou`）/`--endpoint`（可选，默认
`https://dysmsapi.aliyuncs.com/`）保存自有参数；`channels list/get` 输出 REGION/ENDPOINT 与
RAM 账户名/状态/掩码。审计记 `aliyun.ram.account.create|update|delete|test`，不含明文。

## 域名管理（domains）

域名服务建立自己的 `domain_channels`（绑定通用 RAM 账户），域名与解析记录实时经 AliDNS 读写
（不落 Hive 数据库）。权限＝能力 `domains:read|domains:write`（write 蕴含 read，`domains:release`
蕴含两者；admin 直通）+ 令牌 scope `domains:read|domains:write`。域名管理 internal-only：迁移 0049
把 `domains:*` 的 `realm_scope` 回填为 `internal` 并清理 external 存量授权；外部账号在能力校验前即
403 + failed 审计 `reason=realm_external`，不受是否持有能力或应用状态影响。域名范围授权（`**.` 子树）
数据模型（迁移 0049 的 `capability_grant_domain_scopes` 关联表，仅直接授权、无组织继承）与入口强制
已支持：有范围行的授权仅能读/写授权子树内的域名（列表按范围过滤，单通道扫描上限 1000 域名，范围外
记录读写 403 + `reason=domain_scope_denied`，审计 meta 含 `domainScopes`/`domainScopeCount`），通道/RAM
管理端点要求无范围限制的授权（否则 403 + `reason=domain_scope_channel_denied`）；无范围行的授权保持
全量行为；分配 API/UI 暂未开放。

| 操作 | HTTP | token scope | 说明 |
|---|---|---|---|
| `domains ram-accounts list`、`domains channels list/get`、`domains list`、`domains records list` | GET | `domains:read` | 只读；通道只回掩码/账户名/状态；`domains list` 缺省选最高优先级 active 通道；无可用通道 409 |
| `domains channels create/update/delete` | POST/PUT/DELETE | `domains:write` | 创建/更新/删除域名通道；绑定账户须 active；endpoint 空＝默认 `https://alidns.aliyuncs.com/`（生产仅允许 https `alidns.*.aliyuncs.com`）；写 `domain.channel.*` 审计 |
| `domains channels test` | POST | `domains:write` | DescribeDomains 探针，返回 `provider:"aliyun-dns"`；失败 502 `E_ALIYUN_PROVIDER`；写 `domain.channel.test` 审计 |
| `domains records create/update/delete` | POST/PUT/DELETE | `domains:write` | 解析记录写操作（rr/type/value 必填；创建默认 TTL 600、priority 0、line `default`；显式 TTL 须 600–86400，CLI/HTTP 越界报 400 `E_VALIDATION`；更新省略 ttl/priority/line 时保持原记录值）；写 `domain.record.*` 审计（meta 含 domainName/rr/type，不含密钥/上游原文） |

绑定 RAM 账户 disabled 或凭据缺失返回 409 `E_CONFLICT`/503；所有响应 `Cache-Control: no-store`；
上游错误固定文案不回显原文。CLI 写操作（通道/记录的 create/update/delete）需 `--yes`。
