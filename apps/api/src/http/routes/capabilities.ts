import { Hono } from "hono";
import { getAccountById } from "../../domain/accounts.ts";
import { listEffectiveCapabilities } from "../../domain/capabilities.ts";
import type { AppDeps } from "../deps.ts";
import { type AppEnv, mustChangeGate, sessionMiddleware, tokenScopeGate } from "../middleware.ts";

/**
 * 有效能力集（change hive-cli tasks A6 薄路由）：`GET /api/capabilities`。
 *
 * 与 `GET /api/auth/me` 的 capabilities 字段同源（`listEffectiveCapabilities`：子账号＝父∪自身、
 * 自身同名覆盖），但独立成端点供 `hive capabilities list` 生成命令使用——语义单一、响应只含能力面。
 * 登录态（cookie 会话或 API 令牌）＋强改密门；令牌凭据需 `account:read`。
 */
export function createCapabilityRoutes(deps: AppDeps): Hono<AppEnv> {
  const app = new Hono<AppEnv>();
  const { pool } = deps;

  app.use("*", sessionMiddleware(deps));
  app.use("*", mustChangeGate());

  app.get("/", tokenScopeGate("account:read"), async (c) => {
    const sessionUser = c.get("session").user;
    // 权威读账号行（kind/parentAccountId 以库内为准；会话快照只作兜底）
    const account = await getAccountById(pool, sessionUser.id);
    const items = await listEffectiveCapabilities(pool, {
      userId: sessionUser.id,
      kind: account?.kind ?? sessionUser.kind,
      parentAccountId: account?.parentAccountId ?? sessionUser.parentAccountId,
    });
    return c.json({ total: items.length, items });
  });

  return app;
}
