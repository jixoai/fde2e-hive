# hive-cli Specification (delta: hive-cli-go)

## ADDED Requirements

### Requirement: 多部署 origin 配置

CLI SHALL 从 `~/.hive/config.toml` 读取 profiles（至少 `origin` 与默认 profile），
支持 `--profile`、`--origin`、`HIVE_PROFILE`、`HIVE_ORIGIN` 覆盖；不同 profile 的凭据 MUST 相互隔离。
配置 MUST 在工作目录之外（用户主目录），不随仓库移动。

#### Scenario: 指向自部署 Hive

- **WHEN** 用户执行 `hive config set profiles.acme.origin https://hive.acme.example` 后
  `hive --profile acme auth login`
- **THEN** 浏览器打开 acme 的授权页，换票后 `whoami` 返回 acme 的账号；切回 default 不串凭据

### Requirement: CLI 浏览器登录（PKCE）

`hive auth login` SHALL 使用本机回环 + 浏览器批准 + PKCE S256 换取令牌；MUST NOT 在终端让用户
手工粘贴长期令牌作为主路径。令牌 MUST 存入系统凭据存储（不可用时 0600 文件），且 MUST NOT 出现在
命令输出、日志或 shell 历史中。

#### Scenario: 登录与登出

- **WHEN** 用户执行 `hive auth login`
- **THEN** 浏览器完成批准后终端显示登录账号；`hive auth whoami` 返回同一账号；`hive auth logout`
  吊销本机令牌并在本地清除，之后 `whoami` 提示未登录

### Requirement: 全面管理覆盖

CLI SHALL 覆盖 Hive 的全部管理域：账户/子账号/邀请码/能力/令牌/审计/设置/接入点/WebRTC/应用集成。
资源命令 SHALL 支持分页与过滤参数、`-o json` 机器可读输出；危险操作 MUST 默认确认。

#### Scenario: 脚本可用

- **WHEN** 用户执行 `hive tokens list -o json | jq '.[].id'`
- **THEN** 输出为稳定 JSON 数组（不混入表格/提示），退出码 0；出错时非 0 且 stderr 给统一错误码

#### Scenario: 危险操作保护

- **WHEN** 非交互环境执行 `hive endpoints revoke <id>` 且未加 `--yes`
- **THEN** 命令拒绝执行并以非 0 退出；TTY 下要求显式确认

### Requirement: 全局契约开关（dry-run / quiet / debug / anonymous）

CLI SHALL 提供四个全局开关，语义在所有命令上一致：

- `--dry-run`：打印解析后的请求（方法、origin、路径、body 字节数）后以 0 退出，
  MUST NOT 发起任何网络请求、MUST NOT 写入任何文件、MUST NOT 要求 `--yes`；
- `--quiet`：隐藏成功/进度提示，MUST NOT 隐藏 warning、确认提示与错误；
- `--debug`：把请求/响应元数据（方法、路径、状态码、字节数）打到 stderr，
  MUST NOT 打印 body 或 Authorization；
- `hive api --anonymous`：不发送任何凭据且不要求登录，用于探测公开端点。

#### Scenario: dry-run 零网络

- **WHEN** 以 `--dry-run` 执行任意命令（含破坏性命令与 `skills download`）
- **THEN** 服务端收到 0 个请求、目标文件不被创建、退出码 0，stderr 含 `dry-run: <METHOD> <origin><path>`

#### Scenario: quiet 与 debug 的边界

- **WHEN** 以 `--quiet` 执行产生成功行与 warning 的命令
- **THEN** 成功行消失、warning 保留；以 `--debug` 执行时只出现元数据行，凭据不出现

#### Scenario: 匿名探测公开端点

- **WHEN** 未登录用户执行 `hive api GET /healthz --anonymous`
- **THEN** 请求不带 Authorization 头并成功返回；同一命令去掉 `--anonymous` 时要求登录

### Requirement: 浏览器会话面白名单（CLI 不提供）

服务端标记 `x-hive-audience: browser` 的操作 MUST NOT 出现在 CLI 命令树中；CLI 的
覆盖守卫 SHALL 要求每条此类操作配套一条排除理由，`hive --help` SHALL 列出这些端点
及其网页替代路径。

#### Scenario: 新增 browser 端点先红

- **WHEN** 服务端新增一条 `x-hive-audience: browser` 操作而未在 CLI 排除表登记
- **THEN** `go test ./internal/cmd` 的覆盖守卫失败并点名该操作

#### Scenario: 帮助面可发现

- **WHEN** 执行 `hive --help`
- **THEN** 输出包含「仅网页会话可用」段，列出 6 条端点及替代路径
