# env-bootstrap Specification

## Purpose

把 Hive 的「首次配置」从手工复制模板逐项填升级为可上线的初始化引导：一条命令生成开发档
（apps/*/.env）或生产档（部署 env ＋ admin 初始凭据）的 0600 环境文件——密钥现场随机、
跨文件一致、绝不回显、幂等（默认不覆盖、`--force` 才覆盖）；同时不妨碍两条既有路径：
手工配好 env 直接启动（各 app 仍 `--env-file-if-exists=.env`），以及 `deploy/hive/deploy.sh`
服务器首建随机生成（先跑 init-env 并上传则脚本复用不覆盖）。

## Requirements

### Requirement: 初始化向导与档位

仓库根 `scripts/init-env.mjs`（`pnpm init:env` 入口）SHALL 提供初始化引导，覆盖开发
（`--local`）与生产（`--server`）两档位，并 SHALL 支持 `--root <dir>` 指定目标仓根
（默认＝脚本所在仓根，供测试与试跑隔离）。

#### Scenario: local 档生成 api env

- **WHEN** 在空目录执行 `node scripts/init-env.mjs --local --yes --root <dir>`
- **THEN** `<dir>/apps/api/.env` 生成，包含 DATABASE_URL、BETTER_AUTH_SECRET、PORT、HOST、
  WEB_ORIGINS、SERVICE_SECRET、TUNNEL_SERVICE_SECRET 等键；未给 `--workers` 时不生成任何 worker 文件

#### Scenario: server 档生成部署产物

- **WHEN** 执行 `--server --yes`
- **THEN** 生成部署 env（默认 `deploy/hive/.env.generated`，`--out` 可改）与同级
  `secrets/admin-initial`（含 ADMIN_USERNAME / ADMIN_PASSWORD / ADMIN_DISPLAY_NAME 三键）

### Requirement: 档位产出契约

`--local` MUST 生成 `apps/api/.env`；带 `--workers` 时 MUST 顺带生成
`apps/site-worker/.env`、`apps/webrtc-worker/.env`、`apps/tunnel-worker/.env`（字段为该应用
可启动与互联所需的最小完整集，端口取各自 `.env.example` 默认值）。`--server` 生成的部署 env
MUST 与 `deploy/hive/env.example` 的键集合**完全一致**（缺一或多一即不合格）。向导
MUST NOT 直接写 `/opt` 或任何服务器路径、不 ssh、不调用部署脚本。

#### Scenario: workers 档生成三份 worker env

- **WHEN** 执行 `--local --workers --yes`
- **THEN** site/webrtc/tunnel 三份 `.env` 生成，各含 DATABASE_URL 与互联密钥键，
  端口分别为 15440 / 15450 / 15470

#### Scenario: server 字段集与模板对齐

- **WHEN** 将 server 档生成文件的键集合与仓内 `deploy/hive/env.example` 比对
- **THEN** 双向全等（无缺失、无多余）

#### Scenario: 不写服务器路径

- **WHEN** 检查 `--server` 的写盘目标
- **THEN** 只写本机/仓内路径（`deploy/hive/.env.generated` 或 `--out` 指定处及其同级
  `secrets/admin-initial`），不触碰 `/opt/fde2e`

### Requirement: 密钥生成与最小长度

向导 MUST 用高熵随机源现场生成全部密钥值：BETTER_AUTH_SECRET、SERVICE_SECRET、
TUNNEL_SERVICE_SECRET 长度 MUST ≥32 字符；TURN_SECRET MUST ≥16 字符；FRPS_PLUGIN_SECRET、
FRPS_ADMIN_PASSWORD、POSTGRES_PASSWORD MUST 随机生成，MUST NOT 落为占位符文本。

#### Scenario: 密钥质量

- **WHEN** 检查 local 与 server 档生成的密钥值
- **THEN** 各密钥满足上述最小长度，且不等于 `REPLACE_WITH_*` 等模板占位符

### Requirement: 跨文件一致性与复用

同一档位的一次运行内，共享密钥 MUST 同值：`api.SERVICE_SECRET ＝ site.SERVICE_SECRET
＝ webrtc.SERVICE_SECRET ＝ tunnel.SITE_WORKER_SERVICE_SECRET`；
`api.TUNNEL_SERVICE_SECRET ＝ tunnel.TUNNEL_SERVICE_SECRET`。若目标仓根已存在
`apps/api/.env` 且本次不覆盖它，向导 MUST 读取其中这两个键复用于新生成文件（缺键才新生成），
且该读取 MUST NOT 产生任何回显。

#### Scenario: 跨文件密钥一致

- **WHEN** 检查 `--local --workers --yes` 生成的四个文件
- **THEN** 上述两组等式全部成立

#### Scenario: 补生成 worker 时复用既有共享密钥

- **WHEN** 仓根已有含共享密钥的 `apps/api/.env`，再执行 `--local --workers --yes`
- **THEN** api 文件被跳过（不覆盖），新生成的 worker 文件共享键值与既有 api 文件一致，
  且输出中不出现这些既有密钥值

### Requirement: 写盘安全、幂等与零回显

向导写出的每个文件 MUST 为 0600 权限（admin 凭据所在 `secrets/` 目录 MUST 0700）；
MUST NOT 在任何 stdout/stderr 输出中回显任何密钥值（摘要只允许文件路径、字段名、字段数），
交互模式输入的管理员密码同样 MUST NOT 回显。对已存在的目标文件，向导 MUST 默认跳过并提示
「已存在（--force 覆盖）」；`--force` MUST 覆盖重生成且保持档位内一致性。

#### Scenario: 权限与幂等

- **WHEN** 首次生成后再次执行同档位（不带 `--force`）
- **THEN** 文件保持逐字节不变并提示已存在；以 `--force` 重跑后密钥变化且权限仍 0600

#### Scenario: 零回显

- **WHEN** 捕获向导完整 stdout/stderr 并检查其中的密钥值（含 ADMIN_PASSWORD 与全部生成密钥）
- **THEN** 不含任何密钥明文

### Requirement: 非交互与试运行

向导 MUST 支持 `--yes` 全默认非交互（无 TTY 环境可用，供 CI）；MUST 支持 `--dry-run`
只打印将写入的文件与字段名（不含任何值、不落盘、不询问）。交互模式（TTY）SHALL 逐项询问：
档位、数据库 URL、端口、公网基址、管理员用户名/密码（回车自动生成、输入隐藏）/显示名、
是否用 npmmirror。无 TTY 且未给 `--yes` MUST 明确报错退出而非挂起。`--local` 与 `--server`
互斥；`--workers` 用于 server 档、`--out` 用于 local 档 MUST 报用法错（退出码 2）。

#### Scenario: dry-run 零副作用

- **WHEN** 执行 `--local --workers --dry-run`
- **THEN** 退出码 0，stdout 列出将写入的文件与其字段名，且不创建任何文件或目录

#### Scenario: 参数组合校验

- **WHEN** 执行 `--server --workers`、`--local --out x` 或 `--local --server`
- **THEN** 打印用法错误并以退出码 2 结束，不写任何文件

#### Scenario: 无 TTY 防挂起

- **WHEN** 在无 TTY 环境执行交互式（未给 `--yes`）
- **THEN** 立即以退出码 2 报错，提示使用 `--yes` 或手工复制模板

### Requirement: 启动期与部署期衔接

`apps/api/src/config.ts` 在 DATABASE_URL 缺失与 BETTER_AUTH_SECRET 缺失/过短时抛出的错误
信息 MUST 指向 `pnpm init:env`（同时保留原有手工路径提示）。`deploy/hive/README.md` MUST
描述「先用 `pnpm init:env --server` 生成初版 env、人工复核、上传」的路径，并注明与
`deploy/hive/deploy.sh` 的关系：脚本对已存在的 `.env` / `secrets/admin-initial` 一律复用
不覆盖（先跑 init-env 则首建随机生成不再触发）；本 change MUST NOT 改变 deploy.sh 行为。
仓根 `README.md` MUST 提供 Quickstart 两条路径（向导一把梭 / 手工复制 examples 逐项填）。

#### Scenario: 启动报错指向向导

- **WHEN** 以缺失 DATABASE_URL 或 BETTER_AUTH_SECRET 的 env 加载 api 配置
- **THEN** 错误信息包含 `pnpm init:env` 字样，且仍提示可手工复制 `apps/api/.env.example`

#### Scenario: 文档衔接

- **WHEN** 阅读 `deploy/hive/README.md` 首次部署与 env 章节
- **THEN** 可见 init-env 生成初版 env 的步骤与「deploy.sh 不覆盖既有 .env」的说明

### Requirement: 测试

`scripts/init-env.test.mjs`（node:test）SHALL 覆盖：local 干跑/实跑（文件生成、0600、字段
齐全、跨文件密钥一致、输出无密钥哨兵）；幂等与 `--force`；server 档字段集与
`deploy/hive/env.example` 键集合全等；`--dry-run` 不落盘。测试 MUST 在临时目录内执行
（`--root` 指向 mkdtemp 目录），MUST NOT 读写仓内 `apps/*/.env` 本体。

#### Scenario: 测试隔离

- **WHEN** 运行 `node --test scripts/init-env.test.mjs`
- **THEN** 全绿，且仓内既有 `apps/api/.env`（如存在）不被读写或篡改
