import { zValidator } from "@hono/zod-validator";
import { Hono } from "hono";
import { z } from "zod";
import {
  banAccount,
  getQuotaSnapshot,
  listActiveCredentials,
  setQuota,
  unbanAccount,
  usageStats,
} from "../../domain/quotas.ts";
import { ACCOUNT_PATTERN } from "../../turn/credential.ts";
import type { AppDeps } from "../deps.ts";
import { ApiError, ErrorCodes } from "../errors.ts";
import { clientIp } from "../helpers.ts";
import { serviceAuth, type WorkerEnv } from "../serviceAuth.ts";
import { validationHook } from "../validate.ts";

const quotaSchema = z
  .object({
    concurrentLimit: z.number().int("concurrentLimit 须为整数").min(1).max(64).optional(),
    dailyLimit: z.number().int("dailyLimit 须为整数").min(1).max(10_000).optional(),
  })
  .refine(
    (value) => value.concurrentLimit !== undefined || value.dailyLimit !== undefined,
    "至少提供 concurrentLimit 或 dailyLimit",
  );

const banSchema = z.object({
  reason: z.string().max(200, "reason 最长 200 字符").optional(),
});

function requireAccount(raw: string | undefined): string {
  const account = (raw ?? "").trim();
  if (!ACCOUNT_PATTERN.test(account)) {
    throw new ApiError(400, ErrorCodes.E_VALIDATION, "account 只允许 [A-Za-z0-9._-]，长度 1..64");
  }
  return account;
}

function parseDate(raw: string | undefined, fallback: Date, name: string): Date {
  if (raw === undefined || raw.trim() === "") return fallback;
  const date = new Date(raw);
  if (Number.isNaN(date.getTime())) {
    throw new ApiError(400, ErrorCodes.E_VALIDATION, `${name} 不是合法时间`);
  }
  return date;
}

export function createAdminRoutes(deps: AppDeps): Hono<WorkerEnv> {
  const app = new Hono<WorkerEnv>();
  app.use("*", serviceAuth(deps));

  app.get("/quotas/:account", async (c) => {
    const account = requireAccount(c.req.param("account"));
    return c.json(await getQuotaSnapshot(deps.pool, account, deps.config));
  });

  app.put("/quotas/:account", zValidator("json", quotaSchema, validationHook), async (c) => {
    const account = requireAccount(c.req.param("account"));
    const body = c.req.valid("json");
    const snapshot = await setQuota(deps.pool, deps.config, {
      accountId: account,
      ...(body.concurrentLimit !== undefined ? { concurrentLimit: body.concurrentLimit } : {}),
      ...(body.dailyLimit !== undefined ? { dailyLimit: body.dailyLimit } : {}),
      service: c.get("service"),
      ip: clientIp(c, deps.config),
    });
    return c.json(snapshot);
  });

  app.post("/accounts/:account/ban", async (c) => {
    const account = requireAccount(c.req.param("account"));
    const raw = await c.req.json().catch(() => ({}));
    const parsed = banSchema.safeParse(raw ?? {});
    if (!parsed.success) {
      throw new ApiError(
        400,
        ErrorCodes.E_VALIDATION,
        `参数校验失败：${parsed.error.issues[0]?.message ?? "body 非法"}`,
      );
    }
    const snapshot = await banAccount(deps.pool, deps.config, {
      accountId: account,
      ...(parsed.data.reason !== undefined ? { reason: parsed.data.reason } : {}),
      service: c.get("service"),
      ip: clientIp(c, deps.config),
    });
    return c.json(snapshot);
  });

  app.post("/accounts/:account/unban", async (c) => {
    const account = requireAccount(c.req.param("account"));
    const snapshot = await unbanAccount(deps.pool, deps.config, {
      accountId: account,
      service: c.get("service"),
      ip: clientIp(c, deps.config),
    });
    return c.json(snapshot);
  });

  app.get("/usage", async (c) => {
    const accountRaw = c.req.query("account");
    const account = accountRaw === undefined || accountRaw.trim() === ""
      ? undefined
      : requireAccount(accountRaw);
    const now = new Date();
    const since = parseDate(c.req.query("since"), new Date(now.getTime() - 24 * 60 * 60 * 1000), "since");
    const until = parseDate(c.req.query("until"), now, "until");
    if (since.getTime() > until.getTime()) {
      throw new ApiError(400, ErrorCodes.E_VALIDATION, "since 不得晚于 until");
    }
    if (until.getTime() - since.getTime() > 31 * 24 * 60 * 60 * 1000) {
      throw new ApiError(400, ErrorCodes.E_VALIDATION, "时间跨度最大 31 天");
    }
    return c.json(
      await usageStats(deps.pool, {
        ...(account !== undefined ? { accountId: account } : {}),
        since,
        until,
      }),
    );
  });

  app.get("/credentials", async (c) => {
    const accountRaw = c.req.query("account");
    const account = accountRaw === undefined || accountRaw.trim() === ""
      ? undefined
      : requireAccount(accountRaw);
    return c.json({ items: await listActiveCredentials(deps.pool, account) });
  });

  return app;
}
