# 验收记录

本 change 完成 Issue #11 的提供端密钥清单、签名身份本地解析、签名服务绑定、Android lineage 轮换和密钥撤销保护。Hive 只持有公开密钥元数据。Android 私钥及口令留在提供端，Apple 身份与公证 profile 继续由提供端钥匙串提供。

Issue #11 提到的业务 callback 按 Owner 在当前会话中确认的边界处理。Hive 不保存 GitHub 凭据，也不代办 GitHub webhook 或 Tunnel callback。需要业务 callback 的服务由提供端本机程序及其凭据实现。

## 验证结果

- [x] 服务端和 CLI 全量 Go 测试通过。服务端全量测试使用独立 PostgreSQL 17 数据库 `hive_keys_test2`，包括签名密钥登记与轮换、lineage 历史保留、活动引用撤销拒绝、敏感审计字段检查及上传完成事件元数据恢复。
- [x] CLI 全量测试与 `go vet ./...` 通过。真实 Android SDK 集成测试使用本机 JDK、Android SDK Build Tools 和平台资源，生成根密钥、连续扩展三代 signing lineage，经 CLI 轮换服务密钥，再实际签名并验收 APK 的 lineage。
- [x] 增加撤销状态回归测试。提供端发现 Hive key 已撤销时以 `signing_failed` 终止任务，且不发布结果。
- [x] `hive service use` 对 `--input ""`、`--input=`、`--device ""` 与 `--device=` 均一致拒绝。对应 CLI 参数测试通过。
- [x] Web 全量测试 61 个文件、592 项通过。最后对 token scope、CLI 授权和 token 页面相关的 3 个文件复跑，22 项通过。`pnpm typecheck` 通过。
- [x] 服务端 `go vet ./...`、CLI `go vet ./...`、Windows amd64 CLI 构建与测试二进制交叉编译、Linux arm64 CLI 构建通过。
- [x] `go run ./cmd/hive spec check`、`go run ./cmd/hive spec lint-cli` 和 `go run . gen --check` 通过。CLI 操作校验为 136 个操作、19 个浏览器专属例外。
- [x] 服务端设备服务、签名密钥轮换、P2P signaling 与上传完成事件的 race 测试重复 5 次通过。CLI 服务签名、key lifecycle、传输和恢复相关 race 测试重复 2 次通过。
- [x] OpenSpec strict validation 和 `git diff --check` 通过。
- [x] 授权页在 375、390、768、1440 像素宽度完成 before/after 截图复核。令牌创建权限选择器在 1440 像素宽度完成 before/after 复核。所有视觉截图使用相同模拟账号和授权数据，没有使用真实账号。报告和覆盖表位于主仓 `.agents/reports/hive/issue-11-private-device-services/visual-audit/`。
- [x] 三轴只读复核没有发现 P0 或 P1。功能审查发现空 `--input` 值处理不一致，现已修复并加入测试。视觉审查发现 scope 展示顺序和令牌页面的旧数量注释已过期，现已更新。

## 外部环境边界

- Apple 钥匙串、公证 profile 和 `notarytool` 使用隔离 fake 工具测试。本机没有本次可用的 Apple Developer ID 证书及经授权的公证 profile，因此没有向 Apple 公证服务提交真实产物。
- Windows ACL 已完成 Windows amd64 交叉编译和 Windows 专属测试二进制构建，当前没有 Windows 主机进行运行期验证。
- Pion WebRTC 与 Hive signaling 在本机集成网络测试通过。跨公网 NAT、企业防火墙及多地域网络仍需部署环境实测。
- 根 `pnpm-lock.yaml` 出现 pnpm 12 的自动元数据改写，与本 change 无关。该文件保留在工作树中，但不纳入功能提交。
