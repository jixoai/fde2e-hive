# 自托管 Go 缓存设计

## Context

失败链与耗时基线见 proposal。Runner 的工具链和磁盘跨任务保留，远程缓存传输却曾占用 test job 的大部分时间。

## Goals / Non-Goals

目标是让缓存准备耗时有界，并允许相同仓库在同一 runner 重用原生缓存。此变更不改构建目标、验证范围、依赖版本、发布条件或权限。

## Decisions

在 checkout 外的 RUNNER_WORKSPACE/.cache/go/GITHUB_REPOSITORY 下分别保留 build 和 mod，四处 job 初始化均显式创建目录。使用 Go 的原生缓存一致性和版本处理；setup-go 继续按 go.mod 准备工具链，关闭它的远程缓存传输。

保留远程缓存会延续本次已观测的网络/鉴权阻塞；每次清空缓存则丢失自托管持久磁盘的收益。当前选择无需新增缓存服务。

## Risks / Trade-offs

- 冷 runner 首次仍下载模块并填充缓存；完整检查和构建必须执行。
- 缓存信任边界是既有 runner 账户；不声称防御已被攻陷的宿主机。
- 不同机器的耗时不能作为同机受控基准；实际回执分别记录 runner。

## Validation

c4ac085 的 CLI 运行 47029595751 八个 job 全绿，test 19 秒、setup-go 1 秒。之前 47010788869 的 test 为 22 分 25 秒、setup-go 20 分 30 秒；两次宿主不同，因此只能说明远程传输停顿在新回执中消失。

bc69a16 的仅构建 release 运行 47037180525 在 bfs-ubuntu-02 成功，job 3 分 5 秒，六平台构建 1 分 42 秒。版本 0.0.0-ci.20261203，publish=false，npm 发布步骤明确跳过。bc69 与 c4 间仅增加 OIDC 文档，工作流与构建代码逐字相同。

## Migration and rollback

工作流提交即可生效，缓存目录首次运行自动创建。回退只需恢复前版缓存设置，原生缓存可保留；本次没有创建或覆盖已发布产物。
