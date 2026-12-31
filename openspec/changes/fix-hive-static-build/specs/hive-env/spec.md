# hive-env Specification (delta: fix-hive-static-build)

## ADDED Requirements

### Requirement: 部署镜像静态链接门禁

`deploy/hive/deploy-go.sh` 与 `deploy/hive/Dockerfile.go` 构建 linux/amd64 `hive` / `hive-worker`
MUST 携带 `-tags nodynamic`（gen2brain/webp 无动态库的纯 Go 实现），保证二进制为 statically
linked，可在 distroless/static 镜像中执行；镜像 COPY MUST 保留可执行位（`--chmod=0755`）。
`deploy-go.sh` MUST 在投递前用 `file` 做 fail-closed 校验：两二进制任一不满足 `statically linked`
（含 `file` 缺失/二进制缺失）MUST 失败退出（不投递坏镜像）。

#### Scenario: 静态链接构建通过

- **WHEN** 以 `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -tags nodynamic ./cmd/hive` 构建
- **THEN** 产出 `statically linked` 二进制；`deploy-go.sh` 构建门禁放行并正常部署

#### Scenario: 动态链接二进制被门禁拦截

- **WHEN** 构建缺 `-tags nodynamic`（`file` 报 `dynamically linked`）或 `file` 命令/二进制缺失
- **THEN** `deploy-go.sh` 在 build 阶段失败退出（fail-closed），不投递镜像、不切容器；失败原因提示缺 `-tags nodynamic` 或非静态链接

#### Scenario: 镜像内二进制可执行位

- **WHEN** 构建计入镜像的 `hive` / `hive-worker`（本地 umask 可能为 077）
- **THEN** 镜像内 `/usr/local/bin/hive` 与 `/usr/local/bin/hive-worker` 为 0755，distroless nonroot 用户可执行
