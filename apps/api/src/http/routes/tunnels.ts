import { zValidator } from "@hono/zod-validator";
import {
  SITE_DOMAIN,
  SERVICE_SLUGS,
  validateServiceSlug,
  validateTunnelTargetHost,
  validateTunnelTargetPort,
} from "@fde2e-hive/shared";
import { Hono } from "hono";
import { z } from "zod";
import { getAccountById } from "../../domain/accounts.ts";
import { writeAuthEvent } from "../../domain/audit.ts";
import { renderFrpcToml } from "../../domain/frpcConfig.ts";
import {
  TunnelServiceNotConfiguredError,
  TunnelWorkerRequestError,
  type TunnelChannel,
} from "../../domain/tunnelWorker.ts";
import type { AppDeps } from "../deps.ts";
import { ApiError, ErrorCodes } from "../errors.ts";
import { clientIp, type SessionUser, userAgentOf } from "../helpers.ts";
import {
  type AppEnv,
  mustChangeGate,
  rateLimitedResponse,
  sessionMiddleware,
  tokenScopeGate,
} from "../middleware.ts";
import { validationHook } from "../validate.ts";

const UUID_PATTERN = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

const createSchema = z.object({
  serviceSlug: z.string().min(1, "请选择服务").max(32, "服务名过长"),
  targetHost: z.string().max(253, "目标主机过长").optional(),
  targetPort: z.union([z.number(), z.string()]).optional(),
  expiresInDays: z.number().int().min(1).max(365).optional(),
});

function isAdmin(user: SessionUser): boolean {
  return String(user.role ?? "")
    .split(",")
    .map((role) => role.trim())
    .includes("admin");
}

function mapTunnelError(err: unknown): ApiError {
  if (err instanceof TunnelServiceNotConfiguredError) {
    return new ApiError(
      503,
      ErrorCodes.E_UNAVAILABLE,
      "隧道服务互联未配置（TUNNEL_SERVICE_SECRET），请联系管理员",
    );
  }
  if (err instanceof TunnelWorkerRequestError) {
    if (err.code === "E_TUNNEL_QUOTA") {
      return new ApiError(
        409,
        ErrorCodes.E_TUNNEL_QUOTA,
        err.message,
        (err.body ?? undefined) as Record<string, unknown> | undefined,
      );
    }
    if (err.code === "E_TUNNEL_CONFLICT") {
      return new ApiError(
        409,
        ErrorCodes.E_TUNNEL_CONFLICT,
        err.message,
        (err.body ?? undefined) as Record<string, unknown> | undefined,
      );
    }
    if (err.code === "E_VALIDATION") {
      return new ApiError(400, ErrorCodes.E_VALIDATION, err.message);
    }
    if (err.code === "E_NOT_FOUND") {
      return new ApiError(404, ErrorCodes.E_NOT_FOUND, err.message);
    }
    console.error("[api] tunnel.worker 调用失败：", err.status, err.code, err.message);
    return new ApiError(503, ErrorCodes.E_UNAVAILABLE, "隧道服务暂时不可用，请稍后重试");
  }
  console.error("[api] 隧道操作失败（未预期）：", err);
  return new ApiError(503, ErrorCodes.E_UNAVAILABLE, "隧道服务暂时不可用，请稍后重试");
}

function toChannelPayload(deps: AppDeps, channel: TunnelChannel) {
  return {
    id: channel.id,
    userId: channel.userId,
    username: channel.username,
    serviceSlug: channel.slug,
    subdomain: channel.subdomain,
    proxyName: channel.proxyName,
    fqdn: channel.fqdn,
    url: channel.url,
    targetHost: channel.targetHost,
    targetPort: channel.targetPort,
    status: channel.status,
    expiresAt: channel.expiresAt,
    createdAt: channel.createdAt,
    revokedAt: channel.revokedAt,
    frpc: {
      serverAddr: deps.config.tunnelFrpsServerAddr,
      serverPort: deps.config.tunnelFrpsServerPort,
      tls: deps.config.tunnelFrpsTls,
      customDomain: channel.fqdn,
      subdomain: channel.subdomain,
      subdomainHost: SITE_DOMAIN,
      proxyName: channel.proxyName,
      targetHost: channel.targetHost,
      targetPort: channel.targetPort,
    },
  };
}

export function createTunnelRoutes(deps: AppDeps): Hono<AppEnv> {
  const app = new Hono<AppEnv>();
  const { config, tunnelWorker } = deps;

  app.use("*", sessionMiddleware(deps));
  app.use("*", mustChangeGate());

  /** 选项单源：UI 不硬编码 service 白名单/frps 地址/配额/默认目标 */
  app.get("/options", async (c) => {
    const session = c.get("session");
    const username = session.user.username ?? "";
    return c.json({
      siteDomain: SITE_DOMAIN,
      serviceSlugs: [...SERVICE_SLUGS],
      maxActiveChannels: config.tunnelMaxActiveChannels,
      dailyCreateLimit: config.tunnelDailyCreateLimit,
      expiresDays: config.tunnelDefaultExpiresDays,
      frps: {
        serverAddr: config.tunnelFrpsServerAddr,
        serverPort: config.tunnelFrpsServerPort,
        tls: config.tunnelFrpsTls,
      },
      defaultTarget: {
        host: config.tunnelDefaultTargetHost,
        port: config.tunnelDefaultTargetPort,
      },
      username,
      example: username ? `app-${username}.${SITE_DOMAIN}` : `app-<username>.${SITE_DOMAIN}`,
    });
  });

  app.post("/", zValidator("json", createSchema, validationHook), async (c) => {
    const session = c.get("session");
    const user = session.user;
    const ip = clientIp(c, config);
    const limited = deps.limiter.check(
      `tunnel:apply:ip:${ip ?? "unknown"}`,
      config.rateLimits.tunnelApplyPerIp,
    );
    if (!limited.allowed) return rateLimitedResponse(c, limited.retryAfterSec);

    const account = await getAccountById(deps.pool, user.id);
    const username = account?.username ?? user.username;
    if (!username) {
      throw new ApiError(400, ErrorCodes.E_VALIDATION, "当前账号没有可用的用户名");
    }

    const body = c.req.valid("json");
    const slug = validateServiceSlug(body.serviceSlug);
    if (!slug) {
      throw new ApiError(400, ErrorCodes.E_VALIDATION, "服务名不在白名单内");
    }
    const targetHost = validateTunnelTargetHost(
      body.targetHost?.trim() || config.tunnelDefaultTargetHost,
    );
    if (!targetHost) {
      throw new ApiError(400, ErrorCodes.E_VALIDATION, "目标主机须为合法主机名或 IP（不含端口/路径）");
    }
    const targetPort = validateTunnelTargetPort(
      body.targetPort === undefined || body.targetPort === ""
        ? config.tunnelDefaultTargetPort
        : body.targetPort,
    );
    if (targetPort === null) {
      throw new ApiError(400, ErrorCodes.E_VALIDATION, "目标端口须为 1–65535 的整数");
    }

    let result;
    try {
      result = await tunnelWorker.createChannel({
        userId: user.id,
        username,
        slug,
        targetHost,
        targetPort,
        actorId: user.id,
        expiresInDays: body.expiresInDays ?? config.tunnelDefaultExpiresDays,
      });
    } catch (err) {
      throw mapTunnelError(err);
    }

    try {
      await writeAuthEvent(deps.pool, {
        type: "tunnel.channel.create",
        userId: user.id,
        ip,
        userAgent: userAgentOf(c),
        meta: {
          channelId: result.channel.id,
          fqdn: result.channel.fqdn,
          serviceSlug: slug,
          targetHost,
          targetPort,
        },
      });
    } catch (err) {
      // 审计 fail-closed：反向吊销通道（tunnel.worker 侧同时撤销路由）
      await tunnelWorker.revokeChannel(result.channel.id, { actorId: user.id }).catch((cleanupError: unknown) => {
        console.error("[api] 通道审计失败后吊销失败（需人工对账）：", cleanupError);
      });
      console.error("[api] 通道申请审计失败，已回滚：", err);
      throw new ApiError(500, ErrorCodes.E_INTERNAL, "通道创建失败，请稍后重试");
    }

    const frpcToml = renderFrpcToml({
      serverAddr: config.tunnelFrpsServerAddr,
      serverPort: config.tunnelFrpsServerPort,
      tls: config.tunnelFrpsTls,
      channel: result.channel,
      frpc: result.frpc,
      token: result.token,
    });

    return c.json(
      {
        channel: toChannelPayload(deps, result.channel),
        token: result.token,
        frpcToml,
      },
      201,
    );
  });

  app.get("/", async (c) => {
    const session = c.get("session");
    const user = session.user;
    const admin = isAdmin(user);
    const all = c.req.query("all") === "true";
    const requestedUserId = c.req.query("userId")?.trim() || null;
    if (requestedUserId && !admin) {
      throw new ApiError(403, ErrorCodes.E_FORBIDDEN, "只能查看自己的通道");
    }
    const statusRaw = c.req.query("status")?.trim();
    if (statusRaw && statusRaw !== "active" && statusRaw !== "revoked" && statusRaw !== "expired") {
      throw new ApiError(400, ErrorCodes.E_VALIDATION, "参数校验失败：status 非法");
    }
    const page = Number(c.req.query("page") ?? "1") || 1;
    const pageSize = Number(c.req.query("pageSize") ?? "20") || 20;
    const allForAdmin = admin && all;
    const filterUserId = allForAdmin ? (requestedUserId ?? undefined) : user.id;

    let result;
    try {
      result = await tunnelWorker.listChannels({
        userId: filterUserId,
        all: allForAdmin,
        status: (statusRaw as "active" | "revoked" | "expired" | undefined) ?? undefined,
      });
    } catch (err) {
      throw mapTunnelError(err);
    }
    const total = result.items.length;
    const size = Math.min(100, Math.max(1, pageSize));
    const offset = (Math.max(1, page) - 1) * size;
    return c.json({
      total,
      page,
      pageSize: size,
      items: result.items.slice(offset, offset + size).map((channel) => toChannelPayload(deps, channel)),
    });
  });

  /**
   * 单通道详情（change hive-cli tasks A6 薄路由；`hive tunnels show <id>`）。
   *
   * 属主或 admin 可见；**无权限与不存在统一 404 文案**（不泄露他人通道存在性）；
   * 非法 UUID 同样 404（与 DELETE 的入参口径一致）。响应永不含通道令牌。
   */
  app.get("/:id", tokenScopeGate("tunnels:read"), async (c) => {
    const session = c.get("session");
    const user = session.user;
    const id = c.req.param("id");
    if (!UUID_PATTERN.test(id)) {
      throw new ApiError(404, ErrorCodes.E_NOT_FOUND, "通道不存在");
    }

    let channel: TunnelChannel;
    try {
      channel = await tunnelWorker.getChannel(id);
    } catch (err) {
      throw mapTunnelError(err);
    }
    if (channel.userId !== user.id && !isAdmin(user)) {
      // 统一 404：不区分「别人的通道」与「不存在」
      throw new ApiError(404, ErrorCodes.E_NOT_FOUND, "通道不存在");
    }
    return c.json({ channel: toChannelPayload(deps, channel) });
  });

  app.delete("/:id", async (c) => {
    const session = c.get("session");
    const user = session.user;
    const id = c.req.param("id");
    if (!UUID_PATTERN.test(id)) {
      throw new ApiError(404, ErrorCodes.E_NOT_FOUND, "通道不存在");
    }

    let channel;
    try {
      channel = await tunnelWorker.getChannel(id);
    } catch (err) {
      throw mapTunnelError(err);
    }
    if (channel.userId !== user.id && !isAdmin(user)) {
      throw new ApiError(403, ErrorCodes.E_FORBIDDEN, "只能吊销自己的通道");
    }

    let result;
    try {
      result = await tunnelWorker.revokeChannel(id, { actorId: user.id });
    } catch (err) {
      throw mapTunnelError(err);
    }

    try {
      await writeAuthEvent(deps.pool, {
        type: "tunnel.channel.revoke",
        userId: user.id,
        ip: clientIp(c, config),
        userAgent: userAgentOf(c),
        meta: { channelId: id, fqdn: result.channel.fqdn, ownerId: channel.userId },
      });
    } catch (err) {
      console.error("[api] 通道吊销审计失败（通道已吊销，可重试）：", err);
      throw new ApiError(500, ErrorCodes.E_INTERNAL, "通道已吊销但审计写入失败，请重试");
    }

    return c.json({
      ok: true,
      revoked: result.revoked,
      channel: toChannelPayload(deps, result.channel),
    });
  });

  return app;
}
