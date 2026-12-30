# hive-cli Specification

## Purpose
TBD - created by archiving change hive-cli. Update Purpose after archive.

## Requirements

### Requirement: 操作目录单一信源与生成漂移门

hive API 的机器可读操作目录（`apps/api/src/spec/operations.ts`）SHALL 是命令树生成的
**唯一信源**，构建期 SHALL 由它产出 `openapi/hive.openapi.json`（committed）；CLI 的
`src/commands/_generated/` SHALL 仅由该产物生成且 MUST NOT 手改（生成前整体清理重写）。
CI MUST 在重跑「目录 → OpenAPI → CLI 生成」后检查零漂移（含 untracked），MUST 校验
操作目录的 operationId 集合与实际注册路由集合一致。每条操作 SHALL 携带
`audience ∈ public|user|admin|internal` 与 `scopes[]`；`internal` MUST NOT 生成用户命令树；
面向用户的字段名 MUST NOT 占用 CLI 保留名（生成期报错并点名操作与字段）。

#### Scenario: 生成物漂移即红

- **WHEN** 有人改动操作目录或生成器而未重跑生成并提交
- **THEN** CI 的生成门失败（`git diff --exit-code` 覆盖 `_generated/` 与 `openapi/`），
  输出指出漂移文件清单；重跑生成并提交后恢复绿

#### Scenario: 目录与路由不一致被拦

- **WHEN** 新增了一条 HTTP 路由但未登记目录（或反之）
- **THEN** 一致性断言失败并点名缺失的 operationId

#### Scenario: 保留名冲突在生成期报错

- **WHEN** 操作目录中某字段名为 `json`/`config`/`force` 等保留名或单字母
- **THEN** 生成失败，错误信息点名该操作与字段；改造为合法 flagName 后方可通过

### Requirement: 账号模块命令族（账号与授权）

CLI SHALL 依据操作目录生成资源命令族，账号类命令 MUST 统一收敛到 `hive accounts …` 模块化子命令：
`hive accounts list|show|create|reset-password|set-status|set-role`（支持 `--realm internal|external` 与 `--org <id>` 筛选；`create` 删除 `--kind personal|sub` 与 `--parent`，新增 `--realm internal|external` 与 `--actor-kind human|agent`；`show` 对应 `GET /api/admin/accounts/{id}`；`set-role` 仅 internal human 可设 admin）、
`hive accounts grants get|grant|revoke|set`（原能力分配/授予）。

#### Scenario: 命令到操作一一映射（账号模块）

- **WHEN** 检查 `hive accounts grants set`、`hive accounts orgs members create`、`hive accounts templates apply` 等生成命令的元数据
- **THEN** 每条命令映射到操作目录中恰好一个 HTTP 操作（method/path 逐字一致，路径参数转为位置参数或必填 flag），`hive spec check`、`hive gen --check` 与 `lint:cli` 全绿

#### Scenario: 账号列表按 realm/org 筛选

- **WHEN** 执行 `hive accounts list --realm external --org <orgId>`
- **THEN** 请求携带对应查询参数，返回仅属于该 realm 与组织的账号；响应含 `items,page,pageSize,total` 时状态行照常上屏

### Requirement: 账号模块命令族（模板/应用/客户/组织）

账号模块 MUST 同时提供模板/应用/客户/组织子命令：
`hive accounts templates list|show|create|update|delete|apply|batch-apply`（权限模板）、
`hive accounts apps list|show|set-status|beta-add|beta-remove`（应用目录与发布状态）、
`hive accounts customers list|show|convert-lead`（客户管理）、
`hive accounts orgs list|show|create|set-status|members list|create|remove|role|invitations list|create|revoke|grants grant|revoke|apply-template`（组织/成员/角色/席位/组织授权/组织邀请）。

#### Scenario: 账号命令模块化

- **WHEN** 用户查看 `hive accounts --help`
- **THEN** 顶层可见 list/show/create/reset-password/set-status 与 grants/templates/apps/customers/orgs 子命令组；不存在 `hive employee`、`hive customer`、`hive subaccounts` 顶层命令

### Requirement: Alpha 零兼容旧命令迁移

`hive subaccounts` 与 `hive accounts capabilities|grant|revoke-capability|set-capabilities` MUST 按 Alpha 零兼容直接删除（不留别名），MUST NOT 新增 `hive employee`/`hive customer`。迁移 SHALL 为：`hive accounts capabilities <id>` → `hive accounts grants get <id>`；`hive accounts grant|revoke-capability|set-capabilities <id>` → `grants grant|revoke|set <id>`；`hive subaccounts list|create` → `hive accounts orgs members list [--org <id>]|create <orgId>`；`hive dive|chat|token-api …` 保留既有命令（受应用发布状态约束）。

#### Scenario: 旧命令 Alpha 零兼容迁移

- **WHEN** 执行 `hive accounts capabilities <id>`、`hive accounts grant <id>`、`hive accounts set-capabilities <id>` 或 `hive subaccounts list`
- **THEN** 命令按 unknown command 拒绝（退出码 2），不提供兼容别名，stderr 指引新命令（如 `hive accounts grants get <id>`、`hive accounts orgs members list`）；README 迁移表逐条列明旧→新映射

### Requirement: 其余命令族与参数生成规则

其余既有命令族（`hive tunnels …`、`hive tokens …`、`hive invite-registrations …`、`hive capabilities catalog`、`hive settings get|set`、`hive audit list`）SHALL 保持既有命令名。
路径末段（`{id}` 类）参数 SHALL 生成为位置参数，其余 path 参数 SHALL 生成为必填 `--flag`；查询筛选（`--realm`/`--org`）SHALL 生成为可选 `--flag`；每条命令 MUST 映射到目录中恰好一个 HTTP 操作。

#### Scenario: 命令到操作一一映射

- **WHEN** 检查任一生成命令的元数据
- **THEN** 其 method/path/参数名与操作目录条目逐字一致（快照断言）

### Requirement: 访问控制与一次性凭证回显

audience=admin 的命令 MUST 由后端既有强制（非 admin 403、external 账号一律 403），CLI MUST 原样透出错误码与 hint，MUST NOT 本地越权放行。账号模块的 admin 命令（`hive accounts` 下对全站账号/客户/组织/模板/应用的治理操作）MUST 要求 internal admin 会话；组织成员自助命令（`hive accounts orgs members list|create` 由组织 owner/admin 调用时）MUST 由后端按组织角色校验，CLI 不预判。创建类命令产生的一次性明文（初始密码/API 令牌/邀请凭证）SHALL 仅出现在该次响应中，后续 list/show MUST NOT 含明文。

#### Scenario: 非 admin 触达管理命令

- **WHEN** 非 admin 凭据执行 `hive accounts list`
- **THEN** 退出码 1，stderr 错误块含后端 `[code]`（403）与权限指路 hint，stdout 为空

#### Scenario: external 账号触达账号管理命令

- **WHEN** external 客户凭据执行 `hive accounts templates list` 或 `hive accounts orgs create`
- **THEN** 退出码 1，stderr 错误块含 403 与权限指路，stdout 为空；不产生任何写操作

#### Scenario: 一次性令牌回显唯一

- **WHEN** `hive tunnels create` 或 `hive tokens create` 成功
- **THEN** 明文令牌仅出现在该次响应中；随后 `list`/`show` 的输出 MUST NOT 含明文

### Requirement: 聚合派发（`hive <product> <args…>`）

CLI SHALL 把未命中内建命令的第一个 token 解析为产品名并派发到该产品 CLI，解析顺序
（高→低）：项目 `hive.config.ts` 覆盖 bin → 项目 `node_modules/.bin/<bin>` → PATH
`hive-<name>` → PATH 注册表 bin 名。派发 MUST 逐字透传 argv、继承 stdin/stdout/stderr、
透传子进程退出码；子进程因信号终结时 hive MUST 以 `128+signo` 退出；SIGINT/SIGTERM
MUST 转发给子进程。环境注入 SHALL 仅含 `HIVE_CLI=1`、`HIVE_CLI_VERSION`、
`HIVE_PRODUCT=<name>` 三个中性变量；`HIVE_API_TOKEN` 等一切凭据类变量 MUST NOT 默认注入
子进程。向 hive 自身的递归调用 MUST 由哨兵变量防环。未命中时必须：stdout 为空、stderr
给出该产品的安装指引与 `hive products info <name>` 提示、退出码 127。

#### Scenario: 已装产品透传

- **WHEN** `hive omni status -v` 且 omni 可从任一解析级命中
- **THEN** 子进程收到 argv `status -v`，stdout/stderr/退出码与直接执行 omni 完全一致

#### Scenario: 未装产品的指引

- **WHEN** `hive omni status` 且所有解析级均未命中
- **THEN** 退出码 127、stdout 空、stderr 含安装指令与文档链接（来自注册表/清单）

#### Scenario: 凭据不外泄给子进程

- **WHEN** 父进程以 `HIVE_API_TOKEN` 运行任一产品派发
- **THEN** 子进程环境中不存在 `HIVE_API_TOKEN`（fixture 断言 env）

#### Scenario: 信号与退出码保真

- **WHEN** 子进程收到 SIGINT（信号号 2）终结
- **THEN** hive 以 130 退出（128+2），终端无悬挂进程

### Requirement: 产品接入协议与 products 命令

产品 SHALL 通过在 CLI 包内置 `hive.product.json`（schema 版本化；字段：
schemaVersion/name/bin/version/description/docs/installHint/minHiveCli/capabilities）
自注册；`hive products link <bin|path>` SHALL 读取并校验该清单后原子写入
`~/.config/hive/products.d/<name>.json`（0600），`unlink` 摘除，`list|info` 展示合并
视图（内建注册表 ∪ 本地清单 ∪ 探测结果；字段含 name/installed/resolution/version/
source/installHint/docs）。非法清单（缺字段、不识别 schemaVersion、与 CLI 内建命令名
或生成命令族冲突）MUST 明确报错（stderr + 退出码 1）且 MUST NOT 破坏既有注册。

#### Scenario: link 后即可派发

- **WHEN** `hive products link ./some-hive-product-bin` 且同目录清单合法
- **THEN** `hive products list` 出现该产品（source=manifest、installed=true、
  resolution=绝对路径），随后 `hive <name> …` 可派发

#### Scenario: 非法清单不落地

- **WHEN** 清单缺 `bin` 字段或 schemaVersion 为未知值
- **THEN** 退出码 1、stderr 指出缺失/未知项、products.d 无新文件、既有注册不变

#### Scenario: 名称冲突

- **WHEN** 清单 name 与 CLI 内建命令名（如 `auth`）或生成命令族名重复
- **THEN** link 拒绝并点名冲突对象

### Requirement: login 两条路径

CLI SHALL 提供 `hive auth login` 与隐藏别名 `hive login`。路径 A（默认）浏览器授权
回环：仅监听 127.0.0.1、随机端口（`--callback-port` 可指定）、state+PKCE 校验、code
一次性、默认 120s 超时，`--no-browser` 打印授权 URL。路径 B 粘贴 token：`--token <t>`、
`--token -`（stdin 读一行）、TTY 下掩码输入。两条路径 SHALL 在落盘前以 whoami 校验
凭据；非 TTY 且未提供 token 时 MUST NOT 静默等待，MUST 报错并指引（CI 用
`HIVE_API_TOKEN`）。

#### Scenario: 回环授权成功

- **WHEN** 用户在 TTY 执行 `hive auth login` 并在浏览器批准
- **THEN** CLI 回调校验 state 通过、换取令牌成功、whoami 校验通过、凭据落盘 0600，
  stdout 无凭据明文，成功行走 stderr

#### Scenario: state 不符或 code 重放

- **WHEN** 回调的 state 与发起时不一致，或同一 code 被二次兑换
- **THEN** 拒绝并不落盘（无凭据文件），退出码 1

#### Scenario: 非 TTY 无 token

- **WHEN** 非 TTY 环境执行 `hive auth login` 且未给 `--token`
- **THEN** 立即以退出码 1 结束，stderr 含两条指引（`--token -` 或 `HIVE_API_TOKEN`）

### Requirement: logout 与 whoami

`hive auth logout` SHALL 删除本地凭据（凭据含 tokenId 时 best-effort 调服务端撤销，
失败仅警告）；`hive auth whoami` SHALL 输出 JSON（user 快照/capabilities/authSource/
token 元数据/apiBase），未认证时 `--json` MUST 非零退出。

#### Scenario: whoami 未认证

- **WHEN** 无任何凭据执行 `hive auth whoami --json`
- **THEN** JSON 含 `authSource:"none"` 且退出码非零；stderr 指路 `hive auth login`

### Requirement: 凭据存储、优先级与日志卫生

凭据文件 SHALL 位于 `~/.config/hive/credentials.json`（`XDG_CONFIG_HOME` 尊重；目录
0700、文件 0600、原子写）。解析优先级 MUST 为 `HIVE_API_TOKEN`（env）＞ 存储凭据；
无效/过期凭据 MUST 报错并指路重新登录，MUST NOT 静默降级为匿名。令牌明文 MUST NOT
出现在任何 stdout/stderr/日志（含 `--debug` 全量日志）、错误消息或审计中；
`hive auth whoami` SHALL 标注 `authSource ∈ env-token|stored-token|none`。

#### Scenario: 环境变量优先

- **WHEN** 同时存在有效存储凭据与 `HIVE_API_TOKEN`
- **THEN** 请求使用 env 令牌，whoami 的 `authSource` 为 `env-token`

#### Scenario: 文件权限

- **WHEN** login 落盘后检查
- **THEN** 目录权限 0700、文件 0600（darwin/linux 断言；Windows 跳过）

#### Scenario: 日志脱敏

- **WHEN** 以 `--debug` 运行任一失败路径（401/403/5xx）
- **THEN** 全部输出中不出现令牌明文或其可逆片段

### Requirement: API 令牌生命周期与安全

后端 SHALL 以 better-auth `apiKey` 插件承载个人 API 令牌（核心表 SQL 经人工审读固化为
编号迁移），并暴露薄包装路由 `POST/GET/DELETE /api/tokens`。create SHALL 校验
`name` 必填、`scopes` 属于白名单集合、`expiresInDays ≤ 90`（默认 30）；明文令牌 SHALL
仅在 create 响应回显一次并可被前端一次性展示；list/get 与任何审计、日志 MUST NOT
含明文。鉴权 SHALL 支持 `Authorization: Bearer hive_…`；账号被封禁时 MUST 403
`E_TOKEN_BANNED`；`mustChangePassword=true` 时 MUST 403 `E_PASSWORD_CHANGE_REQUIRED`
（机器凭据不豁免强改密门）；scope 不覆盖所请求操作时 MUST 403 `E_TOKEN_SCOPE`。
账号改密成功 MUST 吊销该账号全部 API 令牌；revoke SHALL 幂等且立即生效。

#### Scenario: 创建仅一次回显

- **WHEN** create 成功并随后 list
- **THEN** create 响应含一次性 `token`；list 的每一项都不含 `token` 明文（只有
  start 前缀等元数据）

#### Scenario: 撤销立即生效

- **WHEN** 使用令牌 A 调用任一命令成功后执行 `hive tokens revoke <A的id>`
- **THEN** 再用 A 的请求 401；重复 revoke 幂等（不报 5xx）

#### Scenario: 改密吊销

- **WHEN** 账号在网页改密成功后使用旧令牌调用 API
- **THEN** 401（令牌已吊销）；审计含吊销事实行

#### Scenario: 非法过期与 scope

- **WHEN** create 请求 `expiresInDays: 365` 或含白名单外 scope
- **THEN** 400 `E_VALIDATION`，不建令牌

### Requirement: 结构化输出契约（JSON 默认与版本化）

结构化命令的 stdout SHALL 输出该操作的响应 payload（JSON），MUST NOT 包裹信封；
TTY 且颜色可用时 SHALL 美化并高亮，非 TTY SHALL 输出单行压缩 JSON（agent 省上下文）。
`null`/空结果时 stdout MUST 完全为空。结构化输出的 schema SHALL 等于
`hive schema <操作>` 直出的 schema；演进 MUST additive-only。分页/元数据 MUST 走
stderr（不污染 stdout 管道）。

#### Scenario: 管道消费

- **WHEN** `hive tunnels list | jq '.[0].fqdn'`
- **THEN** 管道输入为合法 JSON（无提示行、无 ANSI 字节）

#### Scenario: TTY 与非 TTY 双形态

- **WHEN** 同一命令分别在 TTY 与非 TTY 执行（管道）
- **THEN** TTY 输出美化可读；非 TTY 为单行压缩；两者 JSON 语义值完全相等

#### Scenario: 空结果静默

- **WHEN** 操作成功但结果为 null（如 revoke 类）
- **THEN** stdout 为空、退出码 0、成功行走 stderr

### Requirement: 人读输出、颜色与 stdout/stderr 纪律

stdout MUST 只承载命令输出；一切提示、进度、成功行、警告、下一步建议 MUST 走 stderr。
成功行 SHALL 为 `✓ <label>`（`--quiet` 隐藏）；`--quiet` MUST NOT 隐藏 warnings、
prompts、fixes。颜色 SHALL 支持 `NO_COLOR`（任意值）与 `TERM=dumb` 关闭、非 TTY 关闭；
无颜色时输出字节 MUST 与 JSON 原文等价（着色不得改写数据）。spinner（若启用）MUST
仅绘制于 stderr、仅 TTY 且非 CI、`HIVE_QUIET=1` 可关；banner SHALL 每次交互调用最多
打印一次到 stderr；`--version` SHALL 同时输出纯版本到 stdout。

#### Scenario: 颜色关闭字节等价

- **WHEN** 在 TTY 下分别以默认与 `NO_COLOR=1` 执行同一命令（另以 `TERM=dumb` 复核一次）
- **THEN** 输出字节一致（diff 为空，着色不改变数据）

#### Scenario: quiet 的边界

- **WHEN** `--quiet` 下命令产生 warning 与提示
- **THEN** 成功行隐藏、warning 与 prompt 仍出现于 stderr

#### Scenario: version 双通道

- **WHEN** 执行 `hive --version`
- **THEN** stdout 为纯版本串（可直接被脚本捕获）；品牌头在 stderr

### Requirement: 交互式补全与 stdin 约定

必填参数缺失时：TTY SHALL 交互询问（字符串=text、枚举=选择列表、敏感=掩码输入）；
非 TTY MUST 立即以退出码 2 报错，错误含 `--<flag> is required`（枚举附全部合法值）。
敏感字段在 stdin 非 TTY 时 SHALL 接受管道输入（`--token -` 语义）；非敏感必填字段
MUST NOT 隐式消费 stdin。枚举值非法 MUST 列出合法值并以退出码 2 拒绝。

#### Scenario: 非 TTY 缺参

- **WHEN** 管道执行且未提供某必填 flag
- **THEN** 退出码 2、stderr 报错含 flag 名；MUST NOT 进入等待

#### Scenario: TTY 枚举补全

- **WHEN** TTY 下 `hive domains create` 缺 service 且其为枚举
- **THEN** 出现选择列表（列出白名单全部值），选定后继续执行

### Requirement: 确认与破坏性操作

破坏性操作（release/revoke/ban/reset-initial-password 等）SHALL 在执行前确认；**仅**
`--force/-f` 可跳过。非交互（非 TTY/CI）时 MUST 打印
`non-interactive; pass --force to confirm` 并以退出码 1 中止（MUST NOT 执行）；
用户拒绝确认时 MUST 打印 `└ Aborted.` 并以退出码 1 结束。CLI MUST NOT 识别
`--yes`/`-y`/`--skip-confirmation` 等变体（严格解析下按未知选项拒绝，退出码 2）。

#### Scenario: 拒绝即中止

- **WHEN** 用户在确认提示中选择否
- **THEN** 操作未发生（后端无新审计行）、stderr 含 `└ Aborted.`、退出码 1

#### Scenario: 仅 force 可跳过

- **WHEN** `hive tunnels revoke <id> --force`（非 TTY）
- **THEN** 无提示直接执行；而 `--yes` 被拒（exit 2、unknown option）

### Requirement: --dry-run 契约

每条生成命令 SHALL 支持 `--dry-run`：打印解析后的 method/path/query/body 摘要后退出
（退出码 0），MUST NOT 发起任何网络请求；缺必参/非法枚举 MUST 与真实执行同规则先行
报错；读操作 MIGHT 省略 body 预览（对表 cf 语义）。

#### Scenario: 零网络

- **WHEN** 在断网或 MSW 拦截环境下执行任一命令的 `--dry-run`
- **THEN** 无请求发出（零网络断言），输出含 method 与 path，退出码 0

### Requirement: 帮助与命令发现

每一层命令（root/group/leaf）SHALL 有 `--help` 渲染（含示例与全局旗标段）；
裸 `hive` SHALL 打印品牌头、起步清单与文档链接；`hive complete <bash|zsh|fish|powershell>`
SHALL 运行时依据命令目录输出补全脚本。当检测到 agent 运行环境时，`--help` SHALL 前置
一段命令发现指引块（要求先 `hive cli search`、再 `--help`、需要请求细节用
`hive schema`，并提示查询保持匿名）。

#### Scenario: 每层可发现

- **WHEN** 枚举任意 root 与 leaf 执行 `--help`
- **THEN** 均输出帮助（退出码 0），含该命令的 `--dry-run` 与全局旗标说明

#### Scenario: agent 指引块

- **WHEN** 以 agent 环境标记运行 `hive --help`
- **THEN** 输出以发现指引块开头（STOP 块语义）；普通终端不出现该块

### Requirement: 命令搜索与 schema 直出

`hive cli search <query>` SHALL 在完整命令目录（生成+手写合并）上搜索并返回至多五个
`{command, summary}` JSON 结果；隐藏命令与显式排除项 MUST NOT 出现；无结果 SHALL
返回空数组（退出码 0）。`hive schema [command..]` SHALL 直出对应操作的 JSON schema
（含每个 flag ↔ path/query/body 字段的映射）；未知命令 MUST 明确报错（退出码 2）。

#### Scenario: top5 命中

- **WHEN** `hive cli search "开一条穿透通道"`
- **THEN** 返回 ≤5 条 JSON，含 `hive tunnels create` 且排在合理前列；隐藏命令不在结果中

#### Scenario: schema 直出

- **WHEN** `hive schema tunnels create`
- **THEN** 输出该操作的 JSON schema 与 flag 映射；用 `jq` 提取字段稳定成立

### Requirement: 全局与项目配置

全局配置 SHALL 位于 `~/.config/hive/config.json`（0600，经 `hive settings get|set|unset|path`
读写、原子写、非法值拒绝）。项目配置 SHALL 支持自 cwd 向上最近的 `hive.config.ts`
（`defineConfig` 类型化导出；`api`/`account`/`products` 三节最小子集）。启动与无关命令
MUST 只读取所需节（懒校验）：某节非法 MUST NOT 使不使用该节的命令失败；使用到非法节的
命令 MUST 报明确错误（含文件路径与字段）。解析优先级 MUST 为：命令行 flag ＞ 环境变量
＞ 项目配置 ＞ 全局配置 ＞ 内置默认（适用于 `apiBaseUrl`、默认账号、产品 bin）。

#### Scenario: 懒校验隔离

- **WHEN** 项目 `hive.config.ts` 的 `products` 节字段非法，执行 `hive domains list`
- **THEN** 正常执行；仅派发相关命令才报配置错误（退出码 1、指出字段）

#### Scenario: 优先级可断言

- **WHEN** 同时配置全局、项目与 `HIVE_API_BASE_URL`
- **THEN** 请求实际发往 env 指定端点（测试栈断言）

### Requirement: 错误文案、退出码与鉴权失败路径

退出码 MUST 固定为：0 成功；1 运行失败（API 错误/未认证/强改密/确认拒绝/配置错误）；
2 用法错误（未知 flag/命令、非 TTY 缺参、非法枚举）；127 产品 CLI 未安装；130
（128+signo）被信号中断。错误输出 SHALL 为错误块：标题 + `[code]` + message +
`HTTP <status>` 尾（有 HTTP 语义时）；MUST 含可行动 hint（401→`hive auth login`；
403→权限/能力指路；强改密→网页改密页指路；5xx→`Retry-After` 提示）。CLI MUST 原样
使用后端错误码，MUST NOT 自造 `E_*`。

#### Scenario: 未认证

- **WHEN** 无凭据执行 `hive domains list`
- **THEN** 退出码 1、stderr 错误块指路 `hive auth login`、stdout 为空

#### Scenario: 强改密门

- **WHEN** 初始密码未改的账号使用令牌执行任意业务命令
- **THEN** 退出码 1、错误块含 `E_PASSWORD_CHANGE_REQUIRED` 与网页改密指路

#### Scenario: 退出码矩阵

- **WHEN** 覆盖各失败路径逐一执行
- **THEN** 实际退出码与本节表一一对应（矩阵测试）

### Requirement: 服务级 introspect（内部命令）

`hive auth introspect` SHALL 为**服务级**命令：仅使用 `HIVE_SERVICE_SECRET`（env）签名
调用 `POST /v1/introspect`；缺 secret MUST 明确报错；用户令牌 MUST NOT 可用；
被核验凭据 MUST 经 stdin/文件输入（MUST NOT 出现在 argv）；命令默认 MUST NOT 出现在
help 与 `hive cli search` 结果中；输出 SHALL 与 `/v1/introspect` 契约一致的账号快照
JSON，且 MUST NOT 回显凭据与签名。

#### Scenario: 缺 secret 明确失败

- **WHEN** 未设 `HIVE_SERVICE_SECRET` 执行 `hive auth introspect`
- **THEN** 退出码 1、错误块说明未配置服务密钥（MUST NOT 静默放行）

#### Scenario: 默认隐藏

- **WHEN** `hive --help` 与 `hive cli search "introspect"`
- **THEN** 均不出现该命令（交付面不含内部命令）

### Requirement: 命令路径与文档一致

CLI 文档（README 迁移表/覆盖矩阵）中出现的命令路径 MUST 与实际可执行路径一致；
集成级测试 SHALL 对每个文档化路径做一次「命令可解析 + 端点在覆盖表」的冒烟断言。
`set-turn` SHALL 位于 `hive tunnels set-turn`（与 `PUT /api/tunnels/bandwidth` 的覆盖映射一致）；
隧道命令组 SHALL 使用 `hive tunnels ...`，与 `/api/tunnels` 同名（Alpha 零兼容，不保留
`hive endpoints` 别名）。

#### Scenario: 文档化路径可执行

- **WHEN** 按 README 执行 `hive tunnels set-turn --kbps <n> --yes`
- **THEN** 命令被解析并发出 `PUT /api/tunnels/bandwidth`（不再出现 unknown flag）

#### Scenario: 旧命令不存在

- **WHEN** 执行 `hive endpoints list`
- **THEN** 命令被拒绝为 unknown command（不提供兼容别名），并在提示中指向 `hive tunnels list`

### Requirement: 列表 total 上屏只含契约字段

列表命令在人读（stderr 状态行）中报告 `total=` 等分页字段时，MUST 只输出服务端契约
响应里实际存在的字段；契约不含 `page/pageSize` 的列表 MUST NOT 伪造零值字段。

#### Scenario: tokens 列表不上屏伪分页

- **WHEN** 执行 `hive tokens list`（契约响应为 `items,total`）
- **THEN** 状态行只含 `total=`，不含 `page=0 pageSize=0`

#### Scenario: 分页列表照常上屏

- **WHEN** 执行 `hive accounts list`（契约响应含 `items,page,pageSize,total`）
- **THEN** 状态行含 `total= page= pageSize=` 三个真实字段

### Requirement: 隧道直连命令

CLI SHALL 提供 `hive tunnels connect <id>`，在**进程内**启动与生产 frps 同版本的官方 frp
客户端完成端口转发；MUST NOT `exec` 外部 frpc 二进制，MUST NOT 把令牌写入 argv、stdout、
stderr 或临时文件。命令 SHALL 支持 `--local-host` / `--local-port` 覆盖本机目标，运行到
Ctrl-C 为止；断线 SHALL 自动重连并提示状态变化；令牌轮换、隧道停用/过期、账号停用、
目标不可达 MUST 映射为人话错误与下一步命令。`--config-out`（frpc 配置落盘 0600）SHALL
作为备用路径保留在 `credentials` / `rotate-token` 命令上。

#### Scenario: 一条命令连通

- **WHEN** 用户运行 `hive tunnels connect <id>`
- **THEN** 终端打印公网地址与连接状态，公网可访问本机目标；Ctrl-C 后退出码 0

#### Scenario: 本机目标覆盖

- **WHEN** 用户以 `--local-port 9090` 运行 `connect`，而隧道登记目标是 8788
- **THEN** 转发指向 9090，且提示覆盖生效；不改动服务端登记值

#### Scenario: 令牌不入日志

- **WHEN** 以 `--debug` 运行 `connect` 并检查 stdout/stderr
- **THEN** 只出现请求元数据与状态，不出现隧道令牌或 frpc `channelToken` 值

#### Scenario: frpc 备用仍然可用

- **WHEN** 用户执行 `hive tunnels credentials <id> --config-out <path>`
- **THEN** 生成可被官方 frpc 直接使用的配置（0600，内容不打印），README 说明其与 `connect` 的区别

### Requirement: CLI 登录 origin 与账密流

`hive auth login` 的浏览器授权页与换票端点 MUST 走统一登录中心 `ACCOUNTS_ORIGIN`（默认
`https://account.fde2e.com`，可 env/flag 覆盖）：打开 `<ACCOUNTS_ORIGIN>/cli/authorize`，
交换 `POST <ACCOUNTS_ORIGIN>/api/cli/token`；换取 PAT 后所有 API 请求仍以 `origin`（默认
`https://hive.fde2e.com`）携带 `Authorization: Bearer`，不依赖跨域 cookie；`hive oauth
consents list` 走 hive host 的 `GET /api/oauth/consents`。交付二进制为 Go `cli/`。

#### Scenario: 授权页指向 accounts 域

- **WHEN** 未登录用户运行 `hive auth login` 且未覆盖 origin
- **THEN** 浏览器打开 `https://account.fde2e.com/cli/authorize?...`，回调换票请求发往 accounts 域
  `/api/cli/token`，后续管理命令请求发往 hive 域并携带 Bearer PAT

#### Scenario: hive 域不再提供密码登录

- **WHEN** 对 `https://hive.fde2e.com` 发起 `POST /api/auth/login` 等密码/通行密钥登录端点
- **THEN** 返回 404/405，不接受密码或通行密钥直输
- **WHEN** 浏览器访问 `GET https://hive.fde2e.com/login`
- **THEN** 返回 200，由 hive SPA 渲染 Hive 登录入口页（仅「使用 FDE2E 账户登录」入口跳 accounts 登录并保留 `redirectTo`，不采集密码/通行密钥）
