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

短信服务（`/api/sms/*`）在分组成员角色（viewer/operator/manager）与 `sms:*` 能力之外，对机器
凭据要求显式 scope；浏览器会话仍以能力/分组为准。

| 操作 | HTTP | token scope | 说明 |
|---|---|---|---|
| groups list/get、members list、channels list/get、signatures list、templates list/get、messages list/get、usage | GET | `sms:read` | 只读；仅返回可访问分组 |
| `POST /api/sms/send`、`POST /api/sms/messages/{id}/sync` | POST | `sms:send` | 发送/同步（分组 operator+、全局 `sms:send` 或 `sms:admin`；`sms:write` 仅为编辑模板，不含发送） |
| groups 创建/删除 | POST/DELETE | `sms:write` | 需 admin 或 `sms:admin` 能力 |
| groups 更新、members/channels 写操作、`POST /api/sms/channels/{id}/test` | PUT/PATCH/DELETE/POST | `sms:write` | 需分组 manager、`sms:admin` 或 admin |
| signatures/templates 创建/更新/删除/审核 | POST/PUT/DELETE | `sms:write` | 需分组 manager 或全局 `sms:write`+（`sms:admin` 蕴含） |

访问默认范围由 `sms_group_members` 决定；`/api/auth/me` 为分组成员派生 `sms:read|send|write`
（source=group），并为已存储的全局 `sms:send|write|admin` 补齐蕴含条目的 `/me` 发布
（`sms:admin` ⇒ `sms:write` + `sms:send` + `sms:read`；`sms:write`/`sms:send` ⇒ `sms:read`；
`sms:write` 不蕴含发送），使控制台 `can(x)` 与服务端排序一致。
审计只记事实行，号码/正文/模板参数/通道密钥永不进审计。
