import { zValidator } from "@hono/zod-validator";
import { Hono } from "hono";
import { z } from "zod";
import { synthesizeEmail, withAuthTransaction } from "../../auth/index.ts";
import { PASSWORD_MAX_LENGTH, PASSWORD_MIN_LENGTH } from "../../auth/password.ts";
import { registrationContext } from "../../auth/registrationContext.ts";
import { generateInitialPassword, generateInviteCode } from "../../auth/tokens.ts";
import { validateUsernameFormat, usernameErrorMessages } from "../../auth/username.ts";
import {
  banAccount,
  getAccountById,
  listAccounts,
  revokeAccountSessions,
  unbanAccount,
  updateAccountFlags,
  usernameExists,
} from "../../domain/accounts.ts";
import { writeAuthEvent } from "../../domain/audit.ts";
import {
  grantCapability,
  listCapabilitiesForUserAdmin,
  listCapabilitiesForUsers,
  listEffectiveCapabilities,
  revokeCapability,
} from "../../domain/capabilities.ts";
import { createInvite, getInviteById, listInvites, revokeInvite, type InviteRow } from "../../domain/invites.ts";
import { listTokensForUser, revokeUserApiKeys } from "../../domain/tokens.ts";
import { withTransaction } from "../../db/pool.ts";
import {
  getInitialPasswordTtlHours,
  getRegistrationMode,
  isRegistrationMode,
  SETTING_KEYS,
  setSetting,
} from "../../domain/settings.ts";
import type { AppDeps } from "../deps.ts";
import { ApiError, ErrorCodes } from "../errors.ts";
import { engineErrorCode, type SessionUser, toAccountDto, userAgentOf, clientIp } from "../helpers.ts";
import { adminGuard, type AppEnv, mustChangeGate, sessionMiddleware } from "../middleware.ts";
import { validationHook } from "../validate.ts";

const CAPABILITY_PATTERN = /^[a-z][a-z0-9]*(?:[._-][a-z0-9]+)*$/;
const CAPABILITY_MAX_LENGTH = 64;
const UUID_PATTERN = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/** 非 uuid 形状的邀请 id 直接按不存在处理（避免 uuid 强转 500） */
function requireInviteId(id: string): string {
  if (!UUID_PATTERN.test(id)) throw new ApiError(404, ErrorCodes.E_NOT_FOUND, "邀请码不存在");
  return id;
}
const passwordSchema = z
  .string()
  .min(PASSWORD_MIN_LENGTH, `密码至少 ${PASSWORD_MIN_LENGTH} 位`)
  .max(PASSWORD_MAX_LENGTH, `密码最长 ${PASSWORD_MAX_LENGTH} 位`);

const createAccountSchema = z.object({
  username: z.string().min(1, "请输入用户名").max(64, "用户名过长"),
  displayName: z.string().max(64, "显示名过长").optional(),
  password: passwordSchema.optional(),
  /** 子账号容器（design §1.3：schema 就绪，完整域名/配额流程留后续 change） */
  kind: z.enum(["personal", "sub"]).optional(),
  parentAccountId: z.string().max(64).optional(),
});

const inviteCreateSchema = z.object({
  note: z.string().max(200, "备注过长").optional(),
  maxUses: z.number().int("使用次数须为整数").min(1).max(100).optional(),
  expiresAt: z.string().datetime({ offset: true }).optional(),
  grants: z
    .array(
      z
        .string()
        .regex(CAPABILITY_PATTERN, "能力名不合法")
        .max(CAPABILITY_MAX_LENGTH, "能力名过长"), // 与手动授权 schema 对齐（复核 F7-6）
    )
    .max(50, "预置能力过多")
    .optional(),
});

const settingsSchema = z.object({
  registrationMode: z.enum(["open", "invite", "closed"]).optional(),
  initialPasswordTtlHours: z.number().int().min(1).max(24 * 30).optional(),
});

const capabilityGrantSchema = z.object({
  capability: z.string().regex(CAPABILITY_PATTERN, "能力名不合法").max(CAPABILITY_MAX_LENGTH),
  expiresAt: z.string().datetime({ offset: true }).optional(),
});

/** 整套替换（PUT 语义）：未列出的直接能力被回收，列出的被授予/更新 */
const capabilityReplaceSchema = z.object({
  grants: z
    .array(
      z.object({
        capability: z.string().regex(CAPABILITY_PATTERN, "能力名不合法").max(CAPABILITY_MAX_LENGTH),
        expiresAt: z.string().datetime({ offset: true }).optional(),
      }),
    )
    .max(100, "能力过多"),
});

export type InviteDto = InviteRow & { status: "active" | "revoked" | "expired" | "exhausted" };

export function inviteStatus(invite: InviteRow, now: Date = new Date()): InviteDto["status"] {
  if (invite.revokedAt !== null) return "revoked";
  if (invite.expiresAt !== null && invite.expiresAt.getTime() <= now.getTime()) return "expired";
  if (invite.usedCount >= invite.maxUses) return "exhausted";
  return "active";
}

export function createAdminRoutes(deps: AppDeps): Hono<AppEnv> {
  const app = new Hono<AppEnv>();
  const { auth, pool, config } = deps;

  app.use("*", sessionMiddleware(deps));
  app.use("*", mustChangeGate());
  app.use("*", adminGuard(deps));

  app.get("/accounts", async (c) => {
    const page = Number(c.req.query("page") ?? "1") || 1;
    const pageSize = Number(c.req.query("pageSize") ?? "20") || 20;
    const search = c.req.query("search")?.trim() || undefined;
    const result = await listAccounts(pool, { page, pageSize, search });
    const capsByUser = await listCapabilitiesForUsers(
      pool,
      result.items.map((item) => item.id),
    );
    return c.json({
      total: result.total,
      page,
      pageSize,
      items: result.items.map((row) => ({
        ...toAccountDto(row as unknown as SessionUser),
        banReason: row.banReason,
        banExpires: row.banExpires,
        capabilities: (capsByUser.get(row.id) ?? []).map((cap) => ({
          capability: cap.capability,
          source: cap.source,
          expiresAt: cap.expiresAt,
        })),
      })),
    });
  });

  /** 内部开号（design §3.3）：引擎 admin createUser + mustChangePassword/初始密码 72h */
  app.post("/accounts", zValidator("json", createAccountSchema, validationHook), async (c) => {
    const operator = c.get("session").user;
    const body = c.req.valid("json");
    const check = validateUsernameFormat(body.username);
    if (!check.ok) {
      throw new ApiError(400, ErrorCodes.E_USERNAME_INVALID, usernameErrorMessages(check.reason));
    }
    if (await usernameExists(pool, check.username)) {
      throw new ApiError(409, ErrorCodes.E_USERNAME_TAKEN, "该用户名已被占用，请更换");
    }
    const ttlHours = await getInitialPasswordTtlHours(pool);
    const initialPasswordExpiresAt = new Date(Date.now() + ttlHours * 60 * 60 * 1000);
    const generated = body.password === undefined;
    const initialPassword = body.password ?? generateInitialPassword();
    const displayName = body.displayName?.trim() || check.username;
    const kind = body.kind ?? "personal";
    if (kind === "sub" && body.parentAccountId) {
      const parent = await getAccountById(pool, body.parentAccountId);
      if (!parent) throw new ApiError(400, ErrorCodes.E_VALIDATION, "参数校验失败：父账号不存在");
    }

    const created = await deps.registrationGate
      .run(() =>
        withAuthTransaction(auth, () =>
          registrationContext.run(
            {
              mode: "internal",
              createdBy: operator.id,
              mustChangePassword: true,
              initialPasswordExpiresAt,
              kind,
              parentAccountId: body.parentAccountId ?? null,
            },
            () =>
              auth.api.createUser({
                body: {
                  email: synthesizeEmail(check.username),
                  password: initialPassword,
                  name: displayName,
                  // admin createUser 无 username 顶层参数：经 data 透传（username 插件字段）
                  data: { username: check.username },
                },
                headers: c.req.raw.headers,
              }),
          ),
        ),
      )
      .catch((err: unknown) => {
        const code = engineErrorCode(err);
        if (code === "USER_ALREADY_EXISTS_USE_ANOTHER_EMAIL" || code === "USERNAME_IS_ALREADY_TAKEN") {
          throw new ApiError(409, ErrorCodes.E_USERNAME_TAKEN, "该用户名已被占用，请更换");
        }
        console.error("[api] 内部开号失败（未预期）：", err);
        throw new ApiError(500, ErrorCodes.E_INTERNAL, "创建账号失败，请稍后重试");
      });

    const account = (await getAccountById(pool, created.user.id)) ?? created.user;
    // 注册事实（design §2.3 `register.internal`）：内部开号同时记注册事件与账号事件（复核 F7-1）
    await writeAuthEvent(pool, {
      type: "register.internal",
      userId: created.user.id,
      ip: clientIp(c, config),
      userAgent: userAgentOf(c),
      meta: { username: check.username, operatorId: operator.id },
    });
    await writeAuthEvent(pool, {
      type: "account.create",
      userId: created.user.id,
      ip: clientIp(c, config),
      userAgent: userAgentOf(c),
      meta: {
        username: check.username,
        generated,
        operatorId: operator.id,
        initialPasswordExpiresAt: initialPasswordExpiresAt.toISOString(),
      },
    });
    return c.json({
      account: toAccountDto(account as unknown as SessionUser),
      // 明文初始密码只随本响应返回一次；审计/日志不含明文
      initialPassword,
      generated,
    });
  });

  /** 封禁（复核 F4）：旗标更新与会话吊销单事务原子——不再依赖「引擎 ban + 事后 DELETE」两段式 */
  app.post("/accounts/:id/ban", async (c) => {
    const operator = c.get("session").user;
    const id = c.req.param("id");
    if (id === operator.id) {
      throw new ApiError(400, ErrorCodes.E_CONFLICT, "不能禁用当前登录的管理员账号");
    }
    const account = await getAccountById(pool, id);
    if (!account) throw new ApiError(404, ErrorCodes.E_NOT_FOUND, "账号不存在");
    const raw = await c.req.raw.clone().json().catch(() => ({}));
    const reason = typeof (raw as { reason?: unknown }).reason === "string" ? (raw as { reason: string }).reason : undefined;
    let revokedSessions = 0;
    try {
      const result = await banAccount(pool, { userId: id, banReason: reason ?? null });
      revokedSessions = result.revokedSessions;
    } catch (err) {
      console.error("[api] 禁用失败（未预期）：", err);
      throw new ApiError(500, ErrorCodes.E_INTERNAL, "禁用账号失败，请稍后重试");
    }
    await writeAuthEvent(pool, {
      type: "account.ban",
      userId: id,
      ip: clientIp(c, config),
      userAgent: userAgentOf(c),
      meta: { operatorId: operator.id, reason: reason ?? null, revokedSessions },
    });
    return c.json({ ok: true });
  });

  app.post("/accounts/:id/unban", async (c) => {
    const operator = c.get("session").user;
    const id = c.req.param("id");
    const account = await getAccountById(pool, id);
    if (!account) throw new ApiError(404, ErrorCodes.E_NOT_FOUND, "账号不存在");
    await unbanAccount(pool, id).catch((err: unknown) => {
      console.error("[api] 解禁失败（未预期）：", err);
      throw new ApiError(500, ErrorCodes.E_INTERNAL, "解禁账号失败，请稍后重试");
    });
    await writeAuthEvent(pool, {
      type: "account.unban",
      userId: id,
      ip: clientIp(c, config),
      userAgent: userAgentOf(c),
      meta: { operatorId: operator.id },
    });
    return c.json({ ok: true });
  });

  /**
   * 重置初始密码（design §1.4/§3.3 管理面路径）：新初始密码 + 72h + 强改密旗标 + 吊销全部会话
   * + 吊销全部 API 令牌（design §5.2「改密即吊销」；重置同属凭据变更，机器凭据不得存活）。
   */
  app.post("/accounts/:id/reset-initial-password", async (c) => {
    const operator = c.get("session").user;
    const id = c.req.param("id");
    const account = await getAccountById(pool, id);
    if (!account) throw new ApiError(404, ErrorCodes.E_NOT_FOUND, "账号不存在");
    const ttlHours = await getInitialPasswordTtlHours(pool);
    const initialPasswordExpiresAt = new Date(Date.now() + ttlHours * 60 * 60 * 1000);
    const initialPassword = generateInitialPassword();

    await auth.api
      .setUserPassword({ body: { userId: id, newPassword: initialPassword }, headers: c.req.raw.headers })
      .catch((err: unknown) => {
        console.error("[api] 重置初始密码失败（未预期）：", err);
        throw new ApiError(500, ErrorCodes.E_INTERNAL, "重置初始密码失败，请稍后重试");
      });
    await updateAccountFlags(pool, id, {
      mustChangePassword: true,
      initialPasswordExpiresAt,
    });
    await revokeAccountSessions(pool, id);
    const revokedTokenIds = (await listTokensForUser(pool, id)).map((row) => row.id);
    const revokedTokens = await revokeUserApiKeys(pool, id);
    await writeAuthEvent(pool, {
      type: "password.reset",
      userId: id,
      ip: clientIp(c, config),
      userAgent: userAgentOf(c),
      meta: {
        operatorId: operator.id,
        initialPasswordExpiresAt: initialPasswordExpiresAt.toISOString(),
        revokedApiTokens: revokedTokens,
      },
    });
    if (revokedTokenIds.length > 0) {
      // 吊销事实行（无明文；只含 id 与数量）
      await writeAuthEvent(pool, {
        type: "token.revoke",
        userId: id,
        ip: clientIp(c, config),
        userAgent: userAgentOf(c),
        meta: { reason: "password_reset", tokenIds: revokedTokenIds, operatorId: operator.id },
      });
    }
    return c.json({ initialPassword, mustChangePassword: true });
  });

  async function capabilityPayload(id: string) {
    const account = await getAccountById(pool, id);
    if (!account) throw new ApiError(404, ErrorCodes.E_NOT_FOUND, "账号不存在");
    const items = await listCapabilitiesForUserAdmin(pool, id);
    const effective = await listEffectiveCapabilities(pool, {
      userId: id,
      kind: account.kind,
      parentAccountId: account.parentAccountId,
    });
    return {
      items,
      effective,
      parentAccountId: account.parentAccountId,
      inheritedFromParent: account.kind === "sub" && account.parentAccountId !== null,
    };
  }

  app.get("/accounts/:id/capabilities", async (c) => {
    return c.json(await capabilityPayload(c.req.param("id")));
  });

  /** 整套替换（change tenant-domains-and-site-worker §3.3）：幂等、逐项 diff 审计 */
  app.put(
    "/accounts/:id/capabilities",
    zValidator("json", capabilityReplaceSchema, validationHook),
    async (c) => {
      const operator = c.get("session").user;
      const id = c.req.param("id");
      const account = await getAccountById(pool, id);
      if (!account) throw new ApiError(404, ErrorCodes.E_NOT_FOUND, "账号不存在");
      const body = c.req.valid("json");

      const desired = new Map<string, Date | null>();
      for (const grant of body.grants) {
        if (desired.has(grant.capability)) {
          throw new ApiError(400, ErrorCodes.E_VALIDATION, `参数校验失败：能力重复 ${grant.capability}`);
        }
        desired.set(grant.capability, grant.expiresAt ? new Date(grant.expiresAt) : null);
      }

      const existing = await listCapabilitiesForUserAdmin(pool, id);
      const existingByCapability = new Map(existing.map((row) => [row.capability, row]));
      const toRevoke = existing.filter((row) => !desired.has(row.capability));
      const toGrant = [...desired.entries()].filter(([capability, expiresAt]) => {
        const current = existingByCapability.get(capability);
        if (!current) return true;
        const currentTs = current.expiresAt ? current.expiresAt.getTime() : null;
        const nextTs = expiresAt ? expiresAt.getTime() : null;
        return currentTs !== nextTs || current.source !== "manual";
      });

      await withTransaction(pool, async (client) => {
        for (const row of toRevoke) {
          await revokeCapability(client, id, row.capability);
          await writeAuthEvent(client, {
            type: "capability.revoke",
            userId: id,
            ip: clientIp(c, config),
            userAgent: userAgentOf(c),
            meta: { capability: row.capability, operatorId: operator.id, via: "put" },
          });
        }
        for (const [capability, expiresAt] of toGrant) {
          await grantCapability(client, {
            userId: id,
            capability,
            source: "manual",
            grantedBy: operator.id,
            expiresAt,
          });
          await writeAuthEvent(client, {
            type: "capability.grant",
            userId: id,
            ip: clientIp(c, config),
            userAgent: userAgentOf(c),
            meta: { capability, operatorId: operator.id, via: "put" },
          });
        }
      });

      return c.json(await capabilityPayload(id));
    },
  );

  app.post("/accounts/:id/capabilities", zValidator("json", capabilityGrantSchema, validationHook), async (c) => {
    const operator = c.get("session").user;
    const id = c.req.param("id");
    const account = await getAccountById(pool, id);
    if (!account) throw new ApiError(404, ErrorCodes.E_NOT_FOUND, "账号不存在");
    const body = c.req.valid("json");
    const granted = await grantCapability(pool, {
      userId: id,
      capability: body.capability,
      source: "manual",
      grantedBy: operator.id,
      expiresAt: body.expiresAt ? new Date(body.expiresAt) : null,
    });
    await writeAuthEvent(pool, {
      type: "capability.grant",
      userId: id,
      ip: clientIp(c, config),
      userAgent: userAgentOf(c),
      meta: { capability: body.capability, operatorId: operator.id },
    });
    return c.json({ capability: granted });
  });

  app.delete("/accounts/:id/capabilities/:capability", async (c) => {
    const operator = c.get("session").user;
    const id = c.req.param("id");
    const capability = c.req.param("capability");
    const removed = await revokeCapability(pool, id, capability);
    if (!removed) throw new ApiError(404, ErrorCodes.E_NOT_FOUND, "该账户没有此项能力");
    await writeAuthEvent(pool, {
      type: "capability.revoke",
      userId: id,
      ip: clientIp(c, config),
      userAgent: userAgentOf(c),
      meta: { capability, operatorId: operator.id },
    });
    return c.json({ ok: true });
  });

  app.post("/invites", zValidator("json", inviteCreateSchema, validationHook), async (c) => {
    const operator = c.get("session").user;
    const body = c.req.valid("json");
    const expiresAt = body.expiresAt ? new Date(body.expiresAt) : null;
    if (expiresAt && expiresAt.getTime() <= Date.now()) {
      throw new ApiError(400, ErrorCodes.E_VALIDATION, "参数校验失败：expiresAt 必须是未来时间");
    }
    const invite = await createInvite(pool, {
      code: generateInviteCode(),
      createdBy: operator.id,
      note: body.note?.trim() || null,
      maxUses: body.maxUses ?? 1,
      grants: body.grants ?? [],
      expiresAt,
    });
    await writeAuthEvent(pool, {
      type: "invite.create",
      userId: operator.id,
      ip: clientIp(c, config),
      userAgent: userAgentOf(c),
      meta: { inviteId: invite.id, maxUses: invite.maxUses, grants: invite.grants },
    });
    return c.json({ invite: { ...invite, status: inviteStatus(invite) } });
  });

  app.get("/invites", async (c) => {
    const page = Number(c.req.query("page") ?? "1") || 1;
    const pageSize = Number(c.req.query("pageSize") ?? "20") || 20;
    const result = await listInvites(pool, { page, pageSize });
    const now = new Date();
    return c.json({
      total: result.total,
      page,
      pageSize,
      items: result.items.map((invite) => ({ ...invite, status: inviteStatus(invite, now) })),
    });
  });

  app.post("/invites/:id/revoke", async (c) => {
    const operator = c.get("session").user;
    const id = requireInviteId(c.req.param("id"));
    const existing = await getInviteById(pool, id);
    if (!existing) throw new ApiError(404, ErrorCodes.E_NOT_FOUND, "邀请码不存在");
    if (existing.revokedAt !== null) throw new ApiError(409, ErrorCodes.E_CONFLICT, "邀请码已吊销");
    const revoked = await revokeInvite(pool, id);
    if (!revoked) throw new ApiError(409, ErrorCodes.E_CONFLICT, "邀请码已吊销");
    await writeAuthEvent(pool, {
      type: "invite.revoke",
      userId: operator.id,
      ip: clientIp(c, config),
      userAgent: userAgentOf(c),
      meta: { inviteId: id },
    });
    return c.json({ ok: true, invite: { ...revoked, status: inviteStatus(revoked) } });
  });

  app.get("/settings/auth", async (c) => {
    return c.json({
      registrationMode: await getRegistrationMode(pool),
      initialPasswordTtlHours: await getInitialPasswordTtlHours(pool),
    });
  });

  app.put("/settings/auth", zValidator("json", settingsSchema, validationHook), async (c) => {
    const operator = c.get("session").user;
    const body = c.req.valid("json");
    if (body.registrationMode === undefined && body.initialPasswordTtlHours === undefined) {
      throw new ApiError(400, ErrorCodes.E_VALIDATION, "参数校验失败：至少提供一项设置");
    }
    if (body.registrationMode !== undefined) {
      if (!isRegistrationMode(body.registrationMode)) {
        throw new ApiError(400, ErrorCodes.E_VALIDATION, "参数校验失败：registrationMode 非法");
      }
      await setSetting(pool, SETTING_KEYS.registrationMode, body.registrationMode);
    }
    if (body.initialPasswordTtlHours !== undefined) {
      await setSetting(pool, SETTING_KEYS.initialPasswordTtlHours, body.initialPasswordTtlHours);
    }
    await writeAuthEvent(pool, {
      type: "settings.update",
      userId: operator.id,
      ip: clientIp(c, config),
      userAgent: userAgentOf(c),
      meta: {
        registrationMode: body.registrationMode ?? null,
        initialPasswordTtlHours: body.initialPasswordTtlHours ?? null,
      },
    });
    return c.json({
      registrationMode: await getRegistrationMode(pool),
      initialPasswordTtlHours: await getInitialPasswordTtlHours(pool),
    });
  });

  return app;
}
