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
hive device   bind|list|rotate-credential|revoke
hive service  add|list|remove|use|status|fetch|serve|key|doctor
hive accounts  list|set-status|capabilities|grant|revoke-capability|set-capabilities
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

### 内部设备服务（device / service）

内部服务让同账号、同分组且已授权的设备调用提供端本机程序。设备凭据、本地命令与本地签名库保存在提供端权限受限的 `~/.hive/services/` 目录；签名密钥清单保存 UUID、类型、SHA-256 证书指纹、设备归属、有效期、托管模式（`local_only` / `hive_encrypted`）与生命周期状态。Android 密钥库与 Apple `.p12` 证书支持默认以 AES-256-GCM（绑定 AAD）加密托管到 Hive 供同组设备灾备拉取，也可使用 `--local-only` 仅留本机或继续通过 macOS 钥匙串 `--identity` 引用。`services:manage` 用于绑定/撤销设备与注册/运行服务，`services:use` 用于发现、调用和领取产物。

```bash
hive device bind --name build-mac --group default
hive device list
hive device rotate-credential <provider-device-id> --yes
hive service add local-build --group default --allow-device <caller-device-id> "node ./build.js"
hive service list
hive service serve --device <provider-device-id>

# 直接调用登记程序；未被 Hive 识别的选项和参数按原顺序作为 argv 传递。
hive service use local-build --device <caller-device-id> --input ./source.tar \
  --idempotency-key build-release-20261218 \
  --target linux --label "nightly build"
# 长耗时任务可配置 GitHub repository_dispatch / Webhook 或 Hive Tunnel 异步回调。
hive service use mac-notary --device <caller-device-id> --input ./app.pkg \
  --callback-url https://api.github.com/repos/owner/project/dispatches \
  --callback-event-type mac-notary-done \
  --callback-header "Accept: application/vnd.github+json" \
  --callback-header "Authorization: @./gh-auth.header" \
  --callback-secret-file ./webhook.secret
hive service use mac-notary --device <caller-device-id> --input ./app.pkg \
  --callback-tunnel <tunnel-id> --callback-secret-file ./webhook.secret
# 无制品命令的 stdout 会成为可领取结果。
hive service use gh --device <caller-device-id> --repo owner/project workflow run publish.yml --ref main
hive service status <job-id> --device <caller-device-id>
hive service fetch <job-id> --device <caller-device-id> --out ./artifact.tar \
  --idempotency-key fetch-release-20261218

# Android 密钥库与 Apple .p12 导入默认加密托管到 Hive（--local-only 仅留本机）。
hive service key generate android android-release --alias release
hive service key generate android local-android --alias release --local-only
hive service key import android legacy-release --keystore ./release.p12 \
  --alias release --password-file ./release.password
hive service key import apple developer-id-p12 --p12 ./dev-id.p12 \
  --p12-password-file ./dev-id.password [--import-keychain]
hive service key import apple developer-id --identity "Developer ID Application: Example" \
  --notary-profile hive-notary
hive service key upload <key-id>
hive service key pull <key-id> [--force] [--import-keychain]
hive service key list [--device <provider-device-id>]
hive service key inspect <key-id>
hive service key verify <key-id>

# 签名服务显式引用提供端已登记的 key ID。
hive service add apk-sign --group default --preset android-sign --key-id <android-key-id> \
  --package-id org.example.app --allow-device <caller-device-id>
hive service add mac-notary --group default --preset apple-notarize --key-id <apple-key-id> \
  --allow-device <caller-device-id>

# Android 工具链只读诊断：报告 Android CLI / SDK / keytool / apksigner / apkanalyzer
# 与 apksim 的路径、版本与可用能力；不下载、不安装、不登录、不读密钥。
hive service doctor android
hive service doctor android -o json

# 可选：签名产物 apksim 运行冒烟（默认关闭）。需先手动预热组件包（约 277 MB，只做一次）：
ANDROID_CLI_APKSIM=1 android apksim -- --version
hive service add apk-smoke --group default --preset android-sign --key-id <android-key-id> \
  --package-id org.example.app --smoke-apksim --allow-device <caller-device-id>

# 轮换前先登记新密钥。Android 必须显式选择兼容 lineage 或新的应用包名。
hive service key rotate <service-id> <new-key-id> --lineage ./release-lineage.bin
hive service key rotate <service-id> <new-key-id> --new-package-id org.example.newapp
hive service key revoke <key-id> --yes
```

同账号同组的新提供端可拉取托管密钥，并用原 key ID 注册服务。Apple `.p12` 可以在任意平台导入、托管和核验。要在 macOS 上用恢复的证书执行签名或公证，还需在 import 或 pull 时指定 `--import-keychain`，让系统签名工具读取该身份。

加密托管的 PKCS#12 文件上限为 512 KiB，解锁口令上限为 4 KiB。CLI 会在 Hive 登记元数据前检查文件大小与口令格式，超限材料可用 `--local-only` 保存在本机。

`service add` 所有预设都必须显式提供至少一个 `--allow-device`，空列表不会默认开放给整个分组。Android 签名预设还必须绑定服务端记录的 `--package-id`，新包轮换由 Hive 与当前包名核对。设备凭据有效期为 90 天，轮换后旧凭据只在 1 小时过渡期内有效。轮换命令会先在本机安全文件保存随机重试键；如果响应丢失或新凭据落盘失败，再次运行同一命令会取回同一个新凭据，不会覆盖当前轮换。过渡期内 Hive 拒绝不同重试键发起的另一轮轮换。`service use` 会先尝试 WebRTC DataChannel 直传，信令或 ICE 超时后使用相同传输 ID 回退到分块 WebSocket 中继；两条路径都校验长度和 SHA-256。命令只有在提供端已持久保存输入并确认受理后才成功返回任务 ID，最长等待 90 秒。重试同一调用时，应重复使用同一个 `--idempotency-key`；领取结果时也可提供幂等键，避免网络重试创建多个下载请求。`--input`、`--device`、`--idempotency-key` 与 `--callback-*` 是 Hive 选项；服务自身需要同名选项时，用 `--` 分隔。command 服务登记时会保存提供端工作目录，之后从其它目录运行 `service serve` 也会在原目录启动命令。提供端拒绝失效或含符号链接的工作目录。`service serve` 不经过 shell 执行登记的 argv，输入与输出临时文件权限为 `0600`。任务完成后输出保留以供领取和断线恢复，超过保留期限的输入、输出、manifest 与公证恢复文件会分批清理。自定义命令的完成结果保存在提供端供重连恢复；如果运行期间断开且没有可验证的结果，为避免重复外部操作，旧任务会失败结束，不会自动重跑。Android 与 Apple `.p12` 导入均使用权限受限的口令文件，口令不会出现在命令参数或注册元数据请求中；启用加密托管时仅通过 `POST /api/service-keys/{id}/custody` 传给服务端并用绑定 AAD 的 AES-256-GCM 加密存储，`--local-only` 模式下不会上传任何材料或口令。`hive service key pull` 在落盘或导入 macOS 钥匙串前会复核 PKCS#12 SHA-256、证书指纹与有效期。`services:manage` 还用于列出、登记、验证、轮换和撤销提供端签名密钥。密钥轮换遇到未完成任务时会被拒绝，管理员应先完成或取消任务，再以原 key ID 为前置条件重试；Android lineage 会登记和保留链上的每个历史 key ID，历史证书到期后仍可验证 lineage，活动密钥到期或历史密钥撤销后则拒绝任务。撤销仍被活动服务引用的密钥会被拒绝。旧版本地签名服务定义需要重建并绑定 key ID 后才能使用。Android 提供端需要 JDK `keytool` 生成/检查密钥库、Android SDK Build Tools `apksigner` 执行签名与验签；签名前确认 APK 包名（`--package-id` 守卫）需要至少一条受支持的 analyzer 路径：先探测 Android CLI 的 `android analyze --analysis=basic --format=json` 结果并严格校验字段，缺失、版本不满足输出契约、超时或坏 JSON 时回退到 Android SDK cmdline-tools 的 `apkanalyzer manifest application-id`。两条路径都先做应用包名校验，结果冲突或无法确认包名时拒绝签名；Android CLI/analyzer 只收到无秘密的参数与环境变量，Hive 令牌、设备凭据、keystore 口令与私钥都不会传给它们。Android CLI 只是可选的本地诊断/元数据适配器，Hive 不会自动安装/更新 SDK 或触发 Android CLI 的自更新启动器（仅执行已完成初始化的 `~/.android/bin/android-cli`）；`hive service doctor android` 会报告缺项。 可选的 `--smoke-apksim` 会在 `apksigner` 验签与指纹核验之后、产物发布之前，用 Android CLI 内置的 `apksim`（`ANDROID_CLI_APKSIM=1`）把已签 APK 以单进程无界面方式跑一次：退出 0/124（运行到 `--timeout`）视为通过，退出 1（崩溃）/3（ANR）/2（安装或启动失败）视为失败且**不发布产物**；APK 没有启动 Activity（库/仅服务）归为「不适用」并照常发布。apksim 是未公开功能，首次使用会下载约 277 MB 组件包，Hive **不会**自动触发下载：只有 `~/.android/cli/packs/<Android CLI 版本>/apksim` 已存在时才运行，否则报错并给出手动预热命令 `ANDROID_CLI_APKSIM=1 android apksim -- --version`。仅 macOS arm64 与 Linux amd64 支持；每次冒烟使用 `hive-smoke-<随机>` 独立实例并在结束后 `reset` 清理；apksim 子进程只收到无秘密参数与allowlist 环境变量（外加 `ANDROID_CLI_APKSIM=1`），不会收到 Hive 令牌、设备凭据、keystore 口令或私钥，且冒烟通过不替代 `apksigner` 验签与活动证书指纹核验。Apple 流程需要 macOS 钥匙串身份、Xcode 命令行工具和预先配置的 `notarytool` profile。`.pkg` 使用 `productsign` 并以 `pkgutil --check-signature` 验证。Windows 上本机服务凭据、签名密钥、lineage 和任务状态使用当前用户专属 ACL；其它平台使用 `0700` 目录与 `0600` 文件权限。

后续流水线进程可以在同账号、同组并获得服务授权后，使用自己的已绑定设备凭据和 Hive token 查询任务并领取产物。每次下载都绑定提出申请的设备，其他设备不能冒领该传输。

任务异步回调支持公网 HTTPS Webhook（含 `api.github.com/repos/<owner>/<repo>/dispatches` 或 `--callback-event-type` 封装的 `repository_dispatch` 载荷）与同账号活跃 HTTP/HTTPS Hive Tunnel（`--callback-tunnel` 或匹配活跃隧道域名的 HTTPS 地址）。回调自定义请求头（`--callback-header Name: @/path/to/secret` 读取权限受限文件）与 HMAC-SHA256 签名密钥（`--callback-secret-file`，用于 `X-Hive-Signature-256`）在服务端按任务与账号 AAD 加密存储且不回传明文；出站请求经 `netguard` 拦截私网/回环地址并禁用重定向，终态按退避策略最多重试 5 次并写入脱敏审计。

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

### 管理面写命令（管理员）

| 命令 | API | 说明 |
|---|---|---|
| `accounts set-status <id> --status active\|suspended` | `unban` / `ban` | suspended 会吊销全部会话；`--reason` 可选；**需要 `--yes`** |
| `accounts capabilities <id>` | `GET .../capabilities` | 直接授予 + 有效集 + 父账号继承 |
| `accounts grant <id> --capability <slug>` | `POST .../capabilities` | `--expires-at RFC3339` 可选 |
| `accounts revoke-capability <id> --capability <slug>` | `DELETE .../capabilities/{slug}` | **需要 `--yes`** |
| `accounts set-capabilities <id> --capability …` | `PUT .../capabilities` | 整套替换；`--clear` 清空；**需要 `--yes`** |
| `invite-registrations list` | `GET /api/admin/invite-registrations` | `--page --page-size` |
| `invite-registrations create` | `POST /api/admin/invite-registrations` | `--count --ttl --grant --note --max-uses` |
| `invite-registrations revoke <id>` | `POST /api/admin/invite-registrations/{id}/revoke` | **需要 `--yes`** |
| `settings get` / `settings set <key> <value>` | `GET/PUT /api/admin/settings/auth` | 键：`registrationMode`、`initialPasswordTtlHours` |
| `tokens create --name …` | `POST /api/tokens` | `--scopes --expires-in-days --token-out` |
| `tokens revoke <id>` | `DELETE /api/tokens/{id}` | 幂等；**需要 `--yes`** |

```bash
hive accounts set-status <id> --status suspended --reason "abuse" --yes
hive accounts capabilities <id>
hive accounts grant <id> --capability tokens:read --expires-at 2027-01-01T00:00:00Z
hive accounts set-capabilities <id> --capability tokens:read --capability audit:read --yes
hive accounts set-capabilities <id> --clear --yes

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

### 确认门（--yes）

破坏性/生效型操作（tunnels create/update/revoke/release/rotate-token、set-turn、
accounts set-status/revoke-capability/set-capabilities、invite-registrations revoke、tokens revoke）：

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

## 与 TS CLI（`apps/cli`）的迁移表

TS CLI 保留在原处作为只读参考，本目录是目标实现。迁移差异：

| TS CLI | Go CLI | 说明 |
|---|---|---|
| `hive auth login` | `hive auth login` | 授权参数改为 `code_challenge`/`redirect_uri`（网页端两种都支持） |
| `hive auth login --token -` | `hive auth login --token-stdin` | 令牌只经 stdin，不进 argv |
| `hive auth logout` / `whoami` | 同名 | 行为一致；whoami JSON 结构见下 |
| `hive settings get|set|unset|path` | `hive config get|set|list|path` | 配置从 `~/.config/hive/config.json` 迁到 `~/.hive/config.toml`；`unset` 后续补 |
| `hive accounts me` | `hive auth whoami` 或 `hive api GET /api/auth/me` | |
| `hive accounts sub list` | `hive subaccounts list` / `hive subaccounts create` | Phase 2 已补齐 |
| `hive accounts …`（管理员） | `hive accounts list\|create\|reset-password\|set-status\|capabilities\|grant\|revoke-capability\|set-capabilities` | 写命令带 `--yes` 确认门；一次性初始密码走 stderr 或 `--password-out` 0600 文件 |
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

- 不在日志、错误信息、API 请求日志中打印令牌或授权 code。
- 凭据默认不出现在 stdout：写入型命令（隧道令牌、API 令牌）只经 stderr 或 0600 文件
  展示一次（`--config-out` / `--token-out` 落盘时不打印内容）；后续 get/list 永不回显。
  `tunnels credentials` 是唯一的受控回显通道：默认只给摘要，`--show-token` /
  `--config-out` 才取令牌，且每次读取都由服务端写审计。
  邀请注册的邀请码是创建命令的交付物，会在创建输出中出现一次；列表只显示不可兑换的提示码。
- CLI 计划与调试日志只显示请求头名称，不记录头值。设备凭据仅随对应设备 API 请求放入 `X-Hive-Device`，不会显示在表格、任务参数、服务端审计或错误信息中。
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

1. **已完成** 管理面补齐：`accounts create|reset-password`、`subaccounts list|create`、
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
- 账号没有按 id 的详情路由；用 `accounts list --search` 或 `accounts capabilities <id>`。
- 能力目录已封装为 `hive capabilities catalog [--group <id>]`。
- Bugsink 列表（issues/events/history）上游没有 total，只有 `hasMore`/`nextCursor`；
  CLI 不伪造总数，翻页靠 stderr 给出的 `--cursor`。
- BFF 的 `mute-for`/`mute-until` 没有专用命令：常用周期由 `mute --period 1d|1w|1m|3m`
  映射（unit=day/week/month）；其它周期或 `mute-until` 的音量阈值走
  `hive api POST /api/apps/bugsink/issues/<id>/actions/mute-for`。
- Skills 治理面只读：publish/deprecate/revoke、钥匙/共享策略/成员管理不在 CLI 范围。
