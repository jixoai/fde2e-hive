# fix-hive-static-build — Tasks

- [ ] 1.1 `deploy/hive/deploy-go.sh` 两处 `go build` 增 `-tags nodynamic` + 构建后 `file` 静态链接门禁
- [ ] 1.2 `deploy/hive/Dockerfile.go` 两处 `go build` 增 `-tags nodynamic`
- [ ] 1.3 负向验证：无 `-tags nodynamic` 的 linux 构建 `file` 报 dynamically linked（门禁会失败）；带 tag 为 statically linked
- [ ] 1.4 门禁：`bash -n deploy/hive/deploy-go.sh`；`openspec validate fix-hive-static-build --type change --strict --json` 0 issue
- [ ] 1.5 独立子代理复核 MERGE
- [ ] 1.6 合并 main → `deploy-go.sh` 部署生产 → 验证容器 healthy（api/pay/dataplane）与 `/api/auth/me`、头像路由；回填归档
