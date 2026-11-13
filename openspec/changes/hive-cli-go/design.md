# Design: hive-cli-go（v0.1）

## 1. 二进制与命令树

```text
hive
  auth        login | logout | whoami | token (PAT 管理转发)
  config      get | set | list | path
  accounts    list | get | create | ban | unban | reset-password
  subaccounts list | create
  invites     list | create | revoke
  capabilities list | grant | revoke | catalog
  tokens      list | create | revoke
  endpoints   list | create | get | update | rotate | revoke   （接入点；随 endpoint change 落地）
  webrtc      ice | usage
  audit       list
  settings    get | set
  apps        bugsink ... | skills ...
  api         <METHOD> <PATH>   （逃生口，走同一 auth/错误映射）
  completion  bash|zsh|fish|powershell
  version
```

- 资源命令由 OpenAPI 生成（operationId → verb），手写覆盖 auth/config/completion/version 与
  需要多步交互的命令（endpoints create 向导式可选）。
- 统一输出：默认人类表格；`-o json|yaml`；`--quiet` 只输出 id/关键值。

## 2. 配置

`~/.hive/config.toml`：

```toml
default_profile = "default"

[profiles.default]
origin = "https://hive.fde2e.com"
# token 不放这里：引用 keychain 条目或 600 文件路径
[profiles.staging]
origin = "https://hive.staging.example.com"
```

优先级：`--profile` flag > `HIVE_PROFILE` env > `default_profile` > `default`。
`--origin` 覆盖当前调用；`HIVE_ORIGIN` env 次之。

## 3. 认证

- `hive auth login [--profile]`：
  1. 生成本机回环监听（127.0.0.1 随机端口）+ `state` + PKCE `code_verifier/challenge`；
  2. 打开浏览器到 `<origin>/cli/authorize?...`（复用现有页面）；
  3. 用户在浏览器批准后，CLI 用回环收到的一次性 code 调 `POST /api/cli/token` 换票；
  4. 令牌写入 keychain（macOS security / Windows credential manager / Linux secret-service），
     失败回退 `~/.hive/credentials.json`（0600）。
- `whoami` 调 `/api/auth/me`；`logout` 调 `/api/tokens/{id}` 吊销本机令牌并清理本地。
- 所有请求用 Bearer；401 提示重新登录；`E_ACCOUNT_BANNED` 明确提示。

## 4. 安全

- 不在 stdout/stderr/日志输出令牌；`tokens create` 明文仅一次并提示保存。
- 危险操作（吊销、封禁、删除接入点）默认交互确认，`--yes` 跳过；非 TTY 无 `--yes` 直接拒绝。
- 自签/TLS 错误默认失败；`--insecure-skip-verify` 明确标注仅测试。

## 5. 发布

- GoReleaser 或 CI 矩阵（darwin/linux/windows × amd64/arm64），产物名无空格；
- `SHA256SUMS.txt` 随 Release；聚合仓 `<product>-v<ver>`；
- Homebrew tap（后续）。

## 6. 风险

| 风险 | 缓解 |
|---|---|
| 生成命令树与 OpenAPI 漂移 | `hive-cli generate --check` 进 CI；生成物零手改 |
| keychain 三平台差异 | 抽象 store 接口；Linux 回退 600 文件并提示 |
| 破坏性旧命令变更 | 迁移表 + 版本号 major bump |
| 自部署 origin/证书差异 | `--insecure-skip-verify` 显式开关 + 文档 |
