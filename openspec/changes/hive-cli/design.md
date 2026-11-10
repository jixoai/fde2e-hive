# Design: hive-cli

> 状态：规格（本 change 不写实现）。标杆＝`cloudflare/cf` 仓库实测（2026-11-10 @ main 快照，
> 经 GitHub API 全文读取：README.md、AGENTS.md、docs/architecture.md、docs/design-history.md、
> packages/cli/{AGENTS.md,package.json,src/index.ts,src/commands/hand-written.ts,
> src/lib/global-options.ts,src/commands/cli/search.ts}）。下文出处一律用「cf 仓·文件:行」。

## 1. 标杆结论（cf 实测，含出处）

| # | 结论 | 出处（cf 仓） |
|---|---|---|
| C1 | **生成式命令树**：`pnpm generate` 拉取固定版本 OpenAPI → 为 CLI 受众过滤 → forge（wasm 插件）生成 `src/commands/_generated/`（yargs 命令模块 + `_operations/` + `_meta/{commands,hand-written-commands,schemas}.json`）；生成物入库、**禁手改**（★ 每次 generate 整体重写）；CI 在 `pnpm check` 后若 `_generated/` 有 modified/deleted/untracked 即失败 | docs/architecture.md:138-176（Pipeline/输出清单）、:367-374（DO NOT EDIT）、:125-126（CI 漂移即红）；AGENTS.md:64-66 |
| C2 | **手写注册表 splice**：`src/commands/hand-written.ts` 是唯一注册表（纯数据、零 import，供生成器打包），五种 kind：`root` / `leafOverride`（覆盖生成叶，须带漂移守卫测试）/ `leaf`（无 API 操作的附加叶）/ `subgroup`（整棵子树拼进生成树，如 `d1 migrations`）/ `parentOverride`（只改展示）；根命令经 `lazyCommand` 懒加载保启动性能 | docs/architecture.md:560-637（Hand-written command directories）、:361-365（Lazy）；hand-written.ts:25-73（类型）、:77-358（注册表实录） |
| C3 | **Agentic 三件套**：① `cf cli search`＝MiniSearch 索引 `_meta/commands.json`（command/summary/description/keywords/context 五字段，boost 命令名 8，前缀+模糊 0.2，**top5**）；② **JSON 默认输出**，无全局 `--json/--ndjson/--pretty/--format`（"Output is JSON by default"；人类 TTY 美化高亮、agent 侧省上下文）；③ `cf schema <command>` 直出该操作的 JSON schema（`_meta/schemas.json` 含「哪个 flag 填哪个 path/query 参数」）；另备 `cf tools`（MCP 工具定义 dump）与 `cf complete`（@bomb.sh/tab 运行时解析命令树） | src/commands/cli/search.ts:36-63；design-history.md:61（JSON 默认+保留名）；architecture.md:173（schemas.json）、:216-218（`cf schema`）、:57（`cf tools`）、:198-201（complete）；README.md（"JSON is the default interface, pretty printed for humans and condensed for agents"） |
| C4 | **UX voice 与 stdout/stderr 纪律**：banner 交互命令打一次 stderr、`--version` 另打纯版本到 stdout；spinner＝braille 帧+计时、仅 stderr+TTY+非 CI、`*_QUIET=1` 可关；错误块＝`APIError` 标题+加粗 `[code]`+暗色 `HTTP <status>` 尾；删除确认 clack.confirm、**仅 `--force` 绕过**、非交互打 "non-interactive; pass --force to confirm"、拒绝 `└ Aborted.`；成功 `✓ <label>` 打 stderr、`--quiet` 隐藏；**stdout 只承载命令输出**，空结果 stdout 完全为空；裸命令＝splash；语义色彩 helper 禁调用点硬编码 ANSI | docs/architecture.md:745-777（UX Conventions）、:646-664（确认/force）、:677-697（Output）；AGENTS.md:117-121 |
| C5 | **旗标所有权与保留名政策**：`flagOwnership` 单一政策（`src/lib/global-options.ts`，生成器与运行时共享）；API 字段**永不**占用 CLI 保留名（`--json/--ndjson/--pretty/--remote/--cwd/--config/-c/--experimental-*/单字母`），生成期即报错并点名操作/字段；未来跨切旗标先入 `FUTURE_OPTION_NAMES`；每条生成命令带 `--dry-run`，body 操作带 `--body`（`@path` 喂文件），上传带 `--file`，破坏性带 `--force/-f`；**"Always `--force`, never `--skip-confirmations`/`--yes`/`-y` variants"**；token 解析顺序：临时账户 → `CLOUDFLARE_API_TOKEN` → 存储 OAuth | docs/architecture.md:779-821（Global Flags/Reserved names）、:800-804（保留名报错）；global-options.ts:104-131（名清单）、:161-181（flagOwnership）；design-history.md:59-62（--force/JSON 默认） |
| C6 | **认证与分发姿态**：`cf auth login` 默认 **OAuth 2.0 Device Authorization Grant（RFC 8628）**——打印验证 URL+user code、容器/Codespaces/SSH 可用、不驻留回调服务器；`--no-device` 才启用 authorization-code+PKCE 与 `localhost:8877` 回调（`--no-browser` 禁开浏览器）；全局安装姿态（`npm i -g cf`，权限范围 `cf *` 而非 `npx *`）、Wrangler-2 式本地 pin 委派（全局 cf 重执行项目内 pin 的 cf；`CF_DELEGATION`/`CF_DELEGATION_PID`/`CF_DELEGATING_CLI_VERSION` 哨兵；持久状态跨版本兼容、schema 变更须迁移）；发行＝Changesets + pkg.pr.new 预览版 + npm 可信发布 OIDC | design-history.md:152-161（device grant）、:78-88（全局安装/委派/状态兼容）、:89-118（单二进制提案与体量估算，未上线）；architecture.md:244（token 加载）、:264（delegation 哨兵）、:943-957（Publishing） |
| C7 | **派发子进程的凭据纪律**：起子进程/委派前必须显式评审「子进程是否应继承来自文件的 Cloudflare 凭据」——**默认不继承**，逐命令登记排除表；跨平台（Win/Linux/macOS）对进程生成、信号与退出码、终端行为一一覆盖 | AGENTS.md:92-110（Dotenv/子进程）、:36-41（跨平台） |
| C8 | **测试姿态**：vitest+MSW 单测/命令级测试（67 文件）；`usecases/` 每命令 YAML 场景目录；`e2e/` JSON fixtures 驱动生成式 bash runner 打真账号（out-of-band）；启动性能 benchmark（hyperfine `cf --help` 冷启） | docs/architecture.md:107-136；AGENTS.md:124-156 |

对照件（wrangler，仅作事实引用）：`wrangler login` 本地回调默认 `localhost:8976`
（`--callback-port` 可改）、凭证默认落 `~/.config/.wrangler/config/default.toml` 明文 TOML
（`--use-keyring` 时 AES-256-GCM + OS keychain）；`CLOUDFLARE_API_TOKEN` 恒优先于 OAuth；
`wrangler whoami --json` 未认证时**非零退出**。出处：Cloudflare 文档
<https://developers.cloudflare.com/workers/wrangler/commands/general/>（login/logout/whoami
节）；<https://developers.cloudflare.com/workers/wrangler/system-environment-variables/>。

## 2. 总体架构

```
┌───────────────────────── 单一信源 ─────────────────────────┐
│ apps/api 操作目录（operation catalogue，TS/JSON）            │
│  每条 = operationId/method/path/summary/audience/参数约束     │
│  → 构建期产出 openapi/hive.openapi.json                      │
│  → CI 门：目录 ↔ 实际路由 ↔ CLI 生成物 三方一致               │
└──────────────┬──────────────────────────┬──────────────────┘
               │ 生成                      │ 手写
┌──────────────▼──────────────────────────▼──────────────────┐
│ apps/cli（@fde2e-hive/cli，bin=hive）                        │
│  src/commands/_generated/  （禁手改，随目录再生成）            │
│  src/commands/hand-written.ts（注册表，纯数据；kind 对齐 cf）  │
│  src/api/（薄请求运行时 Client/ApiError/Page，唯一请求路径）    │
│  bin/hive 薄壳：本地 pin 委派 → 产品派发预解析 → 加载完整 CLI   │
└──────────────┬──────────────────────────────────────────────┘
               │ `hive <product> …`
┌──────────────▼──────────────────────────────────────────────┐
│ 各产品 CLI（omni/…；hive-<product> 或自注册清单 hive.product.json）│
└─────────────────────────────────────────────────────────────┘
```

三条承重设计（全部来自 cf，见 §1）：

1. **API 层优先**（cf 的立项自测：「Should users of the API also have access to this?」
   ——design-history.md:191-208）：每一条 CLI 能力先问「API 消费者是否也该有」——是，则进
   操作目录/API；不是（纯本地编排）才进手写注册表并带漂移/边界说明。
2. **`src/` 产品无关**（architecture.md:280-304）：`index.ts` 与 `lib/` 不得出现产品名分支；
   产品差异留在操作目录（生成侧）或手写命令目录内（有界例外）。
3. **唯一请求路径**：所有 API 调用经 `src/api/`（生成命令与手写命令同路径），禁 ad-hoc fetch。

## 3. 命令树

### 3.1 生成命令（操作目录 → 命令；group/leaf 由目录的 tags/operationId 决定）

| 操作（hive API） | 命令 | 说明 |
|---|---|---|
| `GET /api/auth/me` | `hive accounts me` | 当前账号快照（含 mustChangePassword） |
| `POST /api/accounts/sub` | `hive accounts sub create <name>` | 开子账号（一次性初始密码） |
| `GET /api/accounts/sub` | `hive accounts sub list` | 可见范围＝后端既有语义 |
| `GET /api/capabilities`（新增薄路由） | `hive capabilities list` | 有效能力（含继承标注） |
| `GET /api/domains/options` | `hive domains options` | 选项单一信源 |
| `POST /api/domains` | `hive domains create` | service+target 申请 |
| `GET /api/domains` | `hive domains list` | |
| `POST /api/domains/:id/release` | `hive domains release <id>` | 破坏性（确认） |
| `GET /api/tunnels/options` | `hive tunnels options` | |
| `POST /api/tunnels` | `hive tunnels create` | 一次性通道令牌回显 |
| `GET /api/tunnels` | `hive tunnels list` | |
| `GET /api/tunnels/:id`（新增薄路由） | `hive tunnels show <id>` | owner/admin |
| `DELETE /api/tunnels/:id` | `hive tunnels revoke <id>` | 破坏性（确认） |
| `GET /api/webrtc/ice` | `hive turn credentials get` | 短期 TURN 凭证（no-store） |
| `POST /api/tokens` | `hive tokens create <name>` | 一次性明文回显 |
| `GET /api/tokens` | `hive tokens list` | 永不含明文 |
| `DELETE /api/tokens/:id` | `hive tokens revoke <id>` | 破坏性（确认） |
| `GET /api/admin/accounts` | `hive admin accounts list` | audience=admin |
| `POST /api/admin/accounts` | `hive admin accounts create` | |
| `POST /api/admin/accounts/:id/ban` | `hive admin accounts ban <id>` | 破坏性 |
| `POST /api/admin/accounts/:id/unban` | `hive admin accounts unban <id>` | |
| `POST /api/admin/accounts/:id/reset-initial-password` | `hive admin accounts reset-initial-password <id>` | |
| `GET/PUT /api/admin/accounts/:id/capabilities` | `hive admin accounts capabilities get\|set <id>` | set＝整套替换 |
| `POST/DELETE .../capabilities[/:capability]` | `hive admin accounts capabilities grant\|revoke <id> [capability]` | |
| `POST/GET /api/admin/invites`、`POST /api/admin/invites/:id/revoke` | `hive admin invites create\|list\|revoke` | |
| `GET/PUT /api/admin/settings/auth` | `hive admin settings auth get\|set` | |

生成器规则（对表 cf）：path 末段参数 → 位置参数（`subject`）；其余 path 参数 → 必填
`--flag`；路径/query/body 的字段名与 `hive schema` 输出一一对应；audience=internal 的操作
不下发到命令树（除非显式 `--all`，cf 的 `cli-audience.ts` 同构）。

### 3.2 手写命令（注册表；kind 语义照搬 cf）

| kind | 命令 | 说明 |
|---|---|---|
| root | `hive auth login\|logout\|whoami` | 隐藏别名 `hive login`；`hive auth introspect`（服务级，默认隐藏） |
| root | `hive cli search <query>` | 命令搜索（top5） |
| root | `hive schema [command..]` | 操作 JSON schema 直出 |
| root | `hive complete [shell]` | shell 补全（运行时读命令目录） |
| root | `hive settings get\|set\|unset\|path` | 全局配置读写 |
| root | `hive products list\|info\|link\|unlink` | 产品发现与注册 |
| root | `hive init [directory]`（P2） | 写最小 `hive.config.ts` |
| root | `hive tools`（P2） | MCP 工具定义 dump（对齐 `cf tools`） |
| subgroup | （预留） | 未来无对应 API 操作的多步编排（如 `hive d1` 类的本地簿记）走此 kind |
| leaf | （预留） | 附加到生成树的本地工作流叶 |

命名纪律：手写 root 名、生成 product 名、产品名三方不得冲突——注册表与产品注册表做
生成期 lint（cf 的 collision guard 同构，architecture.md:622-625）。
`logout`/`whoami` 仅存于 `hive auth` 之下、`login` 另有隐藏别名 `hive login`（与 cf
的 root/别名布局一致，hand-written.ts:85-91）。

## 4. 聚合派发协议（`hive <product> <args…>`）

### 4.1 解析顺序（第一个非 flag token 命中内建命令则内建优先，否则按产品解析）

1. 项目级 `hive.config.ts` 的 `products.<name>.bin` 覆盖（显式指定，最高优先）；
2. 项目 `node_modules/.bin/<bin>`（项目 pin 版本优先，cf 的本地 pin 委派先例，
   design-history.md:78-88）；
3. PATH 上的 `hive-<product>`（专名 shim，避免与产品原称冲突）；
4. PATH 上的注册表 bin 名（内建注册表 ∪ `~/.config/hive/products.d/*.json` 清单）。
5. 全部未命中：stderr 打印安装指引（注册表/清单提供的安装命令与文档链接）＋
   `hive products info <name>` 提示；stdout 为空；**退出码 127**。

### 4.2 透传契约（产品 CLI 只需遵守这些就可被聚合）

- **argv 逐字透传**：`hive omni status -v` → 子进程收到 `status -v`（不做任何改写/插入）；
- **stdio 继承**：stdin/stdout/stderr 全继承（子进程直接占据 TTY；交互、流式输出、
  行缓冲一律不失真）；
- **退出码保真**：子进程退出码＝hive 退出码；子进程被信号终结时 hive 以 `128+signo`
  退出（130=SIGINT）；
- **信号转发**：SIGINT/SIGTERM/SIGHUP 转发给子进程（前台进程组语义）；
- **环境注入（最小）**：注入 `HIVE_CLI=1`、`HIVE_CLI_VERSION=<ver>`、`HIVE_PRODUCT=<name>`；
  **默认不注入 `HIVE_API_TOKEN` 及一切凭据类变量**（对表 cf 的子进程凭据纪律，
  cf AGENTS.md:92-110）；产品如需 hive 上下文须在清单 `capabilities.consumesHiveContext`
  声明，后续版本再开 opt-in（v1 一律不注入）；
- **`--dry-run`**：打印解析结果（目标 bin 的绝对路径 + argv），不执行（P0 即有）；
- **不递归**：`hive-<product>` 再次调用 `hive` 时以 `HIVE_PRODUCT` 防环（子进程若也是
  hive 系，检测到哨兵即直通到底层实现，cf 的 `CF_DELEGATION` 防环同构）。

### 4.3 产品接入协议（自注册清单文件方案）

产品仓库在**其 CLI 包内**放 `hive.product.json`（构建产物中与 bin 同目录），schema v1：

```json
{
  "schemaVersion": 1,
  "name": "omni",
  "bin": "omni",
  "version": "1.13.0",
  "description": "Omni 本机运行时（Agent 工位）",
  "docs": "https://…/omni",
  "installHint": "npm i -g fde2e-omni",
  "minHiveCli": "0.1.0",
  "capabilities": { "consumesHiveContext": [] }
}
```

发现与注册：

- **自动（无需产品改动）**：凡有 `hive-<name>`（PATH）或注册表内置 bin 名的产品即刻可派发；
- **清单注册**：`hive products link <bin|path>` 读取同目录 `hive.product.json` 落
  `~/.config/hive/products.d/<name>.json`（原子写、0600）；清单非法（缺字段/schemaVersion
  不识别/与内建命令名冲突）→ 明确报错不崩（stderr + 退出码 1）；
- **展示**：`hive products list`（JSON 默认）合并内建注册表 ∪ 本地清单 ∪ 探测结果，
  字段 `{name, installed, resolution, version, source: builtin|manifest|config, installHint, docs}`；
  `hive products info <name>` 单品详情；`hive products unlink <name>` 摘除本地清单；
- **内置注册表**：随 CLI 发版的静态清单（首批＝omni，对表主仓 PRODUCT-UNIVERSE.md 命名，
  不凭记忆起名）；代码位置 `src/products/registry.ts`（数据 + 类型，生成期 lint）。

## 5. 认证与 API 令牌

### 5.1 令牌方案选型

| 维度 | A. better-auth `apiKey` 插件（推荐） | B. 自建 PAT 表 |
|---|---|---|
| 表/迁移 | 插件生成 SQL，人工审读固化进 `0005_ba_apikey.sql`（延续 README 依赖升级纪律既定流程） | 自建表 + 自建哈希/比较/轮转 |
| 存储安全 | **默认哈希存储**（`disableKeyHashing` 官方明确带安全警告、强烈不建议关；二次存储键 `api-key:${hashedKey}`） | 自研，风险自担 |
| 一次性回显 | create 返回含 `key` 的对象；list/get 返回**除 `key` 外**的全部详情 | 自研 |
| 元数据 | `prefix`/`start`（前 6 字符存库便于辨识）、`name`、`metadata`、`permissions`（statements 模型）、`expiresAt` | 自研 |
| 过期策略 | `keyExpiration.defaultExpiresIn`（默认 null）、`minExpiresIn` 默认 1 天、`maxExpiresIn` 默认 365 天 | 自研 |
| 限流 | 插件级 `rateLimit`（enabled/timeWindow/maxRequests） | 自研 |
| 校验 | `auth.api.verifyApiKey`（可带 permissions 检查）+ `POST /api-key/verify` | 自研 |
| 端点 | `/api-key/{create,verify,get,update,delete,list}` + 过期清理 | 自研 |
| 与引擎一致 | 同一 better-auth 实例（1.7.18 锁版）、同一连接池、事务语义一致；`accounts` spec 已定「新增认证方式以插件或新增表 additive 演进」 | 与既有原则相悖 |

出处：<https://www.better-auth.com/docs/plugins/api-key>（端点、create 一次性回显、列表
不回显 key、permissions 可选校验）、
<https://www.better-auth.com/docs/plugins/api-key/reference>（options 全表：`defaultKeyLength`
默认 64、`startingCharactersConfig.charactersLength` 默认 6、`keyExpiration.*`、
`rateLimit.*`、`disableKeyHashing` 警告全文）。

**选 A**。B 的一切（哈希、常量时间比较、撤销、限流、作用域、迁移）都是插件已交付且被
上游安全维护的面；自建只重复造轮子。

### 5.2 服务端设计（apps/api 侧）

- **插件接线**：`createAuth()` 增 `apiKey({})` 插件（`configId` 用默认 `"default"`）配置：
  `defaultPrefix: "hive_"`、`keyExpiration: { defaultExpiresIn: 30d, maxExpiresIn: 90d,
  disableCustomExpiresTime: false }`、`requireName: true`、`enableMetadata: false`（v1）、
  `rateLimit: { enabled: true, timeWindow: 60s, maxRequests: 120 }`。
- **薄包装路由 `/api/tokens`**（进操作目录）：create/list/revoke。
  - `POST /api/tokens`：入参 `{name, scopes[], expiresInDays?}`；scopes 白名单校验
    （v1 集见下）；调 `auth.api.createApiKey`（`userId`=当前会话用户；**不接受**
    `userId` 别值）；写 `auth_events` `token.create`（meta：tokenId/name/scopes/expiresAt，
    无明文）；**唯一一次**在响应回显 `token` 明文；创建审计失败 fail-closed（撤销刚建的
    key 再返 5xx）；
  - `GET /api/tokens`：仅当前用户；字段 `{id, name, start, scopes, expiresAt, createdAt,
    lastRequest}`，MUST NOT 含明文或可逆凭证；
  - `DELETE /api/tokens/:id`：仅属主（或 admin 审计场景另立）；幂等；写 `token.revoke`。
- **鉴权集成**：`/api/*` 的机器面（非浏览器域）新增 token 鉴权中间件：`Authorization:
  Bearer hive_…`（或 `x-api-key`）→ `verifyApiKey` → 构造与服务端 introspect 等价的
  账号快照（banned 拒 403 `E_TOKEN_BANNED`；`mustChangePassword` 拒 403
  `E_PASSWORD_CHANGE_REQUIRED`——机器凭据不豁免强改密门）；scope 不满足 → 403
  `E_TOKEN_SCOPE`。浏览器会话路径不受影响（cookie 优先级与 Origin 门不变）。
- **改密即吊销**：改密成功事务内吊销该账号**全部** API 令牌（把 accounts spec 的
  「改密全吊销会话」基线扩展到机器凭据，防止「改密后旧凭据仍可用」的漏洞面）。
- **scope 语义（v1 白名单）**：`account:read`、`domains:read`、`domains:write`、
  `tunnels:read`、`tunnels:write`、`turn:read`、`tokens:read`、`tokens:write`；
  admin 类操作**不**可授予个人令牌（admin 面仍限网页会话）。scope 映射到操作目录的
  每条 operation（目录字段 `scopes`），中间件按目录校验——单一信源。
- **service 级 introspect 不变**：`POST /v1/introspect` 仍只服务签名（用户令牌不可调用）；
  `hive auth introspect` 是内部调试命令（`HIVE_SERVICE_SECRET` env），默认隐藏在 help。

### 5.3 `hive auth login` 两条路径

- **路径 A（默认）：浏览器授权回环**
  1. CLI 起 `127.0.0.1` 回环监听（随机端口；`--callback-port` 可指定；MUST NOT 绑定
     0.0.0.0）；
  2. 生成 `state`+PKCE `code_challenge`，打开
     `https://hive.fde2e.com/cli/authorize?port=…&state=…&challenge=…`（`--no-browser`
     则打印 URL；远程 SSH 场景指引把该 URL 在本地浏览器打开后手填回调 URL）；
  3. 用户在网页（已登录会话）看到服务器名/端口/申请的 scope，点「批准」→ 网页以
     `code` 回跳 `http://127.0.0.1:<port>/callback`；CLI 校验 `state` 后以
     `code+verifier` 调 `POST /api/cli/token` 换一次性令牌（服务端此刻才调
     `createApiKey`，name 固定 `cli-<hostname>`，scope 固定集合）；
  4. 校验（`whoami`）成功 → 落盘；失败 → 不留痕。
  超时（默认 120s，可配）后关闭监听并给出可行动指引（重试或改用 `--token`）。
- **路径 B：粘贴 token**：`hive auth login --token hive_…`（参数形式会被 shell 历史记录，
  help 里明示优先用 `--token -`/交互掩码；非 TTY 时从 stdin 读一行）。粘贴后立即
  `whoami` 校验，成功落盘。
- 非 TTY 且未给 `--token`：MUST NOT 静默等待——明确报错并指引（CI 用 `HIVE_API_TOKEN`）。
- `hive auth logout`：删除本地凭据；凭据含 tokenId 时 best-effort 调
  `DELETE /api/tokens/:id` 撤销服务端（失败仅警告，不阻塞）；`HIVE_API_TOKEN` 提供凭据时
  提示「该来源不受 logout 影响，请到网页撤销」。
- `hive auth whoami`：JSON 默认输出
  `{user: {id, username, kind, parentAccountId, status}, capabilities: [...],
  authSource: "env-token"|"stored-token"|"none", token?: {id, name, scopes, expiresAt},
  apiBase}`；未认证时 stderr 指引 `hive auth login` 且 **`whoami --json` 非零退出**
  （对照 wrangler whoami --json 语义）。

### 5.4 落盘与优先级

- `~/.config/hive/credentials.json`（目录 0700、文件 0600；`XDG_CONFIG_HOME` 尊重）；
  写盘原子（tmp+rename）；内容 `{schemaVersion, token, tokenId?, name, scopes, expiresAt,
  apiBase}`。
- 优先级：`HIVE_API_TOKEN`（env）＞ `credentials.json` 存储凭据 ＞ 无（需登录）。
  与 cf 的 `CLOUDFLARE_API_TOKEN → stored OAuth` 同构（architecture.md:244,796）。
- OS keychain 支持列为后续（保留 `--use-keyring` 名称），v1 文件 0600 已满足基线。
- **日志卫生**：token 明文 MUST NOT 出现在任何 stdout/stderr/日志/`--debug` 输出
  （统一脱敏过滤器；错误路径也不回显）。

## 6. 输出与交互契约（voice 对齐 cf）

### 6.1 输出纪律

- **JSON 默认**：结构化命令的 stdout 输出＝该操作的响应 payload（与生成命令一一对应；
  薄请求运行时 unwrap 信封）。TTY+颜色支持 → 美化+语法高亮；非 TTY → **单行压缩 JSON**
  （agent 省上下文）；原始载荷端点（如未来 `--text` 类）直写 stdout。
- **stdout 只承载命令输出**；null/undefined 结果 stdout 完全为空；成功行 `✓ <label>`
  走 stderr 且 `--quiet` 隐藏；`result_info` 类分页元数据走 stderr 单行（不污染 stdout 的
  `jq` 管道）；warnings/prompts/fixes **永不**被 `--quiet` 隐藏。
- **颜色降级**：`NO_COLOR`（任意值）与 `TERM=dumb` 关闭颜色；非 TTY 关闭；输出字节在
  无颜色时与 JSON 原文等价（测试断言）。banner/错误块/spinner 全部走语义色 helper，
  禁调用点硬编码 ANSI（对表 cf architecture.md:750-755）。
- **稳定性承诺**：结构化输出的 schema ＝ `hive schema <op>` 直出的该操作 schema；
  演进 additive-only（新增字段必须先入目录、随 CLI minor 发）；不引入包裹信封；
  `hive --version` 与目录/生成器的版本对应关系记录在 `hive schema --meta`。

### 6.2 全局旗标（v1 live）与保留名

live：`--help/-h`、`--version/-v`、`--quiet/-q`。每命令附加（生成期强制）：`--dry-run`；
body 操作 `--body`（字符串字段及 `@path` 喂文件）；上传类 `--file`；破坏性 `--force/-f`。

保留名（生成期强制，API 字段永不得占用；`src/lib/global-options.ts` 单一政策）：

| 保留名 | 预留给 |
|---|---|
| `--remote` | 未来「强制生产路由」开关 |
| `--cwd` | 换工作目录执行 |
| `--config/-c` | 显式配置文件路径 |
| `--json`/`--ndjson`/`--pretty` | 输出形态开关（**JSON 已是默认**；预留将来默认转人读时的切换） |
| `--profile` | 多档凭据（v1 单凭据；届时同 cf 的 `--profile`） |
| `--mode/-m` | `hive.config.ts` 函数式导出求值模式 |
| `--experimental-*` | 未发布特性门禁命名空间 |
| 任意单字母 | 别名保留 |

未注册的保留名以严格 yargs 拒绝（unknown option，exit 2）；新增跨切旗标必须先入
`FUTURE_OPTION_NAMES` 再发版（对表 cf，architecture.md:821 + global-options.ts:123-131）。

### 6.3 交互与确认

- **缺参补全**（仅有 TTY 时）：必填字符串 → text 提示；枚举 → 选择列表（choices 列出）；
  敏感字段（token 粘贴等）→ 掩码输入；敏感字段在非 TTY 时允许从 stdin 管道读一行
  （`printf '%s' "$TOKEN" | hive auth login --token -`）；非敏感字段不隐式消费 stdin；
  非 TTY 缺参 → 统一 `--<flag> is required` 错误（枚举附 choices），exit 2。
- **破坏性确认**：revoke/release/ban/delete 等走确认提示；**仅 `--force/-f` 可跳过**；
  非交互（非 TTY/CI）→ stderr 打 "non-interactive; pass --force to confirm" 并以 exit 1
  中止；用户在提示中拒绝 → stderr `└ Aborted.`，exit 1；**不提供** `--yes/-y/
  --skip-confirmation`（严格解析拒绝）。
- **错误块**：`APIError` 标题 + 加粗 `[code]` + message + 暗色 `HTTP <status>` 尾；
  status 级 hint（401 → 指 `hive auth login`；403 → 指权限/能力；404 → 指资源名/ID）；
  下一步或修复建议独立成行、命令样式（对表 cf architecture.md:763-776）。
- **banner/spinner**：交互命令启动打一次紧凑品牌头到 stderr（含 `--version`；同时
  `--version` 打印纯版本到 stdout）；spinner 仅 stderr+TTY+非 CI（`HIVE_QUIET=1` 关）；
  标签只用动词（Creating/Deleting/Loading）。
- **splash**：裸 `hive` 打品牌头 + 起步清单（`hive auth login`、`hive cli search`、
  `hive products list`）+ 文档链接。

### 6.4 帮助与命令发现

- 每层 `--help` 由 yargs 渲染（root/group/command 全覆盖）；`hive <product> --help`
  在未装该产品时打安装指引（不报 unknown command）。
- **agent 指引块**：检测到 agent 环境（环境变量标记探测）时，`--help` 前缀一段
  “命令发现指引”（STOP 块）：先 `hive cli search "<任务描述>"`（返回五个紧凑 JSON 命中）
  → 选优 → `<命令> --help` → 需要请求细节替换为 `hive schema <命令>`；查询保持匿名
  （不携敏感值）。对表 cf src/index.ts:116-135。
- `hive cli search <query>`：MiniSearch 索引完整命令目录（生成+手写合并的
  `_meta/commands.json`）；top5；隐藏命令与 `search.exclude` 不出现。
- `hive schema [command..]`：直出该操作 JSON schema（含每个 flag ↔ path/query/body 字段
  的映射说明）；未知命令 → 明确错误 exit 2。
- `hive complete <bash|zsh|fish|powershell>`：运行时解析命令目录输出补全脚本
  （对齐 cf 的 @bomb.sh/tab 姿态，不预生成静态脚本）。

### 6.5 退出码表（hive 自有契约，测试可断言）

| 码 | 语义 |
|---|---|
| 0 | 成功（含 `--dry-run` 预览、`whoami` 成功、`search/schema` 成功） |
| 1 | 运行失败：API 错误、未认证、强改密门、确认被拒（Aborted）、配置错误、清单非法 |
| 2 | 用法错误：未知 flag/命令（严格解析）、非 TTY 缺必参、非法枚举值 |
| 127 | 产品 CLI 未安装（聚合派发未命中） |
| 130 | 被 SIGINT 中断（或获 128+signo） |

`whoami --json` 未认证：exit 1（非零），JSON 仍输出 `authSource:"none"` 便于脚本判定。

## 7. 配置

### 7.1 全局：`~/.config/hive/config.json`（0600）

```json
{
  "schemaVersion": 1,
  "apiBaseUrl": "https://hive.fde2e.com",
  "defaultAccount": { "id": "…", "sub": "…" },
  "products": { "omni": { "bin": "/abs/path", "args": [] } }
}
```

- 读写经 `hive settings get|set|unset|path`（`set` 走原子写）；`defaultAccount.sub` 存在时
  机器面请求以子账号视角执行（服务端仍校验会话/令牌属主）。
- `HIVE_API_BASE_URL` env 可覆盖（测试/本地栈用）；provider 端点、凭据一律不进此文件
  （凭据单独 `credentials.json`）。

### 7.2 项目级：`hive.config.ts`（最小可用子集，对照 `cloudflare.config.ts`）

```ts
import { defineConfig } from "@fde2e-hive/cli/config";
export default defineConfig({
  api: { baseUrl: "https://hive.fde2e.com" },
  account: { id: "…", sub: "…" },
  products: { omni: { bin: "./node_modules/.bin/omni", args: [] } },
});
```

- 类型经包导出子路径 `@fde2e-hive/cli/config`（LSP 服务人+agent）；运行时由 Node ≥24
  原生 TS（本仓既有跑法：`node src/index.ts`，无构建步骤）加载。
- **懒校验纪律**（对表 cf design-history.md:147-151 + architecture.md:379-404）：
  常驻启动与 API 命令只读 `api`/`account` 节；`products` 节只在派发时读、只在相关命令上
  报错——某节非法不得使无关命令失败（`hive domains list` 不能因 `products` 节字段错误
  而挂）。
- 查找规则：自 cwd 向上找最近的 `hive.config.ts`；`--config/-c`（保留名）将来用于显式
  指定；无项目配置＝只用全局配置与 env。
- 优先级（明示）：**命令行 flag ＞ 环境变量 ＞ 项目配置 ＞ 全局配置 ＞ 内置默认**；
  用于 `apiBaseUrl`、`defaultAccount`、产品 bin 三个键。

## 8. hive API 规格化最小方案

**阶段一（本 change 落地口径）**：`apps/api/src/spec/operations.ts` 为**单一信源**，
导出 `OperationSpec[]`（zod schema 自校验）：`{operationId, group[], name, method, path,
summary, audience: "public"|"user"|"admin"|"internal", scopes[], pathParams/query/body 的 zod 字段
定义, resultSummary}`。构建脚本 `scripts/emit-openapi.ts` 从它产出
`openapi/hive.openapi.json`（committed）；CLI 生成器从该 JSON 生成 `_generated/`。
CI 门三连：① 重跑 emit 无 diff；② 重跑 CLI generate 无 diff（含 untracked）；③
「操作目录 operationId 集合 == 路由实际注册集合」（服务端启动自检/测试断言，防目录漏项）。

**阶段二（后续 change）**：迁移到 hono-openapi/zod-openapi 从真实路由派生 OpenAPI，
目录也由路由派生，阶段一的人工目录降级为 audience/scope/命名覆盖层（overlay）——
生成管线与 CI 门不变。

**为什么先人工目录**：现有路由混合了会话中间件、服务令牌、Origin 门与非 zod 校验路径，
一次性全面派生风险高；目录先行让 CLI 与生成门先立住，再把「目录-路由一致性」自动化
（阶段一 CI 门 ③ 已防漏）。

## 9. 发布与安装

- **仓内位置**：`apps/cli`（pnpm workspace 包 `@fde2e-hive/cli`，`bin: { hive: "bin/hive" }`；
  `bin/hive` 薄壳：本地 pin 委派 → 产品派发预解析 → 动态加载完整入口，对表 cf
  architecture.md:71-72）。
- **Node**：engines `>=24`（本仓基线；原生 TS、无 tsx/构建步骤）。
- **打包**：单入口 chunked ESM `dist/*.mjs`（顶层 root 懒加载保留动态 import 分包，
  对表 cf 的 lazy-command 协同），`_meta/` 复制到 dist 旁（`hive --help` 在全局安装后可用）。
- **安装**：
  - Phase 1（内部）：`pnpm --filter @fde2e-hive/cli pack` → `npm i -g ./fde2e-hive-cli-*.tgz`；
    开发态 `pnpm --filter @fde2e-hive/cli link --global` 或把 `bin/hive` 软链入 PATH；
    CI 每次 main 产出 tarball artifact 作预览通道（pkg.pr.new 仅适用公开仓，本仓私有——
    不采用，作为待议项列入开放问题）。
  - Phase 2：私有 npm registry 或 GitHub Packages 常态发版。
- **版本与兼容纪律**（对表 cf design-history.md:78-88）：`~/.config/hive/` 持久状态带
  `schemaVersion`，任何变更须迁移；不假设「进程树里只有一个 hive」（本地 pin 委派）。

## 10. 测试策略（对表 cf，architecture.md:107-136）

- **单测/命令级**（vitest + MSW，包内）：生成器（目录 → 命令树快照）、派发解析（伪产品
  CLI fixtures：`hive-echo`、假 `omni`、清单非法用例）、auth 流程（回环回调、PKCE/state
  拒绝、picker 掩码/管道）、输出契约（JSON 默认/压缩/NO_COLOR 字节等价/退出码矩阵）、
  配置优先级与懒校验。
- **usecases/**：每命令一个 YAML 场景（description/命令/期望 JSON/退出码/前置状态），
  生成 runner；`hive cli search`、`hive schema` 的分类断言（隐藏命令不出现等）在列。
- **e2e/**：JSON fixtures 驱动 runner 打**本地 dev 栈**（README 的 docker compose +
  dev:api/dev:web）——覆盖 login 回环、tokens 生命周期、domains/tunnels/turn 窄路径、
  派发到真 omni（可选）；out-of-band 运行，不进默认 `pnpm test`。
- **后端侧**：令牌中间件（过期/撤销/封禁/强改密/scope/rate limit）、改密吊销、审计
  fail-closed、一次性回显不回显矩阵——进 `apps/api` 既有 vitest 套件。
- **CI 门**：`pnpm generate`（CLI）+ `emit-openapi` 双漂移检查；`openspec validate --strict`。

## 11. 开放问题（需 Owner/后续 change 定）

1. **CLI 文案语言**：本规格按「人类文案中文＋机器字段/错误码英文」起草（与产品面一致）；
   agent 场景（英文更通用）如需切换，属文案层，不影响契约。
2. **`hive auth login` 默认路径**：回环（本设计默认，体验径直）vs cf 式 device grant
   （容器/无浏览器更稳但需服务端加设备授权端点）。建议 v1 回环 + 粘贴兜底，device 留
   P2；若容器化 agent 场景先行，可对调。
3. **令牌 scope 集命名**（`domains:write` 等）是否与未来 capability 名对齐——需对表
   `account_capabilities` 的既有能力字典。
4. **`hive tools`（MCP 定义）与 `hive docs search` 式文档检索**是否进 v1（本设计列 P2）。
5. **发布通道**：私有仓无 pkg.pr.new 等价物——私有 registry vs GitHub Packages vs
   tarball，取决于组织账号形态。
6. **首批接入产品清单**：内置注册表首批是仅 omni 还是全量对表 PRODUCT-UNIVERSE；
   各产品接入改造各自立 change。

## 12. 实现分组与工作量级（详见 tasks.md）

| 组 | 内容 | 量级 |
|---|---|---|
| A | 后端：API 令牌（插件+迁移+路由+中间件+scope+吊销+审计+测试） | M（2–3 人日） |
| B | 后端：操作目录 + OpenAPI 产出 + 三连 CI 门 | S–M（1–2 人日） |
| C | CLI 骨架：yargs 树 + 生成器 + 注册表 + 请求运行时 + 懒加载 | L（3–5 人日） |
| D | 手写命令：auth（回环/粘贴/whoami/introspect）+ settings + products | M（2–3 人日） |
| E | 聚合派发：解析/透传/信号/清单/防环 + fixtures 测试 | M（2–3 人日） |
| F | UX/输出契约：JSON 默认/颜色降级/确认/补全/错误块/退出码 | M（1–2 人日） |
| G | agentic：cli search + schema + complete + agent 指引块 | S–M（1–2 人日） |
| H | 测试与文档：usecases + e2e runner + README/接入指南 | M（2–3 人日） |

总计约 14–23 人日（不含 P2：tools/init/keyring/device grant）。
