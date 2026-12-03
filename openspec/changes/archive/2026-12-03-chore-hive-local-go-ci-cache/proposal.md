# 自托管 CI 复用本地 Go 缓存

## 为什么

CLI 成功运行 [47010788869](https://github.com/jixoai/fde2e-hive/actions/runs/47010788869) 的 test job 耗时 22 分 25 秒，其中 Go 工具链已命中本机缓存，但 `actions/setup-go` 的远程缓存恢复反复重试并遭遇鉴权失败，耗时 20 分 30 秒；缓存收尾再耗时 62 秒，实际格式、静态检查、契约与测试仅 31 秒。自托管 runner 可以直接保留 Go 原生缓存。

## 改什么

- CLI 的三个自托管 job 与 release job 禁用 `actions/setup-go` 的远程缓存。
- `GOCACHE` / `GOMODCACHE` 放在 checkout 之外的 runner 持久目录，并按仓库隔离。
- 保持已有检查、六平台交叉编译、触发条件与发布权限。

## 影响与非目标

仅修改 `.github/workflows/cli.yml`、`.github/workflows/release.yml` 与本 change。首次使用新目录仍需填充本地缓存；后续同 runner 可复用。无产品代码、Go 依赖、编译并发或发布行为变更。
