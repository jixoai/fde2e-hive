# Hive 短信服务（标准层 + 阿里云适配器）

## Why

Hive 需要一套自有的短信领域标准：分组（频道）、上游通道、签名、模板、发送记录与计量。
厂商（首个为阿里云）只作为上游适配器，其 RPC 签名、模板方言、错误码差异由适配器吸收；
Hive 不转发 CLI、也不自造跨厂商传输协议，而是用中立的领域模型映射各厂商方言。
同时授权必须可按组（频道）授予不同账号，实现「不同的人管理不同的短信频道」。

## What Changes

1. **标准短信领域层**：`sms_groups`（分组/频道）、`sms_group_members`（viewer/operator/manager
   角色，按组授权）、`sms_channels`（上游适配器实例，密钥 AES-256-GCM 加密落库）、
   `sms_signatures`、`sms_templates`（`{{var}}` 标准方言 + `provider_refs`）、`sms_messages`、
   `sms_message_attempts`、`sms_usage_events`（只记条数与结果，永不记价格）。
2. **阿里云适配器**：`server/internal/sms` 提供 `Provider` 接口与 Aliyun 实现（RPC HMAC-SHA1
   签名、SendSms、QuerySendDetails 状态查询、QuerySmsSignList 凭据自检），以及标准模板方言
   校验/渲染与国际/国内号码归一。
3. **HTTP API + 权限**：`/api/sms/*` 覆盖分组、成员、通道（含测试）、签名、模板、发送
   （幂等 requestId）、消息列表/详情/状态同步与用量汇总；能力 `sms:read|send|write|admin`
   与分组成员角色共同决定访问（admin 直通）；`/api/auth/me` 为分组成员派生 `sms:*` 能力
   以便导航与能力门一致；新增令牌 scope `sms:read|sms:send|sms:write`。
4. **CLI 全量平价**：`hive sms groups|members|channels|signatures|templates|send|messages|usage`
   与 OpenAPI `x-hive-*` / 生成命令表一致。
5. **控制台**：`/sms` 短信管理页（分组/频道/模板/签名/发送/记录/用量/成员）与导航、能力目录、
   错误/加载/空/无权限态。

## Non-goals

- 不把价格/账单写进 schema（只做客观计量）。
- 不代理厂商控制台的全部能力（如资质申请、模板提交审核由厂商控制台完成，Hive 记录映射）。
- 不新增国际厂商适配器（接口已预留，首个实现仅阿里云）。
