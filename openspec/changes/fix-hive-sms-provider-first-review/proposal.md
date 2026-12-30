# Proposal: fix-hive-sms-provider-first-review

## Why

Owner 2026-12-30（生产验证后）：

1. **审核归阿里云**：后台配置模板不需要再在 Hive 做第二道「审核通过」；权限就是「配置模板（sms:write）」+「发送（sms:send）」，模板直接提交阿里云审核。
2. **列表来自阿里云**：绑定阿里云通道后应能同步拉取阿里云模板/签名列表（QuerySmsTemplateList / QuerySmsSignList），本地 = 阿里云 + 本地草稿箱。
3. **不要平行 Role 系统**：权限是独立能力（`sms:read/send/write/admin`），不存在按组角色阶梯（viewer/operator/manager）；分组成员角色是 12-28 首版多搞的一套，删除，按能力授权即可。

## What Changes

1. **删除本地模板审核**：删除 `POST /api/sms/templates/{id}/approve`、`Store.ApproveTemplate`、CLI `hive sms templates approve`、Web「审核通过」对话框/按钮；签名 `PUT /api/sms/signatures/{id}` 不再接受 `status`（签名状态只来自阿里云 sync/拉取）。
2. **删除短信分组角色系统**：删除 `sms_group_members` 表与 `sms members` 接口/CLI/Web 成员 tab/我的角色/`myRole`；短信访问只按能力：`sms:read`（查看）/ `sms:send`（发送、消息状态同步）/ `sms:write`（配置模板/签名、提交阿里云审核、从阿里云同步）/ `sms:admin`（分组、通道管理、RAM 账户选项）。`/api/auth/me` 不再由成员角色派生 sms 能力，只保留显式 grant 的蕴含（`sms:admin` 蕴含 write/send/read；`sms:write`、`sms:send` 蕴含 read）。
3. **阿里云列表拉取同步**：`sms.Provider` 增加 `ListTemplates`/`ListSignatures`（`QuerySmsTemplateList`/`QuerySmsSignList` 翻页全量）；新增 `POST /api/sms/groups/{groupId}/templates/sync-remote` 与 `/signatures/sync-remote`：按 `TemplateCode`/`SignName` 对账——本地已登记则按阿里云状态更新（含 `approved`/`rejected`/`disabled`/`submitted`），未登记则自动导入为本地记录（带 providerRefs/templateCode/signName 与审核状态）；本地草稿（`draft`，未提交）保留；接口返回新增/更新/跳过明细并写审计 `sms.template.sync_remote` / `sms.signature.sync_remote`。CLI 增加 `hive sms templates sync-remote --group <id>`、`hive sms signatures sync-remote --group <id>`。
4. **迁移 0052**：删除 `sms_group_members` 表（Down 重建原表与约束/索引；Down 数据无法恢复成员行，仅重建结构）。
5. **Web `/sms`**：删「审核通过」与「标记通过」；模板/签名 tab 顶部加「从阿里云同步」；行内按状态给「提交审核」（draft/rejected）与「同步状态」（submitted/approved/rejected/disabled）；成员 tab 与「我的角色」删除；权限门改 `can("sms:write")`/`can("sms:send")`/`can("sms:admin")`。
6. **设计稿/规格/OpenAPI/CLI 生成表/测试**：`design/hive-cloud/sms.html` 删审核通过/标记通过/成员/角色，加「从阿里云同步」与同步状态；`openspec/specs/sms-service/spec.md` 修改相应 Requirement；OpenAPI re-emit、CLI 生成表重生成；HTTP/CLI/Web 测试同步更新（含阿里云列表拉取对账、自动导入、草稿保留、删除 approve/成员角色后的 404/405 断言）。

## Impact

- 数据库：迁移 `0052_sms_drop_group_members.sql`（删表；Down 重建）。
- 服务端：`server/internal/sms/{store,provider,aliyun,provider_actions_test}.go`、`server/internal/httpapi/sms.go`、`cli_operations.go`、`auth.go`（删成员角色派生）、OpenAPI。
- CLI：`cli/internal/cmd/sms.go`、`operations_generated.go`、测试。
- Web：`apps/web/src/routes/sms-page.tsx`、`lib/sms-api.ts`、`lib/sms-hooks.ts`、测试、`design/hive-cloud/sms.html` 与截图。

## Non-Goals

- 不代管阿里云资质申请；不做跨厂商适配；不删除已有已发送记录。
- 不做「阿里云有而本地没有的删除同步」（只增/改，不自动删本地）。
