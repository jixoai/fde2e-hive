import { createHash, timingSafeEqual } from "node:crypto";
import { Hono, type Context } from "hono";
import { z } from "zod";
import { CLI_TOKEN_SCOPES, scopesToStatements, type TokenScope } from "../../auth/tokenScopes.ts";
import { getAccountById } from "../../domain/accounts.ts";
import { writeAuthEvent } from "../../domain/audit.ts";
import {
  consumeCliAuthCode,
  createCliAuthCode,
  deleteCliAuthCode,
  findActiveCliAuthCode,
  hashCliAuthCode,
  pruneCliAuthCodes,
} from "../../domain/cliAuth.ts";
import { revokeApiKey, toTokenDto } from "../../domain/tokens.ts";
import type { AppDeps } from "../deps.ts";
import { ApiError, ErrorCodes } from "../errors.ts";
import {
  clientIp,
  engineErrorCode,
  isTransientDbErrorDeep,
  type SessionBundle,
  type SessionUser,
  userAgentOf,
} from "../helpers.ts";
import {
  type AppEnv,
  isSessionBanned,
  rateLimitedResponse,
} from "../middleware.ts";
import { safeText } from "../validate.ts";

/**
 * CLI 浏览器授权（change hive-cli design §5.3 路径 A；tasks A6 先决件）。
 *
 * 只有**一个** HTTP 操作 `POST /api/cli/token`，两种模式（body 判型）：
 * - **issue（会话）**：网页面 `/cli/authorize` 批准后调用——必须携带登录 cookie 会话；
 *   校验回跳地址必为回环（`http://127.0.0.1:<port>` / `http://localhost:<port>`，防开放重定向），
 *   生成一次性 code（明文仅本次响应回显、库内只存 sha256）并原样回显 state；
 *   `decision:"deny"` 则返回 `error:"access_denied"`（同一端点保证回跳地址校验单一信源）。
 * - **exchange（公开）**：CLI 回环端拿到 code 后调用——`{code, codeVerifier}` 校验 PKCE S256，
 *   原子消费 code（重放 401），此刻才创建 scoped API 令牌（name=`cli-<device>`，
 *   scope=`CLI_TOKEN_SCOPES` 固定集合），明文 token 仅本次响应回显。
 *
 * 单一操作的理由（tasks 口径「操作数 43」）：issue 与 exchange 共享同一路径/契约文档，
 * 两模式鉴权面互不混淆（issue 只认 cookie 会话且拒绝 API 令牌；exchange 不需要会话）。
 *
 * 安全纪律：全部响应 `Cache-Control: no-store`；审计只记元数据（无 code/token 明文）；
 * 限流分桶（issue 按用户、exchange 按 IP）；审计 fail-closed（写不出审计即撤销刚签发材料）。
 */

/** 授权码 TTL：CLI 等待默认 120s，5 分钟给浏览器往返留足余量 */
export const CLI_AUTH_CODE_TTL_MS = 5 * 60_000;
/** CLI 令牌有效期（design：默认 30 天，与个人令牌缺省一致） */
export const CLI_TOKEN_EXPIRES_DAYS = 30;
/** 授权的 scope 固定集合（服务端决定，客户端不可指定） */
export const CLI_AUTHORIZED_SCOPES: readonly TokenScope[] = CLI_TOKEN_SCOPES;

const challengePattern = /^[A-Za-z0-9_-]{43,128}$/;
const verifierPattern = /^[A-Za-z0-9._~-]{32,128}$/;

const issueSchema = z.object({
  state: safeText({ min: 1, max: 512, label: "state", requiredMessage: "缺少 state" }),
  codeChallenge: z
    .string()
    .regex(challengePattern, "code_challenge 须为 43-128 位 base64url（PKCE S256）"),
  method: z.literal("S256").optional(),
  redirectUri: z.string().min(1, "缺少 redirect_uri").max(2048, "redirect_uri 过长"),
  deviceName: safeText({ max: 64, label: "设备名", tooLongMessage: "设备名过长" }).optional(),
  decision: z.enum(["approve", "deny"]).optional(),
});

const exchangeSchema = z.object({
  code: z.string().min(16, "code 非法").max(256, "code 非法"),
  codeVerifier: z
    .string()
    .regex(verifierPattern, "code_verifier 须为 32-128 位 PKCE 字符"),
  redirectUri: z.string().max(2048, "redirect_uri 过长").optional(),
  deviceName: safeText({ max: 64, label: "设备名", tooLongMessage: "设备名过长" }).optional(),
});

/**
 * 回环回跳地址校验（开放重定向防线，单一信源）：
 * 仅接受 `http://127.0.0.1:<port>` / `http://localhost:<port>`（任意端口；无 userinfo/query/fragment）。
 * 返回规范化 URL；非法返回 null。
 */
export function parseLoopbackRedirectUri(raw: string): URL | null {
  let url: URL;
  try {
    url = new URL(raw);
  } catch {
    return null;
  }
  if (url.protocol !== "http:") return null;
  if (url.username !== "" || url.password !== "") return null;
  if (url.search !== "" || url.hash !== "") return null;
  const host = url.hostname.toLowerCase();
  if (host !== "127.0.0.1" && host !== "localhost") return null;
  const port = Number(url.port);
  if (!Number.isInteger(port) || port < 1 || port > 65_535) return null;
  return url;
}

/** 令牌展示名（design：`cli-<hostname>`；设备名缺失/全非法字符时回落 `cli-local`） */
export function cliTokenName(deviceName: string | null): string {
  const cleaned = (deviceName ?? "")
    .trim()
    .replace(/[^A-Za-z0-9._-]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 48);
  return `cli-${cleaned.length > 0 ? cleaned : "local"}`.slice(0, 64);
}

function validationError(err: z.ZodError): ApiError {
  const issue = err.issues[0];
  const field = issue?.path?.length ? `${issue.path.map(String).join(".")}：` : "";
  return new ApiError(400, ErrorCodes.E_VALIDATION, `参数校验失败：${field}${issue?.message ?? ""}`);
}

/** 引擎 createApiKey 失败映射（与 /api/tokens 同口径；绝不回显原始 key/请求体） */
function mapCreateTokenError(err: unknown): ApiError {
  const code = engineErrorCode(err);
  if (code === "NAME_REQUIRED" || code === "INVALID_NAME_LENGTH") {
    return new ApiError(400, ErrorCodes.E_VALIDATION, "参数校验失败：令牌名称非法");
  }
  if (code === "EXPIRES_IN_IS_TOO_LARGE" || code === "EXPIRES_IN_IS_TOO_SMALL") {
    return new ApiError(400, ErrorCodes.E_VALIDATION, "参数校验失败：过期天数非法");
  }
  if (isTransientDbErrorDeep(err)) {
    return new ApiError(503, ErrorCodes.E_UNAVAILABLE, "服务繁忙，请稍后重试");
  }
  console.error("[api] CLI 令牌创建失败（未预期）：", err);
  return new ApiError(500, ErrorCodes.E_INTERNAL, "令牌创建失败，请稍后重试");
}

/** 审计 fail-closed 的清理（撤销刚建的 key；重试一次后高声留痕） */
async function rollbackCreatedToken(deps: AppDeps, keyId: string, userId: string, cause: unknown): Promise<void> {
  for (let attempt = 1; attempt <= 2; attempt += 1) {
    try {
      await revokeApiKey(deps.pool, { id: keyId, userId });
      console.error("[api] CLI 换票审计失败，已撤销刚建的 key（fail-closed）：", { keyId, cause });
      return;
    } catch (err) {
      console.error(`[api] CLI 换票回滚第 ${attempt} 次失败：`, { keyId, err });
      if (attempt < 2) await new Promise((resolve) => setTimeout(resolve, 50));
    }
  }
  console.error(
    "[api] ！！CLI 换票审计失败且回滚失败——存在无审计的可用令牌（最高优先人工对账，keyId）：",
    keyId,
  );
}

async function handleIssue(deps: AppDeps, c: Context<AppEnv>, raw: unknown) {
  const session = (await deps.auth.api.getSession({
    headers: c.req.raw.headers,
  })) as SessionBundle | null;
  // issue 只认浏览器 cookie 会话：API 令牌/匿名一律拒绝（不提供会话则不进入签发路径）
  if (!session) throw new ApiError(401, ErrorCodes.E_UNAUTHENTICATED, "请先登录");
  if (isSessionBanned(session.user)) {
    throw new ApiError(401, ErrorCodes.E_ACCOUNT_BANNED, "账号已被禁用，请联系管理员");
  }
  if (session.user.mustChangePassword === true) {
    throw new ApiError(
      403,
      ErrorCodes.E_PASSWORD_CHANGE_REQUIRED,
      "首次登录须先修改初始密码，之后才能授权命令行",
    );
  }

  const parsed = issueSchema.safeParse(raw);
  if (!parsed.success) throw validationError(parsed.error);
  const body = parsed.data;
  if (body.method !== undefined && body.method !== "S256") {
    throw new ApiError(400, ErrorCodes.E_VALIDATION, "参数校验失败：仅支持 PKCE S256");
  }
  const redirect = parseLoopbackRedirectUri(body.redirectUri);
  if (redirect === null) {
    throw new ApiError(
      400,
      ErrorCodes.E_VALIDATION,
      "回调地址必须为本机回环（http://127.0.0.1:<端口>/… 或 http://localhost:<端口>/…）",
    );
  }

  const config = deps.config;
  const policy = config.rateLimits.cliAuthorizePerUser;
  const limited = deps.limiter.check(`cli:authorize:user:${session.user.id}`, policy);
  if (!limited.allowed) return rateLimitedResponse(c, limited.retryAfterSec);

  const ip = clientIp(c, config);
  const userAgent = userAgentOf(c);
  const deviceName = body.deviceName?.trim() || null;
  const decision = body.decision ?? "approve";
  const auditMeta = {
    decision,
    redirectHost: redirect.host,
    deviceName,
    scopes: [...CLI_AUTHORIZED_SCOPES],
  };

  if (decision === "deny") {
    await writeAuthEvent(deps.pool, {
      type: "cli.authorize",
      userId: session.user.id,
      ip,
      userAgent,
      meta: auditMeta,
    });
    return c.json({
      decision: "deny",
      code: null,
      error: "access_denied",
      redirectUri: redirect.toString(),
      state: body.state,
      expiresAt: null,
    });
  }

  try {
    await pruneCliAuthCodes(deps.pool);
  } catch (err) {
    console.warn("[api] CLI 授权码过期清理失败（不影响签发）：", err);
  }
  const created = await createCliAuthCode(deps.pool, {
    userId: session.user.id,
    redirectUri: redirect.toString(),
    state: body.state,
    codeChallenge: body.codeChallenge,
    deviceName,
    scopes: CLI_AUTHORIZED_SCOPES,
    ttlMs: CLI_AUTH_CODE_TTL_MS,
  });

  try {
    await writeAuthEvent(deps.pool, {
      type: "cli.authorize",
      userId: session.user.id,
      ip,
      userAgent,
      meta: auditMeta,
    });
  } catch (err) {
    // fail-closed：审计写不出 → 撤销刚签发的授权码（不留下无审计的可用 code）
    await deleteCliAuthCode(deps.pool, hashCliAuthCode(created.code)).catch((cleanupError: unknown) => {
      console.error("[api] CLI 授权码审计失败后撤销失败（需人工对账）：", cleanupError);
    });
    console.error("[api] CLI 授权审计失败，已回滚授权码：", err);
    throw new ApiError(500, ErrorCodes.E_INTERNAL, "授权失败，请稍后重试");
  }

  // 明文 code 仅此一次回显（回跳 URL 由网页拼接；此后任何接口都不再出现）
  return c.json({
    decision: "approve",
    code: created.code,
    error: null,
    redirectUri: redirect.toString(),
    state: body.state,
    expiresAt: created.expiresAt.toISOString(),
  });
}

async function handleExchange(deps: AppDeps, c: Context<AppEnv>, raw: unknown) {
  const parsed = exchangeSchema.safeParse(raw);
  if (!parsed.success) throw validationError(parsed.error);
  const body = parsed.data;
  const config = deps.config;
  const ip = clientIp(c, config);
  const limited = deps.limiter.check(`cli:token:ip:${ip ?? "unknown"}`, config.rateLimits.cliTokenPerIp);
  if (!limited.allowed) return rateLimitedResponse(c, limited.retryAfterSec);

  const codeHash = hashCliAuthCode(body.code);
  const row = await findActiveCliAuthCode(deps.pool, codeHash);
  if (row === null) {
    throw new ApiError(401, ErrorCodes.E_UNAUTHENTICATED, "授权码无效或已过期");
  }

  // PKCE S256：sha256(code_verifier) base64url 与签发时 challenge 恒时比较；
  // 校验失败**不消费** code（256 位 code 不可猜；不因错误 verifier 烧掉合法用户的授权）
  const computed = createHash("sha256").update(body.codeVerifier).digest("base64url");
  const expected = Buffer.from(row.codeChallenge);
  const actual = Buffer.from(computed);
  const pkceOk = expected.length === actual.length && timingSafeEqual(expected, actual);
  if (!pkceOk) {
    throw new ApiError(401, ErrorCodes.E_UNAUTHENTICATED, "授权码无效或已过期");
  }

  if (body.redirectUri !== undefined) {
    const normalized = parseLoopbackRedirectUri(body.redirectUri);
    if (normalized === null || normalized.toString() !== row.redirectUri) {
      throw new ApiError(400, ErrorCodes.E_VALIDATION, "redirect_uri 与授权时不一致");
    }
  }

  const account = await getAccountById(deps.pool, row.userId);
  if (!account) {
    throw new ApiError(401, ErrorCodes.E_UNAUTHENTICATED, "授权码无效或已过期");
  }
  if (isSessionBanned({ banned: account.banned, banExpires: account.banExpires } as SessionUser)) {
    await writeAuthEvent(deps.pool, {
      type: "authz.denied",
      userId: account.id,
      ip,
      userAgent: userAgentOf(c),
      meta: { reason: "token_banned", method: c.req.method, path: c.req.path, source: "cli_exchange" },
    }).catch((err: unknown) => {
      console.error("[api] CLI 换票封禁拒绝审计失败：", err);
    });
    throw new ApiError(403, ErrorCodes.E_TOKEN_BANNED, "账号已被禁用，请联系管理员");
  }
  if (account.mustChangePassword === true) {
    throw new ApiError(
      403,
      ErrorCodes.E_PASSWORD_CHANGE_REQUIRED,
      "首次登录须先修改初始密码，之后才能使用命令行",
    );
  }

  // 原子消费：只有赢家创建令牌（并发/重放第二个请求在这里失败）
  if (!(await consumeCliAuthCode(deps.pool, codeHash))) {
    throw new ApiError(401, ErrorCodes.E_UNAUTHENTICATED, "授权码无效或已过期");
  }

  // scope 以签发时快照为准，且只保留当前白名单内的项（版本演进时旧值安全收窄；
  // **绝不**在交集为空时回退扩大——那是权限放大）
  const effectiveScopes = row.scopes.filter((scope): scope is TokenScope =>
    (CLI_AUTHORIZED_SCOPES as readonly string[]).includes(scope),
  );
  if (effectiveScopes.length === 0) {
    throw new ApiError(500, ErrorCodes.E_INTERNAL, "授权范围配置异常，请联系管理员");
  }
  const name = cliTokenName(body.deviceName ?? row.deviceName);

  let created;
  try {
    created = (await deps.auth.api.createApiKey({
      body: {
        userId: account.id,
        name,
        expiresIn: CLI_TOKEN_EXPIRES_DAYS * 86_400,
        permissions: scopesToStatements(effectiveScopes),
      },
    })) as {
      id: string;
      name?: string | null;
      start?: string | null;
      key: string;
      expiresAt?: Date | string | null;
      createdAt?: Date | string;
    };
  } catch (err) {
    throw mapCreateTokenError(err);
  }

  const dto = toTokenDto({
    id: created.id,
    name: created.name ?? name,
    start: created.start ?? null,
    permissions: JSON.stringify(scopesToStatements(effectiveScopes)),
    expiresAt: created.expiresAt ? new Date(String(created.expiresAt)) : null,
    createdAt: created.createdAt ? new Date(String(created.createdAt)) : new Date(),
    lastRequest: null,
  });

  try {
    await writeAuthEvent(deps.pool, {
      type: "cli.token.exchange",
      userId: account.id,
      ip,
      userAgent: userAgentOf(c),
      meta: {
        tokenId: dto.id,
        name: dto.name,
        scopes: dto.scopes,
        expiresAt: dto.expiresAt,
        deviceName: body.deviceName ?? row.deviceName,
        redirectHost: new URL(row.redirectUri).host,
      },
    });
  } catch (err) {
    await rollbackCreatedToken(deps, dto.id, account.id, err);
    throw new ApiError(500, ErrorCodes.E_INTERNAL, "令牌兑换失败，请重试");
  }

  return c.json({
    token: created.key,
    tokenId: dto.id,
    name: dto.name,
    scopes: dto.scopes,
    expiresAt: dto.expiresAt,
  });
}

export function createCliRoutes(deps: AppDeps): Hono<AppEnv> {
  const app = new Hono<AppEnv>();

  // 两模式响应都可能含一次性凭据材料（code / token）：全路径 no-store（含错误响应）
  app.use("*", async (c, next) => {
    c.header("Cache-Control", "no-store");
    await next();
  });

  app.post("/token", async (c) => {
    let raw: unknown;
    try {
      raw = await c.req.raw.clone().json();
    } catch {
      throw new ApiError(400, ErrorCodes.E_VALIDATION, "参数校验失败：请求体须为 JSON");
    }
    const record = raw !== null && typeof raw === "object" ? (raw as Record<string, unknown>) : {};
    // issue 模式：带 state/codeChallenge（网页批准）；其余一律按 exchange 解析（CLI 换票）
    if ("state" in record || "codeChallenge" in record) {
      return handleIssue(deps, c, raw);
    }
    return handleExchange(deps, c, raw);
  });

  return app;
}
