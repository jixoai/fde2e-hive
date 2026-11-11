# hive CLI (Go)

FDE2E Hive 的命令行客户端。本目录是独立 Go module
（`github.com/jixoai/fde2e-hive/cli`），只通过公开 HTTP 契约
（`openapi/hive.openapi.json`）访问后端，不链接 `server/` 内部包。

当前切片（`openspec/changes/hive-cli-go/` C1–C3、A1–A3、G2 只读部分）：
配置系统、浏览器登录、`whoami`/`logout`、`config` 命令、`api` 逃生口、
只读资源命令（accounts/tokens/audit/settings）。

## 构建与安装

```bash
cd cli
go build -o hive .
./hive version
./hive --help
```

跨平台编译（无 CGO）：

```bash
GOOS=darwin  GOARCH=arm64 CGO_ENABLED=0 go build -o dist/hive-darwin-arm64 .
GOOS=linux   GOARCH=amd64 CGO_ENABLED=0 go build -o dist/hive-linux-amd64 .
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -o dist/hive-windows-amd64.exe .
```

发布流水线（CI 交叉编译 + `SHA256SUMS.txt` + 聚合仓）属于后续切片 V4，
当前不产出正式安装包。

## 配置文件 `~/.hive/config.toml`

```toml
default_profile = "default"
output = "table"        # 可选：table|json|yaml
timeout = "30s"         # 可选：API 请求超时

[profiles.default]
origin = "https://hive.fde2e.com"

[profiles.acme]
origin = "https://hive.acme.example"
```

- 配置文件位置：`~/.hive/config.toml`（`--config <path>` 可覆盖，主要供测试）。
- `profiles.<name>` 支持 `origin`、`output`、`timeout`；未知键会原样保留。
- 注释**不会**保留（TOML 库不暴露注释；写回按键名排序，保证可读与稳定）。
- 文件写入为原子替换，权限 `0600`，目录 `0700`。

### 优先级

| 项 | 高 → 低 |
|---|---|
| profile | `--profile` > `HIVE_PROFILE` > `default_profile` > `"default"` |
| origin | `--origin` > `HIVE_ORIGIN` > `profiles.<profile>.origin` > `https://hive.fde2e.com` |
| 输出格式 | `-o/--output` > `HIVE_OUTPUT` > `profiles.<profile>.output` > `output` > 命令默认值 |
| 超时 | `profiles.<profile>.timeout` > `timeout` > `30s` |

```bash
hive config path
hive config list
hive config set profiles.acme.origin https://hive.acme.example
hive config get profiles.acme.origin
hive --profile acme auth login
```

## 登录

```bash
hive auth login
hive auth whoami
hive auth logout
```

登录时序（文字）：

```text
CLI                                                 浏览器 / Hive 控制台
 |  生成 state + PKCE verifier/challenge                  |
 |  监听 127.0.0.1:<随机端口>/callback                     |
 |  open <origin>/cli/authorize?state=…&code_challenge=…  |
 |      &method=S256&redirect_uri=…&device_name=…  ---->  |  用户核对设备并批准
 |                                                        |  POST /api/cli/token（批准腿，浏览器会话）
 |                                                        |  ← 一次性 code
 |  ← GET /callback?code=…&state=…（校验 state）           |
 |  POST /api/cli/token {code, codeVerifier}（换票腿）     |
 |  ← {token, tokenId, name, scopes, expiresAt}            |
 |  GET /api/auth/me（Bearer 校验）                        |
 |  写入系统凭据存储 / ~/.hive/credentials.json             |
 |  打印账号摘要                                           |
```

- 仅监听 `127.0.0.1`，`state` 使用常量时间比较。
- 默认等待 120s（`--timeout 2m`）；`--no-browser` 只打印授权 URL。
- 浏览器无法打开时打印 URL 并**继续等待**，不中止。
- 用户取消时浏览器回跳 `?error=access_denied&state=…`，CLI 明确报错且不落盘。
- 兑换令牌前先用 `/api/auth/me` 校验；校验失败不保存任何凭据。
- CI / 无浏览器：

  ```bash
  printf '%s' "$HIVE_TOKEN" | hive auth login --token-stdin
  ```

  手动令牌没有 token id，`logout` 只能清除本地；吊销请在网页端操作。

## 凭据存储

| 平台 | 后端 |
|---|---|
| macOS | Keychain（`security` generic-password，service `com.fde2e.hive.cli`） |
| Linux | secret-service（`secret-tool`，存在时） |
| Windows | Windows Credential Manager（`CredReadW/CredWriteW/CredDeleteW`；`cmdkey` 无法读回密码，故使用同一凭据管理器原生 API） |
| 其它 / 后端不可用 | `~/.hive/credentials.json`（`0600`，目录 `0700`，原子写） |

- 凭据按 `profile` 隔离；文件格式 `schemaVersion: 1`、`profiles.<name>`。
- 凭据记录 `origin`；若当前 origin 与记录不一致，CLI **拒绝发送令牌**并提示重新登录。
- 令牌不会出现在 stdout/stderr/错误信息中；`whoami` 只输出账号、角色、能力与令牌元数据。
- macOS 的 `security add-generic-password` 通过命令行参数写入，短时间内可能出现在同机
  进程列表中；这是该 CLI 的已知限制，文件回退路径不存在此问题。

## 命令

```text
hive auth login|logout|whoami
hive config get|set|list|path
hive accounts list                  （管理员；--page/--page-size/--search）
hive tokens list
hive audit list                     （--page/--page-size/--type/--since/--until/--all）
hive settings get                   （管理员）
hive api <METHOD> <PATH>            （任意 API；-d/--data，支持 @file）
hive completion bash|zsh|fish|powershell
hive version
```

示例：

```bash
hive tokens list -o json | jq '.[].id'
hive accounts list --page 2 --page-size 50
hive audit list --type cli --since 2026-01-01
hive api GET /api/auth/me
hive api POST /api/tokens -d '{"name":"ci","expiresInDays":7}'
hive api DELETE /api/tokens/<id>
```

### 输出契约

- `-o json`：stdout 只包含 JSON；列表命令输出**数组**（不含分页信封），可直接 `jq`。
- `-o yaml`：同上，YAML。
- 默认 table：人类可读；提示/警告/错误全部走 stderr。
- `hive api` 默认 `-o json`；非 JSON 成功响应原样透传。

### 错误与退出码

| 退出码 | 含义 |
|---|---|
| 0 | 成功 |
| 1 | 运行失败（API 错误、未登录、网络/配置错误） |
| 2 | 用法错误（未知命令/参数、非法枚举、缺少令牌） |
| 130 | 被 SIGINT 中断 |

后端 `E_*` 错误码原样透出，并附中文说明与下一步建议（例如
`E_UNAUTHENTICATED` → `hive auth login`；`E_ACCOUNT_BANNED` → 联系管理员；
`E_PASSWORD_CHANGE_REQUIRED` → 网页端改密）。

## 与 TS CLI（`apps/cli`）的迁移表

TS CLI 保留在原处作为只读参考，本目录是目标实现。迁移差异：

| TS CLI | Go CLI | 说明 |
|---|---|---|
| `hive auth login` | `hive auth login` | 授权参数改为 `code_challenge`/`redirect_uri`（网页端两种都支持） |
| `hive auth login --token -` | `hive auth login --token-stdin` | 令牌只经 stdin，不进 argv |
| `hive auth logout` / `whoami` | 同名 | 行为一致；whoami JSON 结构见下 |
| `hive settings get|set|unset|path` | `hive config get|set|list|path` | 配置从 `~/.config/hive/config.json` 迁到 `~/.hive/config.toml`；`unset` 后续补 |
| `hive accounts me` | `hive auth whoami` 或 `hive api GET /api/auth/me` | |
| `hive accounts sub list` | 后续生成命令（当前 `hive api GET /api/accounts/sub`） | |
| `hive accounts …`（管理员） | `hive accounts list`（只读）；其余见 TODO | |
| `hive tokens list` | `hive tokens list` | `-o json` 现在直接输出数组 |
| `hive tokens create/revoke` | `hive api POST /api/tokens` / `hive api DELETE /api/tokens/{id}` | 生成命令后续补 |
| `hive audit list` | `hive audit list` | 参数一致 |
| `hive domains …` | `hive api …` | 生成命令后续补 |
| `hive tunnels …` | `hive api …` | 生成命令后续补 |
| `hive turn credentials get` | `hive api GET /api/webrtc/ice` | 后续补 `webrtc ice` |
| `hive admin …` | `hive accounts list`、`hive settings get` | 其余后续补 |
| `hive schema/search/complete` | `hive completion` | 生成器与搜索属于后续切片 |
| `hive products …` / `hive omni …` | 不迁移 | 产品聚合派发不属于本 CLI |
| `HIVE_API_URL` | `HIVE_ORIGIN` / `profiles.*.origin` | 新配置模型 |
| `HIVE_API_TOKEN` | `--token-stdin` | 不引入长期环境令牌，避免隐式凭据 |
| `~/.config/hive/credentials.json` | `~/.hive/credentials.json`（仅回退） | 新版优先系统钥匙串 |

`hive auth whoami -o json` 的稳定结构：

```json
{
  "profile": "default",
  "origin": "https://hive.fde2e.com",
  "account": {
    "id": "…",
    "username": "alice",
    "displayName": "Alice",
    "role": "admin",
    "roleLabel": "管理员",
    "kind": "personal",
    "kindLabel": "个人账号",
    "status": "active",
    "statusLabel": "正常"
  },
  "capabilities": ["account:read", "tokens:read"],
  "mustChangePassword": false,
  "token": {
    "id": "…",
    "name": "cli-laptop",
    "scopes": ["account:read", "tokens:read"],
    "expiresAt": "2030-01-01T00:00:00Z"
  }
}
```

## 安全约束

- 不在输出、日志、错误中打印令牌或授权 code。
- PKCE 固定 S256；verifier 为 32 字节随机数的 base64url（43 字符）。
- 回调只接受 `127.0.0.1/localhost` 回环；`state` 常量时间比较。
- API 客户端**拒绝跟随重定向**，避免 Bearer 令牌被转发到其它主机。
- `--insecure-skip-verify` 仅用于自签测试环境，会在 stderr 明确警告。
- 非管理员执行 `accounts list` / `settings get` 会收到后端 `E_FORBIDDEN`，CLI 不自行降级。

## 测试与门

```bash
cd cli
gofmt -l .
go build ./...
go vet ./...
go test ./... -count=1
go test ./... -race -count=1
```

测试使用临时 HOME、临时配置与 `httptest` 模拟 `/api/cli/token`、`/api/auth/me`；
登录测试通过注入的浏览器打开器直接回跳回调地址，不启动真实浏览器、不接触真实钥匙串。

## 后续切片

1. `openapi/hive.openapi.json` → 资源命令生成器 + `generate --check` 漂移门（G1/G2）。
2. 危险操作确认门（TTY 确认、`--yes`、非 TTY 拒绝）与 `tokens create/revoke` 等写命令（G5）。
3. 接入点（`hive-endpoint-unify`）与应用集成（Bugsink/Skills BFF）命令（G3/G4）。
4. 跨平台发布：GoReleaser/CI 矩阵、`SHA256SUMS.txt`、聚合仓与下载页（V4）。
