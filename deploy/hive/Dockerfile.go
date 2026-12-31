# FDE2E Hive · Go 生产镜像（单镜像，双角色二进制）
#
# 构建（仓库根）：
#   docker build -f deploy/hive/Dockerfile.go -t fde2e/hive:<tag> .
#
# 运行：
#   hive            serve | migrate | bootstrap-admin | healthcheck | spec | version
#   hive-worker     dataplane | site | turn | tunnel
#
# 纪律：生产机永不编译（本机构建 → save | ssh | load）；镜像无 node/pnpm；
# 迁移已 go:embed 进 hive 二进制（无需 COPY 迁移目录）。

# syntax=docker/dockerfile:1

FROM golang:1.27-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOOS=linux
COPY server/go.mod server/go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY server/ ./
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    go build -trimpath -tags nodynamic -ldflags="-s -w" -o /out/hive ./cmd/hive && \
    go build -trimpath -tags nodynamic -ldflags="-s -w" -o /out/hive-worker ./cmd/hive-worker

FROM gcr.io/distroless/static-debian12:nonroot
COPY --chmod=0755 --from=build /out/hive /usr/local/bin/hive
COPY --chmod=0755 --from=build /out/hive-worker /usr/local/bin/hive-worker
USER nonroot:nonroot
# 8804 = API；8805 = site 网关；8807 = frps 插件；8810 = pay 网关；3479 = TURN
EXPOSE 8804 8805 8807 8810 3479/tcp 3479/udp
ENTRYPOINT ["/usr/local/bin/hive"]
CMD ["serve"]
