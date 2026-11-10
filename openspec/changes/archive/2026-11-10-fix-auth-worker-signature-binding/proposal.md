# fix-auth-worker-signature-binding — 提案

## 背景

`auth.worker` 面（change `feat-auth-worker-introspect`，已上线）经独立对抗复核（8.5/10 SHIP）
指出两条应在**尚无下游消费者**时立刻收口的加固项：

- **H1 签名不绑定凭据**：被核验会话凭据原走独立 `Cookie` 头，签名只覆盖 method/path/body
  hash → 同一对 `x-hive-ts`/`x-hive-sign` 在 ±300s 窗口内可对**任意** Cookie 复用
  （复核实证：user1 的签头配 user2 的 cookie 同样 200）。叠加 `SERVICE_SECRET` 在
  api/site/webrtc 三服务共享，一份被截获的签头＝5 分钟核验 oracle。
- **H2 路径规范化错位**：验签取 Hono 解码后路径（`c.req.path`）而非原始 request-target
  → `POST /v1/%69ntrospect` 用 `/v1/introspect` 的签名可过（复核实证 200；nginx 原样透传
  %-编码，边缘可达）。同端点、仍需有效签名，非绕过，但签名可校验未签过的拼写。

配套小项：健康探针的「非 GET/HEAD → 405」实际由 vhost 层承担（应用层直连为 404 语义），
规格措辞归层；补 healthz DB-down 分支与加固回归单测。

## 变更内容

1. **凭据进 body**：`POST /v1/introspect` 请求体改为 `{"cookie":"<原始 Cookie 头值>"}`；
   签名覆盖 body hash → 签名与凭据天然绑定（不改共享签名规范本身，其余消费方零影响）。
   请求体非 JSON / 缺 `cookie` / 长度非法（空或 >16 KiB）→ 400 `E_VALIDATION`；
   会话无效语义不变（401 `E_INVALID_SESSION`）。
2. **原始路径验签**：`PATH_WITH_QUERY` 取 `new URL(c.req.url)` 的 `pathname+search`
   （保留 %-编码、不做解码）。
3. **规格归层**：健康探针 405 明确「由 vhost 层承担；应用层直连 404 语义等价拒绝」。
4. **测试**：改写既有 15 例适配 body 契约；新增 4 例——签名-凭据绑定（user1 签头配
   user2 体 → 401）、%-编码变体不得通过、请求体缺字段/非 JSON → 400、healthz DB-down →
   503 `{ok:false}`。

## 非目标

- 不改共享服务签名规范（`packages/shared/service-auth.ts`；site/tunnel 消费方零改动）；
- 不引入 nonce/重放缓存（签名-凭据绑定后，签头仅对同一凭据、同一体有效，可重放面收敛为
  「同凭据同请求」——无升级副作用）；
- 不为 healthz 加限流/缓存（登记为非阻塞观察项，见最终交付报告）。

## 影响

- 兼容性：`/v1/introspect` 为新面（无下游消费者），契约切换零破坏；
- 迁移/部署：无迁移、无新端口/容器/env；随下次 api 镜像重建生效；
- 安全面：消除 H1/H2 两项复核发现；凭据明文进 body 不改变落盘/日志面
  （body 不写日志、不外泄，测试以哨兵断言）。
