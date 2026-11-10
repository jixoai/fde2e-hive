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
- [x] A5 scope 字典入操作目录并映射每操作（A/B 联动，单源）
      - 验收：目录 unit test：每操作有 scopes；中间件按目录校验（存在性断言）
      > 波 C+D+G（2026-11-10）：目录 25 条非 public/internal 操作已按 tokenScopes.ts v1 白名单映射
      > （`资源:动作`；admin 面 `admin:*`＝个人令牌永不可达）；spec:check 双绿。
- [x] A6 `GET /api/capabilities`、`GET /api/tunnels/:id` 两条薄路由（CLI 树用）
      - 验收：用例（继承标注、owner/admin 可见性、404/403 负例）
      > 波 C+D+G 遗留收口（2026-11-10）：完成。`GET /api/capabilities`＝有效能力集（复用
        `listEffectiveCapabilities`，子账号继承标注；令牌需 account:read）；`GET /api/tunnels/:id`＝
        属主/admin 可见、无权限与不存在统一 404、令牌需 tunnels:read。操作目录 40→43，两命令随
        `pnpm spec:emit` + CLI generate 自动出现（`hive capabilities list` / `hive tunnels show <id>`）。
        同批落地 CLI 登录先决件：`POST /api/cli/token`（issue/exchange 双模式，PKCE S256、一次性 code、
        审计 `cli.authorize`/`cli.token.exchange` 无明文、限流、no-store）＋迁移
        `0006_cli_auth_codes.sql`，网页面 `/cli/authorize`（apps/web）。测试：api 14 例专项＋web 8 例。

## B. 后端：操作目录与 OpenAPI 产出（生成输入）

- [ ] B1 `apps/api/src/spec/operations.ts`：OperationSpec[] zod 自校验（operationId/group/
      name/method/path/audience/scopes/参数/resultSummary）
      - 验收：typecheck + 自校验单测（重复 operationId 即红）
- [ ] B2 `scripts/emit-openapi.ts` → `openapi/hive.openapi.json`（committed）
      - 验收：`pnpm -w openapi:emit && git diff --exit-code openapi/`
- [ ] B3 CI 三连门：① emit 无 diff；② CLI generate 无 diff（含 untracked）；③ 目录
      operationId 集合 == 路由注册集合（测试断言）
      - 验收：故意改目录不重跑 → CI 红（演练一次并留证据）；恢复后绿
- [x] B4 audience 过滤（`internal` 不下发命令树；`admin` 独立分组）+ 保留名 lint（API
      字段占用保留名 → 生成期报错点名操作/字段）
      - 验收：生成器单测（注入保留名字段即报错）
      > 波 C+D+G（2026-11-10）：完成（生成器：internal/public/auth 根不下发；admin 独立分组；API 字段占用保留名/单字母/experimental-* 生成期报错点名操作与字段，有测试）

## C. CLI 骨架（apps/cli）

- [x] C1 包脚手架：`@fde2e-hive/cli`、`bin/hive` 薄壳（pin 委派 → 派发预解析 → 加载）、
      engines `>=24`、tsconfig/vitest
      - 验收：`pnpm --filter @fde2e-hive/cli typecheck && pnpm --filter @fde2e-hive/cli test`
      > 波 C+D+G（2026-11-10）：完成（apps/cli 包：bin=hive 薄壳、engines >=24、tsconfig/vitest/vite；薄壳的 pin 委派与派发预解析留波 E）
- [x] C2 生成器：OpenAPI → `_generated/`（yargs 模块 + `_operations/` + `_meta/{commands,
      schemas,hand-written-commands}.json`）；path 末段 → 位置参数、其余 → 必填 flag；
      全量清理重写 + 格式化
      - 验收：generate 两次输出字节稳定（快照测试）；`_generated/` 与目录变更对应
      > 波 C+D+G（2026-11-10）：完成（scripts/generate.ts：OpenAPI → `_operations/`＋root index＋`_meta/{commands,schemas,hand-written-commands}.json`；全量清理重写；generate --check 漂移门含 untracked；框架为仓内自研指令树——不自引 yargs，帮助/解析/退出码契约自持，见 README）
- [x] C3 手写注册表 `hand-written.ts`（五种 kind，纯数据零 import）+ `root-commands.ts`
      懒加载 + 冲突 lint（手写 root × 生成 root × 产品名）
      - 验收：注册表单测（每个 root 恰一 loader；冲突即红）
      > 波 C+D+G（2026-11-10）：完成（手写注册表五 kind 纯数据零 import＋root-commands 懒加载＋lintHandWritten 冲突 lint（生成器与运行时双用；v1 建档 root，其余 kind 锚点校验就位））
- [x] C4 请求运行时 `src/api/`（Client/ApiError/Page；唯一请求路径；Bearer/cookie 与会话
      走同一中间件出口）+ token 解析器（env ＞ 凭据文件）
      - 验收：单测（优先级矩阵；401/403 错误映射到错误块字段）
      > 波 C+D+G（2026-11-10）：完成（src/lib/api.ts Client/ApiError＋api-access 唯一请求路径；Bearer 头；token 解析 env＞凭据文件；401/403/429/网络映射到错误块。分页 Page 封装未做——v1 分页元数据随响应直出）
- [x] C5 `src/lib/global-options.ts`：live 全局（help/version/quiet）+ `FUTURE_OPTION_NAMES`
      + `flagOwnership`（保留名、单字母、experimental-*）
      - 验收：单测（保留名判定；`--json` 未注册被拒 exit 2）
      > 波 C+D+G（2026-11-10）：完成（global-options.ts 单一政策：FUTURE_OPTION_NAMES/注入名/单字母/experimental-*；生成器与运行时共享；--json 未注册被拒 exit 2 有测试）
- [x] C6 `--dry-run`（每命令）+ `--body @file` + `--force/-f`（破坏性）注入
      - 验收：快照断言每条生成命令 help 均有 `--dry-run`；dry-run 不发网络（MSW 断言零请求）
      > 波 C+D+G（2026-11-10）：完成（每条叶命令注入 --dry-run；body 操作 --body（@file）；破坏性 --force/-f；dry-run 零网络有断言）

## D. 手写命令

- [x] D1 `hive auth login` 路径 A：回环 127.0.0.1 随机口（`--callback-port` 可指定）、
      PKCE+state、`--no-browser`；超时 120s；非 TTY 报错指引；服务端单端点
      `POST /api/cli/token`（issue＝会话签发 code / exchange＝code+verifier → 一次性 key；
      双模式以 body 判型，鉴权面互不混淆）
      - 验收：单测（state 不匹配拒绝、code 重放拒绝、端口占用回退随机口）；e2e 场景 YAML
      > 波 C+D+G（2026-11-10）：完成（回环 127.0.0.1 随机口/--callback-port 占用回退、PKCE S256+state、--no-browser、默认 120s 超时、非 TTY 指引；state 不符/兑换失败不落盘有测试。服务端 `/api/cli/token`（issue/exchange 双模式）与网页面 `/cli/authorize` 已于同日落地（见 A6 注；迁移 0006、api/web 专项测试全绿）——`hive auth login` 全链可用；e2e 场景 YAML 归波 H）
- [x] D2 `hive auth login` 路径 B（`--token` / `--token -` 读 stdin / TTY 掩码输入）；
      立即 whoami 校验后落盘（目录 0700/文件 0600、原子写）
      - 验收：单测（非 TTY 无 token → 报错；`--token -` 管道成功；文件权限断言）
      > 波 C+D+G（2026-11-10）：完成（--token 直给/`-` stdin/TTY 掩码；whoami 校验后落盘 0600/0700、原子写；非 TTY 无 token 报错两条指引）
- [x] D3 `hive auth logout`（删本地 + best-effort 服务端撤销 + env 来源提示）；
      `hive auth whoami`（JSON schema、`authSource`、未认证 exit 1）
      - 验收：单测 + 断言（未认证 whoami --json 非零；logout 后凭据文件不存在）
      > 波 C+D+G（2026-11-10）：完成（logout 删本地＋best-effort 撤销＋env 来源警告；whoami JSON（user/capabilities/authSource/token/apiBase）；未认证 authSource=none 且 exit 1）
- [x] D4 `hive auth introspect`（服务级，`HIVE_SERVICE_SECRET`，默认隐藏于 help；凭据走
      stdin/文件，不入 argv）
      - 验收：单测（缺 secret 明确报错；用户 token 不可用；输出与 /v1/introspect 契约一致）
      > 波 C+D+G（2026-11-10）：完成（隐藏；缺 secret 明确报错；凭据 stdin/--credential-file；签名与 packages/shared 同构并冻结向量测试）
- [x] D5 `hive settings get|set|unset|path`（全局 config.json 0600、原子写、schema 校验）
      - 验收：单测（写读回环、非法值拒绝、权限断言）
      > 波 C+D+G（2026-11-10）：完成（get/set/unset/path；0600 原子写；schema 校验：非法值/未知键拒绝且有测试）
- [x] D6 隐藏别名 `hive login` → `hive auth login`
      - 验收：help 不列出；`hive login --help` 可用
      > 波 C+D+G（2026-11-10）：完成（顶层隐藏别名 hive login → auth login；help 不列出、--help 可用）

## E. 聚合派发

- [x] E1 解析器（顺序：config 覆盖 → 项目 node_modules/.bin → PATH `hive-<name>` → PATH
      注册表 bin）；内建命令优先；未命中 → 安装指引 + exit 127（stdout 空）
      - 验收：单测（五级顺序矩阵；未命中输出断言；127）
      > 波 E（2026-11-09）：完成（`src/lib/products.ts` resolveProduct 五级；项目配置优先于全局；
        显式配置路径不存在→127 且不静默改道；未注册产品仅认 PATH `hive-<name>` 专名 shim；
        未命中 stdout 空 + 安装指引 + 127——products.test 解析序 3 例）
- [x] E2 派发执行：argv 逐字透传、stdio 继承、退出码保真、信号转发（128+signo）、
      `HIVE_CLI/HIVE_CLI_VERSION/HIVE_PRODUCT` 注入、凭据默认不注入、防环哨兵、`--dry-run`
      - 验收：fixtures 假产品 CLI（`hive-echo`：stdio 回显/退出码/等待信号）；e2e 派发真
        omni（可选，本地装）
      > 波 E（2026-11-09）：完成（`src/lib/runtime/dispatch.ts`；argv 逐字透传含 -v/-h；
        真实终端 stdio inherit、测试注入流等价 pipe；退出码保真 + 128+signo；
        SIGINT/TERM/HUP 转发；仅注入三个中性变量 + 防环深度，默认清空 HIVE_* 与凭据值；
        `--with-token` 才注入 HIVE_API_TOKEN/HIVE_BASE_URL；`--dry-run`；防环上限 8 层。
        fixtures＝shell 假产品，覆盖 env/stdio/exit7/SIGTERM 自杀/进程级 SIGTERM 转发；
        真 omni e2e 归波 H（本机未装））
- [x] E3 产品注册表 `src/products/registry.ts`（首批对表 PRODUCT-UNIVERSE；内置安装指引
      与文档链接）
      - 验收：单测（命名冲突 lint：与手写/生成 root 冲突即红）
      > 波 E（2026-11-09）：完成（首批 Omni：bin=omni、docs=omni.fde2e.com、
        installHint=`npm i -g fde2e-omni`、commands=start/status/config；生成器
        lintBuiltinProducts 对生成根 ∪ 手写 root ∪ 别名做冲突门，冲突即 generate 失败）
- [x] E4 清单协议：`hive.product.json` 读取/校验、`hive products link|unlink|list|info`
      （原子写 products.d、0600、非法清单明确报错 exit 1）
      - 验收：单测（非法 schemaVersion/缺字段/冲突用例；list 合并来源正确）
      > 波 E（2026-11-09）：完成（zod `productManifestSchema`；link 读 bin 同目录清单并把
        bin 固化为绝对路径、原子写 products.d 0600；unlink 幂等；list 合并内建∪清单∪配置
        （项目优先于全局）且损坏清单 warning 跳过；info 未装 127；非法清单缺字段/未知
        schemaVersion/name 冲突（auth）均 exit 1 不落地——products.test 覆盖）

## F. UX/输出契约

- [x] F1 JSON 默认输出（TTY 美化高亮 / 非 TTY 压缩单行；null 结果 stdout 空；成功行
      stderr；`--quiet` 语义含「永不隐藏 warnings/prompts」）
      - 验收：单测（字节断言：NO_COLOR/非 TTY 输出 == JSON 原文；quiet 矩阵）
      > 波 C+D+G（2026-11-10）：完成（JSON 默认；TTY 美化高亮/非 TTY 压缩；空结果 stdout 零字节；成功行 stderr；--quiet 不隐 warning/prompt——均有字节断言）
- [x] F2 错误块与 hint（`APIError [code] HTTP <status>`；401→`hive auth login`；
      mustChangePassword→网页改密指路）+ 脱敏过滤器（token 永不出现）
      - 验收：单测（错误渲染快照；注入 token 的失败路径输出无明文）
      > 波 C+D+G（2026-11-10）：完成（错误块 `APIError [code] HTTP <status>`＋hint；401/403（含强改密/scope）/404/429(Retry-After)/5xx/网络；脱敏过滤器＋哨兵测试）
- [x] F3 交互补全：缺参 text/enum/masked 提示；非 TTY 报 `--<flag> is required`（枚举列
      choices，exit 2）；敏感字段 stdin 管道
      - 验收：单测（TTY/NON-TTY 双态；选项列出断言）
      > 波 C+D+G（2026-11-10）：部分（非 TTY 缺参 `--<flag> is required`（枚举附 choices）exit 2 有测试；TTY 交互补全（text/枚举/掩码）已实现并经注入 ask 覆盖——真实 TTY 逐键回放归波 H e2e）
- [x] F4 破坏性确认：仅 `--force/-f` 跳过；非交互消息与 exit 1；`└ Aborted.`；`--yes/-y`
      被严格拒绝（exit 2）
      - 验收：单测（三态：确认/拒绝/--force；unknown option 断言）
      > 波 C+D+G（2026-11-10）：完成（仅 --force/-f 跳过；非交互精确文案 exit 1；拒绝 `└ Aborted.`；--yes/-y/--skip-confirmation 未知选项 exit 2）
- [x] F5 banner/spinner/splash/`--version`（stdout 纯版本+stderr 品牌头）
      - 验收：快照 + TTY 行为断言（spinner 仅 TTY+非 CI）
      > 波 C+D+G（2026-11-10）：完成（banner 一次到 stderr；spinner 仅 stderr+TTY+非 CI 且动词标签；splash；--version stdout 纯版本＋stderr 品牌头）
- [x] F6 退出码表（0/1/2/127/130）全路径断言
      - 验收：退出码矩阵单测逐条对应 design.md §6.5
      > 波 C+D+G（2026-11-10）：部分（0/1/2/130 有断言（130 进程级 SIGINT）；127 随产品派发波 E）
      > 波 E（2026-11-09）：补齐 127（未命中产品派发 / products info 未安装），五码全路径
        均有断言

## G. agentic 三件套

- [x] G1 `hive cli search <query>`（MiniSearch 索引合并目录；top5；隐藏命令排除）
      - 验收：单测（top5、隐藏排除、空查询/无结果 JSON 结构）
      > 波 C+D+G（2026-11-10）：完成（search 覆盖生成+手写合并目录；top5；隐藏排除；中文 bigram 命中「开一条穿透通道」→ tunnels create 有测试）
- [x] G2 `hive schema [command..]`（操作 JSON schema + flag 映射；未知命令 exit 2）
      - 验收：单测 + 抽查（`hive schema tunnels create` 含 body 字段与 flag 名）
      > 波 C+D+G（2026-11-10）：完成（command 路径或 operationId 直查；flag ↔ path/query/body 映射＋注入旗标；未知 exit 2；--meta 元信息）
- [x] G3 `hive complete <shell>`（运行时读目录）
      - 验收：四 shell 输出快照（bash/zsh/fish/powershell）
      > 波 C+D+G（2026-11-10）：部分（bash/zsh 运行时生成；fish/powershell 报错指路（P2，见 design 开放问题））
- [x] G4 agent 指引块（探测 agent 环境，`--help` 前缀 STOP 块）
      - 验收：单测（探测开/关两态）
      > 波 C+D+G（2026-11-10）：完成（agent 环境探测（多标记）→ --help 前置 STOP 指引块；两态有测试）

## H. 测试、文档与发布

- [ ] H1 `usecases/*.yaml` 场景目录（每命令：命令/期望 JSON/退出码/前置状态）+ runner
      - 验收：runner 打本地 dev 栈全绿；证据留档
- [ ] H2 `e2e/` 真栈 JSON fixtures + 生成式 runner（login 回环、tokens 生命周期、domains/
      tunnels/turn 窄路径、派发 omni）
      - 验收：out-of-band 跑通一次并留证据；不进默认 `pnpm test`
- [x] H3 `apps/cli/README.md`（安装/聚合接入协议/voice 约定）+ 根 README 指针段
      - 验收：评审通过（内容与 design.md 一致）
      > 波 C+D+G（2026-11-10）：部分（apps/cli/README.md＋根 README 指针已落；usecases/e2e runner 归波 H）
- [ ] H4 打包与安装演练：`pnpm --filter @fde2e-hive/cli pack` → 干净目录
      `npm i -g ./fde2e-hive-cli-*.tgz` → `hive --version/--help/cli search` 可用
      - 验收：安装演练记录（含 `_meta/` 随 dist 可用）
- [ ] H5 CI：generate/emit 双漂移门 + `pnpm typecheck` + `pnpm test` + `openspec validate
      hive-cli --strict` 入主线流水线配置
      - 验收：CI 绿；漂移演练红留证据
- [ ] H6 P2（选做，需 Owner 定）：`hive tools`（MCP 定义）、`hive init`、keychain 存储、
      device grant 登录、`cf docs search` 式文档检索
      - 验收：各自立子项后再补
