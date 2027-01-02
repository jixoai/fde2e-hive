# Tasks: feat-cloud-resource-ucloud

## S. 规格

- [x] S1 proposal + specs（ADDED cloud-resource；MODIFIED nav-capability / console-ux 文本 delta）；`openspec validate feat-cloud-resource-ucloud --strict` 0 issue

## B. 后端

- [x] B1 `server/internal/ucloudrpc`：Client（固定 BaseURL、30s 超时、不跟随重定向、1MiB 上限、Action 白名单、SSRF-guarded 生产 transport）；签名（官方测试向量 `cba5cf5ec4d4233d206b1b54951e3787350a642f`）；`RetCode` 稳定码 + 固定文案；只读有限重试（最多 2 次退避）；密钥不入日志/错误
- [x] B2 `server/internal/cloud`：`Provider` 接口 + `UCloudProvider`（GetRegion 发现/缓存、DescribeULHostInstance/DescribeUHostInstance 分页、数组/对象兼容、状态/规格/IP/磁盘归一）；`Aggregate` 有界并发 5 + 单地域失败 `errors[]`；`Act` 映射 Start/Stop/Reboot 的 ULHost/UHost Action 名并二次校验 confirm
- [x] B3 配置：`UCloud`（成对必填/半配置报错/未配置禁用/`UCLOUD_REGIONS`/`UCLOUD_PROJECT_ID`/`UCLOUD_API_BASE_URL` 仅 development）；`cmd/hive` serve 接线 + 启动日志（不打印密钥）
- [x] B4 HTTP API：`GET /api/cloud/providers`、`GET /api/cloud/instances`（60s 缓存/refresh/errors[]）、`POST /api/cloud/instances/{kind}/{id}/actions`（confirm 门/审计/缓存失效）；`requireAdminConsole` + browser-only + `cloud:read`/`cloud:operate`；`noStore`；`E_CLOUD_PROVIDER`；审计 allowlist + humanize/audit 标签
- [x] B5 迁移 `0065_cloud_resource_ucloud.sql`（cloud 组 + cloud:read/cloud:operate，internal/both 规则、无回填、Down 清理）
- [x] B6 `cli_operations.go` 三条 browser-only + `// hive-cli:ignore` 说明；`hive spec emit` + `cli gen` 生成物更新
- [x] B7 测试：ucloudrpc/cloud 单测；httpapi（providers/instances/缓存/部分地域失败/未配置 503/非 admin 403/机器令牌 403/confirm 门/Action 映射/审计/allowlist）；config 半配置与端点门；迁移 0065 Up/Down；fresh DB `hive_cloud_<epoch>` 跑完后 DROP WITH (FORCE)

## W. 前端（不在本 lane，仅 spec 文本）

- [ ] W1 前端 lane：云资源页 `/cloud` 导航条目（应用组，`cloud:read` 能力门）、五态、实例表 + 生命周期确认对话框

## G. 门禁（三轴）

- [x] G1 门禁轴 A（代码/测试）：`gofmt -l` 空、`go build ./...`、`go vet`；fresh DB 跑 `ucloudrpc`/`cloud`/`httpapi` Cloud 用例并 `DROP DATABASE ... WITH (FORCE)`
- [x] G2 门禁轴 B（契约/生成物）：`hive spec emit` + `spec check` + `spec lint-cli`、`cli gen --check`、`openspec validate feat-cloud-resource-ucloud --strict`、`git diff --check`
- [x] G3 门禁轴 C（线上冒烟）：真实 key **只读** `providers`/`instances`（27 地域、2 台 ULightHost@hk-02、errors=0）；不执行任何生命周期动作；独立复核 VERDICT: MERGE
