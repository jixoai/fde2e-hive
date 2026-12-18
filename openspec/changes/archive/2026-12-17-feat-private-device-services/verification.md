# 验收记录

本 change 实现 Issue #11 的 Hive 设备服务注册、授权调用、异步任务、签名服务与设备直传。依据 Owner 在会话中的明确裁决，Hive 不代管开发者业务 callback、GitHub 凭据或 Repository Dispatch。开发者将本地 `gh` 或其它工具注册为服务后，由提供端本机执行其业务动作；Hive 只承担设备授权、任务状态与制品传输。

## 已验证

- [x] PostgreSQL migrations 0023–0024 在独立临时 PostgreSQL 17 实例上运行，`go test ./...` 覆盖迁移与完整服务端包。0024 为既有下载传输回填原调用设备，之后以约束确保每个新下载绑定申请设备。
- [x] 服务设备绑定、服务注册/发现/授权、调用/报告、令牌 scope、API schema 和服务文档已对齐。
- [x] 无输入服务调用覆盖空输入摘要、无上传记录、加密 argv、提供端持久受理、任务状态、stdout 结果领取。
- [x] WebSocket 结果下载覆盖完整性摘要、分块中继字节计量和服务撤销时主动传输关闭。
- [x] CLI Pion 两端 DataChannel 文件传输及 Hive WebSocket 自动回退测试通过。
- [x] 服务端 HTTPAPI/Pion 双端集成测试通过。实际设备通过 Hive signaling 协商；提供端经 Pion DataChannel 发送签名结果，调用端接收后按相同长度和 SHA-256 共同确认完成。Hive 只记录 signaling，不中继制品数据。该用例连续运行 10 次通过。
- [x] 服务移除、设备撤销、任务执行租约失效与监听断开测试通过。任务终态完成与设备/服务撤销检查在数据库事务中锁定服务、任务及设备，避免检查后再提交的竞态。
- [x] 服务报告和服务移除并发测试通过；双方按服务行、任务行的顺序加锁，任务终态只能是完成或撤销失败。
- [x] 同服务授权列表内的后续设备可查询并领取先前设备创建的任务；下载传输记录绑定申请设备，其他设备无法加入该传输。未授权设备的状态查询与领取均返回 404。
- [x] 后续设备的 WebSocket 与 P2P 结果领取均通过服务端集成验证；同组但未授权设备被拒绝，原调用设备不能加入后续设备所申请的下载传输。
- [x] 提供端将已完成的输出和匹配的任务/服务/输入/输出摘要清单持久化后才报告成功。重连恢复先校验清单和文件，再报告现有结果；自定义命令不重跑。CLI 测试覆盖已持久化结果恢复及缺少结果时拒绝重放。
- [x] Unix 命令执行测试覆盖输出限制、取消和父进程提前退出，确认后代进程不能继续写结果；Windows Job Object 路径完成 Windows amd64 交叉编译，当前主机未做 Windows 运行时实测。
- [x] 命令 argv 原样传递测试通过。stdout 结果由设备授权保护；空输入时不添加虚构的文件路径参数。
- [x] Android keystore 在当前主机安装的 JDK `keytool` 中实际生成，并由同一 JDK 用环境变量引用口令读取验收；APK 签名工具流程以 fake `apksigner` 验证参数、环境隔离和签名后验收顺序。
- [x] Apple `.dmg`/`.pkg` 签名与恢复以 fake macOS 工具进行隔离测试。`.pkg` 调用 `productsign` 并由 `pkgutil --check-signature` 验证；公证提交 ID 超时后可本机恢复。
- [x] CLI 与服务端完整测试通过，服务端测试连接 PostgreSQL 17。Web 全量 592 项和 TypeScript 类型检查通过。服务端 `go vet`、Windows amd64 与 Linux arm64 CLI 构建、OpenAPI `spec check`、CLI parity lint、OpenSpec strict validation 和 `git diff --check` 均通过。
- [x] CLI 服务 race 测试重复 3 次通过；P2P DataChannel 数据传输与正常关闭状态用例重复 50 次通过。Hive signaling 的 P2P 服务端集成测试在完整 PostgreSQL 回归中通过。

## 外部环境与资质限制

- 当前测试主机未配置 Android SDK Build Tools 的 `apksigner`，未使用真实 Android 密钥对 APK 做端到端签名。本 change 测了 JDK keystore 生成与假 apksigner 调用契约。实际启用 `android-sign` 还需提供端安装对应 SDK 工具。
- 当前未提供 Apple Developer ID Installer/Application 签名身份或获授权的 `notarytool` Keychain profile，故未向 Apple 公证服务提交真实制品。需要 macOS、Xcode 命令行工具和开发者自身的 Apple 资质。
- 两端 Pion DataChannel 在本机网络环境中与 Hive HTTPAPI signaling 完成直传。跨公网 NAT、企业防火墙、TURN 与真实多网络路径需部署环境进一步验收；本机集成测试不能代表所有网络拓扑。
- Hive 不保存 callback URL/密钥，也不发起 GitHub 或 Hive Tunnel 业务 callback。相关配置、凭据和回调处理属于开发者提供端注册的本机命令。

## 复现命令

服务端集成命令使用独立 PostgreSQL 17 测试库。`TEST_DATABASE_URL` 可替换为专用测试数据库连接串；下面是 macOS Homebrew PostgreSQL 17 临时库示例。

```bash
PGROOT="$(mktemp -d /tmp/hive-private-services-pg.XXXXXX)"
/opt/homebrew/opt/postgresql@17/bin/initdb -D "$PGROOT/data" --auth=trust --no-locale --encoding=UTF8
/opt/homebrew/opt/postgresql@17/bin/pg_ctl -D "$PGROOT/data" -o "-h 127.0.0.1 -p 55441 -k $PGROOT" -l "$PGROOT/postgres.log" start
/opt/homebrew/opt/postgresql@17/bin/createdb -h 127.0.0.1 -p 55441 -U "$USER" hive_go_dev
export TEST_DATABASE_URL="postgres://$USER@127.0.0.1:55441/hive_go_dev?sslmode=disable"
```

测试完毕后用 `pg_ctl -D "$PGROOT/data" stop` 停止该实例并移除临时目录。

- `cd server && TEST_DATABASE_URL="postgres://$USER@127.0.0.1:55441/hive_go_dev?sslmode=disable" go test ./... -count=1`
- `cd server && TEST_DATABASE_URL="postgres://$USER@127.0.0.1:55441/hive_go_dev?sslmode=disable" go test ./internal/httpapi -run TestPrivateServiceP2PDataChannelThroughHiveSignaling -count=10`
- `cd server && TEST_DATABASE_URL="postgres://$USER@127.0.0.1:55441/hive_go_dev?sslmode=disable" go test ./internal/httpapi -run '^TestPrivateServiceReportAndRemovalSerialize$' -count=10`
- `cd server && go run ./cmd/hive spec emit && go run ./cmd/hive spec check && go run ./cmd/hive spec lint-cli`
- `cd cli && go test ./... -count=1`
- `cd cli && go test -race ./internal/cmd -run 'Test(ServiceUse|ServiceStatus|ServiceServe|RunServiceCommandWith|RunServiceCommandReaps|ServiceTaskController|RecoverRunning|P2PSender|P2PDataChannel|SigningToolsReceiveOnly|InstalledJDKKeytool|CreateAndroidSigningBundle|SignAndroidArtifact|SignApple)' -count=3`
- `cd cli && go test -race ./internal/cmd -run '^(TestRecoverRunningCustomCommandReportsDurableManifestWithoutRerunning|TestP2PPeerClosedStateDoesNotOverrideTransferResult|TestP2PDataChannelTransfersFileWithoutRelayingBytesThroughWebSocket)$' -count=50`
- `cd cli && GOOS=windows GOARCH=amd64 go build ./... && GOOS=linux GOARCH=arm64 go build ./...`
- `cd cli && GOOS=windows GOARCH=amd64 go test -c -o /tmp/fde2e-hive-cli-tests.exe ./internal/cmd`
- `pnpm test:web && pnpm typecheck`
