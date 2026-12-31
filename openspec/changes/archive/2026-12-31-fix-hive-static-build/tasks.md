# fix-hive-static-build — Tasks

- [x] 1.1 `deploy/hive/deploy-go.sh` 两处 `go build` 增 `-tags nodynamic` + 构建后 `file` 静态链接门禁
- [x] 1.2 `deploy/hive/Dockerfile.go` 两处 `go build` 增 `-tags nodynamic`
- [x] 1.3 负向验证：无 `-tags nodynamic` 的 linux 构建 `file` 报 dynamically linked（门禁会失败）；带 tag 为 statically linked
- [x] 1.4 门禁：`bash -n deploy/hive/deploy-go.sh`；`openspec validate fix-hive-static-build --type change --strict --json` 0 issue
- [x] 1.5 独立子代理复核 MERGE（VERDICT: MERGE，无 P0/P1；P2×3 已修 1.7：fail-closed 门禁 + COPY --chmod=0755 + 残余 1.8 记账；PR #56 squash 1662708e）
- [x] 1.6 合并 main（1662708e）→ `deploy-go.sh` 部署 go-202612312331 → 三容器 healthy，/api/auth/me 401、/api/avatars anon 401、account_avatars 表在库；归档 ✓
- [x] 1.7 复核 P2 修复：门禁改 fail-closed `grep -q 'statically linked'`；deploy-go 临时 Dockerfile 与 Dockerfile.go 的 COPY 增 `--chmod=0755`（umask 077 下镜像二进制 0700 对 nonroot 不可 exec）
- [ ] 1.8 已知残余（后续修）：deploy-go.sh on_exit 回滚 env 后用新 `$TAG` compose up，坏镜像仍被引用——应记录旧 `HIVE_IMAGE_TAG` 并在回滚时 `up -d` 旧 tag
