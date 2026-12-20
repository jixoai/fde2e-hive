## 本地验收

- `actionlint .github/workflows/pkg-pr-new.yml` 通过。用本地 gh 运行解析步骤，确认 #12 对应 `078585e`，拒绝非数字 PR 和非精确评论。
- `node --test scripts/pkg-pr-new-report.test.mjs` 4 项通过，覆盖伪造标记、分页、失败、过时/关闭和异常地址。`npm --prefix cli/npm test` 29 项通过，正式 `npm pack --dry-run` 仍只有原来的 5 个文件。
- `pnpm install --filter fde2e-hive --frozen-lockfile --ignore-scripts` 通过。以 `4ff761e` 的 CLI 构建六平台预览，约 38 MiB；本机 macOS arm64 离线 npm 安装和 npx 执行均回显完整 SHA。用模拟 HTTP 响应验证锁定的 pkg-pr-new 读取同一 tgz、发送目标 SHA、关闭自动评论及返回长地址。没有本地向外发布。
- CLI `go vet ./...` 和 `go run . gen --check` 通过。基线 `4ff761e` 的 `go test ./... -count=1` 失败于 `TestGeneratedCommandsResolve`（contact、dive 命令映射），本次未修改 CLI 源码，未放宽预览发布前全量测试门槛。#12 已将这些接口标为非 CLI 客户端。
- 真实评论触发、App 仓库授权和公网包下载须在工作流进入默认分支后验证；不涉及服务端部署。
