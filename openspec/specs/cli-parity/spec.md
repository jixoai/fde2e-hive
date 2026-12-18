# cli-parity Specification

## Purpose
保证每个 HTTP 能力都有明确的 CLI 投影或可审计的浏览器例外，防止业务能力静默变成
UI-only；CLI 命令表只由 OpenAPI 的 `x-hive-*` 元数据生成，例外必须给出可复核的理由。

## Requirements

### Requirement: 默认暴露 CLI

每个 HTTP operation SHALL 声明 CLI audience 与命令名。新增业务 operation 的默认策略 MUST
为 `user` 或 `admin` 暴露；仅浏览器会话可用的 operation MUST 使用
`// hive-cli:ignore: <reason>` 显式排除并给出理由。缺少 audience/name 的新 operation
MUST 使 lint/CI 失败，不得静默成为 UI-only。

#### Scenario: 新业务操作未投影

- **WHEN** 新增 `POST /api/mail/webmail/send` 但未声明 CLI 元数据
- **THEN** lint 失败，错误提示默认应暴露，并给出 `x-hive-name`/ignore 二选一

#### Scenario: 合法 browser 例外

- **WHEN** OAuth 同意页操作声明 `browser` 且带
  `// hive-cli:ignore: OAuth 同意必须由用户在浏览器交互完成`
- **THEN** lint 通过，并在例外清单中列出该 operation 与理由

### Requirement: 单一信源与生成漂移

CLI 命令表 MUST 只由 OpenAPI `x-hive-*` 生成；browser 理由 MUST 存在服务端
`x-hive-reason`，不得在 CLI 测试维护第二份排除表。`hive spec check`、`hive gen --check`
与 parity lint MUST 在 CI 中阻止元数据/生成表漂移。

#### Scenario: 生成表落后

- **WHEN** 修改 operation audience/name 但未运行 `hive gen`
- **THEN** CLI 测试/CI 失败并提示重生成

### Requirement: 例外可审计

lint SHALL 输出所有 browser-only 例外及理由；理由 MUST 至少 20 字且不得为
`browser`/`ui only` 等模板词。安全会话面（登录/注册/改密/OAuth 同意）是合法例外；
邮件/Webmail 等业务能力 MUST NOT 以 browser 排除，除非有明确产品决策与理由。

#### Scenario: 过短理由被拒

- **WHEN** browser 理由为 `ui only`
- **THEN** lint 失败，要求写明为什么 CLI 无法或不应暴露

### Requirement: 公开仓库 CLI CI 使用 GitHub 托管 runner

公开仓库的 CLI 单测、OpenAPI 漂移检查及跨平台构建 MUST 使用 GitHub 托管 runner，不得依赖仓库管理员注册或维护 self-hosted runner。Go 依赖和构建缓存 MUST 通过 GitHub Actions 支持的缓存机制处理，不得依赖 runner 的持久工作目录。

#### Scenario: 没有 self-hosted runner 时仍执行 PR 检查

- **WHEN** CLI、服务端 HTTP API 实现或 OpenAPI 契约变更提交到公开仓库 PR
- **THEN** 单测、漂移检查和跨平台构建均使用 `ubuntu-latest` 并能由 GitHub Actions 调度

#### Scenario: PR 只修改 CLI workflow

- **WHEN** PR 仅修改 `.github/workflows/cli.yml`
- **THEN** CLI 检查工作流仍会被路径过滤器触发

### Requirement: CLI 操作投影必须能解析到真实命令

任何 OpenAPI operation 声明 `x-hive-name` 时，该命令路径 MUST 能在 Hive CLI Cobra 命令树中解析。只由官网页面或外部桌面客户端调用的操作 MUST 显式标记为对应的非 CLI audience 并说明原因，不能保留一个实际不存在的 CLI 命令名。生成表与契约的漂移门 MUST 将失配报告为失败。

#### Scenario: 投影命令尚未实现

- **WHEN** OpenAPI operation 声明 `hive contact list`，但 CLI 命令树不包含此命令
- **THEN** parity 测试失败；实现命令或将 operation 改为有理由的非 CLI audience 后才通过

#### Scenario: Dive 桌面设备 API 不伪装成 Hive CLI

- **WHEN** Dive 桌面端专属设备协议不提供 Hive CLI 子命令
- **THEN** OpenAPI 明确记录该外部客户端 audience 和访问原因，生成的 Hive CLI 命令表不包含虚构命令
