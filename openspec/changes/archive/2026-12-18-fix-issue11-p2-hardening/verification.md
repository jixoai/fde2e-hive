# 验收记录

本 change 处理 PR #12 复核中确认的 P2，包括凭据和任务生命周期、幂等与限流、Android 签名身份、提供端任务路径与工作目录、下载 worker 和跨实例补投、撤销竞态、数据库完整性及服务端/Web CI。Contact 管理界面和 Dive 桌面设备接口继续采用各自 OpenAPI 的明确非 CLI audience；Issue #11 已确认的 callback 边界保持不变。

## 已验证

- [x] 私有服务迁移 `0029`–`0033` 在全新 PostgreSQL 18 数据库顺序应用，重复执行保持幂等。迁移集成测试另建 schema，在 `0032` 状态注入重复活动指纹、服务与进行中任务，再单独应用 `0033`，确认重复 key 被撤销、对应服务被停用、任务失败结束，唯一指纹约束随后拒绝第二个活动重复指纹。
- [x] 服务端和 CLI 全量 `go test ./... -count=1` 通过。服务端使用隔离测试库 `hive_issue11_p2_test`，不会复用之前迁移状态异常的本地数据库。
- [x] 设备凭据轮换单测模拟第一次请求响应丢失，确认 CLI 先安全保存幂等重试键，重试返回相同凭据并清除 pending 键；服务端确认相同键不重复写审计，其他键在一小时重叠期内冲突。
- [x] 服务端 `go test -race ./... -count=1` 和 CLI `go test -race ./internal/cmd -count=1` 通过。Race 测试曾发现 TURN wrapper 在分配登记和撤销关闭并发时存在竞态。加入注册屏障后，该撤销测试单项以 race 模式连续 10 次通过，之后服务端 race 全量通过。
- [x] 服务端 `go vet ./...`、`go build ./...`、`CGO_ENABLED=0 go build ./...` 通过；CLI `go vet ./...` 与 `CGO_ENABLED=0 go build ./...` 通过。
- [x] CLI Linux amd64/arm64、macOS amd64/arm64、Windows amd64/arm64 六个目标交叉构建通过。
- [x] `pnpm test` 通过，CLI 129 项、Web 613 项、40 项语义颜色对比断言均通过；workspace TypeScript 类型检查通过。TTY 颜色用例显式去除宿主继承的 `NO_COLOR`，以免环境变量掩盖其默认着色路径。
- [x] Android SDK Build Tools `apksigner` 和 JDK 在本机可用。使用本机生成的 key 和 APK，扩展 signing lineage 后实际签名并读取 `apksigner --print-certs` 输出；测试确认当前活动 key 必须出现，lineage 内其它签名证书可按 SDK 区间出现，未登记证书会被拒绝。
- [x] 单测覆盖 Android 活动证书到期拒绝、lineage 历史证书过期容许、非 lineage 错误 signer 拒绝、工作目录重开与符号链接拒绝、tar 输入格式契约、幂等键 CLI 透传、旧任务文件分批清理和符号链接安全清理。
- [x] GitHub runner 的 Android Build Tools 37.0.0 signer 输出格式在隔离 SDK 根目录下复现。解析器现在识别 `V3.1 Signer:`、`V3.0 Signer:` 与旧版编号格式，并覆盖冒号分隔摘要；真实 lineage 签名集成测试和格式单测通过。
- [x] 修复后在隔离的 Build Tools 37.0.0 SDK 环境重跑 CLI 全量 `go test ./... -count=1` 与 `go vet ./...`，并再次通过 `actionlint .github/workflows/cli.yml` 和 `git diff --check`。
- [x] 服务端集成测试覆盖凭据有效期与轮换、任务/领取幂等和速率限制、相同 transfer ID 的 P2P 到 WebSocket 回退、设备撤销与 listen/transfer 并发、跨组 requester 外键拒绝、跨 provider lineage 引用拒绝、重复指纹拒绝、活动 lineage key 撤销拒绝，以及只有 `services:manage` scope 的令牌读取服务绑定用于轮换对账。
- [x] `hive spec emit` 后 `hive spec check`、CLI parity、生成命令表检查、OpenSpec strict、`actionlint .github/workflows/cli.yml` 和 `git diff --check` 通过。
- [x] GitHub Actions workflow 使用 GitHub-hosted `ubuntu-latest` runner。服务端 job 启动 PostgreSQL 18 并运行全量 Go 测试，Web job 运行全量测试和类型检查，同时保留 CLI 测试、OpenAPI 漂移和六目标交叉构建。
- [x] Web job 关闭 `setup-node` 的自动包管理器缓存探测，避免在 `pnpm/action-setup` 安装 pnpm 之前因找不到 `pnpm` 而中断。

## 未在本机覆盖的外部条件

- 本机没有 Apple Developer ID 和获授权的 `notarytool` Keychain profile，因此未向 Apple 提交真实公证任务。Apple 工具流程已有隔离 fake-tool 测试。
- 本机执行了 Windows amd64/arm64 交叉构建，没有 Windows 主机上的运行时与 ACL 验收。
- Pion/WebRTC 的本地集成覆盖传输和 Hive 信令，但不同公网 NAT、企业防火墙、TURN 部署拓扑仍需目标部署环境实测。
- [x] 先前 GitHub Actions run `50154678374` 和 `50154667393` 暴露了 Build Tools 37.0.0 signer 输出兼容问题与 pnpm 初始化顺序问题。修复提交 `98dbb3235b8f2cd7be63a69491d4aed72126e968` 推送后，GitHub-hosted `push` run `50160155554` 与 `pull_request` run `50160164736` 均成功；PR 检查页显示 20/20 检查通过。

## 可复现命令

```bash
cd server && TEST_DATABASE_URL='postgres://hive:hive@127.0.0.1:15432/hive_issue11_p2_test?sslmode=disable' go test ./... -count=1
cd server && TEST_DATABASE_URL='postgres://hive:hive@127.0.0.1:15432/hive_issue11_p2_test?sslmode=disable' go test -race ./... -count=1
cd cli && go test ./... -count=1 && go test -race ./internal/cmd -count=1
pnpm test && pnpm typecheck
cd server && go run ./cmd/hive spec emit && go run ./cmd/hive spec check && go run ./cmd/hive spec lint-cli
openspec validate fix-issue11-p2-hardening --strict
actionlint .github/workflows/cli.yml
```
