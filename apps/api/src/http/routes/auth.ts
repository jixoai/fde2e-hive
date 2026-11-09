import { zValidator } from "@hono/zod-validator";
import { Hono } from "hono";
import { z } from "zod";
import {
  synthesizeEmail,
  withAuthTransaction,
} from "../../auth/index.ts";
import {
  INVITE_INVALID_CODE,
  INVITE_INVALID_MESSAGE,
  InviteRejection,
  settleInviteRedemption,
} from "../../auth/inviteRedemption.ts";
import { PASSWORD_MAX_LENGTH, PASSWORD_MIN_LENGTH, verifyPassword } from "../../auth/password.ts";
import { registrationContext, type RegistrationContextStore } from "../../auth/registrationContext.ts";
import {
  normalizeUsername,
  USERNAME_MAX_LENGTH,
  USERNAME_MIN_LENGTH,
  USERNAME_PATTERN,
  usernameErrorMessages,
  validateUsernameFormat,
} from "../../auth/username.ts";
import {
  deleteAccountForCompensation,
  getAccountById,
  getCredentialPasswordHash,
  revokeAccountSessions,
  usernameExists,
} from "../../domain/accounts.ts";
import { writeAuthEvent } from "../../domain/audit.ts";
import { listCapabilitiesForUser } from "../../domain/capabilities.ts";
import { getInitialPasswordTtlHours, getRegistrationMode } from "../../domain/settings.ts";
import { isPoolTimeoutError } from "../../db/pool.ts";
import type { AppDeps } from "../deps.ts";
import { ApiError, ErrorCodes } from "../errors.ts";
import {
  clientIp,
  cloneJson,
  engineErrorCode,
  findCause,
  forwardSetCookies,
  type SessionBundle,
  type SessionUser,
  toAccountDto,
  userAgentOf,
} from "../helpers.ts";
import {
  type AppEnv,
  mustChangeGate,
  rateLimitedResponse,
  sessionMiddleware,
} from "../middleware.ts";
import type { RateLimitPolicy } from "../../config.ts";
import { validationHook } from "../validate.ts";

const passwordSchema = z
  .string()
  .min(PASSWORD_MIN_LENGTH, `密码至少 ${PASSWORD_MIN_LENGTH} 位`)
  .max(PASSWORD_MAX_LENGTH, `密码最长 ${PASSWORD_MAX_LENGTH} 位`);

const registerSchema = z.object({
  username: z.string().min(1, "请输入用户名").max(64, "用户名过长"),
  password: passwordSchema,
  displayName: z.string().max(64, "显示名过长").optional(),
});

const inviteRegisterSchema = registerSchema.extend({
  inviteCode: z.string().min(1, "请输入邀请码").max(64, "邀请码过长"),
});

const loginSchema = z.object({
  username: z.string().min(1, "请输入用户名").max(64, "用户名过长"),
  password: z.string().min(1, "请输入密码").max(PASSWORD_MAX_LENGTH * 2, "密码过长"),
});

const passwordChangeSchema = z.object({
  oldPassword: z.string().min(1, "请输入当前密码").max(PASSWORD_MAX_LENGTH * 2, "密码过长"),
  newPassword: passwordSchema,
});

function enforceRateLimit(
  deps: AppDeps,
  key: string,
  policy: RateLimitPolicy,
): { ok: true } | { ok: false; retryAfterSec: number } {
  const checked = deps.limiter.check(key, policy);
  return checked.allowed ? { ok: true } : { ok: false, retryAfterSec: checked.retryAfterSec };
}

/** 限流键的 IP 段：IP 解析不出（畸形/无 socket）时退化为共用桶——轮换畸形值不能换来新桶 */
function ipBucket(ip: string | null): string {
  return ip ?? "unknown";
}

/** 建号失败映射：邀请四态统一文案 / 撞名 409 / 池超时 503 / 其余 500 */
function mapRegistrationError(err: unknown): unknown {
  const inviteRejection = findCause(err, (candidate): candidate is InviteRejection => {
    return candidate instanceof InviteRejection;
  });
  if (inviteRejection) {
    return new ApiError(400, ErrorCodes.E_INVITE_INVALID, INVITE_INVALID_MESSAGE);
  }
  const code = engineErrorCode(err);
  if (code === INVITE_INVALID_CODE) {
    return new ApiError(400, ErrorCodes.E_INVITE_INVALID, INVITE_INVALID_MESSAGE);
  }
  if (
    code === "USERNAME_IS_ALREADY_TAKEN" ||
    code === "USER_ALREADY_EXISTS_USE_ANOTHER_EMAIL" ||
    code === "USER_ALREADY_EXISTS"
  ) {
    return new ApiError(409, ErrorCodes.E_USERNAME_TAKEN, "该用户名已被占用，请更换");
  }
  if (code === "INVALID_USERNAME" || code === "USERNAME_TOO_SHORT" || code === "USERNAME_TOO_LONG") {
    return new ApiError(400, ErrorCodes.E_USERNAME_INVALID, "用户名不符合规则：3-30 位小写字母或数字");
  }
  if (isPoolTimeoutError(err)) {
    return new ApiError(503, ErrorCodes.E_UNAVAILABLE, "服务繁忙，请稍后重试");
  }
  console.error("[api] 注册失败（未预期）：", err);
  return new ApiError(500, ErrorCodes.E_INTERNAL, "注册失败，请稍后重试");
}

/** 建号已提交、收尾（核销/审计）失败时的错误映射：账号已被补偿撤销，5xx 让客户端重试 */
function mapPostRegistrationFailure(err: unknown): unknown {
  if (isPoolTimeoutError(err)) {
    return new ApiError(503, ErrorCodes.E_UNAVAILABLE, "服务繁忙，请稍后重试");
  }
  return new ApiError(500, ErrorCodes.E_INTERNAL, "注册失败，请稍后重试");
}

/**
 * 建号收尾失败补偿（复核 F1，fail-closed）：撤销刚建的账号（session/account 级联删除）。
 * 不变量「账号存在 ⇒ 核销已提交」——收尾（核销提交/审计落库）任一失败都不允许留下活账号。
 * 删除本身也失败时重试一次并高声留痕（人工对账线索）。
 */
async function compensateRegistration(deps: AppDeps, userId: string, cause: unknown): Promise<void> {
  for (let attempt = 1; attempt <= 2; attempt += 1) {
    try {
      await deleteAccountForCompensation(deps.pool, userId);
      console.error("[api] 注册收尾失败，已撤销建号（fail-closed）：", { userId, cause });
      return;
    } catch (err) {
      console.error(`[api] 注册补偿删除第 ${attempt} 次失败：`, { userId, err });
      if (attempt < 2) await new Promise((resolve) => setTimeout(resolve, 50));
    }
  }
  console.error("[api] 注册补偿删除彻底失败——存在需人工对账的账号：", { userId, cause });
}

export function createAuthRoutes(deps: AppDeps): Hono<AppEnv> {
  const app = new Hono<AppEnv>();
  const { auth, pool, config } = deps;

  /** 注册策略（公开：前端据此呈现注册形态） */
  app.get("/registration-policy", async (c) => {
    const mode = await getRegistrationMode(pool);
    return c.json({
      mode,
      usernamePattern: USERNAME_PATTERN.source,
      usernameMinLength: USERNAME_MIN_LENGTH,
      usernameMaxLength: USERNAME_MAX_LENGTH,
    });
  });

  /** 用户名可用性预检（宽松限流；不泄露已存在账号以外信息） */
  app.get("/username-available", async (c) => {
    const ip = clientIp(c, config);
    const limited = enforceRateLimit(deps, `available:ip:${ipBucket(ip)}`, config.rateLimits.usernameAvailablePerIp);
    if (!limited.ok) return rateLimitedResponse(c, limited.retryAfterSec);
    const raw = c.req.query("username") ?? "";
    const check = validateUsernameFormat(raw);
    if (!check.ok) {
      return c.json({ username: normalizeUsername(raw), available: false, reason: check.reason });
    }
    const taken = await usernameExists(pool, check.username);
    return c.json({ username: check.username, available: !taken, reason: taken ? "taken" : null });
  });

  /** 开放注册（design §3.1）：策略门 → 合成占位邮箱 → 建号即会话 */
  app.post("/register/open", zValidator("json", registerSchema, validationHook), async (c) => {
    const ip = clientIp(c, config);
    const limited = enforceRateLimit(deps, `register:ip:${ipBucket(ip)}`, config.rateLimits.registerPerIp);
    if (!limited.ok) return rateLimitedResponse(c, limited.retryAfterSec);

    const mode = await getRegistrationMode(pool);
    if (mode !== "open") {
      throw new ApiError(403, ErrorCodes.E_REGISTRATION_CLOSED, "当前未开放注册");
    }
    const body = c.req.valid("json");
    const check = validateUsernameFormat(body.username);
    if (!check.ok) {
      throw new ApiError(400, ErrorCodes.E_USERNAME_INVALID, usernameErrorMessages(check.reason));
    }
    const displayName = body.displayName?.trim() || check.username;

    const signedUp = await deps.registrationGate
      .run(() =>
        withAuthTransaction(auth, () =>
          registrationContext.run({ mode: "open" }, () =>
            auth.api.signUpEmail({
              body: {
                email: synthesizeEmail(check.username),
                password: body.password,
                name: displayName,
                username: check.username,
              },
              returnHeaders: true,
            }),
          ),
        ),
      )
      .catch((err: unknown) => {
        throw mapRegistrationError(err);
      });

    const user = signedUp.response.user as unknown as SessionUser;
    try {
      // 审计先于会话下发：写不出审计即 fail-closed（撤销建号 + 5xx），不留「无审计的活账号」
      await writeAuthEvent(pool, {
        type: "register.open",
        userId: user.id,
        ip,
        userAgent: userAgentOf(c),
        meta: { username: check.username },
      });
    } catch (err) {
      await compensateRegistration(deps, user.id, err);
      throw mapPostRegistrationFailure(err);
    }
    forwardSetCookies(c, signedUp.headers);
    return c.json({ account: toAccountDto(user), mustChangePassword: false });
  });

  /** 邀请注册（design §3.2）：核销在 databaseHooks.user.create.before（行锁 + 预占），此处收尾提交 */
  app.post("/register/invite", zValidator("json", inviteRegisterSchema, validationHook), async (c) => {
    const ip = clientIp(c, config);
    const limited = enforceRateLimit(deps, `register:ip:${ipBucket(ip)}`, config.rateLimits.registerPerIp);
    if (!limited.ok) return rateLimitedResponse(c, limited.retryAfterSec);

    const mode = await getRegistrationMode(pool);
    if (mode !== "invite") {
      throw new ApiError(403, ErrorCodes.E_REGISTRATION_CLOSED, "当前未开放邀请注册");
    }
    const body = c.req.valid("json");
    const check = validateUsernameFormat(body.username);
    if (!check.ok) {
      throw new ApiError(400, ErrorCodes.E_USERNAME_INVALID, usernameErrorMessages(check.reason));
    }
    const displayName = body.displayName?.trim() || check.username;
    const store: RegistrationContextStore = { mode: "invite", inviteCode: body.inviteCode };

    const signedUp = await deps.registrationGate
      .run(() =>
        withAuthTransaction(auth, () =>
          registrationContext.run(store, () =>
            auth.api.signUpEmail({
              body: {
                email: synthesizeEmail(check.username),
                password: body.password,
                name: displayName,
                username: check.username,
              },
              returnHeaders: true,
            }),
          ),
        ),
      )
      .catch(async (err: unknown) => {
        if (store.inviteHandle) {
          await settleInviteRedemption(store.inviteHandle, null).catch(() => undefined);
        }
        if (store.inviteRejection) {
          throw new ApiError(400, ErrorCodes.E_INVITE_INVALID, INVITE_INVALID_MESSAGE);
        }
        throw mapRegistrationError(err);
      });

    const user = signedUp.response.user as unknown as SessionUser;
    try {
      // 收尾次序：核销提交（含 redemptions + grants 同事务）→ 审计落库。
      // 任一失败 → 撤销建号并 5xx（复核 F1：绝不允许 console.error 后照常 200 超领）
      if (store.inviteHandle) {
        await settleInviteRedemption(store.inviteHandle, { userId: user.id, ip });
      }
      await writeAuthEvent(pool, {
        type: "invite.redeem",
        userId: user.id,
        ip,
        userAgent: userAgentOf(c),
        meta: { inviteId: store.inviteHandle?.invite.id ?? null },
      });
      await writeAuthEvent(pool, {
        type: "register.invite",
        userId: user.id,
        ip,
        userAgent: userAgentOf(c),
        meta: { username: check.username },
      });
    } catch (err) {
      await compensateRegistration(deps, user.id, err);
      // 失败事实尽力留痕（审计本身故障时必然也失败；不含邀请码明文）
      await writeAuthEvent(pool, {
        type: "register.invite",
        ip,
        userAgent: userAgentOf(c),
        meta: { username: check.username, failed: true },
      }).catch(() => undefined);
      throw mapPostRegistrationFailure(err);
    }
    forwardSetCookies(c, signedUp.headers);
    return c.json({ account: toAccountDto(user), mustChangePassword: false });
  });

  /** 登录（design §3.4）：限流（IP + 用户名两档）→ 统一失败文案 → banned/初始密码过期拒 */
  app.post("/login", async (c) => {
    const ip = clientIp(c, config);
    const ipLimited = enforceRateLimit(deps, `login:ip:${ipBucket(ip)}`, config.rateLimits.loginPerIp);
    if (!ipLimited.ok) {
      await writeAuthEvent(pool, {
        type: "login.rate_limited",
        ip,
        userAgent: userAgentOf(c),
        meta: { scope: "ip" },
      });
      return rateLimitedResponse(c, ipLimited.retryAfterSec);
    }

    const raw = await cloneJson(c);
    const parsed = loginSchema.safeParse(raw);
    if (!parsed.success) {
      throw new ApiError(400, ErrorCodes.E_VALIDATION, "参数校验失败：用户名或密码缺失");
    }
    const body = parsed.data;
    const username = normalizeUsername(body.username);

    const userLimited = enforceRateLimit(deps, `login:user:${username}`, config.rateLimits.loginPerUsername);
    if (!userLimited.ok) {
      await writeAuthEvent(pool, {
        type: "login.rate_limited",
        ip,
        userAgent: userAgentOf(c),
        meta: { scope: "username", username },
      });
      return rateLimitedResponse(c, userLimited.retryAfterSec);
    }

    const signedIn = await auth.api
      .signInUsername({
        body: { username, password: body.password },
        returnHeaders: true,
      })
      .catch(async (err: unknown) => {
        const code = engineErrorCode(err);
        const reason = code === "BANNED_USER" ? "banned" : (code ?? "invalid_credentials");
        // 审计写在抛出前：审计失败（writeAuthEvent 抛出）即 fail-closed，本请求 5xx 而非 401
        await writeAuthEvent(pool, {
          type: "login.fail",
          ip,
          userAgent: userAgentOf(c),
          meta: { username, reason },
        });
        if (code === "BANNED_USER") {
          throw new ApiError(403, ErrorCodes.E_ACCOUNT_BANNED, "账号已被禁用，请联系管理员");
        }
        throw new ApiError(401, ErrorCodes.E_INVALID_CREDENTIALS, "用户名或密码错误");
      });

    const user = signedIn.response.user as unknown as SessionUser;
    if (user.banned === true) {
      await revokeAccountSessions(pool, user.id);
      await writeAuthEvent(pool, {
        type: "login.fail",
        userId: user.id,
        ip,
        userAgent: userAgentOf(c),
        meta: { username, reason: "banned" },
      });
      throw new ApiError(403, ErrorCodes.E_ACCOUNT_BANNED, "账号已被禁用，请联系管理员");
    }
    const expiry = user.initialPasswordExpiresAt ? new Date(user.initialPasswordExpiresAt) : null;
    if (expiry && expiry.getTime() < Date.now()) {
      // 初始密码过期：拒绝登录并吊销刚建立的会话（design §3.4 / T4.4）
      await revokeAccountSessions(pool, user.id);
      await writeAuthEvent(pool, {
        type: "login.fail",
        userId: user.id,
        ip,
        userAgent: userAgentOf(c),
        meta: { username, reason: "initial_password_expired" },
      });
      throw new ApiError(
        403,
        ErrorCodes.E_INITIAL_PASSWORD_EXPIRED,
        "初始密码已过期，请联系管理员重置",
      );
    }

    // 审计先于会话下发（fail-closed：审计写不出就不给会话 cookie）
    await writeAuthEvent(pool, { type: "login.ok", userId: user.id, ip, userAgent: userAgentOf(c) });
    forwardSetCookies(c, signedIn.headers);
    return c.json({
      account: toAccountDto(user),
      mustChangePassword: user.mustChangePassword === true,
    });
  });

  /** 登出（幂等） */
  app.post("/logout", async (c) => {
    const session = (await auth.api.getSession({ headers: c.req.raw.headers })) as SessionBundle | null;
    if (session) {
      await writeAuthEvent(pool, {
        type: "logout",
        userId: session.user.id,
        ip: clientIp(c, config),
        userAgent: userAgentOf(c),
      });
      const signedOut = await auth.api.signOut({ headers: c.req.raw.headers, returnHeaders: true });
      forwardSetCookies(c, signedOut.headers);
    }
    return c.json({ ok: true });
  });

  /** 当前账户（含 capabilities 回声 + mustChangePassword；强改密门放行） */
  app.get("/me", sessionMiddleware(deps), mustChangeGate(), async (c) => {
    const session = c.get("session");
    const account = await getAccountById(pool, session.user.id);
    const capabilities = await listCapabilitiesForUser(pool, session.user.id);
    const dto = toAccountDto((account ?? session.user) as SessionUser);
    return c.json({
      account: dto,
      mustChangePassword: dto.mustChangePassword,
      capabilities: capabilities.map((capability) => ({
        capability: capability.capability,
        source: capability.source,
        grantedAt: capability.grantedAt,
        expiresAt: capability.expiresAt,
      })),
    });
  });

  /** 改密（design §3.4）：引擎 changePassword + revokeOtherSessions（轮换当前会话）+ 清强改密旗标 */
  app.post("/password", sessionMiddleware(deps), mustChangeGate(), async (c) => {
    const body = passwordChangeSchema.safeParse(await cloneJson(c));
    if (!body.success) {
      const issue = body.error.issues[0];
      throw new ApiError(400, ErrorCodes.E_VALIDATION, `参数校验失败：${issue?.message ?? ""}`);
    }
    const session = c.get("session");
    const { oldPassword, newPassword } = body.data;
    // 同密码检查（复核 F5）：引擎无「新旧相同」检查，属应用层责任——
    // 否则强改密门可被「空转」满足（初始密码继续有效）
    if (newPassword === oldPassword) {
      throw new ApiError(400, ErrorCodes.E_VALIDATION, "新密码不能与当前密码相同");
    }
    const currentHash = await getCredentialPasswordHash(pool, session.user.id);
    if (currentHash && (await verifyPassword({ hash: currentHash, password: newPassword }))) {
      throw new ApiError(400, ErrorCodes.E_VALIDATION, "新密码不能与当前密码相同");
    }
    const changed = await auth.api
      .changePassword({
        body: {
          currentPassword: body.data.oldPassword,
          newPassword: body.data.newPassword,
          revokeOtherSessions: true, // 改密全吊销他端；当前会话由引擎轮换新 token
        },
        headers: c.req.raw.headers,
        returnHeaders: true,
      })
      .catch((err: unknown) => {
        const code = engineErrorCode(err);
        if (code === "INVALID_PASSWORD") {
          throw new ApiError(400, ErrorCodes.E_PASSWORD_INVALID, "当前密码不正确");
        }
        if (code === "PASSWORD_TOO_SHORT" || code === "PASSWORD_TOO_LONG") {
          throw new ApiError(
            400,
            ErrorCodes.E_VALIDATION,
            `新密码须为 ${PASSWORD_MIN_LENGTH}-${PASSWORD_MAX_LENGTH} 位`,
          );
        }
        console.error("[api] 改密失败（未预期）：", err);
        throw new ApiError(500, ErrorCodes.E_INTERNAL, "修改密码失败，请稍后重试");
      });
    await pool.query(
      `UPDATE "user" SET "mustChangePassword" = false, "initialPasswordExpiresAt" = NULL, "updatedAt" = now() WHERE id = $1`,
      [session.user.id],
    );
    await writeAuthEvent(pool, {
      type: "password.change",
      userId: session.user.id,
      ip: clientIp(c, config),
      userAgent: userAgentOf(c),
    });
    forwardSetCookies(c, changed.headers);
    return c.json({ ok: true, mustChangePassword: false });
  });

  /** 初始密码 TTL（前端展示提示语用；非敏感） */
  app.get("/initial-password-ttl", async (c) => {
    return c.json({ hours: await getInitialPasswordTtlHours(pool) });
  });

  return app;
}
