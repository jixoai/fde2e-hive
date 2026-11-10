# 任务

> 目标：H1/H2 两项复核加固落地＋规格归层＋测试补齐；分支 `fix/auth-worker-hardening`。

## 1. 实现

- [x] 1.1 `apps/api/src/http/routes/authWorker.ts`：introspect 凭据改请求体
      `{"cookie": …}`（JSON 解析 + 形状/长度校验 → 400 `E_VALIDATION`；空体/非 JSON 同）。
- [x] 1.2 同文件：验签路径改原始 request-target（`new URL(c.req.url)` 的 `pathname+search`，
      不解码）；注释记录复核实证出处（H1/H2）。
- [x] 1.3 文档注释同步（路由头注：body 承载凭据、原始路径验签、400 语义）。

## 2. 规格

- [x] 2.1 `openspec/specs/auth-worker/spec.md` 经本 change 的 MODIFIED 增量更新：
      会话核验接口（body 承载凭据＋400 语义＋绑定场景）、服务签名鉴权（原始路径＋编码变体
      场景）、健康探针（405 归 vhost 层措辞）。
- [x] 2.2 `openspec validate fix-auth-worker-signature-binding --strict` 通过；归档。

## 3. 测试（真 PG，隔离库）

- [x] 3.1 既有 15 例适配 body 契约（请求体与签名同源构造；哨兵断言不含明文）。
- [x] 3.2 新增：签名-凭据绑定（user1 签头 + user2 体 → 401 `E_SERVICE_AUTH`）。
- [x] 3.3 新增：%-编码变体 `/v1/%69ntrospect` 不得以 `/v1/introspect` 签名通过（≠200）。
- [x] 3.4 新增：请求体缺 `cookie` 字段 → 400 `E_VALIDATION`；非 JSON（空体）→ 400。
- [x] 3.5 新增：`/v1/healthz` DB 不可达 → 503 `{ok:false}`（fake pool 注入）。
- [x] 3.6 全仓回归：api 套件全绿（143 例）＋`pnpm lint` 0 告警＋`pnpm -r typecheck`。

## 4. 收口

- [x] 4.1 提交推送 `fix/auth-worker-hardening`，ff 合入 main（线性无 merge）。
- [x] 4.2 生产部署随下一次 api 镜像重建（与 S6c TURN 自助批合并执行）；
      部署后 curl 验收：vhost 正签 introspect（body 携 cookie）200、篡改体/编码路径 401。
- [x] 4.3 主仓指针跟进 ＋ 交付报告登记（加固段）。
