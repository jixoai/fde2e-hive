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
  type InviteRejectAuditReason,
  type InviteRejectReason,
  isInviteInfrastructureError,
  settleInviteRedemption,
} from "../../auth/inviteRedemption.ts";
import { PASSWORD_MAX_LENGTH, PASSWORD_MIN_LENGTH, verifyPassword } from "../../auth/password.ts";
import { registrationContext, type RegistrationContextStore } from "../../auth/registrationContext.ts";
import {
  containsControlChars,
  normalizeUsername,
  USERNAME_MAX_LENGTH,
  USERNAME_MIN_LENGTH,
  USERNAME_PATTERN,
  usernameErrorMessages,
  validateUsernameFormat,
} from "../../auth/username.ts";
import {
  banAccount,
  compensateFailedRegistration,
  getAccountById,
  getCredentialPasswordHash,
  revokeAccountSessions,
  usernameExists,
} from "../../domain/accounts.ts";
import { writeAuthEvent } from "../../domain/audit.ts";
import { listEffectiveCapabilities } from "../../domain/capabilities.ts";
import { getInitialPasswordTtlHours, getRegistrationMode } from "../../domain/settings.ts";
import { listTokensForUser, revokeUserApiKeys } from "../../domain/tokens.ts";
import type { AppDeps } from "../deps.ts";
import { ApiError, ErrorCodes } from "../errors.ts";
import {
  clientIp,
  cloneJson,
  engineErrorCode,
  findCause,
  forwardSetCookies,
  isTransientDbErrorDeep,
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
  sessionOnlyGate,
} from "../middleware.ts";
import type { RateLimitPolicy } from "../../config.ts";
import { safeText, validationHook } from "../validate.ts";

const passwordSchema = z
  .string()
  .min(PASSWORD_MIN_LENGTH, `密码至少 ${PASSWORD_MIN_LENGTH} 位`)
  .max(PASSWORD_MAX_LENGTH, `密码最长 ${PASSWORD_MAX_LENGTH} 位`);

const registerSchema = z.object({
  username: z.string().min(1, "请输入用户名").max(64, "用户名过长"),
  password: passwordSchema,
  // 通用文本防护（F-R3-2）：控制字符（如 U+0000）→ 400 E_VALIDATION，不得落到 PG 报 22021/500
  displayName: safeText({ max: 64, label: "显示名", tooLongMessage: "显示名过长" }).optional(),
});

const inviteRegisterSchema = registerSchema.extend({
  // 通用文本防护（F-R3-1）：控制字符邀请码 → 400 E_VALIDATION，不得被核销异常分类误判成 503
  inviteCode: safeText({
    min: 1,
    max: 64,
    label: "邀请码",
    requiredMessage: "请输入邀请码",
    tooLongMessage: "邀请码过长",
  }),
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

/** 建号失败映射：邀请四态统一文案 / 撞名 409 / 瞬态 DB 故障 503 / 其余 500 */
function mapRegistrationError(err: unknown): unknown {
  // 核销 begin 基础设施故障（复核 N2）：显式 503——不得落到 500，更不得伪装成 400
  if (isInviteInfrastructureError(err)) {
    console.error("[api] 邀请核销基础设施故障（映射 503）：", err);
    return new ApiError(503, ErrorCodes.E_UNAVAILABLE, "服务繁忙，请稍后重试");
  }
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
  // 瞬态 DB 故障（池等待超时/锁超时/语句超时/连接故障）走 cause 链判定（复核 N1/N2）：
  // 引擎会把 pg 错误包进 APIError.cause——直检必漏；语义是「稍后重试」而非输入非法。
  if (isTransientDbErrorDeep(err)) {
    return new ApiError(503, ErrorCodes.E_UNAVAILABLE, "服务繁忙，请稍后重试");
  }
  console.error("[api] 注册失败（未预期）：", err);
  return new ApiError(500, ErrorCodes.E_INTERNAL, "注册失败，请稍后重试");
}

/** 建号已提交、收尾（核销/审计）失败时的错误映射：账号已被补偿撤销，5xx 让客户端重试 */
function mapPostRegistrationFailure(err: unknown): unknown {
  if (isTransientDbErrorDeep(err)) {
    return new ApiError(503, ErrorCodes.E_UNAVAILABLE, "服务繁忙，请稍后重试");
  }
  return new ApiError(500, ErrorCodes.E_INTERNAL, "注册失败，请稍后重试");
}

/** 补偿自动封禁的 banReason（可查询、可人工对账） */
export const COMPENSATION_BAN_REASON = "registration compensation failed (auto-ban)";

/**
 * 建号收尾失败补偿（复核 F1/N4，fail-closed）：撤销刚建的账号与邀请侧副作用（单事务）。
 * 不变量「账号存在 ⇒ 核销已提交」——收尾（核销提交/审计落库）任一失败都不允许留下可用账号。
 * 删除本身也失败时重试一次；**重试仍失败 → 自动封禁（R2 兜底）**：账号残留时也绝不可
 * 凭注册密码登录，并高声留痕（人工对账线索）。
 */
async function compensateRegistration(deps: AppDeps, userId: string, cause: unknown): Promise<void> {
  for (let attempt = 1; attempt <= 2; attempt += 1) {
    try {
      await compensateFailedRegistration(deps.pool, userId);
      console.error("[api] 注册收尾失败，已撤销建号与邀请副作用（fail-closed）：", { userId, cause });
      return;
    } catch (err) {
      console.error(`[api] 注册补偿第 ${attempt} 次失败：`, { userId, err });
      if (attempt < 2) await new Promise((resolve) => setTimeout(resolve, 50));
    }
  }
  // R2 兜底：补偿删除连续失败 → 账号可能残活。绝不留下「可凭注册密码登录的幽灵账号」：
  // 引擎语义 ban（banned=true + 同事务吊销会话），登录即被拒。
  try {
    const { revokedSessions } = await banAccount(deps.pool, {
      userId,
      banReason: COMPENSATION_BAN_REASON,
    });
    await writeAuthEvent(deps.pool, {
      type: "account.ban",
      userId,
      meta: { auto: true, reason: "compensation_failed", revokedSessions },
    }).catch(() => undefined); // 审计自身故障时仅降级为 stderr（下方大声留痕）
    console.error(
      "[api] ！！注册补偿彻底失败，已自动封禁账号（防登录；存在需人工对账的残留数据）：",
      { userId, cause, revokedSessions },
    );
  } catch (banErr) {
    console.error("[api] ！！注册补偿与自动封禁均失败——存在可登录的幽灵账号（最高优先人工对账）：", {
      userId,
      cause,
      banErr,
    });
  }
}

/** 从注册上下文/错误链解析「码不可用」四态：优先上下文标记，其次 cause 链实例（复核 N2/F7-7） */
function resolveInviteRejectReason(
  store: RegistrationContextStore,
  err: unknown,
): InviteRejectReason | null {
  if (store.inviteRejection instanceof InviteRejection) return store.inviteRejection.reason;
  const rejection = findCause(err, (candidate): candidate is InviteRejection => {
    return candidate instanceof InviteRejection;
  });
  return rejection?.reason ?? null;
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
        const rejectReason = resolveInviteRejectReason(store, err);
        const isInviteReject = rejectReason !== null || engineErrorCode(err) === INVITE_INVALID_CODE;
        if (isInviteReject) {
          // F7-7：「码不可用」四态统一拒绝事实审计（meta.reason；不含明文码）。
          // 限流在本路由最前 → 限流下的连发轰炸到不了这里，不会刷屏。
          // `unknown` 为类型内防御兜底（仅引擎透传 E_INVITE_INVALID 且实例丢失时可达）。
          const auditReason: InviteRejectAuditReason = rejectReason ?? "unknown";
          await writeAuthEvent(pool, {
            type: "invite.reject",
            ip,
            userAgent: userAgentOf(c),
            meta: { reason: auditReason },
          });
          throw new ApiError(400, ErrorCodes.E_INVITE_INVALID, INVITE_INVALID_MESSAGE);
        }
        // 基础设施故障（行锁超时/核销池耗尽/DB 不可用）走分类映射（503/500），不伪装成 400（复核 N2）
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

    // N3：控制字符（如 U+0000）先按输入校验拒掉（400，不得 500）。控制字符会让
    // login.fail 的 meta 写入 JSONB 失败——先拦 + 审计写入自身剔除 NUL 且三级降级保
    // 事实行，双保险确保「该次失败登录必留痕」。放在用户名限流桶之前（不为垃圾输入开桶）。
    if (containsControlChars(username)) {
      await writeAuthEvent(pool, {
        type: "login.fail",
        ip,
        userAgent: userAgentOf(c),
        meta: { username, reason: "malformed" },
      });
      throw new ApiError(400, ErrorCodes.E_VALIDATION, "参数校验失败：用户名包含非法字符");
    }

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
    // 有效能力（can 语义）：子账号＝父∪自身，自身同名覆盖（change tenant-domains §3.3）
    const capabilities = await listEffectiveCapabilities(pool, {
      userId: session.user.id,
      kind: account?.kind ?? session.user.kind,
      parentAccountId: account?.parentAccountId ?? session.user.parentAccountId,
    });
    const dto = toAccountDto((account ?? session.user) as SessionUser);
    return c.json({
      account: dto,
      mustChangePassword: dto.mustChangePassword,
      capabilities: capabilities.map((capability) => ({
        capability: capability.capability,
        source: capability.source,
        grantedAt: capability.grantedAt,
        expiresAt: capability.expiresAt,
        inheritedFromParent: capability.inheritedFromParent,
        inheritedFromUserId: capability.inheritedFromUserId,
      })),
    });
  });

  /**
   * 改密（design §3.4）：引擎 changePassword + revokeOtherSessions（轮换当前会话）+ 清强改密旗标
   * + **吊销该账号全部 API 令牌**（design §5.2「改密即吊销」：把「改密全吊销会话」基线扩展到
   * 机器凭据；复用 revokeAccountSessions 同款直删口径）。改密仅限网页会话（sessionOnlyGate）。
   */
  app.post("/password", sessionMiddleware(deps), sessionOnlyGate(), mustChangeGate(), async (c) => {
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
    // 改密即吊销全部 API 令牌（design §5.2）：先吊销（机器凭据立刻失效）再留审计事实行。
    // 与 revokeAccountSessions 同款口径：删除失败即向上抛（改密已提交，按既有语义 5xx，绝不静默放过）。
    const revokedTokenIds = (await listTokensForUser(pool, session.user.id)).map((row) => row.id);
    const revokedTokens = await revokeUserApiKeys(pool, session.user.id);
    await writeAuthEvent(pool, {
      type: "password.change",
      userId: session.user.id,
      ip: clientIp(c, config),
      userAgent: userAgentOf(c),
      meta: { revokedApiTokens: revokedTokens },
    });
    if (revokedTokenIds.length > 0) {
      // 吊销事实行（spec「改密吊销」：审计含吊销事实；meta 只含 id，无明文凭据材料）
      await writeAuthEvent(pool, {
        type: "token.revoke",
        userId: session.user.id,
        ip: clientIp(c, config),
        userAgent: userAgentOf(c),
        meta: { reason: "password_change", tokenIds: revokedTokenIds, count: revokedTokens },
      });
    }
    forwardSetCookies(c, changed.headers);
    return c.json({ ok: true, mustChangePassword: false });
  });

  /** 初始密码 TTL（前端展示提示语用；非敏感） */
  app.get("/initial-password-ttl", async (c) => {
    return c.json({ hours: await getInitialPasswordTtlHours(pool) });
  });

  return app;
}
