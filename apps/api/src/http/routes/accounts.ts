import { zValidator } from "@hono/zod-validator";
import { Hono } from "hono";
import { z } from "zod";
import { synthesizeEmail, withAuthTransaction } from "../../auth/index.ts";
import { PASSWORD_MAX_LENGTH, PASSWORD_MIN_LENGTH } from "../../auth/password.ts";
import { registrationContext } from "../../auth/registrationContext.ts";
import { generateInitialPassword } from "../../auth/tokens.ts";
import { validateUsernameFormat, usernameErrorMessages } from "../../auth/username.ts";
import {
  compensateFailedRegistration,
  getAccountById,
  usernameExists,
} from "../../domain/accounts.ts";
import { writeAuthEvent } from "../../domain/audit.ts";
import { getInitialPasswordTtlHours } from "../../domain/settings.ts";
import { listSubAccounts, withParentSubAccountLock } from "../../domain/subaccounts.ts";
import type { AppDeps } from "../deps.ts";
import { ApiError, ErrorCodes } from "../errors.ts";
import {
  clientIp,
  engineErrorCode,
  isTransientDbErrorDeep,
  type SessionUser,
  toAccountDto,
  userAgentOf,
} from "../helpers.ts";
import { type AppEnv, mustChangeGate, sessionMiddleware } from "../middleware.ts";
import { safeText, validationHook } from "../validate.ts";

const passwordSchema = z
  .string()
  .min(PASSWORD_MIN_LENGTH, `密码至少 ${PASSWORD_MIN_LENGTH} 位`)
  .max(PASSWORD_MAX_LENGTH, `密码最长 ${PASSWORD_MAX_LENGTH} 位`);

const createSubAccountSchema = z.object({
  username: safeText({
    min: 1,
    max: 64,
    label: "用户名",
    requiredMessage: "请输入用户名",
    tooLongMessage: "用户名过长",
  }),
  displayName: safeText({ max: 64, label: "显示名", tooLongMessage: "显示名过长" }).optional(),
  password: passwordSchema.optional(),
  /** admin 可指定父账号；主账号只能给自己开（缺省＝自己） */
  parentAccountId: z.string().max(64).optional(),
});

function isAdmin(user: SessionUser): boolean {
  return String(user.role ?? "")
    .split(",")
    .map((role) => role.trim())
    .includes("admin");
}

function mapCreateError(err: unknown): unknown {
  if (err instanceof ApiError) return err;
  const code = engineErrorCode(err);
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
  if (isTransientDbErrorDeep(err)) {
    return new ApiError(503, ErrorCodes.E_UNAVAILABLE, "服务繁忙，请稍后重试");
  }
  console.error("[api] 开子账号失败（未预期）：", err);
  return new ApiError(500, ErrorCodes.E_INTERNAL, "创建子账号失败，请稍后重试");
}

export function createAccountsRoutes(deps: AppDeps): Hono<AppEnv> {
  const app = new Hono<AppEnv>();
  const { auth, pool, invitePool, config } = deps;

  app.use("*", sessionMiddleware(deps));
  app.use("*", mustChangeGate());

  /** 子账号列表：admin 全部/按父过滤；主账号仅自己的孩子；子账号 403 */
  app.get("/sub", async (c) => {
    const caller = c.get("session").user;
    if (caller.kind === "sub") {
      throw new ApiError(403, ErrorCodes.E_FORBIDDEN, "子账号不能管理子账号");
    }
    const admin = isAdmin(caller);
    const requestedParent = c.req.query("parentAccountId")?.trim() || null;
    if (requestedParent && !admin && requestedParent !== caller.id) {
      throw new ApiError(403, ErrorCodes.E_FORBIDDEN, "只能查看自己的子账号");
    }
    const page = Number(c.req.query("page") ?? "1") || 1;
    const pageSize = Number(c.req.query("pageSize") ?? "20") || 20;
    const search = c.req.query("search")?.trim() || undefined;
    const result = await listSubAccounts(pool, {
      page,
      pageSize,
      parentAccountId: admin ? requestedParent : caller.id,
      search,
    });
    return c.json({
      total: result.total,
      page,
      pageSize,
      limit: config.subAccountLimit,
      items: result.items.map((row) => ({
        ...toAccountDto(row as unknown as SessionUser),
        parentUsername: row.parentUsername,
      })),
    });
  });

  /** 开子账号：admin 或主账号；一次性初始密码＋首登强改密；父账号配额严格锁 */
  app.post("/sub", zValidator("json", createSubAccountSchema, validationHook), async (c) => {
    const operator = c.get("session").user;
    if (operator.kind === "sub") {
      throw new ApiError(403, ErrorCodes.E_FORBIDDEN, "子账号不能开通子账号");
    }
    const body = c.req.valid("json");
    const admin = isAdmin(operator);
    const parentAccountId = body.parentAccountId?.trim() || operator.id;
    if (!admin && parentAccountId !== operator.id) {
      throw new ApiError(403, ErrorCodes.E_FORBIDDEN, "只能为自己开通子账号");
    }
    const parent = await getAccountById(pool, parentAccountId);
    if (!parent) {
      throw new ApiError(400, ErrorCodes.E_VALIDATION, "参数校验失败：父账号不存在");
    }
    if (parent.kind === "sub") {
      throw new ApiError(400, ErrorCodes.E_VALIDATION, "参数校验失败：子账号不能再开子账号");
    }
    const check = validateUsernameFormat(body.username);
    if (!check.ok) {
      throw new ApiError(400, ErrorCodes.E_USERNAME_INVALID, usernameErrorMessages(check.reason));
    }
    if (await usernameExists(pool, check.username)) {
      throw new ApiError(409, ErrorCodes.E_USERNAME_TAKEN, "该用户名已被占用，请更换");
    }

    const displayName = body.displayName?.trim() || check.username;
    const generated = body.password === undefined;
    const initialPassword = body.password ?? generateInitialPassword();
    const initialPasswordExpiresAt = new Date(
      Date.now() + (await getInitialPasswordTtlHours(pool)) * 60 * 60 * 1000,
    );

    const created = await deps.registrationGate
      .run(() =>
        withParentSubAccountLock(invitePool, parentAccountId, async (currentCount) => {
          if (currentCount >= config.subAccountLimit) {
            throw new ApiError(
              409,
              ErrorCodes.E_SUB_ACCOUNT_LIMIT,
              `每个主账号最多开通 ${config.subAccountLimit} 个子账号`,
              { limit: config.subAccountLimit },
            );
          }
          return withAuthTransaction(auth, () =>
            registrationContext.run(
              {
                mode: "internal",
                createdBy: operator.id,
                mustChangePassword: true,
                initialPasswordExpiresAt,
                kind: "sub",
                parentAccountId,
              },
              () =>
                auth.api.signUpEmail({
                  body: {
                    email: synthesizeEmail(check.username),
                    password: initialPassword,
                    name: displayName,
                    username: check.username,
                  },
                  returnHeaders: true,
                }),
            ),
          );
        }),
      )
      .catch((err: unknown) => {
        throw mapCreateError(err);
      });

    const userId = created.response.user.id;
    // 引擎 signUpEmail 会顺带创建会话（autoSignIn）；本接口不向调用方下发 cookie，
    // 清掉该孤儿会话，避免「子账号刚建好就有一条无主 session」。
    await pool.query(`DELETE FROM session WHERE "userId" = $1`, [userId]).catch(() => undefined);
    try {
      await writeAuthEvent(pool, {
        type: "account.sub.create",
        userId,
        ip: clientIp(c, config),
        userAgent: userAgentOf(c),
        meta: {
          username: check.username,
          parentAccountId,
          operatorId: operator.id,
          generated,
          initialPasswordExpiresAt: initialPasswordExpiresAt.toISOString(),
        },
      });
    } catch (err) {
      // 审计 fail-closed：撤销刚建的子账号（含能力/域名孤儿清理），不留无审计的活账号
      await compensateFailedRegistration(pool, userId).catch((compensationError: unknown) => {
        console.error("[api] 子账号建号补偿失败（需人工对账）：", { userId, compensationError });
      });
      throw new ApiError(500, ErrorCodes.E_INTERNAL, "创建子账号失败，请稍后重试");
    }

    const account = (await getAccountById(pool, userId)) ?? created.response.user;
    return c.json({
      account: toAccountDto(account as unknown as SessionUser),
      initialPassword,
      generated,
      parentAccountId,
    });
  });

  return app;
}
