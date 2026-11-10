# @fde2e-hive/cli（bin=`hive`）

FDE2E Hive 聚合型 CLI：**生成式命令树**（操作目录单一信源）＋手写命令（auth/settings/schema/complete/search）
＋产品派发（波 E）。规格正本：`openspec/changes/hive-cli/`（design.md 与 specs/hive-cli/spec.md）。

## 安装与使用（Phase 1：私有 npm / 本机 link）

```bash
# 仓内开发（直跑 TS 源，Node ≥24 原生 type stripping；无构建步骤）
node apps/cli/bin/hive --help

# 本机 link（全局 hive 指向本包）
pnpm --filter @fde2e-hive/cli build        # 产出 dist（bin/hive 优先 dist、缺省回落 src）
pnpm --filter @fde2e-hive/cli link --global

# 从包安装（预览通道）
pnpm --filter @fde2e-hive/cli pack
npm i -g ./fde2e-hive-cli-*.tgz
```

前置：Node ≥ 24；`HIVE_API_URL`（可选，默认 `https://hive.fde2e.com`）。

## 快速开始

```bash
hive --help                      # 三层帮助（root/组/叶）＋产品命令组
hive cli search "开一条穿透通道"   # 命令搜索（返回 top5 {command, summary}）
hive schema tunnels create       # 该操作的 JSON schema 与 flag ↔ 字段映射
hive auth login                  # 登录（默认回环 PKCE 浏览器授权）
hive tunnels list                # 结构化输出：stdout 只放 JSON
hive products list               # 可聚合的产品 CLI（内建注册表 ∪ 本地清单 ∪ 配置）
hive omni status                 # 聚合派发：逐字透传给产品 CLI（未装 → 127 + 安装指引）
hive audit list --page-size 5    # 本人审计事件（admin 可 --all 1 读全站）
```

## 命令树

| 来源 | 命令 | 说明 |
|---|---|---|
| 生成 | `hive accounts me\|sub create\|sub list`、`hive domains options\|create\|list\|release <id>`、`hive tunnels options\|create\|list\|revoke <id>`、`hive turn credentials get`、`hive tokens create\|list\|revoke <id>`、`hive audit list`（`--type`/`--since`/`--until`/`--page`/`--page-size`；admin `--all 1`）、`hive admin …` | 从 `openapi/hive.openapi.json` 生成；`_generated/` **禁手改**（重生成：`pnpm --filter @fde2e-hive/cli generate`；漂移门：`generate --check`——CI 检查含 untracked 零 diff） |
| 手写 | `hive auth login\|logout\|whoami`（＋隐藏 `hive login`、隐藏 `hive auth introspect`）、`hive settings get\|set\|unset\|path`、`hive products list\|info\|link\|unlink`、`hive cli search`、`hive schema`、`hive complete` | 注册表 `src/commands/hand-written.ts`（五 kind 纯数据）＋实现懒加载 |
| 派发 | `hive <product> …` | 未命中内建命令的首词按「配置 → 项目 node_modules/.bin → PATH `hive-<name>` → 注册表 bin」解析；逐字透传 argv、stdio 继承、退出码保真；未命中给出安装指引、退出码 127 |

生成规则（对表 design §3.1）：`audience ∈ public|user|admin|internal`；`internal` 与 `public`（浏览器会话面）
不下发命令树，`auth` 根为手写命令族；path **末段参数** → 位置参数，其余 path 参数 → 必填 `--flag`；
路径/query/body 字段名 kebab-case 成旗标（`serviceSlug` → `--service-slug`），与 `hive schema` 逐字对应；
API 字段占用 CLI 保留名＝生成期报错（点名操作与字段）。

## 输出与交互契约（design §6）

- **JSON 默认**：stdout 只承载命令输出；TTY 美化高亮，非 TTY 单行压缩；`null` 结果 stdout 零字节；
  TTY 高亮仅着色（`NO_COLOR` 存在 / `TERM=dumb` / 非 TTY 时与 JSON 原文逐字节一致）。
- **stderr**：成功行 `✓`、提示、warning（`⚠`，**永不**被 `--quiet` 隐藏）、错误块与 hint。
- **错误块**：`APIError [code] HTTP <status> <reason>`＋message＋可行动 hint（401→`hive auth login`；
  403 `E_PASSWORD_CHANGE_REQUIRED`→网页改密；`E_TOKEN_SCOPE`→补 scope；429→Retry-After；5xx→重试）。
  后端错误码**原样**透出（CLI 不自造 `E_*`）。
- **严格解析**：未知/保留旗标（`--json`、`--yes` 等）、未知命令、非 TTY 缺必参 → exit 2。
- **退出码**：0 成功；1 运行失败；2 用法错误；127 产品未安装（波 E）；130 SIGINT。
- **每命令 `--dry-run`**：打印解析后的 `{method, path, query?, body?}` 预览，零网络，exit 0。
- **破坏性命令**（凭 `x-hive-destructive` 注入 `--force/-f`）：非交互未给 force →
  `non-interactive; pass --force to confirm`（exit 1）；交互拒绝 → `└ Aborted.`。
- `--body '<json>' | @file`：与字段旗标合并（字段旗标优先）。

## 认证

- **路径 A（默认）**：回环授权——仅监听 `127.0.0.1` 随机端口（`--callback-port` 可指定，占用即回退随机口）、
  `state`+PKCE(S256)、默认 120s 超时（`--timeout`）、`--no-browser` 仅打印授权 URL。
  浏览器打开 `${HIVE_WEB_URL:-apiBase}/cli/authorize?port&state&challenge&method=S256`（网页面已上线：
  展示设备/回跳地址/账号/请求能力，可批准或取消）；批准后回跳
  `http://127.0.0.1:<port>/callback?code&state`（取消回跳 `?error=access_denied&state`），CLI 以
  `code+codeVerifier` 调 `POST {apiBase}/api/cli/token` 换取一次性令牌。
- **服务端授权契约**（单一操作 `POST /api/cli/token`，两模式）：
  - **issue（网页面，需登录会话）**：`{state, codeChallenge, method:"S256", redirectUri, deviceName?, decision?}`
    → `{decision, code, error, redirectUri, state, expiresAt}`。`redirectUri` 仅接受回环
    （`http://127.0.0.1:<port>` / `http://localhost:<port>`，任意端口，无 query/fragment；防开放重定向）；
    code 5 分钟一次性（库内只存 sha256 哈希），`decision:"deny"` 时返回 `error:"access_denied"` 且不签发。
  - **exchange（CLI，公开）**：`{code, codeVerifier}` → `{token, tokenId?, name?, scopes?, expiresAt?}`；
    PKCE S256 恒时比较，code 原子消费（重放/过期 401），此刻才创建 API 令牌——`name=cli-<device>`、
    scope＝个人面白名单全集（admin 永不授予）、默认 30 天；封禁/强改密 403，响应 `no-store`。
    审计写 `cli.authorize` / `cli.token.exchange`（只含 tokenId/设备名/回跳主机等元数据，无明文）。
- **路径 B（粘贴兜底）**：`--token <t>` / `--token -`（stdin 一行）/ TTY 下 `--token` 缺值掩码输入；
  两条路径都在**落盘前**以 whoami（`GET /api/auth/me`，取自操作目录单一信源）校验，失败不留痕。
- **非 TTY 且未给 token**：立即 exit 1，指引 `--token -` 或 `HIVE_API_TOKEN`（CI 推荐），MUST NOT 等待。
- **凭据存储**：`~/.config/hive/credentials.json`（目录 0700、文件 0600、原子写；`XDG_CONFIG_HOME` 尊重）。
- **优先级**：`HIVE_API_TOKEN`（env）＞ 存储凭据；无效/过期凭据报错指路重登，MUST NOT 静默降级匿名。
- **日志卫生**：令牌明文不出现在任何 stdout/stderr/日志（统一脱敏过滤器；错误输出前替换 `***`）。
- `hive auth introspect`（**隐藏**）：服务级核验；密钥取 `HIVE_SERVICE_SECRET` ＞ `SERVICE_SECRET`（auth worker 运行名）；
  被核验凭据经 stdin 或 `--credential-file`（**不入 argv**）；签名与 `packages/shared/src/service-auth.ts` 同构（冻结向量测试）。

## 配置

- 全局：`~/.config/hive/config.json`（0600；`hive settings get|set|unset|path`；schema 校验、非法值拒绝）。
  键：`apiBaseUrl`、`defaultAccount.id|sub`、`products.<name>.bin|args`。
- 项目：`hive.config.ts`（自 cwd 向上找最近；类型入口 `@fde2e-hive/cli/config` 的 `defineConfig`）。
  按节懒校验：`products` 节非法不影响 API 命令；用到非法节才报错（含路径与字段）。
- base URL 解析：`HIVE_API_URL` ＞ `HIVE_API_BASE_URL` ＞ 项目配置 ＞ 全局配置 ＞ `https://hive.fde2e.com`。

## 命令发现（agent 场景）

- `hive cli search "<任务描述>"` → top5 `{command, summary}`（隐藏命令与排除项不出现；中文 bigram 支持）。
- `hive schema <command|operationId>` → flag ↔ path/query/body 映射＋注入旗标＋错误码面；`--meta` 给目录元信息。
- `hive complete bash|zsh` → 运行时读目录输出补全脚本（fish/powershell 列 P2）。
- 检测到 agent 环境标记（`CLAUDECODE`/`ZCODE`/`CURSOR_AGENT`/`CODEX_*` 等）时，`--help` 前置命令发现 STOP 指引块。

## 聚合产品 CLI（`hive <product> <args…>`）

hive 是**聚合型** CLI：每个产品保留自己的 CLI，hive 负责发现、注册与透传。产品只需满足
下面的透传契约即可被聚合；`hive --help` 的「产品命令组」与 `hive cli search` 会展示已注册产品。

### 解析顺序（高 → 低）

1. **配置覆盖**：项目 `hive.config.ts` 的 `products.<name>.bin`（相对路径以配置文件目录为基准）
   ＞ 全局 `~/.config/hive/config.json` 的 `products.<name>.bin`（相对路径以 cwd 为基准）；
2. **项目 `node_modules/.bin/<bin>`**（自 cwd 向上逐级查找；项目 pin 版本优先）；
3. **PATH `hive-<name>`**（专名 shim，未注册产品也即刻可派发）；
4. **PATH 注册表 bin 名**（内建注册表 ∪ `~/.config/hive/products.d/*.json` 清单的 `bin`）；
5. 全部未命中：stdout 为空、stderr 打印安装指引与文档链接、退出码 **127**。

`hive <product> --help` 在未安装时同样给安装指引（不报 unknown command），退出码 127。

### 透传契约

- **argv 逐字透传**：`hive omni status -v` → 子进程收到 `status -v`（`-v/-h` 也归产品，
  不会被 hive 全局旗标拦截）；配置 `products.<name>.args` 会作为固定前缀先拼在参数前；
- **stdio 继承**：真实终端下子进程直接占据 stdin/stdout/stderr（交互、流式输出不失真）；
- **退出码保真**：子进程退出码＝hive 退出码；被信号终结 → `128+signo`（SIGTERM→143）；
  SIGINT/SIGTERM/SIGHUP 转发给子进程；
- **环境最小注入**：仅 `HIVE_CLI=1`、`HIVE_CLI_VERSION`、`HIVE_PRODUCT=<name>`（+ 防环
  `HIVE_CLI_DISPATCH_DEPTH`）；**默认清空全部 `HIVE_*` 与已知 hive 凭据**，子进程不继承
  父进程的 `HIVE_API_TOKEN`；
- **`--with-token`（显式 opt-in）**：才注入 `HIVE_API_TOKEN` 与 `HIVE_BASE_URL`
  （例：`hive omni --with-token status`；`--` 之后的同名 token 原样透传）；
- **`--dry-run`**：打印解析结果（`{dryRun, product, bin, argv, resolution, withToken}`），
  不执行子进程，exit 0；
- **防环**：`HIVE_CLI_DISPATCH_DEPTH` 逐层 +1，达到 8 层即拒绝并报错（不递归执行）。

### 产品自注册清单 `hive.product.json`

产品仓在**其 CLI 包内**（构建产物中与 bin 同目录）提供：

```json
{
  "schemaVersion": 1,
  "name": "omni",
  "display": "Omni",
  "bin": "omni",
  "version": "1.13.0",
  "description": "Omni 本机运行时（Agent 工位）",
  "docs": "https://omni.fde2e.com",
  "installHint": "npm i -g fde2e-omni",
  "minHiveCli": "0.1.0",
  "commands": ["start", "status", "config"],
  "capabilities": { "consumesHiveContext": [] }
}
```

必填：`schemaVersion`（当前仅 `1`）/`name`（kebab-case）/`bin`/`version`/`description`；
可选：`display`/`docs`/`installHint`/`minHiveCli`/`commands`/`capabilities`。
运行时校验实现＝`src/lib/products.ts` 的 zod schema（`productManifestSchema`）。

### products 命令

| 命令 | 行为 |
|---|---|
| `hive products list` | 合并视图（内建 ∪ 清单 ∪ 配置），JSON 字段 `{name, installed, resolution, version, source, installHint, docs}`；损坏清单在 stderr 警告并跳过 |
| `hive products info <name>` | 单品详情（能力/用法/安装指引/manifestPath）；未安装 → stdout 仍输出 JSON、stderr 给指引、**exit 127** |
| `hive products link <bin\|路径>` | 读取 bin 同目录 `hive.product.json`，校验后原子写 `~/.config/hive/products.d/<name>.json`（0600）；清单 `bin` 固化为绝对路径（任意 cwd 可派发） |
| `hive products link <name> --bin <path>` | 显式产品名形式；清单 name 必须一致 |
| `hive products unlink <name>` | 摘除本地清单（幂等）；全局配置仍指向时给 `hive settings unset` 指路 |

非法清单（缺字段、未知 `schemaVersion`、名字与内建命令/别名冲突）→ 明确报错 exit 1，
**不落地**且不破坏既有注册。

### 首批内置：Omni

| 项 | 值 |
|---|---|
| 派发 | `hive omni start\|status\|config …`（映射 `omni` CLI；bin 名可用清单/配置覆盖） |
| 未安装 | stderr：`npm i -g fde2e-omni` + `https://omni.fde2e.com` + `hive products link` 指引；exit 127 |
| 注册表位置 | `src/products/registry.ts`（纯数据；生成期 lint 产品名与内建命令冲突） |

## 开发

```bash
pnpm --filter @fde2e-hive/cli typecheck
pnpm --filter @fde2e-hive/cli test            # 128 例（生成器/契约/帮助/搜索/schema/补全/settings/auth/whoami/输出纪律/spawn/产品派发）
pnpm --filter @fde2e-hive/cli build           # vite → dist（懒加载命令分包）
pnpm --filter @fde2e-hive/cli generate        # 重生成 _generated/（committed；禁手改）
pnpm --filter @fde2e-hive/cli generate --check  # 漂移门（含 untracked；CI 用）
```

变更操作目录（`apps/api/src/spec/operations.ts`）后：`pnpm spec:emit`（重产 openapi）→
`pnpm --filter @fde2e-hive/cli generate` → 提交两侧生成物。新增手写命令：改 `hand-written.ts`
（元数据）＋`root-commands.ts`（loader）＋实现文件；冲突 lint 会把关（根/别名/loader 键）。

## 已知限制与待办

- 派发边界：**未注册**产品只认 PATH `hive-<name>` 专名 shim（防止 `hive ls` 误跑系统
  `ls`）；项目 `node_modules/.bin/<bin>` 与 PATH 同名 bin 仅对注册表/清单/配置里已知的产品
  生效。清单 `capabilities.consumesHiveContext` 已解析但 v1 一律不注入 hive 上下文（须
  `--with-token` 显式 opt-in）。
- `hive products link` 会把清单 `bin` 固化为绝对路径（`~/.config/hive/products.d/<name>.json`
  0600）；产品升级换路径后重新 `link` 一次。
- 浏览器授权全链已可用：网页面 `/cli/authorize`（apps/web）＋后端 `POST /api/cli/token`
  （issue/exchange 双模式，迁移 `0006_cli_auth_codes.sql`）；`hive capabilities list` /
  `hive tunnels show <id>` 已随两条薄路由（`GET /api/capabilities`、`GET /api/tunnels/:id`）生成。
- 文档链接 `https://hive.fde2e.com/cli` 为占位（splash/help 展示用；正式文档页随部署排期）。
- 补全覆盖 bash/zsh（当前词 + 该层子命令/旗标；旗标穿插场景的补全有限）；fish/powershell＝P2。
- `--json` 为**保留名**（JSON 已是默认输出形态，注册它会破坏「输出形态可演进」的空间）；
  `hive auth whoami --json` 在现代解析下按未知选项拒绝（exit 2，非零）——未认证断言用无参 `hive auth whoami`
  （JSON 仍输出 `authSource:"none"`，exit 1）。