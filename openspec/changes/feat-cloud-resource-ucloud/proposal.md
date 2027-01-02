# Proposal: feat-cloud-resource-ucloud —— 云资源（UCloud V1）只读盘点 + 非破坏性生命周期

## Why

控制台需要统一查看多云主机的只读盘点，并在管理员确认后执行最小生命周期动作。V1 先落 UCloud：
账号实测 27 个地域、2 台 ULightHost（hk / hk-02，均 Running）、UHost 0；`GetRegion` 返回 34 条
（去重 27 个地域，`Regions` 字段；旧形态兼容 `RegionSet`）。UDNS 是 VPC 私有 DNS，不在 V1。

## What Changes

1. **新建 `server/internal/ucloudrpc`**：固定端点 `https://api.ucloud.cn`（生产拒绝覆盖，防 SSRF）、
   30s 超时、不跟随重定向、1MiB 响应上限、V1 Action 白名单（只读 `GetRegion`/`DescribeULHostInstance`/
   `DescribeUHostInstance` + 生命周期 `Start|Stop|RebootULHostInstance`/`Start|Stop|RebootUHostInstance`；
   破坏性操作不入选、调用前拒绝）。签名＝参数按名升序拼 `key+value`（`PublicKey` 本身参与），末尾接
   Secret，SHA1 hex；bool `true/false`，浮点去 `.0`。`RetCode` 归一为 `retcode_<n>` 稳定码并给固定
   中文文案，绝不回显上游 `Message`；只对幂等 `Describe*`/`GetRegion` 做最多 2 次退避重试（429/5xx/网络），
   生命周期写不重试。请求/响应/日志不含密钥。
2. **新建 `server/internal/cloud`**：provider-neutral `Provider` 接口（`ID/Name/Configured/Regions/
   ListInstances/Act`）与 `UCloudProvider` 实现；跨地域有界并发（默认 5）+ 单地域失败汇总 `errors[]`
   不拖垮整体；响应结构兼容数组/对象两种形态；统一 `Instance` DTO；`Aggregate` 去重/排序/补齐空 IP 数组。
3. **配置**：`server/internal/config` 新增 `UCloud` 配置（`UCLOUD_ACCESS_KEY_ID`/`UCLOUD_ACCESS_KEY_SECRET`
   成对——都缺＝未配置，页面显示配置指引；只配一半启动报错；可选 `UCLOUD_PROJECT_ID`/`UCLOUD_REGIONS`；
   `UCLOUD_API_BASE_URL` 仅 development 允许、生产拒绝以保持固定端点）；`server/cmd/hive` 接线。
4. **HTTP API（Huma，管理端；仅管理员浏览器会话 + 模块能力）**：
   - `GET /api/cloud/providers` → `{providers:[{id:"ucloud",name:"UCloud",configured,regions}]}`（`cloud:read`）。
   - `GET /api/cloud/instances?provider=ucloud&refresh=1` → `{items:[...],scannedRegions,errors:[{region,code}]}`；
     服务端 60s 内存缓存（`refresh=1` 绕过，动作成功后失效）；`errors[].code` 为稳定码，绝不泄漏上游 `Message`。
   - `POST /api/cloud/instances/{kind}/{id}/actions` `{provider,region,action,confirm}` → `{ok:true,action}`；
     `action ∈ start|stop|reboot`，无 `confirm:true` 返回 400 `E_VALIDATION`；写审计
     `cloud.instance.start|stop|reboot`（meta：provider/kind/region/instanceId/action，失败的 `result=failed`
     + 稳定 `reason`），加入 `security_audit.go` 读侧 allowlist。
   - 权限：`requireAdminConsole` + `cloud:read`（盘点）/`cloud:operate`（动作，蕴含 `cloud:read`）；
     机器凭据（PAT、CLI token、URL token）一律 403；`cli_operations.go` 标 browser-only `hive-cli:ignore`
     说明（交互式云操作不入 CLI）；全部响应 `no-store`；错误码用 `apierr`（新增 `E_CLOUD_PROVIDER`）。
   - 迁移 `0065_cloud_resource_ucloud.sql`：新增 `cloud` 能力组（云资源，sort 18）与 `cloud:read`
     （read/internal）、`cloud:operate`（write/internal）两项定义；不做默认 grant 回填（admin 直通）。
5. **OpenSpec**：新 capability `cloud-resource`；`nav-capability`/`console-ux` 仅写 spec delta 文本
   （云资源导航条目与 `/cloud` 控制台页落点、五态与权限门），**不改 apps/web 前端代码**（前端 lane 负责）。
6. **测试**：签名官方向量；`ucloudrpc` httptest 签名参数/`RetCode` 映射/超时/重定向/大小上限/重试；
   provider fake 响应（数组/对象）聚合与单地域失败；Action 名映射与 confirm 门；httpapi 权限（非 admin 403、
   机器令牌 403）、审计 allowlist、配置半配置；迁移 0065 Up/Down；fresh DB 验证后 DROP。

## Impact

- 新增：`server/internal/ucloudrpc/*`、`server/internal/cloud/*`、`server/internal/httpapi/cloud.go`（+测试）、
  `server/db/migrations/0065_cloud_resource_ucloud.sql`。
- 修改：`server/internal/config/config.go`（+测试）、`server/cmd/hive/main.go`、`server/internal/httpapi/server.go`、
  `nav_capability.go`、`security_audit.go`、`cli_operations.go`、`apierr/apierr.go`、`audit/audit.go`、
  `humanize/humanize.go`、`testfixture/scopes.go`、`accounts_test.go`（目录计数 19 组/50 项）、生成物
  `server/api/openapi.json` 与 `cli/internal/cmd/operations_generated.go`。
- 安全边界：UCloud 密钥只经环境注入、不入库/不落日志/不回显；实例 ID 与公网 IP 仅回管理员页面，审计与日志不含公网 IP；
  V1 不提供 create/delete/reinstall/reset/Resize/EIP/防火墙写。
