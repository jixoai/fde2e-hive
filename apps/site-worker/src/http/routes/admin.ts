import { zValidator } from "@hono/zod-validator";
import {
  TARGET_KINDS,
  TARGET_MAX_LENGTH,
  normalizeSiteHost,
  parseSiteHost,
  validateTargetUrl,
} from "@fde2e-hive/shared";
import { Hono } from "hono";
import { z } from "zod";
import type { SiteWorkerConfig } from "../../config.ts";
import { RouteConflictError, RouteStore, toRouteDto } from "../../domain/routes.ts";
import { serviceAuthMiddleware, type ServiceAuthEnv } from "../serviceAuth.ts";

const UUID_PATTERN = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

const upsertSchema = z.object({
  host: z.string().min(1, "缺少 host").max(255, "host 过长"),
  targetKind: z.enum(TARGET_KINDS, { message: "targetKind 非法" }),
  target: z
    .string()
    .min(1, "缺少 target")
    .max(TARGET_MAX_LENGTH, "target 过长")
    .refine((value) => validateTargetUrl(value) !== null, "target 须为合法 http(s) URL"),
  domainId: z.string().regex(UUID_PATTERN, "domainId 非法").nullish(),
  replace: z.boolean().optional(),
});

function validationHook(
  result: {
    success: boolean;
    error?: { issues: Array<{ path?: Array<string | number | symbol>; message?: string }> };
  },
  c: import("hono").Context,
) {
  if (!result.success && result.error) {
    const issue = result.error.issues[0];
    const field = issue?.path?.length ? `${issue.path.map(String).join(".")}：` : "";
    return c.json({ code: "E_VALIDATION", message: `参数校验失败：${field}${issue?.message ?? ""}` }, 400);
  }
  return undefined;
}

function clientIp(c: import("hono").Context): string | null {
  const env = c.env as { incoming?: { socket?: { remoteAddress?: string } } } | undefined;
  return env?.incoming?.socket?.remoteAddress ?? null;
}

export type AdminRoutesDeps = {
  store: RouteStore;
  config: SiteWorkerConfig;
};

export function createRoutesAdminApp(deps: AdminRoutesDeps): Hono<ServiceAuthEnv> {
  const app = new Hono<ServiceAuthEnv>();
  app.use("*", serviceAuthMiddleware(deps.config));

  app.post("/", zValidator("json", upsertSchema, validationHook), async (c) => {
    const body = c.req.valid("json");
    const parts = parseSiteHost(body.host);
    if (!parts) {
      return c.json({ code: "E_VALIDATION", message: "host 不是合法的站点域名" }, 400);
    }
    try {
      const result = await deps.store.upsert(
        {
          host: parts.fqdn,
          targetKind: body.targetKind,
          target: body.target.trim(),
          domainId: body.domainId ?? null,
          replace: body.replace === true,
        },
        { ip: clientIp(c) },
      );
      return c.json(
        { route: toRouteDto(result.route), created: result.created, changed: result.changed },
        result.created ? 201 : 200,
      );
    } catch (err) {
      if (err instanceof RouteConflictError) {
        return c.json(
          {
            code: "E_ROUTE_CONFLICT",
            message: "该域名已存在其他来源的 active 路由",
            existingDomainId: err.existingDomainId,
          },
          409,
        );
      }
      throw err;
    }
  });

  app.get("/", async (c) => {
    const statusRaw = c.req.query("status")?.trim();
    if (statusRaw && statusRaw !== "active" && statusRaw !== "revoked") {
      return c.json({ code: "E_VALIDATION", message: "status 非法" }, 400);
    }
    const hostRaw = c.req.query("host")?.trim();
    let host: string | undefined;
    if (hostRaw) {
      const parts = parseSiteHost(hostRaw);
      if (!parts) return c.json({ code: "E_VALIDATION", message: "host 非法" }, 400);
      host = parts.fqdn;
    }
    const domainId = c.req.query("domainId")?.trim();
    if (domainId && !UUID_PATTERN.test(domainId)) {
      return c.json({ code: "E_VALIDATION", message: "domainId 非法" }, 400);
    }
    const limitRaw = Number.parseInt(c.req.query("limit") ?? "50", 10);
    const offsetRaw = Number.parseInt(c.req.query("offset") ?? "0", 10);
    const limit = Number.isFinite(limitRaw) ? Math.min(200, Math.max(1, limitRaw)) : 50;
    const offset = Number.isFinite(offsetRaw) ? Math.max(0, offsetRaw) : 0;
    const result = await deps.store.list({
      status: statusRaw as "active" | "revoked" | undefined,
      host,
      domainId: domainId || undefined,
      limit,
      offset,
    });
    return c.json({
      total: result.total,
      limit,
      offset,
      items: result.items.map(toRouteDto),
    });
  });

  app.delete("/:host", async (c) => {
    const raw = c.req.param("host");
    let decoded = raw;
    try {
      decoded = decodeURIComponent(raw);
    } catch {
      decoded = raw;
    }
    const host = normalizeSiteHost(decoded);
    const parts = parseSiteHost(host);
    if (!parts) {
      return c.json({ code: "E_VALIDATION", message: "host 不是合法的站点域名" }, 400);
    }
    const result = await deps.store.revoke(parts.fqdn, { ip: clientIp(c) });
    return c.json({
      ok: true,
      revoked: result.revoked,
      route: result.route ? toRouteDto(result.route) : null,
    });
  });

  return app;
}
