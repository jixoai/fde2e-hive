# Tasks: hive-cli

> 分组见 design.md §12。每项给验收命令/证据；实现另立实施记录，本文件是分解与验收口径。
> 纪律：先改操作目录/后端，再生成 CLI；`_generated/` 禁手改；价格永不入 schema。

## A. 后端：API 令牌（先决件）

- [ ] A1 better-auth `apiKey` 插件接线：`createAuth()` 增插件配置（`defaultPrefix: "hive_"`、
      `keyExpiration {defaultExpiresIn: 30d, maxExpiresIn: 90d}`、`requireName: true`、
      `rateLimit {60s/120}`）；跑官方生成流程 → 人工审读 → 固化 `db/migrations/0005_ba_apikey.sql`
      - 验收：`pnpm db:migrate` 幂等重跑绿；`pnpm --filter @fde2e-hive/api test`（迁移断言：
        apikey 表存在、列与插件产出一致）
- [ ] A2 包装路由 `/api/tokens` create/list/revoke（作用域白名单校验、过期上限、审计
      `token.create|token.revoke`、create 审计 fail-closed、一次性明文回显）
      - 验收：新 vitest 用例（明文只出现一次；list 无明文；非法 scope 400；>90d 400；
        审计失败 5xx 且无残留 key）
- [ ] A3 机器面鉴权中间件（Bearer `hive_…` → `verifyApiKey` → 账号快照；banned 403
      `E_TOKEN_BANNED`、强改密 403 `E_PASSWORD_CHANGE_REQUIRED`、scope 403 `E_TOKEN_SCOPE`；
      会话 cookie 路径不受影响）
      - 验收：用例覆盖五态 + Origin/cookie 既有回归全绿（`pnpm --filter @fde2e-hive/api test`）
- [ ] A4 改密吊销全部令牌（改密事务内置）；封禁即时生效
      - 验收：用例「改密后旧 token 401」「ban 后 token 403」；`auth_events` 断言
- [ ] A5 scope 字典入操作目录并映射每操作（A/B 联动，单源）
      - 验收：目录 unit test：每操作有 scopes；中间件按目录校验（存在性断言）
- [ ] A6 `GET /api/capabilities`、`GET /api/tunnels/:id` 两条薄路由（CLI 树用）
      - 验收：用例（继承标注、owner/admin 可见性、404/403 负例）

## B. 后端：操作目录与 OpenAPI 产出（生成输入）

- [ ] B1 `apps/api/src/spec/operations.ts`：OperationSpec[] zod 自校验（operationId/group/
      name/method/path/audience/scopes/参数/resultSummary）
      - 验收：typecheck + 自校验单测（重复 operationId 即红）
- [ ] B2 `scripts/emit-openapi.ts` → `openapi/hive.openapi.json`（committed）
      - 验收：`pnpm -w openapi:emit && git diff --exit-code openapi/`
- [ ] B3 CI 三连门：① emit 无 diff；② CLI generate 无 diff（含 untracked）；③ 目录
      operationId 集合 == 路由注册集合（测试断言）
      - 验收：故意改目录不重跑 → CI 红（演练一次并留证据）；恢复后绿
- [ ] B4 audience 过滤（`internal` 不下发命令树；`admin` 独立分组）+ 保留名 lint（API
      字段占用保留名 → 生成期报错点名操作/字段）
      - 验收：生成器单测（注入保留名字段即报错）

## C. CLI 骨架（apps/cli）

- [ ] C1 包脚手架：`@fde2e-hive/cli`、`bin/hive` 薄壳（pin 委派 → 派发预解析 → 加载）、
      engines `>=24`、tsconfig/vitest
      - 验收：`pnpm --filter @fde2e-hive/cli typecheck && pnpm --filter @fde2e-hive/cli test`
- [ ] C2 生成器：OpenAPI → `_generated/`（yargs 模块 + `_operations/` + `_meta/{commands,
      schemas,hand-written-commands}.json`）；path 末段 → 位置参数、其余 → 必填 flag；
      全量清理重写 + 格式化
      - 验收：generate 两次输出字节稳定（快照测试）；`_generated/` 与目录变更对应
- [ ] C3 手写注册表 `hand-written.ts`（五种 kind，纯数据零 import）+ `root-commands.ts`
      懒加载 + 冲突 lint（手写 root × 生成 root × 产品名）
      - 验收：注册表单测（每个 root 恰一 loader；冲突即红）
- [ ] C4 请求运行时 `src/api/`（Client/ApiError/Page；唯一请求路径；Bearer/cookie 与会话
      走同一中间件出口）+ token 解析器（env ＞ 凭据文件）
      - 验收：单测（优先级矩阵；401/403 错误映射到错误块字段）
- [ ] C5 `src/lib/global-options.ts`：live 全局（help/version/quiet）+ `FUTURE_OPTION_NAMES`
      + `flagOwnership`（保留名、单字母、experimental-*）
      - 验收：单测（保留名判定；`--json` 未注册被拒 exit 2）
- [ ] C6 `--dry-run`（每命令）+ `--body @file` + `--force/-f`（破坏性）注入
      - 验收：快照断言每条生成命令 help 均有 `--dry-run`；dry-run 不发网络（MSW 断言零请求）

## D. 手写命令

- [ ] D1 `hive auth login` 路径 A：回环 127.0.0.1 随机口（`--callback-port` 可指定）、
      PKCE+state、`--no-browser`；超时 120s；非 TTY 报错指引；服务端两端点
      `POST /api/cli/authorize`（会话）＋ `POST /api/cli/token`（code+verifier → 一次性 key）
      - 验收：单测（state 不匹配拒绝、code 重放拒绝、端口占用回退随机口）；e2e 场景 YAML
- [ ] D2 `hive auth login` 路径 B（`--token` / `--token -` 读 stdin / TTY 掩码输入）；
      立即 whoami 校验后落盘（目录 0700/文件 0600、原子写）
      - 验收：单测（非 TTY 无 token → 报错；`--token -` 管道成功；文件权限断言）
- [ ] D3 `hive auth logout`（删本地 + best-effort 服务端撤销 + env 来源提示）；
      `hive auth whoami`（JSON schema、`authSource`、未认证 exit 1）
      - 验收：单测 + 断言（未认证 whoami --json 非零；logout 后凭据文件不存在）
- [ ] D4 `hive auth introspect`（服务级，`HIVE_SERVICE_SECRET`，默认隐藏于 help；凭据走
      stdin/文件，不入 argv）
      - 验收：单测（缺 secret 明确报错；用户 token 不可用；输出与 /v1/introspect 契约一致）
- [ ] D5 `hive settings get|set|unset|path`（全局 config.json 0600、原子写、schema 校验）
      - 验收：单测（写读回环、非法值拒绝、权限断言）
- [ ] D6 隐藏别名 `hive login` → `hive auth login`
      - 验收：help 不列出；`hive login --help` 可用

## E. 聚合派发

- [ ] E1 解析器（顺序：config 覆盖 → 项目 node_modules/.bin → PATH `hive-<name>` → PATH
      注册表 bin）；内建命令优先；未命中 → 安装指引 + exit 127（stdout 空）
      - 验收：单测（五级顺序矩阵；未命中输出断言；127）
- [ ] E2 派发执行：argv 逐字透传、stdio 继承、退出码保真、信号转发（128+signo）、
      `HIVE_CLI/HIVE_CLI_VERSION/HIVE_PRODUCT` 注入、凭据默认不注入、防环哨兵、`--dry-run`
      - 验收：fixtures 假产品 CLI（`hive-echo`：stdio 回显/退出码/等待信号）；e2e 派发真
        omni（可选，本地装）
- [ ] E3 产品注册表 `src/products/registry.ts`（首批对表 PRODUCT-UNIVERSE；内置安装指引
      与文档链接）
      - 验收：单测（命名冲突 lint：与手写/生成 root 冲突即红）
- [ ] E4 清单协议：`hive.product.json` 读取/校验、`hive products link|unlink|list|info`
      （原子写 products.d、0600、非法清单明确报错 exit 1）
      - 验收：单测（非法 schemaVersion/缺字段/冲突用例；list 合并来源正确）

## F. UX/输出契约

- [ ] F1 JSON 默认输出（TTY 美化高亮 / 非 TTY 压缩单行；null 结果 stdout 空；成功行
      stderr；`--quiet` 语义含「永不隐藏 warnings/prompts」）
      - 验收：单测（字节断言：NO_COLOR/非 TTY 输出 == JSON 原文；quiet 矩阵）
- [ ] F2 错误块与 hint（`APIError [code] HTTP <status>`；401→`hive auth login`；
      mustChangePassword→网页改密指路）+ 脱敏过滤器（token 永不出现）
      - 验收：单测（错误渲染快照；注入 token 的失败路径输出无明文）
- [ ] F3 交互补全：缺参 text/enum/masked 提示；非 TTY 报 `--<flag> is required`（枚举列
      choices，exit 2）；敏感字段 stdin 管道
      - 验收：单测（TTY/NON-TTY 双态；选项列出断言）
- [ ] F4 破坏性确认：仅 `--force/-f` 跳过；非交互消息与 exit 1；`└ Aborted.`；`--yes/-y`
      被严格拒绝（exit 2）
      - 验收：单测（三态：确认/拒绝/--force；unknown option 断言）
- [ ] F5 banner/spinner/splash/`--version`（stdout 纯版本+stderr 品牌头）
      - 验收：快照 + TTY 行为断言（spinner 仅 TTY+非 CI）
- [ ] F6 退出码表（0/1/2/127/130）全路径断言
      - 验收：退出码矩阵单测逐条对应 design.md §6.5

## G. agentic 三件套

- [ ] G1 `hive cli search <query>`（MiniSearch 索引合并目录；top5；隐藏命令排除）
      - 验收：单测（top5、隐藏排除、空查询/无结果 JSON 结构）
- [ ] G2 `hive schema [command..]`（操作 JSON schema + flag 映射；未知命令 exit 2）
      - 验收：单测 + 抽查（`hive schema tunnels create` 含 body 字段与 flag 名）
- [ ] G3 `hive complete <shell>`（运行时读目录）
      - 验收：四 shell 输出快照（bash/zsh/fish/powershell）
- [ ] G4 agent 指引块（探测 agent 环境，`--help` 前缀 STOP 块）
      - 验收：单测（探测开/关两态）

## H. 测试、文档与发布

- [ ] H1 `usecases/*.yaml` 场景目录（每命令：命令/期望 JSON/退出码/前置状态）+ runner
      - 验收：runner 打本地 dev 栈全绿；证据留档
- [ ] H2 `e2e/` 真栈 JSON fixtures + 生成式 runner（login 回环、tokens 生命周期、domains/
      tunnels/turn 窄路径、派发 omni）
      - 验收：out-of-band 跑通一次并留证据；不进默认 `pnpm test`
- [ ] H3 `apps/cli/README.md`（安装/聚合接入协议/voice 约定）+ 根 README 指针段
      - 验收：评审通过（内容与 design.md 一致）
- [ ] H4 打包与安装演练：`pnpm --filter @fde2e-hive/cli pack` → 干净目录
      `npm i -g ./fde2e-hive-cli-*.tgz` → `hive --version/--help/cli search` 可用
      - 验收：安装演练记录（含 `_meta/` 随 dist 可用）
- [ ] H5 CI：generate/emit 双漂移门 + `pnpm typecheck` + `pnpm test` + `openspec validate
      hive-cli --strict` 入主线流水线配置
      - 验收：CI 绿；漂移演练红留证据
- [ ] H6 P2（选做，需 Owner 定）：`hive tools`（MCP 定义）、`hive init`、keychain 存储、
      device grant 登录、`cf docs search` 式文档检索
      - 验收：各自立子项后再补
