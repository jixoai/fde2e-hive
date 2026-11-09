import { zValidator } from "@hono/zod-validator";
import { Hono } from "hono";
import { z } from "zod";
import { issueCredential } from "../../domain/quotas.ts";
import { ACCOUNT_PATTERN, TTL_MAX_SECONDS, TTL_MIN_SECONDS } from "../../turn/credential.ts";
import type { AppDeps } from "../deps.ts";
import { clientIp } from "../helpers.ts";
import { serviceAuth, type WorkerEnv } from "../serviceAuth.ts";
import { validationHook } from "../validate.ts";

const issueSchema = z.object({
  account: z.string().regex(ACCOUNT_PATTERN, "account 只允许 [A-Za-z0-9._-]，长度 1..64"),
  sub: z
    .string()
    .regex(ACCOUNT_PATTERN, "sub 只允许 [A-Za-z0-9._-]，长度 1..64")
    .optional(),
  ttlSeconds: z
    .number()
    .int("ttlSeconds 须为整数")
    .min(TTL_MIN_SECONDS, `ttlSeconds 最小 ${TTL_MIN_SECONDS}`)
    .max(TTL_MAX_SECONDS, `ttlSeconds 最大 ${TTL_MAX_SECONDS}`)
    .optional(),
  via: z
    .string()
    .min(1)
    .max(32)
    .regex(/^[A-Za-z0-9._-]+$/, "via 只允许 [A-Za-z0-9._-]，长度 1..32")
    .optional(),
});

export function createCredentialRoutes(deps: AppDeps): Hono<WorkerEnv> {
  const app = new Hono<WorkerEnv>();

  app.post(
    "/turn-credentials",
    serviceAuth(deps),
    zValidator("json", issueSchema, validationHook),
    async (c) => {
      const service = c.get("service");
      const body = c.req.valid("json");
      const issued = await issueCredential(deps.pool, deps.config, {
        accountId: body.account,
        sub: body.sub ?? body.account,
        ttlSeconds: body.ttlSeconds ?? deps.config.turnTtlSeconds,
        via: body.via ?? "api",
        service,
        ip: clientIp(c, deps.config),
      });
      return c.json({
        username: issued.username,
        credential: issued.credential,
        expiresAt: issued.expiresAt.toISOString(),
        ttlSeconds: issued.ttlSeconds,
        iceServers: issued.iceServers,
        quota: {
          concurrentLimit: issued.quota.concurrentLimit,
          concurrentUsed: issued.quota.concurrentUsed,
          dailyLimit: issued.quota.dailyLimit,
          dailyUsed: issued.quota.dailyUsed,
        },
      });
    },
  );

  return app;
}
