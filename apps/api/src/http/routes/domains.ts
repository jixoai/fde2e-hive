import { zValidator } from "@hono/zod-validator";
import {
  SITE_DOMAIN,
  SERVICE_SLUGS,
  TARGET_KINDS,
  TARGET_MAX_LENGTH,
  buildSiteFqdn,
  parseSiteHost,
  validateServiceSlug,
  validateTargetUrl,
} from "@fde2e-hive/shared";
import type { Context } from "hono";
import { Hono } from "hono";
import { z } from "zod";
import { getAccountById } from "../../domain/accounts.ts";
import { writeAuthEvent } from "../../domain/audit.ts";
import {
  deleteDomain,
  domainCooldownUntil,
  findActiveDomainByFqdn,
  findLatestReleasedDomain,
  getDomainById,
  insertDomain,
  listDomains,
  markDomainReleased,
  revertDomainRelease,
  toDomainDto,
} from "../../domain/domains.ts";
import {
  ServiceNotConfiguredError,
  SiteWorkerRequestError,
  type SiteWorkerClient,
} from "../../domain/siteWorker.ts";
import type { AppDeps } from "../deps.ts";
import { ApiError, ErrorCodes } from "../errors.ts";
import { clientIp, type SessionUser, userAgentOf } from "../helpers.ts";
import {
  type AppEnv,
  mustChangeGate,
  rateLimitedResponse,
  sessionMiddleware,
} from "../middleware.ts";
import { safeText, validationHook } from "../validate.ts";

const UUID_PATTERN = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

const applyDomainSchema = z.object({
  serviceSlug: z.string().min(1, "请选择服务").max(32, "服务名过长"),
  targetKind: z.enum(TARGET_KINDS, { message: "目标类型不合法" }),
  target: safeText({
    min: 1,
    max: TARGET_MAX_LENGTH,
    label: "目标地址",
    requiredMessage: "请输入目标地址",
    tooLongMessage: "目标地址过长",
  }),
});

function isAdmin(user: SessionUser): boolean {
  return String(user.role ?? "")
    .split(",")
    .map((role) => role.trim())
    .includes("admin");
}

function mapSyncError(err: unknown): ApiError {
  if (err instanceof ServiceNotConfiguredError) {
    return new ApiError(
      503,
      ErrorCodes.E_UNAVAILABLE,
      "域名服务互联未配置（SERVICE_SECRET），请联系管理员",
    );
  }
  if (err instanceof SiteWorkerRequestError) {
    if (err.code === "E_ROUTE_CONFLICT") {
      return new ApiError(409, ErrorCodes.E_DOMAIN_CONFLICT, "域名在网关侧存在冲突，请稍后重试");
    }
    console.error("[api] 域名同步到 site-worker 失败：", err);
    return new ApiError(503, ErrorCodes.E_UNAVAILABLE, "域名网关暂时不可用，请稍后重试");
  }
  console.error("[api] 域名同步失败（未预期）：", err);
  return new ApiError(503, ErrorCodes.E_UNAVAILABLE, "域名网关暂时不可用，请稍后重试");
}

async function rejectAudit(
  deps: AppDeps,
  c: Context,
  userId: string | null,
  reason: string,
  meta: Record<string, unknown> = {},
): Promise<void> {
  try {
    await writeAuthEvent(deps.pool, {
      type: "domain.reject",
      userId,
      ip: clientIp(c, deps.config),
      userAgent: userAgentOf(c),
      meta: { reason, ...meta },
    });
  } catch (err) {
    // 拒绝审计尽力而为：审计自身故障不得把 4xx 变成 5xx
    console.error("[api] domain.reject 审计写入失败（不改变拒绝结果）：", err);
  }
}

export function createDomainRoutes(deps: AppDeps): Hono<AppEnv> {
  const app = new Hono<AppEnv>();
  const { pool, config, siteWorker } = deps;

  app.use("*", sessionMiddleware(deps));
  app.use("*", mustChangeGate());

  /** 选项单一信源：UI 不硬编码 service 白名单/冷却天数/规则 */
  app.get("/options", async (c) => {
    const session = c.get("session");
    const username = session.user.username ?? "";
    return c.json({
      siteDomain: SITE_DOMAIN,
      serviceSlugs: [...SERVICE_SLUGS],
      targetKinds: [...TARGET_KINDS],
      cooldownDays: config.domainCooldownDays,
      maxTargetLength: TARGET_MAX_LENGTH,
      username,
      example: username ? buildSiteFqdn("app", username) : `app-<username>.${SITE_DOMAIN}`,
    });
  });

  app.post("/", zValidator("json", applyDomainSchema, validationHook), async (c) => {
    const session = c.get("session");
    const user = session.user;
    const ip = clientIp(c, config);
    const limited = deps.limiter.check(`domain:apply:ip:${ip ?? "unknown"}`, config.rateLimits.domainApplyPerIp);
    if (!limited.allowed) return rateLimitedResponse(c, limited.retryAfterSec);

    const account = await getAccountById(pool, user.id);
    const username = account?.username ?? user.username;
    if (!username) {
      await rejectAudit(deps, c, user.id, "no_username");
      throw new ApiError(400, ErrorCodes.E_VALIDATION, "当前账号没有可用的用户名");
    }

    const body = c.req.valid("json");
    const serviceSlug = validateServiceSlug(body.serviceSlug);
    if (!serviceSlug) {
      await rejectAudit(deps, c, user.id, "service_slug", { serviceSlug: body.serviceSlug });
      throw new ApiError(400, ErrorCodes.E_VALIDATION, "服务名不在白名单内");
    }
    const fqdn = buildSiteFqdn(serviceSlug, username);
    if (!parseSiteHost(fqdn)) {
      await rejectAudit(deps, c, user.id, "reserved_host", { fqdn });
      throw new ApiError(400, ErrorCodes.E_VALIDATION, "该域名被系统保留，请更换服务名");
    }
    if (fqdn.length > 63 + 1 + SITE_DOMAIN.length) {
      await rejectAudit(deps, c, user.id, "host_too_long", { fqdn });
      throw new ApiError(400, ErrorCodes.E_VALIDATION, "域名过长");
    }
    const target = validateTargetUrl(body.target);
    if (!target) {
      await rejectAudit(deps, c, user.id, "target", { targetKind: body.targetKind });
      throw new ApiError(400, ErrorCodes.E_VALIDATION, "目标地址须为合法的 http(s) URL");
    }

    const active = await findActiveDomainByFqdn(pool, fqdn);
    if (active) {
      await rejectAudit(deps, c, user.id, "already_active", { fqdn, domainId: active.id });
      throw new ApiError(409, ErrorCodes.E_DOMAIN_CONFLICT, "该域名已被注册");
    }
    const released = await findLatestReleasedDomain(pool, fqdn);
    const cooldownUntil = domainCooldownUntil(released?.releasedAt ?? null, config.domainCooldownDays);
    if (cooldownUntil) {
      await rejectAudit(deps, c, user.id, "cooldown", { fqdn, availableAt: cooldownUntil.toISOString() });
      throw new ApiError(
        409,
        ErrorCodes.E_DOMAIN_COOLDOWN,
        `该域名处于冷却期，${cooldownUntil.toISOString()} 后可重新申请`,
        { availableAt: cooldownUntil.toISOString() },
      );
    }

    let domain;
    try {
      domain = await insertDomain(pool, {
        userId: user.id,
        serviceSlug,
        fqdn,
        targetKind: body.targetKind,
        target,
        createdBy: user.id,
      });
    } catch (err) {
      if ((err as { code?: unknown }).code === "23505") {
        await rejectAudit(deps, c, user.id, "already_active", { fqdn });
        throw new ApiError(409, ErrorCodes.E_DOMAIN_CONFLICT, "该域名已被注册");
      }
      throw err;
    }

    try {
      await siteWorker.upsertRoute({
        host: fqdn,
        targetKind: body.targetKind,
        target,
        domainId: domain.id,
      });
    } catch (err) {
      // 同步失败：撤销刚插入的域名行（不留「hive 有域名、网关没路由」的假注册）
      await deleteDomain(pool, domain.id).catch((cleanupError: unknown) => {
        console.error("[api] 域名同步失败后清理行失败（需人工对账）：", cleanupError);
      });
      throw mapSyncError(err);
    }

    try {
      await writeAuthEvent(pool, {
        type: "domain.apply",
        userId: user.id,
        ip,
        userAgent: userAgentOf(c),
        meta: {
          domainId: domain.id,
          fqdn,
          serviceSlug,
          targetKind: body.targetKind,
        },
      });
    } catch (err) {
      // 审计 fail-closed：反向吊销网关路由并撤销域名行
      await siteWorker.revokeRoute(fqdn).catch((cleanupError: unknown) => {
        console.error("[api] 域名审计失败后吊销路由失败（需人工对账）：", cleanupError);
      });
      await deleteDomain(pool, domain.id).catch((cleanupError: unknown) => {
        console.error("[api] 域名审计失败后清理行失败（需人工对账）：", cleanupError);
      });
      console.error("[api] 域名申请审计失败，已回滚：", err);
      throw new ApiError(500, ErrorCodes.E_INTERNAL, "域名申请失败，请稍后重试");
    }

    return c.json({ domain: toDomainDto(domain, config.domainCooldownDays) });
  });

  app.get("/", async (c) => {
    const session = c.get("session");
    const user = session.user;
    const admin = isAdmin(user);
    const all = c.req.query("all") === "true";
    const requestedUserId = c.req.query("userId")?.trim() || null;
    if (requestedUserId && !admin) {
      throw new ApiError(403, ErrorCodes.E_FORBIDDEN, "只能查看自己的域名");
    }
    // admin：userId 过滤 > all=true 全库 > 默认自己的域名
    const filterUserId = !admin ? user.id : (requestedUserId ?? (all ? null : user.id));
    const statusRaw = c.req.query("status")?.trim();
    if (statusRaw && statusRaw !== "active" && statusRaw !== "released") {
      throw new ApiError(400, ErrorCodes.E_VALIDATION, "参数校验失败：status 非法");
    }
    const page = Number(c.req.query("page") ?? "1") || 1;
    const pageSize = Number(c.req.query("pageSize") ?? "20") || 20;
    const result = await listDomains(pool, {
      page,
      pageSize,
      userId: filterUserId,
      status: (statusRaw as "active" | "released" | undefined) ?? null,
    });
    return c.json({
      total: result.total,
      page,
      pageSize,
      items: result.items.map((row) => toDomainDto(row, config.domainCooldownDays)),
    });
  });

  app.post("/:id/release", async (c) => {
    const session = c.get("session");
    const user = session.user;
    const id = c.req.param("id");
    if (!UUID_PATTERN.test(id)) {
      throw new ApiError(404, ErrorCodes.E_NOT_FOUND, "域名不存在");
    }
    const domain = await getDomainById(pool, id);
    if (!domain) throw new ApiError(404, ErrorCodes.E_NOT_FOUND, "域名不存在");
    if (domain.userId !== user.id && !isAdmin(user)) {
      throw new ApiError(403, ErrorCodes.E_FORBIDDEN, "只能释放自己的域名");
    }
    if (domain.status === "released") {
      throw new ApiError(409, ErrorCodes.E_CONFLICT, "域名已释放");
    }

    // 先吊销网关路由（失败则不改变域名状态，避免「已释放但仍可访问」）
    try {
      await siteWorker.revokeRoute(domain.fqdn);
    } catch (err) {
      throw mapSyncError(err);
    }

    let updated;
    try {
      updated = await markDomainReleased(pool, { id, releasedBy: user.id });
    } catch (err) {
      // DB 更新失败：尽力重建路由，恢复可服务状态
      await restoreRoute(siteWorker, domain).catch((restoreError: unknown) => {
        console.error("[api] 域名释放回滚后重建路由失败（需人工对账）：", restoreError);
      });
      throw err;
    }
    if (!updated) {
      throw new ApiError(409, ErrorCodes.E_CONFLICT, "域名已释放");
    }

    try {
      await writeAuthEvent(pool, {
        type: "domain.release",
        userId: user.id,
        ip: clientIp(c, config),
        userAgent: userAgentOf(c),
        meta: { domainId: id, fqdn: domain.fqdn, ownerId: domain.userId },
      });
    } catch (err) {
      await revertDomainRelease(pool, id).catch((revertError: unknown) => {
        console.error("[api] 域名释放审计失败后回滚状态失败（需人工对账）：", revertError);
      });
      await restoreRoute(siteWorker, domain).catch((restoreError: unknown) => {
        console.error("[api] 域名释放审计失败后重建路由失败（需人工对账）：", restoreError);
      });
      console.error("[api] 域名释放审计失败，已回滚：", err);
      throw new ApiError(500, ErrorCodes.E_INTERNAL, "域名释放失败，请稍后重试");
    }

    return c.json({ ok: true, domain: toDomainDto(updated, config.domainCooldownDays) });
  });

  return app;
}

async function restoreRoute(
  siteWorker: SiteWorkerClient,
  domain: { fqdn: string; targetKind: "channel" | "upstream"; target: string; id: string },
): Promise<void> {
  await siteWorker.upsertRoute({
    host: domain.fqdn,
    targetKind: domain.targetKind,
    target: domain.target,
    domainId: domain.id,
  });
}
