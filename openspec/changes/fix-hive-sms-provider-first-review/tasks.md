# Tasks: fix-hive-sms-provider-first-review

## 1. 服务端领域层（server/internal/sms）

- [ ] 1.1 `provider.go`：`Provider` 增加 `ListTemplates(ctx, cfg) ([]TemplateListing, error)` 与 `ListSignatures(ctx, cfg) ([]SignatureListing, error)`；定义中性结构（`TemplateCode/TemplateName/Content/Category/Status/RelatedSignName`、`SignName/Status`），不携带上游拒绝原文。
- [ ] 1.2 `aliyun.go`：实现 `ListTemplates`（`QuerySmsTemplateList` 翻页，PageIndex/PageSize≤50，`SmsTemplateList[]`、`AuditStatus` 枚举→neutral、`OuterTemplateType` 映射 category：0=otp/1=notification/2=marketing/3=国际跳过或 notification；容错 `TemplateType` 0/1/2/6）、`ListSignatures`（`QuerySmsSignList` 翻页，`SmsSignList[]`+`AuditStatus`）；解析失败/未知状态按跳过或 invalid_response 处理；分页上限保护（如最多 100 页）。
- [ ] 1.3 `store.go`：删除 `ListMembers`/`SetMember`/`RemoveMember`/`MemberRoles`/`MemberRoleRank`/`Member` 与 `MemberCount`（groupSelect 去 member_count、`ListGroups(accountID)` 不再 join sms_group_members）；删除 `ApproveTemplate`；`UpdateSignature` 不再接受 `Status`（SignaturePatch 去 Status；API 层 `status` 字段删除）；新增 `UpsertTemplateFromProvider`/`UpsertSignatureFromProvider`（或统一 `SyncRemoteTemplates/SyncRemoteSignatures`）在事务内按 code/name 对账：已存在更新状态（不改本地 content/name? 对账规则见 spec），不存在创建为本地记录（带 providerRefs、status；草稿 `draft` 行被同名/同 code 匹配时按阿里云为准并记录 updated）。
- [ ] 1.4 `store.go`：`MarkTemplateSubmitted`/`MarkSignatureSubmitted` 保留（草稿提交阿里云后 submitted）；`ApplyTemplateSyncStatus`/`ApplySignatureSyncStatus` 保留（单条 sync）；`ApproveTemplate` 删除后 `sms.go` 中 approve handler 删除。
- [ ] 1.5 测试：`provider_actions_test.go` 覆盖列表两个 action；`sms_test.go`/`store_validation_test.go` 去掉成员角色/approve 相关用例，补列表解析与状态映射（AUDIT_STATE_INIT/PASS/NOT_PASS/SATE_CANCEL → submitted/approved/rejected/disabled；未知→跳过）。

## 2. 服务端 HTTP（server/internal/httpapi/sms.go + auth.go）

- [ ] 2.1 删除 `sms-templates-approve` 操作与 `smsTemplateApprove` handler、`smsTemplateApproveInput`、`ApproveTemplate` 引用；`sms-templates-update` 描述去掉「需重新审核」改为「发布新草稿，需重新提交阿里云审核」。
- [ ] 2.2 删除成员相关操作 `sms-members-list/set/remove` 与 handlers/inputs、`smsGroupDTO.MyRole`/`canSend/canWrite/canManage` 改为按全局能力（`smsAccess` 改为纯 capability 判定：`canRead`=sms:read 或 admin；`canSend`=sms:send 或 admin；`canWriteContent`=sms:write 或 admin；`canManageGroup`=sms:admin 或 admin）；`accessibleGroupIDs` 不再按 roles（无 sms:read 且无 admin → 无访问；仅 sms:* 能力即有全部组或按现有语义：有任一 sms 能力即可访问全部组）。
- [ ] 2.3 `sms-signatures-update` 删除 `status` 字段（body 仅 name/notes）；`UpdateSignature` 调用无 Status；`sms-signature` DTO 不删（保留 status 输出）。`sms-group` DTO 删除 `myRole`（及我检查 can* 字段是 DTO 常量/动态？按实现改）。`sms-group-update` 不变。
- [ ] 2.4 新增 `POST /api/sms/groups/{groupId}/templates/sync-remote`（`sms-templates-sync-remote`）与 `POST /api/sms/groups/{groupId}/signatures/sync-remote`（`sms-signatures-sync-remote`）：`sms:write` 或 admin；用 `smsGroupActiveProvider`；调 `ListTemplates`/`ListSignatures` 翻页全量；事务对账写入（`imported`/`updated`/`unchanged`/`skipped` 计数与明细列表 ≤ 可回显安全字段（templateCode/name/status/action，不含 reject 原文））；写审计 `sms.template.sync_remote`/`sms.signature.sync_remote`（meta 含 counts，无敏感）；`Cache-Control: no-store`；上游失败 502 `E_SMS_PROVIDER`；分组停用/无通道 409。
- [ ] 2.5 `auth.go`：删除 `appendSMSGroupCapabilities`（成员角色派生）及调用；保留 `appendImpliedSMSCapabilities`（`sms:admin`⇒write/send/read，`sms:write`/`sms:send`⇒read；注意 `sms:write` 不蕴含 send，既有口径）。
- [ ] 2.6 测试：`sms_http_test.go` 更新（去掉成员/approve 用例或改为断言 404/405）；`sms_application_http_test.go` 更新（用 admin 或 sms:write 直接建/提交，不再走 approveSignature 标记；新增 sync-remote 测试：假阿里云 QuerySmsTemplateList/QuerySmsSignList 分页、状态映射、自动导入未登记、已登记对账、草稿保留本地、幂等 unchanged、审计无敏感、权限门）。

## 3. 迁移

- [ ] 3.1 `server/db/migrations/0052_sms_drop_group_members.sql`：Up `DROP TABLE IF EXISTS sms_group_members;`；Down 重建 0034 原表结构 + 索引 + 约束（无数据）。测试 `migration_sms_*_test.go` 或既有迁移测试里验证 Up/Down（放入 db 包或 pay TestMigrationUpDownUp 的兼容——检查是否有依赖 0051 之后编号的测试）。

## 4. CLI / 契约

- [ ] 4.1 `cli/internal/cmd/sms.go`：删除 `sms members` 命令组；删除 `sms templates approve`；`sms signatures update` 去 `--status`；新增 `sms templates sync-remote --group <groupId>` 与 `sms signatures sync-remote --group <groupId>`；表格输出计数/明细；`sms templates submit`/`signatures submit` 保留。
- [ ] 4.2 `server/internal/httpapi/cli_operations.go` 删除 4 个 sms-members 与 approve 的映射、新增 2 个 sync-remote 映射；`server/api/openapi.json` re-emit；`cd cli && go run . gen`（重新生成 operations_generated.go）；`spec check`/`gen --check`/`spec lint-cli` 绿。
- [ ] 4.3 `cli/internal/cmd/sms_test.go` 更新（members 删除、approve 删除、sync-remote 新增）。

## 5. Web / 设计稿

- [ ] 5.1 `lib/sms-api.ts`：去 `setMember`/`listMembers`/`removeMember`、`approveTemplate`、`SmsGroup.myRole/canSend/canWrite/canManage`（或改由能力门派生）；`updateSignature` 去 status；新增 `syncRemoteTemplates(groupId)`/`syncRemoteSignatures(groupId)`。
- [ ] 5.2 `lib/sms-hooks.ts`：删成员 hooks/approve hook；加 sync-remote hooks；签名 update hook 改 body。
- [ ] 5.3 `routes/sms-page.tsx`：删 `ApproveTemplateDialog`/「审核通过」/「标记通过」/`MemberPanel`/成员 tab/「我的角色」/`roleLabel`/`MemberCreateDialog`；`group.canWrite` → `can("sms:write")`（或 canWrite derived），canSend → `can("sms:send")`，canManage → `can("sms:admin")`；模板/签名 tab 顶部「从阿里云同步」按钮（写权限）与行内「提交审核」（draft/rejected）、「同步状态」（submitted/approved/rejected/disabled），toast 显示同步结果计数；记录/发送/通道等沿用能力门。
- [ ] 5.4 `routes/sms-page.test.tsx` 更新：删 approve/member 断言；列表「从阿里云同步」与 submit/sync 按钮测试；权限门用能力集断言；保留既有五态/统计卡/用量等测试。
- [ ] 5.5 `design/hive-cloud/sms.html`：模板/签名 tab 删「审核通过」「标记通过」与成员/角色展示；加「从阿里云同步」、行内「提交审核」「同步状态」；状态徽章保留；截图重拍 + `README.md`/`brief.md` 同步；`tools/screenshot-sms.mjs` 与 fixture 校验更新；`verify-sms-design-fixtures.mjs` 仍通过或同步。

## 6. 规格 / 归档 / 复核

- [ ] 6.1 `openspec/specs/sms-service/spec.md` 修改：分组与按组授权 → 分组与能力授权（删成员角色）；模板标准方言与厂商映射（删本地审批门、仅 approved 可发送 → 阿里云审核通过（approved）+templateCode 可发送；`ApproveTemplate` 删除）；签名与模板上游申请及审核状态同步（加 sync-remote 列表拉取与自动导入规则；签名状态不接受本地手工写）；CLI 与控制台平价（members 删除、sync-remote 新增）；`cli-parity`/`console-ux`/`README`/`docs/cli-parity.md` 同步。
- [ ] 6.2 `openspec validate fix-hive-sms-provider-first-review --strict` 通过；归档到 `openspec/changes/archive/2026-12-30-fix-hive-sms-provider-first-review/` 并同步主 spec。
- [ ] 6.3 独立子代理复核 MERGE；门禁：server `go test ./...`（受影响包）、`go vet`、`spec check`、`gen --check`、CLI 测试、web tests/typecheck/lint、openspec strict。
