import {
  SITE_DOMAIN,
  normalizeUsername,
  validateServiceSlug,
  validateTunnelTargetHost,
  validateTunnelTargetPort,
  validateUsernameFormat,
} from "@fde2e-hive/shared";
import { Hono } from "hono";
import { z } from "zod";
import { zValidator } from "@hono/zod-validator";
import type { TunnelWorkerDeps } from "../app.ts";
import {
  TunnelConflictError,
  TunnelQuotaError,
  createChannel,
  getChannelById,
  listChannels,
  reapExpiredChannels,
  revokeChannel,
  toChannelDto,
} from "../../domain/channels.ts";
import { ServiceNotConfiguredError, SiteWorkerRequestError } from "../../domain/siteWorker.ts";
import { errorResponse, serviceAuthMiddleware, type ServiceAuthEnv } from "../serviceAuth.ts";

const UUID_PATTERN = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

const createSchema = z.object({
  userId: z.string().min(1, "缺少 userId").max(100, "userId 过长"),
  username: z.string().min(1, "缺少 username").max(64, "username 过长"),
  slug: z.string().min(1, "缺少 slug").max(32, "slug 过长"),
  targetHost: z.string().min(1, "缺少 targetHost").max(253, "targetHost 过长"),
  targetPort: z.union([z.number(), z.string()]),
  actorId: z.string().max(100).nullish(),
  expiresInDays: z.number().int().min(1).max(365).optional(),
});

type ValidationResult = {
  success: boolean;
  error?: { issues: Array<{ path?: Array<string | number | symbol>; message?: string }> };
};

function validationHook(result: ValidationResult, c: import("hono").Context) {
  if (!result.success && result.error) {
    const issue = result.error.issues[0];
    const field = issue?.path?.length ? `${issue.path.map(String).join(".")}：` : "";
    return c.json(
      { code: "E_VALIDATION", message: `参数校验失败：${field}${issue?.message ?? ""}` },
      400,
    );
  }
  return undefined;
}

function mapError(c: import("hono").Context, err: unknown) {
  if (err instanceof TunnelQuotaError) {
    return errorResponse(c, 409, "E_TUNNEL_QUOTA", err.message, {
      quota: err.quota,
      limit: err.limit,
      used: err.used,
    });
  }
  if (err instanceof TunnelConflictError) {
    return errorResponse(c, 409, "E_TUNNEL_CONFLICT", err.message, { fqdn: err.fqdn });
  }
  if (err instanceof ServiceNotConfiguredError) {
    return errorResponse(c, 503, "E_UNAVAILABLE", err.message);
  }
  if (err instanceof SiteWorkerRequestError) {
    console.error("[tunnel-worker] site.worker 调用失败：", err.status, err.code, err.message);
    return errorResponse(c, 503, "E_UNAVAILABLE", "站点网关暂时不可用，请稍后重试");
  }
  console.error("[tunnel-worker] 未处理异常：", err);
  return errorResponse(c, 500, "E_INTERNAL", "服务器内部错误");
}

export function createChannelsAdminApp(deps: TunnelWorkerDeps): Hono<ServiceAuthEnv> {
  const app = new Hono<ServiceAuthEnv>();
  app.use("*", serviceAuthMiddleware(deps.config));

  app.post("/", zValidator("json", createSchema, validationHook), async (c) => {
    const body = c.req.valid("json");
    const usernameCheck = validateUsernameFormat(body.username);
    if (!usernameCheck.ok) {
      return errorResponse(c, 400, "E_VALIDATION", "username 非法或为保留字");
    }
    const slug = validateServiceSlug(body.slug);
    if (!slug) {
      return errorResponse(c, 400, "E_VALIDATION", "服务名不在白名单内");
    }
    const targetHost = validateTunnelTargetHost(body.targetHost);
    if (!targetHost) {
      return errorResponse(c, 400, "E_VALIDATION", "targetHost 须为合法主机名或 IP（不含端口/路径）");
    }
    const targetPort = validateTunnelTargetPort(body.targetPort);
    if (targetPort === null) {
      return errorResponse(c, 400, "E_VALIDATION", "targetPort 须为 1–65535 的整数");
    }
    const expiresInDays = body.expiresInDays ?? deps.config.defaultExpiresDays;

    try {
      const result = await createChannel(deps, {
        userId: body.userId,
        username: normalizeUsername(usernameCheck.username),
        slug,
        targetHost,
        targetPort,
        actorId: body.actorId?.trim() || null,
        expiresInDays,
      });
      return c.json(
        {
          channel: result.channel,
          token: result.token,
          frpc: {
            proxyName: result.channel.proxyName,
            subdomain: result.channel.subdomain,
            subdomainHost: SITE_DOMAIN,
            targetHost: result.channel.targetHost,
            targetPort: result.channel.targetPort,
          },
        },
        201,
      );
    } catch (err) {
      return mapError(c, err);
    }
  });

  app.get("/", async (c) => {
    const all = c.req.query("all") === "true";
    const userId = c.req.query("userId")?.trim() || null;
    const statusRaw = c.req.query("status")?.trim();
    if (statusRaw && statusRaw !== "active" && statusRaw !== "revoked" && statusRaw !== "expired") {
      return errorResponse(c, 400, "E_VALIDATION", "status 非法");
    }
    if (!all && !userId) {
      return errorResponse(c, 400, "E_VALIDATION", "缺少 userId（或 all=true）");
    }
    const status = (statusRaw as "active" | "revoked" | "expired" | undefined) ?? null;
    try {
      await reapExpiredChannels(deps, { userId: all ? null : userId });
      const rows = await listChannels(deps.pool, {
        userId: all ? userId : userId,
        status,
      });
      return c.json({ total: rows.length, items: rows.map(toChannelDto) });
    } catch (err) {
      return mapError(c, err);
    }
  });

  app.delete("/:id", async (c) => {
    const id = c.req.param("id");
    if (!UUID_PATTERN.test(id)) {
      return errorResponse(c, 400, "E_VALIDATION", "id 非法");
    }
    let body: { actorId?: unknown; reason?: unknown } = {};
    try {
      const raw = await c.req.text();
      if (raw.trim()) body = JSON.parse(raw) as typeof body;
    } catch {
      return errorResponse(c, 400, "E_VALIDATION", "请求体须为 JSON");
    }
    const actorId = typeof body.actorId === "string" && body.actorId.trim() ? body.actorId.trim() : null;
    const reason = typeof body.reason === "string" && body.reason.trim() ? body.reason.trim() : null;
    try {
      const result = await revokeChannel(deps, { id, actorId, reason });
      if (!result.channel) {
        return errorResponse(c, 404, "E_NOT_FOUND", "通道不存在");
      }
      return c.json({ ok: true, revoked: result.revoked, channel: result.channel });
    } catch (err) {
      return mapError(c, err);
    }
  });

  app.get("/:id", async (c) => {
    const id = c.req.param("id");
    if (!UUID_PATTERN.test(id)) {
      return errorResponse(c, 400, "E_VALIDATION", "id 非法");
    }
    const row = await getChannelById(deps.pool, id);
    if (!row) return errorResponse(c, 404, "E_NOT_FOUND", "通道不存在");
    return c.json({ channel: toChannelDto(row) });
  });

  return app;
}
