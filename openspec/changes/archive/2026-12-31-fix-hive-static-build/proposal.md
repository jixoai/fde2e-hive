# fix-hive-static-build — 生产镜像静态链接修复（webp 动态库 → distroless 不可执行）

## 背景

PR #54（头像上传，`c29f05c9`）引入 `github.com/gen2brain/webp` 后，`deploy/hive/deploy-go.sh` 的
`CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build` 产出的 `hive` / `hive-worker` 在 linux 上仍被
链接为 **dynamically linked**（webp 包在 `unix && !nodynamic` 下走 purego 动态
`libwebp.so`，需要 glibc 动态加载器）：2026-12-31 部署 `go-202612312257` 时容器在
`distroless/static-debian12:nonroot` 中无法执行（`exec /usr/local/bin/hive: no such file or
directory`，api/pay restart loop、dataplane unhealthy），on_exit 自动回滚 env 但 compose 仍指向
失效的 `$TAG`，生产一度处于旧 env + 新坏镜像状态；人工 `HIVE_IMAGE_TAG=go-202612312253 compose up -d`
恢复。

## 变更

- `deploy/hive/deploy-go.sh`：两处 `go build` 增 `-tags nodynamic`（webp 包在 `nodynamic` 下切到
  纯 Go wasm2go 实现，产出 statically linked 二进制）；构建后增加 fail-closed 门禁：`file` 必须
  匹配 `statically linked`，否则（动态链接/`file` 缺失/二进制缺失）立即失败（在投递前阻断）。
- `deploy/hive/Dockerfile.go`（镜像内构建备用路径）：两处 `go build` 同步增 `-tags nodynamic`；
  镜像 COPY 增 `--chmod=0755`（umask 077 下 root 0700 二进制对 distroless nonroot 不可读/不可
  exec；生产内核允许但本机 Docker 复现 permission denied）。
- `deploy/hive/deploy-go.sh` 临时 Dockerfile 的 COPY 同样 `--chmod=0755`。

## 非目标

- 不改 webp 库调用与头像功能；不改 on_exit 回滚逻辑（已正确恢复 env，但 compose 仍引用新 tag
  的问题按 `HIVE_IMAGE_TAG` 回滚旧值也应在 on_exit 恢复——本次以「构建门禁阻断坏镜像」为最小
  修复，回滚逻辑保持现状；已知残余记入 tasks.md 末项待后续修）。
- 不改 CLI 发布（cli.yml / release.yml 构建的是 `cli/` 模块，不依赖 server 的 webp 包）。

## 验收

- 本机 `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -tags nodynamic` 产出 `statically linked`；
- `bash -n deploy/hive/deploy-go.sh`；`file` 门禁在无 nodynamic 的二进制上能触发失败（负向验证）；
- 部署 `deploy-go.sh` 成功、生产 api/pay/dataplane healthy、`/api/avatars` 路由可用（404 未登录），
  `deploy-go.sh` 结束时容器镜像 tag 等于本次新 tag。
