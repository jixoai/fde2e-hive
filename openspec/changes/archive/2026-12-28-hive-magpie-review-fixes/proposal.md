# hive-magpie-review-fixes

## Why

独立复核 hive-magpie-service 后确认 5 个 P1 与 2 个 P2：清空 Web Key 违反 `web_key_sealed NOT NULL`、
修改密码/重置密码/封禁未吊销 chat 站点 Bearer 会话、首个服务在 UI 默认不设为默认导致 chat 首次绑定 503、
首次绑定在 Magpie 并发调用失败后留下孤儿 Key、绑定/余额更新在 DB 提交失败时与 Magpie 状态漂移、
新增 Key 按名称回退匹配可能绑定同名的旧 Key、以及 `chat-runtime-config` 使用错误的 browser-only 理由。

## What Changes

1. **服务管理**：`clearWebKey` 写入空 bytea（保留 `NOT NULL` 约束语义）；首个服务无论请求是否传
   `isDefault:false` 都自动成为默认；UI 在列表为空时把「设为默认服务」默认打开。
2. **账号凭据生命周期**：新增 `RevokeChatSessionsByAccount`；修改密码、邮箱重置密码、管理员重置初始密码、
   封禁账号在同一事务内吊销该账号全部 `chat_sessions`（封禁后解封不会复活旧 chat 令牌）；审计 meta 记录
   `revokedChatSessions`。
3. **绑定与网关一致性**：首次绑定创建的 Magpie Key 在并发/上限/落库/审计/提交任一步失败时移除；
   管理员调整绑定在第二次 Magpie 调用或 DB 事务失败时回滚到先前 concurrency 与 cost 上限；
   批量余额分发在 DB 事务失败时按每个成功项恢复原 cost 上限。
4. **Magpie 客户端**：`AddCallerKey` 只按掩码匹配新 Key（不再按名称回退），避免同名旧 Key 被误绑。
5. **chat 响应与投影**：`balanceCents`/`concurrency` 总是出现在响应 JSON（$0 明确返回 0）；
   `chat-runtime-config` 使用独立的 browser-only 理由（登录者运行时配置面，不同于匿名 public-config）。

## Non-goals

- 不改动已上线接口的路径、鉴权模型或数据结构；不新增迁移（仅新增 sqlc 查询）。
