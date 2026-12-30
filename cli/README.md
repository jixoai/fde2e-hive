# hive CLI (Go)

FDE2E Hive 的命令行客户端。本目录是独立 Go module
（`github.com/jixoai/fde2e-hive/cli`），只通过公开 HTTP 契约
（`server/api/openapi.json`）访问后端，不链接 `server/` 内部包。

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

## 发布（`v*` tag → GitHub Release 资产 + npm `fde2e-hive`）

分发形态＝**npm 包只做 JS 启动器 + 按需下载器**（Owner 2026-12-06 口径，issue #9）：
npm 包里只有 `bin/hive.js` + `lib/launcher.js`，**不含任何二进制**；六平台真实 Go 二进制
与 `SHA256SUMS` 作为 GitHub Release `v<ver>` 的资产发布，启动器首次运行按平台下载、
SHA256 校验通过后缓存并 exec。

```bash
npm i -g fde2e-hive
hive version          # 首次运行自动下载本平台二进制（约 15 MB），之后走缓存
```

### 首次运行与缓存

- 平台：`darwin/linux/win32 × x64/arm64`；其它平台启动器直接报错并给手动下载路径。
- 缓存：`~/.hive/bin/v<version>/<platform>/hive[.exe]`，旁边 `<binary>.sha256` 是期望值；
  每次启动都重算二进制哈希对表，不一致即重新下载（防本地篡改/半损坏）。
- `HIVE_CLI_CACHE_DIR` 可覆盖缓存根（CI 隔离/多版本共存）。
- 下载成功才落盘：临时文件 → 校验 → 原子 rename → `chmod 755`（Windows 不改权限）；
  失败清理临时文件，绝不把未校验内容放到缓存路径。

### 下载通路（按顺序回退）

每个源都必须同时提供 `hive-<platform>[.exe]` 与 `SHA256SUMS`，SHA256 不匹配即换下一个源：

1. `HIVE_CLI_BINARY_BASE`（显式基址，内网镜像/本地产物用）
2. GitHub Releases 直链：`https://github.com/jixoai/fde2e-hive/releases/download/v<ver>/`
   （默认主分发源；`HIVE_CLI_GITHUB_RELEASE_BASE` 可整体覆盖）
3. `HIVE_CLI_MIRRORS`（逗号分隔模板，默认 `https://gh-proxy.com/{url}`、
   `https://ghproxy.net/{url}`；`{url}` 替换为 GitHub 资产直链，不含 `{url}` 时按基址拼接）

全部源失败时退出码 2，stderr 逐源列出失败原因，并给手动下载 URL（二进制 + SHA256SUMS）、
缓存落位与 `HIVE_CLI_BINARY` 用法。日志只打 origin+path（查询串会被剥掉）。

> **私有仓库注意**：`jixoai/fde2e-hive` 目前是 private，GitHub Release 资产不带凭据会 404
> （gh-proxy 镜像同理）。此时需要 `HIVE_CLI_GITHUB_TOKEN` / `GITHUB_TOKEN` / `GH_TOKEN`
> 之一；token **只发给 `github.com` / `api.github.com`**，镜像与自建基址一律不带。
> 公开分发前必须把仓库转 public，或改用内网 `HIVE_CLI_BINARY_BASE`。

### 离线 / CI

- `HIVE_CLI_BINARY=/path/to/hive`：直接跑本地二进制（零网络、零缓存写入），CI 冒烟用这个。
- `HIVE_CLI_NO_DOWNLOAD=1`：无可用缓存时明确失败（退出 2 + 手动下载提示），绝不静默联网。
- `HIVE_CLI_GITHUB_TOKEN` / `GITHUB_TOKEN` / `GH_TOKEN`：私有仓下载 Release 资产时用
  （只发给 GitHub 官方主机；不进日志）。
- 手动安装（内网）：下载 `hive-<platform>[.exe]` 与 `SHA256SUMS`，`sha256sum -c` 后
  放到 `~/.hive/bin/v<version>/<platform>/` 并写入期望哈希，或直接用 `HIVE_CLI_BINARY`。
- 启动器测试 `cd cli/npm && npm test`（`node --test` + 本地 mock server，零真实网络）。

### 发布链路 `.github/workflows/release.yml`

文件名与环境名是 npm 侧的绑定条件，不可改名。单 job（self-hosted Linux，零 artifact 中转）：

1. 版本门：tag `v<ver>` 必须等于 `cli/npm/package.json` 的 version（npm 内容不可覆盖，
   发版前先 bump 该文件；本次起为 `0.2.0`）。
2. 启动器单测（`npm test`）→ 六平台交叉编译注入 ldflags（`Version/Commit/BuildDate`），
   产物落 `dist/cli-binaries/<platform>/hive[.exe]`。
3. 生成扁平资产 `dist/cli-binaries/hive-<platform>[.exe]` 与 `SHA256SUMS`（sha256sum 格式，
   行首哈希 + 资产名，启动器按 basename 匹配；不再混入 `<platform>/hive` 路径口径）。
4. GitHub Release：`--verify-tag` 创建并上传六平台资产 + `SHA256SUMS`；Release 已存在时
   下载已有资产逐项哈希比对——一致即通过、缺失才补传、**不一致直接红（绝不 --clobber）**。
5. 冒烟：本平台二进制 `hive version` 回显 → `HIVE_CLI_BINARY` 指向刚构建的二进制跑
   `node cli/npm/bin/hive.js version`（不依赖网络）→ `npm pack` 预检断言包内无
   `binaries/**` 且含 `bin/hive.js`/`lib/launcher.js`/README/LICENSE。
6. npm 发布：`environment: npm-publish` + `permissions.id-token: write` → **OIDC trusted
   publishing**（无长期 token；同版本重跑按 E409 幂等），`npm publish --access public`。

- npm 侧三元组（Owner 2026-11-14 配置）：`jixoai/fde2e-hive` × `release.yml` × `npm-publish`。
- **已上线（2026-11-15）**：`fde2e-hive@0.1.0` 经 OIDC 首发（run 43616006976），
  该版仍是「包内自带六平台二进制」的旧形态。
- runner 全部走 self-hosted 池（仓库变量 `BUILD_POOL`），绕开 GH-hosted 的账户 billing 拦截；
  billing 恢复只需改变量值。
- 坑（bu 仓实证，已内置防线）：self-hosted 机器级 `NODE_AUTH_TOKEN` 会让 npm 用失效 classic
  凭据而不走 OIDC——发布步先 `unset NODE_AUTH_TOKEN` 并清 npmrc 的 `_authToken` 行；
  多 node 共存时用 `npx --yes npm@^11.5.1` 钉版执行（OIDC 需 npm ≥ 11.5.1）。
- npm provenance 仅公开仓可用：本仓当前私有，故不带 `--provenance`（trusted publishing 不受影响）。

## 配置文件 `~/.hive/config.toml`

```toml
default_profile = "default"
output = "table"        # 可选：table|json|yaml
timeout = "30s"         # 可选：API 请求超时

[profiles.default]
origin = "https://hive.fde2e.com"
accounts_origin = "https://account.fde2e.com"

[profiles.acme]
origin = "https://hive.acme.example"
```

- 配置文件位置：`~/.hive/config.toml`（`--config <path>` 可覆盖，主要供测试）。
- `profiles.<name>` 支持 `origin`（Hive API）、`accounts_origin`（FDE2E 统一登录中心）、
  `output`、`timeout`；未知键会原样保留。
- 注释**不会**保留（TOML 库不暴露注释；写回按键名排序，保证可读与稳定）。
- 文件写入为原子替换，权限 `0600`，目录 `0700`。

### 优先级

| 项 | 高 → 低 |
|---|---|
| profile | `--profile` > `HIVE_PROFILE` > `default_profile` > `"default"` |
| origin | `--origin` > `HIVE_ORIGIN` > `profiles.<profile>.origin` > `https://hive.fde2e.com` |
| accounts origin | `--accounts-origin` > `HIVE_ACCOUNTS_ORIGIN` > `ACCOUNTS_ORIGIN` > `profiles.<profile>.accounts_origin` > `https://account.fde2e.com` |
| 输出格式 | `-o/--output` > `HIVE_OUTPUT` > `profiles.<profile>.output` > `output` > 命令默认值 |
| 超时 | `profiles.<profile>.timeout` > `timeout` > `30s` |
| 凭据后端 | `HIVE_CREDENTIAL_STORE`（`auto`/`file`/`keychain`，未设置＝`auto`）> 平台探测 |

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
CLI                                             浏览器 / FDE2E 统一登录中心（accounts origin）
 |  生成 state + PKCE verifier/challenge                  |
 |  监听 127.0.0.1:<随机端口>/callback                     |
 |  open <accounts-origin>/cli/authorize?state=…  ---->   |  用户核对设备并批准（FDE2E 登录）
 |      &code_challenge=…&method=S256&redirect_uri=…      |
 |                                                        |  批准后由 accounts 域签发一次性 code
 |  ← GET /callback?code=…&state=…（校验 state）           |
 |  POST <accounts-origin>/api/cli/token {code, codeVerifier}（换票）
 |  ← {token, tokenId, name, scopes, expiresAt}            |
 |  GET <origin>/api/auth/me（Bearer 校验，hive origin）    |
 |  写入系统凭据存储 / ~/.hive/credentials.json             |
 |  打印账号摘要                                           |
```

- 授权页与换票走 **accounts origin**（默认 `https://account.fde2e.com`）；换取 PAT 后所有业务
  API 请求仍发往 **hive origin**（默认 `https://hive.fde2e.com`）并携带
  `Authorization: Bearer`，不依赖跨域 cookie。`hive oauth consents list` 走 hive host 的
  `GET /api/oauth/consents`。
- 登录是登录 FDE2E（统一登录中心），不是登录 Hive；internal 与 external 使用同一登录页。
- 可用 `--accounts-origin` / `HIVE_ACCOUNTS_ORIGIN` / `ACCOUNTS_ORIGIN` 或
  `profiles.<name>.accounts_origin` 覆盖 accounts origin（测试与自建部署用）。
- 仅监听 `127.0.0.1`，`state` 使用常量时间比较。
- 默认等待 120s（`--timeout 2m`）；`--no-browser` 只打印授权 URL。
- 浏览器无法打开时打印 URL 并**继续等待**，不中止。
- 用户取消时浏览器回跳 `?error=access_denied&state=…`，CLI 明确报错且不落盘。
- 兑换令牌前先用 `/api/auth/me` 校验；校验失败不保存任何凭据。
- CI / 无浏览器：

  ```bash
  printf '%s' "$HIVE_TOKEN" | HIVE_CREDENTIAL_STORE=file hive auth login --token-stdin
  ```

  手动令牌没有 token id，`logout` 只能清除本地；吊销请在网页端操作。
  CI、容器或无 TTY 环境请同时设 `HIVE_CREDENTIAL_STORE=file`：macOS 上
  `security` 写 Keychain 会弹授权框，没有可交互会话时会挂起。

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

### 选择后端：`HIVE_CREDENTIAL_STORE`

环境变量优先于平台探测（未设置等同 `auto`）：

| 值 | 行为 |
|---|---|
| `auto`（默认） | 优先系统凭据后端；不可用或操作失败时回退 `~/.hive/credentials.json`（`0600`） |
| `file` | 只用 `~/.hive/credentials.json`（`0600`），**完全不触碰**钥匙串——CI / 无 TTY / 沙箱 Agent |
| `keychain` | 只用系统凭据后端（Keychain / secret-service / Credential Manager）；当前平台没有后端时**直接报错**，不回退文件 |

- 对 `auth login`、`auth whoami`、`auth logout` 以及所有需要凭据的命令生效。
- 取值大小写不敏感、忽略首尾空格；**其它取值直接报错**（退出码 1）并列出可用值，
  不会静默回退到钥匙串——拼写错误正是要避免的「CI 里弹 Keychain 授权框」。
- `keychain` 不做文件回退：写入失败原样报错，避免「以为写进钥匙串、其实落在文件」的假象。

## 命令

```text
hive auth login|logout|whoami
hive config get|set|list|path

hive tunnels list|get|create|update|revoke|release|rotate-token|credentials|connect|bandwidth|set-turn|options
hive accounts  list|show|create|reset-password|set-status|set-role
hive accounts  grants get|grant|revoke|set
hive accounts  templates list|show|create|update|delete|apply|batch-apply
hive accounts  apps list|show|set-status|beta-add|beta-remove
hive accounts  customers list|show|convert-lead|apply-template
hive accounts  orgs list|show|create|set-status
hive accounts  orgs members list|create|remove|role
hive accounts  orgs invitations list|create|revoke
hive accounts  orgs grants list|grant|revoke|apply-template
hive accounts  org-requests list|approve|reject
hive invite-registrations list|create|revoke
hive tokens    list|create|revoke
hive audit     list
hive settings  get|set

hive bugsink   projects|issues|issue|events|event|history
hive bugsink   resolve|resolve-next|resolve-latest|mute|unmute|comment|batch|setup
hive skills    catalog|show|content|files|download|inbox|activity|network

hive mail      inbox|me|list|read|send|image|attach|attachment|move|mark|label|recipients
hive mail      mailboxes list|create|rename|delete
hive mail      draft save|delete
hive mail      contacts list|create|delete
hive mail      identities list|update
hive mail      admin mailboxes list|get|create|update|delete|reset-password
hive mail      admin aliases list|create|delete
hive mail      admin health|reconcile|retry-jobs

hive token-api templates list|get|create|update|delete|apply
hive token-api codes list|get|create|update|revoke|restore|reveal|delete|detach-template
hive token-api members list|get|create|update|revoke|restore|delete|devices-delete
hive token-api devices delete
hive token-api usage --api-key <key>
hive token-api me --api-key <key>
hive sms       groups list|get|create|update|delete
hive sms       ram-accounts list
hive sms       channels list|get|create|update|delete|test
hive sms       signatures list|create|update|delete|submit|sync|sync-remote <groupId>
hive sms       templates list|get|create|update|delete|submit|sync|sync-remote <groupId>
hive sms       send
hive sms       messages list|get|sync
hive sms       usage
hive aliyun-ram accounts list|get|create|update|delete|test
hive domains   channels list|get|create|update|delete|test
hive domains   ram-accounts list
hive domains   list
hive domains   records list|create|update|delete
hive pay       apps list|get|create|update|delete|rotate-secret
hive pay       apps channels list|set
hive pay       apps assignments list|set
hive pay       channels list|get|create|update|delete|check
hive pay       orders list|get|export|close|reconcile|reverse
hive pay       entries list
hive pay       events list
hive pay       reconciliation candidates|exceptions
hive pay       notifications list|retry|resend
hive pay       system status
hive pay       jobs create|get
hive pay       audit list
hive dive      profiles list|get|create|update|delete|copy
hive dive      devices register|list|select-profile|heartbeat|sync|save-profile|offline
hive contact   submit|list|set-status|export
hive contact   subscriptions list|add|remove

hive api <METHOD> <PATH>            （任意 API；-d/--data，支持 @file）
hive completion bash|zsh|fish|powershell
hive version
```

### 邮件（mail）

自助面走 Webmail BFF，命令行的身份就是令牌所属账号——**不能指定他人邮箱**；
管理面走 `/api/admin/mail*`，需要管理员账号。服务端按 scope 拒绝：

| scope | 覆盖 |
|---|---|
| `mail:read` | `inbox` / `me` / `list` / `read` / `attachment` / `image` / `recipients` / `contacts list` / `identities list` / `mailboxes list` |
| `mail:write` | `mailboxes create|rename|delete`（自定义文件夹）、`mark` / `move` / `label`、`draft save|delete`、`contacts create|delete`、`attach`、`identities update` |
| `mail:send` | `send`（外发；与 `mail:write` 分开授权） |
| `mail:admin` | `admin *` 写操作（另需管理员身份；读操作要 `mail:read`） |

管理面邮箱归属已收敛为 `account`：`hive mail admin mailboxes list|create` 的 `--owner-type` 仅接受
`account`（不再有 `agent` 选项与 `--owner-ref`）；AI 员工邮箱通过其标准账号 id 传 `--owner-account-id`。

```bash
hive mail inbox                       # 地址/配额/发件身份
hive mail list --unread --limit 10
hive mail read <id> -o json           # 默认只给纯文本；--html 打印清洗后的 HTML
hive mail read <id> --out ./mail.txt  # 0600 落盘
hive mail attach ./report.pdf          # 返回 blobId
hive mail send --to alice@example.com --subject "周报" --text-file body.txt --yes
hive mail image https://example.com/a.png --out ./a.png   # 代理远程图片
hive mail attachment <blobId> --out ./report.pdf
```

- `send` 是破坏性命令：先打印计划，未加 `--yes` 且非交互时拒绝；`--idempotency-key` 防重发。
- `attachment` / `image` 必须给 `--out`，CLI 不把二进制打印到终端；写入走临时文件 + 重命名。
- 浏览器会话仍然是 Webpage 全功能；CLI 没有 SSE，用 `hive mail list` 轮询代替。

### 隧道（tunnels）

| 命令 | API | 说明 |
|---|---|---|
| `tunnels list` | `GET /api/tunnels` | `--page --page-size --status --mode --search --all --user-id`；`--all/--user-id` 仅管理员 |
| `tunnels get <id>` | `GET /api/tunnels/{id}` | 完整详情；永不回显头值/令牌 |
| `tunnels create` | `POST /api/tunnels` | proxy/tunnel 创建；带宽 `--bandwidth-mode`/`--bandwidth-kbps`/`--bandwidth-weight`；**需要 `--yes`** |
| `tunnels update <id>` | `PATCH /api/tunnels/{id}` | 协议/目标/路径/头/带宽分配/到期；**需要 `--yes`** |
| `tunnels revoke <id>` | `POST /api/tunnels/{id}/revoke` | 停用，幂等；**需要 `--yes`** |
| `tunnels release <id>` | `POST /api/tunnels/{id}/release` | revoke 的语义别名；**需要 `--yes`** |
| `tunnels rotate-token <id>` | `POST /api/tunnels/{id}/rotate-token` | 仅客户端隧道；旧令牌立即失效；**需要 `--yes`** |
| `tunnels connect <id>` | `GET /api/tunnels/{id}` + `.../credentials` | **一条命令直连**：进程内 frp client（v0.62.1），`--local-host/--local-port` 覆盖；令牌只在内存；只读，不需要 `--yes` |
| `tunnels credentials <id>` | `GET /api/tunnels/{id}/credentials` | 受控回显隧道令牌；默认隐藏，`--show-token` / `--config-out`；只读，不需要 `--yes` |
| `tunnels bandwidth` | `GET /api/tunnels/bandwidth` | 总额度/固定已预留/弹性共享池/弹性权重和/TURN 预留/剩余可固定 |
| `tunnels set-turn` | `PUT /api/tunnels/bandwidth` | `--kbps N`；**需要 `--yes`** |
| `tunnels options` | `GET /api/tunnels/options` | 站点根域、label 规则、带宽模式与权重上限等；默认 `-o json` |

```bash
# 列表（表格列：ID/LABEL/FQDN/MODE/CLIENT/BANDWIDTH/EXPIRES/STATUS）
# CLIENT＝FRPC（隧道）或 HTTP/HTTPS（代理）；BANDWIDTH＝固定 “4 Mbps” 或弹性 “弹性 ×2 · 约5.3 Mbps”
hive tunnels list
hive tunnels list --status active --mode proxy --search app -o json | jq '.[].fqdn'

# 一条命令直连（客户端隧道；无需安装 frpc）
hive tunnels connect <id>
hive tunnels connect <id> --local-port 8787        # 本机目标不是登记端口
hive tunnels connect <id> --local-host 127.0.0.1 --local-port 8080

# HTTP 隧道（代理形态）：把 https://my-app.<站点根域> 代理到本机/上游（固定预留 4 Mbps）
hive tunnels create --mode proxy --label my-app \
  --target-url http://127.0.0.1:8080 --path-mode strip \
  --header X-Api-Key=… --bandwidth-mode fixed --bandwidth-kbps 4000 --expires-in 30d --yes

# 弹性模式：不占固定额度，按权重共享剩余弹性池
hive tunnels create --mode proxy --label my-app \
  --target-url http://127.0.0.1:8080 --bandwidth-mode elastic --bandwidth-weight 2 --yes

# 客户端隧道：创建返回令牌；备用 frpc 配置落盘 0600（日常直连用上面的 connect）
hive tunnels create --mode tunnel --label my-app \
  --target-host 127.0.0.1 --target-port 8080 \
  --config-out ~/.frpc/my-app.toml --expires-in never --yes

# 随时回显隧道凭据：默认只打印摘要；--show-token 打印令牌；--config-out 落盘
hive tunnels credentials <id>
hive tunnels credentials <id> --config-out ~/.frpc/my-app.toml
hive tunnels credentials <id> --show-token

# 轮换令牌（旧令牌立即失效，frpc 需重启）
hive tunnels rotate-token <id> --config-out ~/.frpc/my-app.toml --yes

# 修改与停用：固定预留、切换弹性、只改权重
hive tunnels update <id> --bandwidth-kbps 8000 --expires-in never --yes
hive tunnels update <id> --bandwidth-mode elastic --yes
hive tunnels update <id> --bandwidth-weight 3 --yes
hive tunnels update <id> --clear-headers --yes
hive tunnels revoke <id> --yes
hive tunnels release <id> --yes            # 与 revoke 等价

# 带宽与选项
hive tunnels bandwidth
hive tunnels set-turn --kbps 2000 --yes
hive tunnels options | jq -r .siteDomain
hive tunnels options | jq '.bandwidthModes, .maxBandwidthWeight'
```

`--expires-in` 接受 `30d`、`720h`、RFC3339 或 `never`；`never` 在 update 中表示
清除到期时间。`--header` 可重复，值只加密存服务端、CLI 计划与输出只显示键名；
update 时 `--header` 整体替换，`--clear-headers` 清空。

#### 直连与 frpc 备用

`hive tunnels connect <id>` 是客户端隧道的一等方式：CLI 在进程内启动与生产 frps
同版本的官方 frp client（v0.62.1），从凭据接口取回服务端渲染的配置，运行到 Ctrl-C。
令牌不打印、不落盘、不进 argv；`--debug` 也只输出请求元数据与状态。

需要外部 frpc（如放到 systemd/容器里常驻）时用备用路径：
`hive tunnels credentials <id> --config-out <path>`（0600）后运行官方 frpc。
断开原因的人话映射：令牌被轮换 → 重新 `connect` 取最新凭据；隧道停用/过期 →
恢复或新建；账号停用 → 联系管理员；目标不可达 → 先启动本机服务或 `--local-port`。

#### 带宽与令牌回显

- 带宽两种分配：`--bandwidth-mode fixed`（默认，用 `--bandwidth-kbps` 固定预留）或
  `elastic`（用 `--bandwidth-weight` 按权重共享剩余弹性池，不占固定额度）。elastic
  模式 CLI 拒绝 `--bandwidth-kbps`（服务端同样拒绝非 0 值）；权重范围 1-100，上限
  以 `hive tunnels options` 的 `maxBandwidthWeight` 为准，省略时由服务端取默认值
  （契约默认 1）。切换模式用 `tunnels update --bandwidth-mode …`。
- tunnel `create` 与 `rotate-token` 的响应含令牌与 frpc 配置：
  - 未指定 `--config-out`：把含令牌的 frpc 配置打印到 stderr 一次（stdout 保持纯数据）；
  - 指定 `--config-out <path>`：写入 `0600` 文件，终端只回显路径（内容与令牌都不打印）；
  - CLI 会在发起创建/轮换**之前**校验 `--config-out` 的目标目录，避免「服务端已建好、
    本机却写不下令牌」的孤儿资源。
- `tunnels credentials <id>` 受控回显隧道凭据（属主或管理员；仅客户端隧道）：
  - 默认只打印摘要（fqdn/mode/带宽），令牌不出现；`-o json|yaml` 默认也不含令牌；
  - `--config-out <path>`：把 frpc 配置写入 `0600` 文件，终端只回显路径；
  - `--show-token`：才把令牌打印到 stdout；每次成功读取都由服务端写审计
    （`tunnel.credentials.reveal`），CLI 会明确提示；
  - HTTP 隧道（代理）没有令牌（CLI 直接给「HTTP 隧道（代理）没有隧道令牌」的人话提示，服务端
    同路径返回 400 `E_VALIDATION`）；早期未保存密文的隧道返回 409
    `E_CREDENTIAL_NOT_REVEALABLE`，轮换一次令牌即可回显；无权限与不存在统一 404，
    不泄露存在性；
  - 读命令不需要 `--yes`。
- `release`/`revoke` 幂等：重复执行返回 `revoked=false`，CLI 明确输出「此前已停用」。

### 账号域命令（管理员）：`hive accounts …`

### 账号命令命名（Alpha 零兼容）

- 顶层不提供 `hive employee` / `hive customer` / `hive subaccounts`；
  账号治理全部在 `hive accounts …`（`grants` / `templates` / `apps` / `customers` / `orgs`）。
- `hive accounts capabilities|grant|revoke-capability|set-capabilities` 与 `hive subaccounts list|create`
  直接删除，不保留别名；执行时按 unknown command 拒绝（退出码 2），stderr 给出新命令提示。
- `hive dive …` / `hive chat …` / `hive token-api …` 保留现有命令名（产品应用命令）。

账号类命令统一收进 `hive accounts` 模块化子命令（change `hive-account-domains`，任务 6.3）。
`hive accounts` 下所有治理命令需要 internal admin；组织成员自助命令由后端按组织角色校验。
写命令带 `--yes` 确认门；一次性初始密码/邀请码/令牌走 stderr 或 0600 文件（`--password-out` /
`--code-out`）。

#### 员工 / 客户账号（`hive accounts`）

| 命令 | API | 说明 |
|---|---|---|
| `accounts list` | `GET /api/admin/accounts` | `--realm internal\|external`、`--org <id>`（服务端无 orgId 参数：CLI 读组织详情 `members` 后本地过滤当前页）、`--actor-kind human\|agent`、`--role admin\|user`、`--status active\|banned`、`--search`、`--page --page-size` |
| `accounts show <id>` | `GET /api/admin/accounts/{id}` | 详情（realm/actorKind/联系方式/所属组织） |
| `accounts create` | `POST /api/admin/accounts` | `--username` 必填；`--realm internal\|external`（默认 internal）、`--actor-kind human\|agent`（默认 human）、`--display-name`、`--password`、`--contact-name/email/phone`、`--password-out`；**需要 `--yes`**。删除旧 `--kind`/`--parent` |
| `accounts reset-password <id>` | `POST /api/admin/accounts/{id}/reset-initial-password` | 一次性初始密码；**需要 `--yes`** |
| `accounts set-status <id> --status active\|suspended` | `unban` / `ban` | suspended 会吊销全部会话；`--reason` 可选；**需要 `--yes`** |
| `accounts set-role <id> --role admin\|user` | `PATCH /api/admin/accounts/{id}/role` | 仅 internal human 可设 admin；external/AI 员工被服务端拒绝；**需要 `--yes`** |

#### 直接能力授予（`hive accounts grants …`）

| 命令 | API | 说明 |
|---|---|---|
| `accounts grants get <id>` | `GET /api/admin/accounts/{id}/capabilities` | 直接授予 + 有效集 + 组织继承 |
| `accounts grants grant <id> --capability <slug>` | `POST /api/admin/accounts/{id}/capabilities` | `--expires-at RFC3339` 可选 |
| `accounts grants revoke <id> --capability <slug>` | `DELETE /api/admin/accounts/{id}/capabilities/{slug}` | **需要 `--yes`** |
| `accounts grants set <id> --capability …` | `PUT /api/admin/accounts/{id}/capabilities` | 整套替换；`--clear` 清空；**需要 `--yes`** |

#### 权限模板（`hive accounts templates …`）

| 命令 | API | 说明 |
|---|---|---|
| `accounts templates list` | `GET /api/admin/permission-templates` | `--scope internal\|external\|both`、`--search`（服务端无筛选参数，CLI 本地过滤） |
| `accounts templates show <id>` | `GET /api/admin/permission-templates/{id}` | 模板详情 |
| `accounts templates create` | `POST /api/admin/permission-templates` | `--name`、`--scope`、`--slug`（可重复）、`--description`；**`--yes`** |
| `accounts templates update <id>` | `GET` + `PUT /api/admin/permission-templates/{id}` | 先 GET 现状，再以显式 flag 覆盖并提交完整 body（name/scope/slugs + description）；**`--yes`** |
| `accounts templates delete <id>` | `DELETE /api/admin/permission-templates/{id}` | 种子/被引用返回 409；**`--yes`** |
| `accounts templates apply <id>` | `POST /api/admin/permission-templates/{id}/apply` | `--account <id>` 或 `--org <orgId>`；`--mode replace\|append`；`--preview` 只预览；写入先 `dryRun` 预览再 `confirmed:true` + `previewHash`；**`--yes`** |
| `accounts templates batch-apply <id>` | `POST /api/admin/permission-templates/{id}/batch-apply` | `--account` 可重复（`accountIds[]`，逐主体独立事务）；`--mode`、`--preview`、`--preview-hash`；**`--yes`** |

#### 应用目录与发布状态（`hive accounts apps …`）

| 命令 | API | 说明 |
|---|---|---|
| `accounts apps list` | `GET /api/admin/apps` | `--category`、`--state internal_only\|beta\|public_on\|public_off`、`--realm`、`--search`（服务端无筛选参数，CLI 本地过滤） |
| `accounts apps show <key>` | `GET /api/admin/apps/{key}` | 详情（entryRoute / visibleRealms / allowedCapabilities / betaSubjectCount / authorizationCount） |
| `accounts apps set-status <key> --state …` | `PATCH /api/admin/apps/{key}` | 请求体 `{state}`；状态切换；`public_off` 对 external 立即停止服务；**`--yes`** |
| `accounts apps beta-add <key> --account <id>\|--org <id>` | `POST /api/admin/apps/{key}/beta-subjects` | 加入尝鲜名单；**`--yes`** |
| `accounts apps beta-remove <key> --account <id>\|--org <id>` | `DELETE /api/admin/apps/{key}/beta-subjects/{subjectType}/{subjectId}` | 移出尝鲜名单；**`--yes`** |

#### 客户管理（`hive accounts customers …`）

| 命令 | API | 说明 |
|---|---|---|
| `accounts customers list` | `GET /api/admin/customers` | `--status active\|banned`、`--search`、`--page --page-size`；解析 `banned/kind/orgCount` |
| `accounts customers show <id>` | `GET /api/admin/customers/{id}` | 客户详情（组织归属/角色/直接与有效能力/应用授权/脱敏联系方式） |
| `accounts customers convert-lead` | `POST /api/admin/customers/convert-lead` | `--lead <submissionId>`（必填）、`--username` 与 `--linked-account <accountId>` 二选一、`--display-name`、`--password`、`--password-out`；**`--yes`** |
| `accounts customers apply-template <id>` | `POST /api/admin/customers/{id}/template` | `--template`、`--mode replace\|append`、`--preview`、`--preview-hash`；写入先预览再 confirmed；**`--yes`** |

#### 企业管理（`hive accounts orgs …`）

| 命令 | API | 说明 |
|---|---|---|
| `accounts orgs list` | `GET /api/admin/orgs` | `--status active\|suspended`、`--search`、`--page --page-size` |
| `accounts orgs show <orgId>` | `GET /api/admin/orgs/{orgId}` | 组织详情 |
| `accounts orgs create` | `POST /api/admin/orgs` | `--name`、`--owner <accountId>`（external human）、`--slug`、`--seat-limit 1-100`；**`--yes`** |
| `accounts orgs set-status <orgId> --status active\|suspended` | `PATCH /api/admin/orgs/{orgId}` | 请求体 `{status, reason?}`；`--reason` 可选；**`--yes`** |
| `accounts orgs members list [orgId] [--org <id>]` | `GET /api/admin/orgs/{orgId}` | 读取组织详情的 `members` 数组（服务端无跨组织成员列表端点，org 必填）；`--page --page-size` 本地分页 |
| `accounts orgs members create <orgId>` | `POST /api/admin/orgs/{orgId}/members` | `--username`（新建 external human，可带 `--display-name`/`--password`）或 `--account <id>`（已有账号）；`--role admin\|member`（默认 member；owner 由组织创建/角色转让维护）、`--password-out`；**`--yes`** |
| `accounts orgs members remove <orgId> <accountId>` | `DELETE /api/admin/orgs/{orgId}/members/{accountId}` | 释放席位；**`--yes`** |
| `accounts orgs members role <orgId> <accountId> --role …` | `PATCH /api/admin/orgs/{orgId}/members/{accountId}/role` | `owner\|admin\|member`；**`--yes`** |
| `accounts orgs invitations list <orgId>` | `GET /api/admin/orgs/{orgId}/invitations` | `--status active\|revoked\|used\|expired`（本地过滤） |
| `accounts orgs invitations create <orgId>` | `POST /api/admin/orgs/{orgId}/invitations` | `--role admin\|member`、`--template`、`--ttl`、`--target`、`--max-uses`、`--code-out`；一次性邀请码；**`--yes`** |
| `accounts org-requests list` | `GET /api/admin/org-creation-requests` | `--status pending\|approved\|rejected\|withdrawn`、`--search`、`--page --page-size` |
| `accounts org-requests approve <id>` | `POST /api/admin/org-creation-requests/{id}/approve` | 请求体 `{seatLimit?}`（1-100，缺省 5）；**`--yes`** |
| `accounts org-requests reject <id> --reason …` | `POST /api/admin/org-creation-requests/{id}/reject` | 请求体 `{reason}`（≤500 字）；**`--yes`** |
| `accounts orgs invitations revoke <orgId> <id>` | `POST /api/admin/orgs/{orgId}/invitations/{id}/revoke` | **`--yes`** |
| `accounts orgs grants list <orgId>` | `GET /api/admin/orgs/{orgId}/grants` | 组织能力授权 |
| `accounts orgs grants grant <orgId> --capability <slug>` | `POST /api/admin/orgs/{orgId}/grants` | 仅 external 可授予；`--expires-at`；**`--yes`** |
| `accounts orgs grants revoke <orgId> --capability <slug>` | `DELETE /api/admin/orgs/{orgId}/grants/{slug}` | **`--yes`** |
| `accounts orgs grants apply-template <orgId>` | `POST /api/admin/orgs/{orgId}/grants/apply-template` | `--template`、`--mode`、`--preview`、`--preview-hash`；写入先预览再 confirmed；**`--yes`** |

- 组织创建申请：管理员用 `hive accounts org-requests list|approve|reject` 审核；
  用户端没有 `hive accounts orgs requests` / `me-*` CLI 命令，申请由用户在 accounts 网页提交
  （浏览器会话专用）。

#### 其他管理面写命令

| 命令 | API | 说明 |
|---|---|---|
| `invite-registrations list` | `GET /api/admin/invite-registrations` | `--page --page-size` |
| `invite-registrations create` | `POST /api/admin/invite-registrations` | `--count --ttl --grant --note --max-uses` |
| `invite-registrations revoke <id>` | `POST /api/admin/invite-registrations/{id}/revoke` | **需要 `--yes`** |
| `settings get` / `settings set <key> <value>` | `GET/PUT /api/admin/settings/auth` | 键：`registrationMode`、`initialPasswordTtlHours` |
| `tokens create --name …` | `POST /api/tokens` | `--scopes --expires-in-days --token-out` |
| `tokens revoke <id>` | `DELETE /api/tokens/{id}` | 幂等；**需要 `--yes`** |

```bash
hive accounts list --realm external --org org-1
hive accounts show acct-1
hive accounts create --username newbie --realm internal --actor-kind human --yes
hive accounts set-role acct-1 --role admin --yes
hive accounts set-status acct-1 --status suspended --reason "abuse" --yes

hive accounts grants get acct-1
hive accounts grants grant acct-1 --capability tokens:read --expires-at 2027-01-01T00:00:00Z
hive accounts grants set acct-1 --capability tokens:read --capability audit:read --yes
hive accounts grants set acct-1 --clear --yes

hive accounts templates list --scope external
hive accounts templates apply tpl-1 --org org-1 --mode replace --preview
hive accounts templates apply tpl-1 --org org-1 --mode replace --yes
hive accounts templates batch-apply tpl-2 --account acct-1 --account acct-2 --yes

hive accounts apps list --state beta
hive accounts apps set-status dive --state public_on --yes
hive accounts apps beta-add dive --org org-1 --yes

hive accounts customers list --status active --search cust
hive accounts customers show cust-1
hive accounts customers convert-lead --lead lead-1 --username cust --password Temp-Pass-1 --yes
hive accounts customers apply-template cust-1 --template tpl-1 --mode replace --preview
hive accounts customers apply-template cust-1 --template tpl-1 --mode replace --yes

hive accounts orgs create --name Acme --owner acct-9 --seat-limit 5 --yes
hive accounts orgs members list --org org-1
hive accounts orgs members create org-1 --username member --role member --yes
hive accounts orgs invitations create org-1 --role admin --ttl 7d --yes
hive accounts orgs grants grant org-1 --capability chat.basic --yes
hive accounts orgs grants apply-template org-1 --template tpl-2 --mode replace --yes

hive accounts org-requests list --status pending
hive accounts org-requests approve req-1 --seat-limit 8 --yes
hive accounts org-requests reject req-1 --reason "信息不完整" --yes

hive invite-registrations create --count 3 --ttl 7d --grant tokens:read --note "team onboarding"
hive invite-registrations revoke <id> --yes

hive settings set registrationMode invite
hive settings set initialPasswordTtlHours 48

hive tokens create --name ci --scopes tokens:read,audit:read --expires-in-days 7
hive tokens create --name ci --token-out ~/.hive/ci-token --expires-in-days 30
hive tokens revoke <id> --yes
```

- `invite-registrations create --count N` 顺序调用单条创建 API（OpenAPI 没有批量端点）。
  邀请注册的邀请码明文只在创建输出中出现一次，列表里的 `code` 是不可兑换的提示码。
- `tokens create` 的明文令牌规则与隧道令牌一致：默认打印到 stderr 一次；
  `--token-out <path>` 写入 `0600` 文件（不打印内容），适合 CI。
- 非管理员调用管理命令会收到后端 `E_FORBIDDEN`，CLI 明确提示「需要管理员能力」。

### 应用集成（Bugsink / Skills BFF）

Hive 只做薄 BFF：上游地址与凭据都在服务端，CLI 只带 Hive 会话调用
`/api/apps/*`，不接触 Bugsink / Skills 的任何上游令牌。

| 命令 | API | 能力 |
|---|---|---|
| `bugsink projects` | `GET /api/apps/bugsink/projects` | `bugtracker:read` |
| `bugsink issues` | `GET /api/apps/bugsink/issues` | `bugtracker:read` |
| `bugsink issue <friendlyId>` | `GET /api/apps/bugsink/issues/{issueID}` | `bugtracker:read` |
| `bugsink events <friendlyId>` | `GET .../issues/{issueID}/events` | `bugtracker:read` |
| `bugsink event <eventId>` | `GET /api/apps/bugsink/events/{eventID}` | `bugtracker:read` |
| `bugsink history <friendlyId>` | `GET .../issues/{issueID}/history` | `bugtracker:read` |
| `bugsink resolve\|resolve-next\|resolve-latest\|mute\|unmute <friendlyId>` | `POST .../issues/{issueID}/actions/{action}` | `bugtracker:triage` |
| `bugsink comment <friendlyId>` | `POST .../issues/{issueID}/comments` | `bugtracker:triage` |
| `bugsink batch` | `POST /api/apps/bugsink/issues/batch` | `bugtracker:triage` |
| `bugsink setup <project>` | `GET /api/apps/bugsink/setup/{project}` | `bugtracker:manage`（+管理员） |
| `skills catalog` | `GET /api/apps/skills/catalog` | `skills:read` |
| `skills show <name>` | `GET /api/apps/skills/skills/{name}` | `skills:read` |
| `skills content <name>` | `GET .../skills/{name}/content` | `skills:read` |
| `skills files <name>` | `GET .../skills/{name}/files` | `skills:read` |
| `skills download <name>` | `GET .../skills/{name}/download` | `skills:read` |
| `skills inbox` | `GET /api/apps/skills/inbox` | `skills:manage`（+管理员） |
| `skills activity` | `GET /api/apps/skills/activity` | `skills:manage`（+管理员） |
| `skills network` | `GET /api/apps/skills/network` | `skills:manage`（+管理员） |

```bash
# 错误监控：先看项目，再按状态筛 issue（游标分页，下一页游标打印在 stderr）
hive bugsink projects
hive bugsink issues --project omni-web --status open --sort last_seen --page-size 20
hive bugsink issues --cursor <上一次 stderr 里的 nextCursor>
hive bugsink issue OMNI-WEB-8            # 摘要
hive bugsink issue OMNI-WEB-8 --stack    # 追加 stacktraceMd
hive bugsink events OMNI-WEB-8 --page-size 10
hive bugsink event <eventId>
hive bugsink history OMNI-WEB-8

# 处置（写操作必须 --yes；动作非幂等，不会自动重试）
hive bugsink resolve OMNI-WEB-8 --yes
hive bugsink resolve-next OMNI-WEB-8 --yes
hive bugsink mute OMNI-WEB-8 --period 1w --yes    # 1d|1w|1m|3m → mute-for
hive bugsink unmute OMNI-WEB-8 --yes
hive bugsink comment OMNI-WEB-8 --body "已在 v1.4.2 修复" --yes
hive bugsink comment OMNI-WEB-8 --body-file /tmp/note.md --yes
hive bugsink batch --action resolve --issue OMNI-WEB-8,OMNI-WEB-9 --yes

# 项目 DSN：默认不打印；落盘 0600 或显式展示
hive bugsink setup omni-web --dsn-out ~/.hive/omni-web.dsn
hive bugsink setup omni-web --show-dsn

# 技能库
hive skills catalog --q bugsink --tag fde2e.com --page 1 --page-size 20
hive skills show bugsink-triage
hive skills content bugsink-triage > /tmp/SKILL.md     # 原文直接进 stdout
hive skills content bugsink-triage --out /tmp/SKILL.md # 0600，只回显路径与 sha256
hive skills files bugsink-triage
hive skills download bugsink-triage --out /tmp/bugsink-triage.tar.gz
hive skills inbox
hive skills activity --type download --skill bugsink-triage
hive skills network
```

规则与边界：

- **能力**：`bugtracker:read|triage|manage`、`skills:read|manage` 一律服务端校验。
  403 时 CLI 明确提示「本命令需要 <能力> 能力」，不会自行提权；管理员在控制台授予。
- **游标分页**：issues/events/history 上游没有 total，`-o json` 仍是纯数组，
  是否还有更多与 `--cursor` 提示打印在 stderr。
- **写操作确认门**：处置、评论、批量全部需要 `--yes`；非交互环境缺 `--yes` 直接拒绝（退出码 2）。
  `batch` 逐条执行、部分失败不回滚：成功/失败逐条打印，任一条失败时退出码 1。
- **不打印全文**：评论正文只显示字符数（计划与结果都不回显正文）；BFF 还会加
  `[Hive/<账号>]` 前缀，Hive 审计只记长度与 sha256。
- **一次性/敏感输出**：`bugsink setup` 的 DSN 默认隐藏，`--dsn-out` 写 0600 文件
  （只回显路径），`--show-dsn` 才在输出中出现并附警告；`skills download` 必填 `--out`，
  先写同目录临时文件、成功后重命名（失败不留半成品），落盘 0600 并打印字节数与 sha256。
- **降级状态**：issue 详情的标签/堆栈、skills inbox 的聚合块、network 的节点/peers
  都可能按块降级；CLI 在 stderr 说明哪一块不可用，退出码仍为 0。

### Token API

`/api/token-api/*`，服务端按 scope 拒绝：

| scope | 覆盖 |
|---|---|
| `tokenapi:read` | templates/codes/members 读取、`usage`、`me` |
| `tokenapi:write` | templates create/update/delete/apply、codes create/update/revoke/restore/delete/detach-template、members create/update/revoke/restore/delete/devices-delete、devices delete |
| `tokenapi:reveal` | `codes reveal`（查看授权码明文；授权码可随时再次查看） |

```bash
hive token-api templates list
hive token-api codes create --name "设计部 Mac" --max-devices 3
hive token-api codes reveal <id>           # 需要 tokenapi:reveal；可随时再次查看
hive token-api members create --username alice --max-devices 3
hive token-api members list                # 只列 kind=member 的成员 access
hive token-api members revoke <id> --yes   # 在线成员设备收到 revoked 并断开
hive token-api usage --api-key <magpie-key> --period 7d
hive token-api me --api-key <magpie-key>   # 官方 /v1/magpie/me 服务信息（模型/额度/用量）
```

- 授权码不是一次性凭据：创建响应与 `codes reveal` 都会返回完整明文，每次 reveal 写入审计。
- `codes reveal` 的 API 令牌必须带 `tokenapi:reveal`；仅有 `tokenapi:read` 或 `tokenapi:write` 会被服务端 403 拒绝。
- `hive token-api me` / `usage` 需要 `--api-key`（Magpie 网关 API Key）；`--period` 支持 `24h/7d/30d/all` 等。
- 成员账号在 FDE2E 统一登录中心（accounts 域）登录：桌面客户端调用公开的 `POST /api/token-api/member/login` 换取 30 天 `hm_` 设备令牌，再以 `memberToken` 连接 WebSocket；CLI 不提供该登录命令（不得代持成员密码），成员管理走 `members` 子命令。
- 成员 access 与授权码共用模板/席位/WS/用量底座：`templates apply --items` 的 `codeId` 同时接受授权码 id 与成员 access id；成员行不支持 `codes reveal`（返回 400）。

### 阿里云 RAM 管理（aliyun-ram，管理员）

集中保存阿里云 RAM **通用凭据**（AccessKeyId / AccessKeySecret 加密落库、只写不读），
不绑定任何云服务：账户本身不含 region/endpoint。各服务（短信通道、域名通道）自己保存
区域/端点等业务参数并用 `--ram-account-id` 引用 RAM 账户。

| 命令 | API | 说明 |
|---|---|---|
| `aliyun-ram accounts list` | `GET /api/aliyun-ram/accounts` | 表格列：ID/NAME/STATUS/ACCESSKEY/USAGE/CONFIGURED/LASTCHECK；USAGE 按 `usedBy` 拼 `sms:N`（多服务逗号分隔）；密钥只显示掩码 |
| `aliyun-ram accounts get <id>` | `GET /api/aliyun-ram/accounts/{id}` | 详情（含 `usedBy`/`usageCount` / lastCheckOk） |
| `aliyun-ram accounts create` | `POST /api/aliyun-ram/accounts` | `--name --access-key-id --access-key-secret`（或 `--access-key-id-file`/`--access-key-secret-file`）必填；`--description --status active\|disabled`；**需要 `--yes`** |
| `aliyun-ram accounts update <id>` | `PUT /api/aliyun-ram/accounts/{id}` | 部分字段 `--name/--description/--status/--access-key-id/--access-key-secret(+file)`，至少一项；**需要 `--yes`** |
| `aliyun-ram accounts delete <id>` | `DELETE /api/aliyun-ram/accounts/{id}` | 仍有服务绑定时服务端 409；**需要 `--yes`** |
| `aliyun-ram accounts test <id>` | `POST /api/aliyun-ram/accounts/{id}/test` | 通用连通性探针（STS GetCallerIdentity）；输出 OK/PROVIDER/LATENCYMS（PROVIDER 取响应值，如 `aliyun-sts`），无需 `--yes` |
| `sms ram-accounts list` | `GET /api/sms/ram-accounts` | 建 SMS 通道时可选 RAM 账户（ID/NAME/ACCESSKEY/STATUS） |

```bash
hive aliyun-ram accounts create --name 通用主账户 \
  --access-key-id-file ~/.hive/ali-ak --access-key-secret-file ~/.hive/ali-sk --yes
hive aliyun-ram accounts test <id>
hive sms ram-accounts list
hive sms channels create <groupId> --name 阿里云 --ram-account-id <id> \
  --region cn-hangzhou --endpoint https://dysmsapi.aliyuncs.com/ --default-sign Hive --yes
hive sms channels update <channelId> --region cn-shanghai --ram-account-id <newId> --yes
```

- 短信通道表格列：ID/NAME/PROVIDER/REGION/ENDPOINT/RAM-ACCOUNT/RAM-ACCOUNT-STATUS/STATUS/PRIORITY/MASK；
  `channels get` 详情含 `region`/`endpoint` 与 `ramAccountId`/`ramAccountName`/`ramAccountStatus`。
- `channels create` 的 `--region` 默认 `cn-hangzhou`，`--endpoint` 可选（缺省由服务端取 `https://dysmsapi.aliyuncs.com/`）；
  `channels update` 为半更新，`--region`/`--endpoint` 只在显式传入时提交（endpoint 空串保持原值）。
- 通道不再自存 AccessKey：`--access-key-id*/--access-key-secret*/--clear-secrets` 已移除（Alpha 零兼容）。

### 域名管理（domains）

阿里云 RAM 账户是通用凭据；域名服务建立自己的 `domain_channels`（绑定 RAM 账户），
域名与解析记录**实时**从 AliDNS 读写（不落库）。权限按 `domains:read` / `domains:write`
能力与令牌 scope 判定（admin 直通）。

| 命令 | API | 说明 |
|---|---|---|
| `domains channels list` | `GET /api/domains/channels` | 表格列：ID/NAME/PROVIDER/RAM-ACCOUNT/RAM-ACCOUNT-STATUS/ENDPOINT/STATUS/PRIORITY/MASK |
| `domains channels get <id>` | `GET /api/domains/channels/{id}` | 详解（含 `ramAccountId`/`endpoint`/`lastCheckOk` 等） |
| `domains channels create` | `POST /api/domains/channels` | `--name --ram-account-id` 必填；`--endpoint --status active\|disabled --priority`；**需要 `--yes`** |
| `domains channels update <id>` | `PUT /api/domains/channels/{id}` | 部分字段 `--name/--ram-account-id/--endpoint/--status/--priority`，至少一项；**需要 `--yes`** |
| `domains channels delete <id>` | `DELETE /api/domains/channels/{id}` | **需要 `--yes`** |
| `domains channels test <id>` | `POST /api/domains/channels/{id}/test` | 只读探针（DescribeDomains）；输出 OK/PROVIDER/LATENCYMS（provider=`aliyun-dns`），无需 `--yes` |
| `domains ram-accounts list` | `GET /api/domains/ram-accounts` | 可绑定的 RAM 账户选项（ID/NAME/ACCESSKEY/STATUS） |
| `domains list` | `GET /api/domains` | `--channel-id --keyword --page --page-size`；列 DOMAIN/DOMAIN-ID/CHANNEL/CHANNEL-ID；channelId 缺省选最高优先级 active 通道 |
| `domains records list <domainName>` | `GET /api/domains/{domainName}/records` | `--channel-id --rr-keyword --type-keyword --value-keyword --page --page-size`；列 RECORD-ID/RR/TYPE/VALUE/TTL/PRIORITY/LINE/STATUS |
| `domains records create <domainName>` | `POST /api/domains/{domainName}/records` | `--rr --type --value` 必填；`--ttl(默认 600) --priority(默认 0) --line(默认 default) --channel-id`；**需要 `--yes`** |
| `domains records update <recordId>` | `PUT /api/domains/records/{recordId}` | `--rr --type --value` 必填；`--ttl --priority --line --channel-id`（省略时保持原记录值）；**需要 `--yes`** |
| `domains records delete <recordId>` | `DELETE /api/domains/records/{recordId}[?channelId=]` | **需要 `--yes`** |

```bash
hive domains ram-accounts list
hive domains channels create --name 主域名通道 --ram-account-id <id> --yes
hive domains channels test <channelId>          # OK/PROVIDER=aliyun-dns/LATENCYMS
hive domains list --keyword example.com
hive domains records list example.com --type-keyword A
hive domains records create example.com --rr www --type A --value 1.2.3.4 --ttl 600 --yes
hive domains records update <recordId> --rr www --type A --value 5.6.7.8 --yes
hive domains records delete <recordId> --channel-id <channelId> --yes
```

- 绑定账户 disabled 或凭据缺失由服务端返回 409/503；路径参数按 `smsPath` 风格逐段转义。
- 新建/编辑/删除通道与解析记录均过确认门（`--yes`）；`test` 与所有 `list`/`get` 不需要 `--yes`。

### 确认门（--yes）

破坏性/生效型操作（tunnels create/update/revoke/release/rotate-token、set-turn、
accounts set-status、accounts grants revoke/set、invite-registrations revoke、tokens revoke、
aliyun-ram accounts create/update/delete、sms channels create/update/delete、
domains channels create/update/delete、domains records create/update/delete）：

- 未加 `--yes` 时只把**计划**打印到 stderr，然后：
  - 非交互 stdin（管道/CI）：直接拒绝，退出码 2，不发起任何请求；
  - 交互终端：提示 `确认执行？输入 y 继续`，回答非 `y` 视为取消（退出码 2）。
- 计划中不会出现请求头值、令牌或其它凭据明文。

### 其它示例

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

### 全局开关

| 开关 | 行为 |
|---|---|
| `--dry-run` | 打印解析后的请求（方法、origin、路径、body 字节数）后以 0 退出；**不发起任何网络请求**，也不要求 `--yes` |
| `--quiet` | 隐藏成功/进度类提示（`info`）；warning、确认提示、错误照常输出 |
| `--debug` | 把请求/响应元数据（方法、路径、状态码、字节数）打到 stderr；绝不打印 body 或 Authorization |

`--dry-run` 覆盖包括下载（`skills download`）与破坏性命令在内的全部 API 调用：
计划先打印，随后命令直接结束，不会解析任何响应。

### 仅网页会话可用的操作（P9 白名单）

以下 API 存在但 CLI **不提供命令**，需在浏览器完成；`hive --help` 与本节同步列出：

| 端点 | 替代路径 |
|---|---|
| `POST /api/auth/login` | `hive auth login`（PKCE 浏览器授权，CLI 不接触密码） |
| `POST /api/auth/password` | 网页「账号设置」改密 |
| `POST /api/auth/register/open` | 网页注册页（自助注册） |
| `POST /api/auth/register/invite` | 网页注册页（邀请注册） |
| `GET /api/auth/registration-policy` | 网页注册页 |
| `GET /api/auth/username-available` | 网页注册页（表单实时校验） |
| `POST /api/mail/me/password` | 网页「邮箱设置」；管理员重置走 `hive mail admin mailboxes reset-password` |
| `GET /api/mail/webmail/events`（SSE） | `hive mail list` 轮询 |
| `GET/POST /api/oauth/consent/{requestId}` | 浏览器 OAuth 同意页 |

服务端把这些标为 `x-hive-audience: browser`，CLI 覆盖守卫要求每条都有排除理由
（服务端 `cli_operations.go` 的 `Reason` 单一信源），新增此类端点会先红再补理由。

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

隧道/管理面常见错误：

| HTTP | 错误码 | CLI 提示 |
|---|---|---|
| 400 | `E_VALIDATION` | 请求参数无效；技术细节按字段列出（`body.*`/`query.*`） |
| 401 | `E_UNAUTHENTICATED` | 运行 `hive auth login` |
| 403 | `E_FORBIDDEN` | 管理接口提示「需要管理员能力」；其余按服务端 message |
| 404 | `E_NOT_FOUND` | 用对应 `list` 命令确认 id |
| 409 | `E_CONFLICT` | label 冲突/状态冲突：换 label 或先刷新状态 |
| 409 | `E_BANDWIDTH_EXHAUSTED` | 带宽额度不足：`hive tunnels bandwidth` 查看，或先释放闲置隧道 |
| 409 | `E_CREDENTIAL_NOT_REVEALABLE` | 早期隧道未保存可回显凭据：`hive tunnels rotate-token <id> --yes` 轮换一次即可回显 |
| 400 | `E_VALIDATION`（凭据回显） | 代理模式没有隧道令牌：改用 `hive tunnels get <id>` 查看代理配置 |
| 429 | `E_RATE_LIMITED` | 请求过于频繁：退避后重试（服务端限流） |
| 503 | `E_UNAVAILABLE` / 非 Hive 响应 | 服务暂时不可用；非 Hive 响应会附状态码人话说明 |
| 503 | `E_APP_NOT_CONFIGURED` | 应用尚未接入 Hive：请管理员补齐应用 URL/凭据配置 |
| 503 | `E_APP_UNAVAILABLE` | 应用暂时不可用：稍后重试，持续失败联系管理员 |
| 403 | `E_APP_UPSTREAM_DENIED` | 应用拒绝了本次访问：Hive 持有的应用凭据能力不足或已吊销 |

网关/代理返回的非 Hive 响应体（HTML、纯文本）也会映射为可读信息，
并保留 HTTP 状态码与「响应不是 Hive 错误格式」标记。

## 账号命令旧→新迁移表（hive-account-domains 6.3）

| 旧命令（已删除） | 新命令 |
|---|---|
| `hive accounts capabilities <id>` | `hive accounts grants get <id>` |
| `hive accounts grant <id> --capability <slug>` | `hive accounts grants grant <id> --capability <slug>` |
| `hive accounts revoke-capability <id> --capability <slug>` | `hive accounts grants revoke <id> --capability <slug>` |
| `hive accounts set-capabilities <id> …` | `hive accounts grants set <id> …` |
| `hive subaccounts list` | `hive accounts orgs members list [--org <id>]` |
| `hive subaccounts create` | `hive accounts orgs members create <orgId>` |
| `hive accounts list` / `create` / `set-status` / `reset-password` | 同名保留；`list` 增 `--realm`/`--org`；`create` 删 `--kind`/`--parent`，增 `--realm`/`--actor-kind` |
| （新增） | `hive accounts show <id>`、`hive accounts set-role <id> --role admin\|user` |
| `hive dive …` / `hive chat …` / `hive token-api …` | 保留（产品应用命令） |

## 与 TS CLI（`apps/cli`）的迁移表

TS CLI 保留在原处作为只读参考，本目录是目标实现。迁移差异：

| TS CLI | Go CLI | 说明 |
|---|---|---|
| `hive auth login` | `hive auth login` | 授权参数改为 `code_challenge`/`redirect_uri`（网页端两种都支持） |
| `hive auth login --token -` | `hive auth login --token-stdin` | 令牌只经 stdin，不进 argv |
| `hive auth logout` / `whoami` | 同名 | 行为一致；whoami JSON 结构见下 |
| `hive settings get|set|unset|path` | `hive config get|set|list|path` | 配置从 `~/.config/hive/config.json` 迁到 `~/.hive/config.toml`；`unset` 后续补 |
| `hive accounts me` | `hive auth whoami` 或 `hive api GET /api/auth/me` | |
| `hive accounts sub list` / `create` | `hive accounts orgs members list` / `create <orgId>` | 旧 `hive subaccounts` 已按 Alpha 零兼容删除（见下「旧→新迁移表」） |
| `hive accounts …`（管理员） | `hive accounts list\|show\|create\|reset-password\|set-status\|set-role`、`grants …`、`templates …`、`apps …`、`customers …`、`orgs …` | 写命令带 `--yes` 确认门；一次性初始密码走 stderr 或 `--password-out` 0600 文件 |
| `hive tokens list` | `hive tokens list` | `-o json` 现在直接输出数组 |
| `hive tokens create/revoke` | `hive tokens create` / `hive tokens revoke` | 明文令牌只显示一次；`--token-out` 可落盘 0600 |
| `hive audit list` | `hive audit list` | 参数一致 |
| `hive endpoints …` | `hive tunnels …` | 接入点已统一改名为隧道（change `feat-hive-cli-tunnel`，无兼容别名） |
| `hive tunnels …` | `hive tunnels …` | 同上；隧道令牌/frpc 配置由 create 返回，也可用 `credentials` 受控回显 |
| `hive turn credentials get` | `hive webrtc ice`（另 `webrtc usage` / `webrtc revoke`） | 凭证不出 stdout：stderr 或 `--out` 0600 |
| `hive admin …` | `hive accounts …`、`hive invite-registrations …`、`hive settings get\|set` | 管理面写命令已覆盖主要路径 |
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
    "realm": "internal",
    "realmLabel": "内部员工",
    "actorKind": "human",
    "actorKindLabel": "人类",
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

- 不在日志、错误信息、API 请求日志中打印令牌或授权 code。
- 凭据默认不出现在 stdout：写入型命令（隧道令牌、API 令牌）只经 stderr 或 0600 文件
  展示一次（`--config-out` / `--token-out` 落盘时不打印内容）；后续 get/list 永不回显。
  `tunnels credentials` 是唯一的受控回显通道：默认只给摘要，`--show-token` /
  `--config-out` 才取令牌，且每次读取都由服务端写审计。
  邀请注册的邀请码是创建命令的交付物，会在创建输出中出现一次；列表只显示不可兑换的提示码。
- 请求头值只在请求体中出现；CLI 计划、表格、错误信息只显示头名称。
- 凭据落盘前先校验目录/路径；目标不可写时**不发起**创建/轮换请求，避免孤儿资源。
- PKCE 固定 S256；verifier 为 32 字节随机数的 base64url（43 字符）。
- 回调只接受 `127.0.0.1/localhost` 回环；`state` 常量时间比较。
- API 客户端**拒绝跟随重定向**，避免 Bearer 令牌被转发到其它主机。
- `--insecure-skip-verify` 仅用于自签测试环境，会在 stderr 明确警告。
- 非管理员执行 `accounts list` 等管理命令会收到后端 `E_FORBIDDEN`，
  CLI 提示「需要管理员能力」，不自行降级、不绕过权限。
- 所有破坏性写入必须过确认门（`--yes`；非 TTY 无 `--yes` 直接拒绝）。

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
凭据后端用注入的假平台后端断言 `HIVE_CREDENTIAL_STORE=file` 全程不构建、不调用钥匙串，
并覆盖 `auto` 行为不变、`keychain` 强制平台与无后端报错、未知取值报错。
隧道与管理面命令用 `httptest` 覆盖成功/401/403/404/409/503、`--yes` 拦截、
交互确认、令牌默认隐藏与 `--show-token` 只打印一次、`--config-out`/`--token-out` 的
0600 权限，以及「目标不可写时不发起创建请求」的预检。

应用集成命令（Bugsink/Skills）另有假 BFF 测试：22 条命令全部过
401/403/404/429/503（退出码 1、stdout 保持空）、`-o json|yaml` 全命令可解析、
`--yes` 拦截与交互确认、批量部分失败退出码 1、DSN 默认隐藏/`--show-dsn` 门、
`--dsn-out` 与 `content --out`、`download --out` 的 0600 落盘与 sha256 断言、
下载失败不留临时文件、降级块只告警不失败。

## 后续切片（Phase 2，2026-11-14 起）

1. **已完成** 管理面补齐：`accounts create|reset-password`、`accounts orgs members list|create`、
   `capabilities catalog`、`overview`、`webrtc ice|usage|revoke`、`health`；
   所有列表命令在 stderr 打印 `total/page/pageSize`。
2. 覆盖矩阵守卫 + CI（命令表 ↔ OpenAPI 操作集；`hive spec check`/vet/test/gofmt/交叉编译）。
3. **已完成** 生成器 v1：服务端注册处 `x-hive-audience/name/destructive`（未登记即
   `hive spec check` 失败）→ `hive gen` 生成 `internal/cmd/operations_generated.go`，
   `hive gen --check` 字节漂移门进 CI；覆盖矩阵改为读生成表。旧 `openapi/hive.openapi.json`
   的删除随 TS CLI（`apps/cli`）退役（P6 发布后）。
   **CLI 平价 lint**：新增 operation 默认必须暴露 CLI；browser-only 必须在
   `cli_operations.go` 给出 ≥20 字理由（OpenAPI `x-hive-reason`）。运行
   `pnpm lint:cli` / `hive spec lint-cli`；规则与示例见 `docs/cli-parity.md`。
4. **已完成** 发布：npm 包 `fde2e-hive`（**只含 JS 启动器 + 按需下载器**，二进制走
   GitHub Release 多通路下载）+ OIDC trusted publishing；见「发布」节。
   runner 走 self-hosted 池（`BUILD_POOL`）。
   发版＝先 bump `cli/npm/package.json` version，再 `git tag v<ver> && git push origin v<ver>`。
5. **已完成** 契约收口：`--quiet` / `--debug` / `--dry-run`（零网络，覆盖全部 API 调用与
   下载）、`config unset`、匿名 `hive api --anonymous`；浏览器会话面白名单写入 `hive --help`
   与本文档（见「仅网页会话可用的操作」）。动态补全沿用 cobra 的 `Gen*Completion`
   （静态生成，命令树变化后重新生成脚本即可）。

### 已记录的 API gap

- 邀请注册没有批量创建端点；`invite-registrations create --count` 顺序调用单条创建。
- 账号没有通用状态端点；`accounts set-status` 映射 active→`unban`、suspended→`ban`。
- `hive accounts 旧→新迁移表`（Alpha 零兼容，旧命令直接删除、无别名；执行旧命令退出码 2 并在 stderr 指引新命令）：
  - `hive accounts capabilities <id>` → `hive accounts grants get <id>`
  - `hive accounts grant <id> --capability <slug>` → `hive accounts grants grant <id> --capability <slug>`
  - `hive accounts revoke-capability <id> --capability <slug>` → `hive accounts grants revoke <id> --capability <slug>`
  - `hive accounts set-capabilities <id> …` → `hive accounts grants set <id> …`
  - `hive subaccounts list` → `hive accounts orgs members list [--org <id>]`
  - `hive subaccounts create` → `hive accounts orgs members create <orgId>`
  - `hive accounts create --kind … --parent …` → `hive accounts create --realm internal|external --actor-kind human|agent`（组织成员走 `orgs members create`）
  - `hive dive …` / `hive chat …` / `hive token-api …` 保留为产品应用命令。
- 依赖 server 侧新 operation（与 server 切片并行）：`GET /api/admin/accounts/{id}`、
  `PATCH /api/admin/accounts/{id}/role`、`/api/admin/customers/convert-lead`、
  `/api/admin/orgs*`（org/成员/邀请/授权/apply-template）、`/api/admin/permission-templates*`、
  `/api/admin/apps*`（目录/状态/beta 名单）；server 侧上线并登记 `cli_operations.go` 后
  `hive spec emit` + `hive gen` 重生成命令表。
- 能力目录已封装为 `hive capabilities catalog [--group <id>]`。
- Bugsink 列表（issues/events/history）上游没有 total，只有 `hasMore`/`nextCursor`；
  CLI 不伪造总数，翻页靠 stderr 给出的 `--cursor`。
- BFF 的 `mute-for`/`mute-until` 没有专用命令：常用周期由 `mute --period 1d|1w|1m|3m`
  映射（unit=day/week/month）；其它周期或 `mute-until` 的音量阈值走
  `hive api POST /api/apps/bugsink/issues/<id>/actions/mute-for`。
- Skills 治理面只读：publish/deprecate/revoke、钥匙/共享策略/成员管理不在 CLI 范围。
