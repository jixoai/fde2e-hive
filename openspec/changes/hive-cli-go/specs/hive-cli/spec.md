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
