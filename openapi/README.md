# OpenAPI 产出（committed 构建物）

`hive.openapi.json` 是 **FDE2E Hive API 的机器可读接口文档**，由操作目录
（`apps/api/src/spec/operations.ts`）派生的 **committed 产物——禁手改**：要改它，先改目录，
再重生成（见下「更新流程」）。

## 来源与链路

```
apps/api/src/spec/operations.ts（单一信源：人工登记、zod 构造即验）
        │  scripts/emit-openapi.ts（pnpm spec:emit）
        ▼
openapi/hive.openapi.json（本目录；committed）
        │  apps/cli 生成器
        ▼
apps/cli/src/commands/_generated/（CLI 命令树；禁手改，随目录再生成）
```

- OpenAPI **3.1**（JSON Schema 2020-12 方言）；`servers` 指向 `https://hive.fde2e.com`。
- path 为 Hono 风格路径转 OpenAPI 形态：`:id` → `{id}`（目录与路由按 Hono 原样比对）。
- 每条操作携带扩展键（CLI 生成器消费契约）：
  - `x-hive-audience`：`public`（免会话）/ `user`（账号会话）/ `admin`（admin 角色）/
    `internal`（运维/服务面，**不下发** CLI 用户命令树）；
  - `x-hive-name`：命令叶名（`tags` 为组路径，首段即根命令）；
  - `x-hive-scopes`：令牌 scope 名单（当前为空位，随 API 令牌 change 填充）；
  - `x-hive-destructive`（仅真时出现）：破坏性操作标记（释放/吊销/封禁/重置密码/删除），
    CLI 生成器据此注入 `--force/-f` 确认；
  - 错误响应上的 `x-hive-error-codes`：该状态可返回的错误码数组（引用
    `apps/api/src/http/errors.ts` 的 `ErrorCodes` 枚举，单一信源）。
- `--audience` 过滤（`node scripts/emit-openapi.ts --audience public,user`）可导出子集；
  过滤产物带 `x-hive-audience-filter` 标注，committed 主产物为全量（无该键）。

## 更新流程（改路由的人必读）

1. 在 `apps/api/src/spec/operations.ts` 增/改操作——以现状路由为准**逐字登记**
   （method/path/参数/错误码；完整性门会按字节比对 method+path）；
2. `pnpm spec:emit` 重生成 `openapi/hive.openapi.json`，随代码一并提交；
3. `pnpm spec:check` 双门与代码同批验证：
   - **漂移门**：重跑 emit 与 committed 产物零 diff（有 diff 打印差异摘要并退出 1）；
   - **完整性门**：目录 method+path 集合 == `createApp()` 实际注册路由集合
     （运行时装配真实 Hono app 读取 `app.routes`；两侧任一多出即红并打印差异清单）；
4. `pnpm spec:test`（node --test）：目录自校验负例（重复 operationId/路径冲突/坏形状）、
   emit 幂等（连跑两次字节一致）、完整性门正/负例（注入假操作/假路由即红）。

CI 在流水线上跑 `pnpm spec:check` ＋ `pnpm spec:test`：任一漂移/缺失即红。

## 为什么先人工目录

现有路由混合会话中间件、服务令牌、Origin 门与非 zod 校验路径（见 change `hive-cli`
design §8「hive API 规格化最小方案」）：一次性从真实路由派生 OpenAPI 风险高。阶段一
人工目录先行、完整性门防漏；阶段二再迁移到从真实路由派生（目录降级为
audience/scope/命名覆盖层），生成管线与两道门不变。

## 与 CLI 生成的关系

`apps/cli` 只消费本 JSON：path 末段参数 → 位置参数、其余 path 参数 → 必填 `--flag`、
query/body 字段 → flags；`audience=internal` 的操作不下发命令树；`hive schema <command>`
直出该操作 schema。目录改动 → 重生成本 JSON → 重生成 CLI `_generated/`，三者由 CI
漂移门串成一条链（`operations.ts` → `hive.openapi.json` → `_generated/`）。
