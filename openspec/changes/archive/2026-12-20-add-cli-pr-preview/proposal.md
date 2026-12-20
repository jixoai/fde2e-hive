## Why

手测 #12 需要在多台设备运行同一提交。正式 npm 启动器下载的是已发布版本，直接打包它不能验证 PR 的 Go 代码。

## What Changes

- 按需为打开的 PR 构建可直接安装的六平台 CLI 预览，在 PR 留下与提交绑定的安装命令和日志。
- 隔离仅用于预览的包和正式发版流程；只更新工作流自己的评论。

## Capabilities

### New Capabilities

- `cli-pr-preview`：按 PR 提交构建、验证和分发 CLI 预览。

## Impact

新增 GitHub Actions 工作流、构建与报告脚本、测试和 CLI 使用说明。需要仓库启用 pkg.pr.new GitHub App。不发布正式 npm 版本、GitHub Release 或服务端。
