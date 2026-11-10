import { Hono } from "hono";
import { listAuditEvents } from "../../domain/audit.ts";
import type { AppDeps } from "../deps.ts";
import { ApiError, ErrorCodes } from "../errors.ts";
import {
  type AppEnv,
  mustChangeGate,
  rateLimitedResponse,
  sessionMiddleware,
  tokenScopeGate,
} from "../middleware.ts";

/** 事件类型前缀字符集：只允许类型名本身（`login.rate_limited` 等），杜绝通配/注入字形 */
const TYPE_PREFIX_PATTERN = /^[a-z][a-z0-9._-]{0,63}$/;
const DEFAULT_PAGE_SIZE = 20;
const MAX_PAGE_SIZE = 100;

function invalid(message: string): ApiError {
  return new ApiError(400, ErrorCodes.E_VALIDATION, `参数校验失败：${message}`);
}

function parseInteger(
  raw: string | undefined,
  fallback: number,
  min: number,
  max: number,
  label: string,
): number {
  if (raw === undefined || raw === "") return fallback;
  if (!/^\d+$/.test(raw)) throw invalid(`${label} 须为正整数`);
  const value = Number(raw);
  if (!Number.isSafeInteger(value) || value < min || value > max) {
    throw invalid(`${label} 须在 ${min}-${max} 之间`);
  }
  return value;
}

function parseTimestamp(raw: string | undefined, label: string): Date | null {
  if (raw === undefined || raw.trim() === "") return null;
  const date = new Date(raw);
  if (Number.isNaN(date.getTime())) throw invalid(`${label} 须为 ISO 8601 时间`);
  return date;
}

function parseAll(raw: string | undefined): boolean {
  if (raw === undefined || raw === "") return false;
  if (raw === "1" || raw === "true") return true;
  if (raw === "0" || raw === "false") return false;
  throw invalid("all 取值须为 1/0（或 true/false）");
}

function isAdmin(role: string | null | undefined): boolean {
  return String(role ?? "")
    .split(",")
    .map((entry) => entry.trim())
    .includes("admin");
}

/**
 * 审计读面（change hive-console-redesign tasks G3.1；规格 specs/audit-log）。
 *
 * `GET /api/audit`：登录态默认读**本人**事件；admin 传 `all=1` 读全站。
 * - 参数：`page`（≥1）、`pageSize`（1-100，缺省 20）、`type`（事件类型前缀）、
 *   `since`/`until`（ISO 8601 时间范围）；
 * - 返回 `{total, items:[{id,type,actor:{id,username}|null,ip,meta,createdAt}]}`；
 * - meta 读取侧白名单脱敏（凭据类字段即使误写入也不会回传）；
 * - 只读：**不写新审计**（避免读取自激）；全部响应 `Cache-Control: no-store`；
 * - 按会话用户限流（429 + Retry-After；未登录 401 不占桶）；
 * - 非 admin 携带 `all=1` → 403（不降级、不泄漏全站总数）。
 */
export function createAuditRoutes(deps: AppDeps): Hono<AppEnv> {
  const app = new Hono<AppEnv>();
  const { pool, config } = deps;

  // 只读事件流同样不应被任何中间层缓存（含错误路径）
  app.use("*", async (c, next) => {
    c.header("Cache-Control", "no-store");
    await next();
  });
  app.use("*", sessionMiddleware(deps));
  app.use("*", mustChangeGate());

  app.get("/", tokenScopeGate("audit:read"), async (c) => {
    const session = c.get("session");
    const user = session.user;

    const policy = config.rateLimits.auditReadPerUser;
    const limited = deps.limiter.check(`audit:read:user:${user.id}`, policy);
    if (!limited.allowed) return rateLimitedResponse(c, limited.retryAfterSec);

    const all = parseAll(c.req.query("all"));
    if (all && !isAdmin(user.role)) {
      throw new ApiError(403, ErrorCodes.E_FORBIDDEN, "需要管理员权限");
    }

    const typeRaw = c.req.query("type")?.trim() ?? "";
    if (typeRaw !== "" && !TYPE_PREFIX_PATTERN.test(typeRaw)) {
      throw invalid("type 须为事件类型前缀（小写字母、数字、点、下划线或连字符）");
    }

    const page = parseInteger(c.req.query("page"), 1, 1, 100_000, "page");
    const pageSize = parseInteger(
      c.req.query("pageSize"),
      DEFAULT_PAGE_SIZE,
      1,
      MAX_PAGE_SIZE,
      "pageSize",
    );
    const since = parseTimestamp(c.req.query("since"), "since");
    const until = parseTimestamp(c.req.query("until"), "until");
    if (since && until && since.getTime() > until.getTime()) {
      throw invalid("since 不能晚于 until");
    }

    const result = await listAuditEvents(pool, {
      userId: all ? null : user.id,
      typePrefix: typeRaw === "" ? null : typeRaw,
      since,
      until,
      page,
      pageSize,
    });
    return c.json({ total: result.total, items: result.items });
  });

  return app;
}
