import { zValidator } from "@hono/zod-validator";
import { Hono } from "hono";
import { z } from "zod";
import {
  DEFAULT_TOKEN_SCOPES,
  isTokenScope,
  scopesToStatements,
  type TokenScope,
} from "../../auth/tokenScopes.ts";
import {
  listTokensForUser,
  revokeApiKey,
  toTokenDto,
} from "../../domain/tokens.ts";
import { writeAuthEvent } from "../../domain/audit.ts";
import type { AppDeps } from "../deps.ts";
import { ApiError, ErrorCodes } from "../errors.ts";
import { clientIp, engineErrorCode, isTransientDbErrorDeep, userAgentOf } from "../helpers.ts";
import {
  type AppEnv,
  mustChangeGate,
  rateLimitedResponse,
  sessionMiddleware,
  tokenScopeGate,
} from "../middleware.ts";
import { safeText, validationHook } from "../validate.ts";

/** 过期口径：默认 30 天、上限 90 天（spec「expiresInDays ≤ 90（默认 30）」） */
export const DEFAULT_TOKEN_EXPIRES_DAYS = 30;
export const MAX_TOKEN_EXPIRES_DAYS = 90;

const createTokenSchema = z.object({
  name: safeText({
    min: 1,
    max: 64,
    label: "名称",
    requiredMessage: "请输入名称",
    tooLongMessage: "名称过长",
  }),
  /** scope 白名单校验在处理器内做（z 层只做形状/规模限制），非法项 → 400 E_VALIDATION */
  scopes: z.array(z.string().max(64, "scope 过长")).min(1, "scopes 不能为空").max(32, "scopes 过多").optional(),
  expiresInDays: z
    .number()
    .int("过期天数须为整数")
    .min(1, "过期天数至少 1 天")
    .max(MAX_TOKEN_EXPIRES_DAYS, `过期天数最多 ${MAX_TOKEN_EXPIRES_DAYS} 天`)
    .optional(),
});

/** 引擎 createApiKey 返回的注册面（仅取所需；key 明文只在本次响应回显） */
type EngineCreatedApiKey = {
  id: string;
  name?: string | null;
  start?: string | null;
  key: string;
  permissions?: unknown;
  expiresAt?: Date | string | null;
  createdAt?: Date | string;
  lastRequest?: Date | string | null;
};

/** 引擎创建失败映射：已知输入类 → 400；瞬态 DB → 503；其余 500（绝不回显原始 key/请求体） */
function mapCreateTokenError(err: unknown): ApiError {
  const code = engineErrorCode(err);
  if (code === "NAME_REQUIRED" || code === "INVALID_NAME_LENGTH") {
    return new ApiError(400, ErrorCodes.E_VALIDATION, "参数校验失败：令牌名称非法");
  }
  if (code === "EXPIRES_IN_IS_TOO_LARGE" || code === "EXPIRES_IN_IS_TOO_SMALL") {
    return new ApiError(
      400,
      ErrorCodes.E_VALIDATION,
      `参数校验失败：过期天数须在 1–${MAX_TOKEN_EXPIRES_DAYS} 天`,
    );
  }
  if (code === "METADATA_DISABLED" || code === "SERVER_ONLY_PROPERTY") {
    // 本路由从不发送 metadata/服务端专属字段；出现即代码错误（防御性映射，不静默吞）
    console.error("[api] 令牌创建参数契约异常：", code);
    return new ApiError(400, ErrorCodes.E_VALIDATION, "参数校验失败：不支持的字段");
  }
  if (isTransientDbErrorDeep(err)) {
    return new ApiError(503, ErrorCodes.E_UNAVAILABLE, "服务繁忙，请稍后重试");
  }
  console.error("[api] 令牌创建失败（未预期）：", err);
  return new ApiError(500, ErrorCodes.E_INTERNAL, "令牌创建失败，请稍后重试");
}

/**
 * 审计 fail-closed 的清理（design §5.2「create 审计失败 fail-closed（撤销刚建的 key 再返 5xx）」）：
 * 直删刚建的 key（幂等），重试一次；仍失败 → 高声留痕（存在「无审计的可用令牌」，需人工对账）。
 */
async function rollbackCreatedToken(deps: AppDeps, keyId: string, userId: string, cause: unknown): Promise<void> {
  for (let attempt = 1; attempt <= 2; attempt += 1) {
    try {
      await revokeApiKey(deps.pool, { id: keyId, userId });
      console.error("[api] 令牌创建审计失败，已撤销刚建的 key（fail-closed）：", { keyId, cause });
      return;
    } catch (err) {
      console.error(`[api] 令牌创建回滚第 ${attempt} 次失败：`, { keyId, err });
      if (attempt < 2) await new Promise((resolve) => setTimeout(resolve, 50));
    }
  }
  console.error(
    "[api] ！！令牌创建审计失败且回滚失败——存在无审计的可用令牌（最高优先人工对账，keyId）：",
    keyId,
  );
}

/**
 * 个人 API 令牌管理面（change hive-cli §A；design §5.2）。
 *
 * - `POST /api/tokens`：创建——`{name, scopes[]?, expiresInDays?}`；明文 key **仅此一次**回显；
 * - `GET /api/tokens`：本人令牌列表——永不含 key（SELECT 面恒定排除 key 列）；
 * - `DELETE /api/tokens/:id`：按属主吊销——幂等（重复/不存在/非属主均 200 `revoked:false`）。
 *
 * 门禁同款：登录态（cookie 会话或 API 令牌）＋强改密门；限流按用户（tokensManagePerUser 共桶，
 * 未认证 401 不占桶）；写审计 `token.create`/`token.revoke`（meta 无明文，fail-closed）；
 * 全部响应 `Cache-Control: no-store`（响应可含一次性凭据材料，绝不缓存）。
 * scope 门（`tokens:read`/`tokens:write`）仅对令牌凭据生效（v1 最小实现，见 middleware.ts）。
 */
export function createTokenRoutes(deps: AppDeps): Hono<AppEnv> {
  const app = new Hono<AppEnv>();
  const { auth, pool, config } = deps;

  // 全部响应（含错误路径）no-store：POST 响应含一次性明文 key，绝不允许任何缓存存留
  app.use("*", async (c, next) => {
    c.header("Cache-Control", "no-store");
    await next();
  });
  app.use("*", sessionMiddleware(deps));
  app.use("*", mustChangeGate());

  app.post("/", tokenScopeGate("tokens:write"), zValidator("json", createTokenSchema, validationHook), async (c) => {
    const session = c.get("session");
    const user = session.user;
    const ip = clientIp(c, config);
    const userAgent = userAgentOf(c);

    const policy = config.rateLimits.tokensManagePerUser;
    const limited = deps.limiter.check(`tokens:manage:user:${user.id}`, policy);
    if (!limited.allowed) return rateLimitedResponse(c, limited.retryAfterSec);

    const body = c.req.valid("json");
    const invalidScopes = (body.scopes ?? []).filter((scope) => !isTokenScope(scope));
    if (invalidScopes.length > 0) {
      throw new ApiError(
        400,
        ErrorCodes.E_VALIDATION,
        `参数校验失败：scope 不在白名单（${invalidScopes.join(", ")}）`,
      );
    }
    const scopes: TokenScope[] =
      body.scopes && body.scopes.length > 0
        ? [...new Set(body.scopes as TokenScope[])]
        : [...DEFAULT_TOKEN_SCOPES];
    const expiresInDays = body.expiresInDays ?? DEFAULT_TOKEN_EXPIRES_DAYS;
    const name = body.name.trim();

    let created: EngineCreatedApiKey;
    try {
      // 服务端调用（不传 headers）：属主＝显式 userId（路由已鉴权，不接受他人别值）；
      // expiresIn 口径＝秒（@better-auth/api-key 1.7.18 运行期语义，见 auth/index.ts 接线注）
      created = (await auth.api.createApiKey({
        body: {
          userId: user.id,
          name,
          expiresIn: expiresInDays * 86_400,
          permissions: scopesToStatements(scopes),
        },
      })) as EngineCreatedApiKey;
    } catch (err) {
      throw mapCreateTokenError(err);
    }

    const dto = toTokenDto({
      id: created.id,
      name: created.name ?? name,
      start: created.start ?? null,
      permissions: JSON.stringify(scopesToStatements(scopes)),
      expiresAt: created.expiresAt ? new Date(String(created.expiresAt)) : null,
      createdAt: created.createdAt ? new Date(String(created.createdAt)) : new Date(),
      lastRequest: null,
    });

    try {
      // 审计先于响应下发：写不出审计即 fail-closed（撤销 key + 5xx），不留「无审计的可用令牌」
      await writeAuthEvent(pool, {
        type: "token.create",
        userId: user.id,
        ip,
        userAgent,
        meta: {
          tokenId: dto.id,
          name: dto.name,
          scopes: dto.scopes,
          expiresAt: dto.expiresAt,
        },
      });
    } catch (err) {
      await rollbackCreatedToken(deps, dto.id, user.id, err);
      throw new ApiError(500, ErrorCodes.E_INTERNAL, "令牌创建失败，请稍后重试");
    }

    // 明文 key 仅此一次回显；此后任何响应/审计/日志都不再出现
    return c.json({ token: created.key, apiKey: dto }, 201);
  });

  app.get("/", tokenScopeGate("tokens:read"), async (c) => {
    const session = c.get("session");
    const user = session.user;
    const limited = deps.limiter.check(`tokens:manage:user:${user.id}`, config.rateLimits.tokensManagePerUser);
    if (!limited.allowed) return rateLimitedResponse(c, limited.retryAfterSec);
    const rows = await listTokensForUser(pool, user.id);
    const items = rows.map(toTokenDto);
    return c.json({ total: items.length, items });
  });

  app.delete("/:id", tokenScopeGate("tokens:write"), async (c) => {
    const session = c.get("session");
    const user = session.user;
    const ip = clientIp(c, config);
    const userAgent = userAgentOf(c);
    const limited = deps.limiter.check(`tokens:manage:user:${user.id}`, config.rateLimits.tokensManagePerUser);
    if (!limited.allowed) return rateLimitedResponse(c, limited.retryAfterSec);

    const id = c.req.param("id");
    const { revoked, row } = await revokeApiKey(pool, { id, userId: user.id });

    try {
      // 幂等语义下的「吊销事实」审计：未命中（不存在/非属主/已吊销）也留一行（revoked:false），
      // 全过程无明文；丢弃被吊销 key 的任何凭据材料（row 的 SELECT 面本就不含 key 列）。
      await writeAuthEvent(pool, {
        type: "token.revoke",
        userId: user.id,
        ip,
        userAgent,
        meta: { tokenId: id, name: row?.name ?? null, revoked },
      });
    } catch (err) {
      console.error("[api] 令牌吊销审计失败（吊销已生效，可重试）：", err);
      throw new ApiError(500, ErrorCodes.E_INTERNAL, "令牌已吊销但审计写入失败，请重试");
    }

    return c.json({ ok: true, revoked, apiKey: row ? toTokenDto(row) : null });
  });

  return app;
}
