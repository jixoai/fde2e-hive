import { randomUUID } from "node:crypto";
import { parseSiteHost } from "@fde2e-hive/shared";
import { Hono } from "hono";
import type { SiteWorkerConfig } from "../config.ts";
import type { RouteStore, SiteRouteRow } from "../domain/routes.ts";
import { renderErrorPage } from "../page.ts";
import { createRoutesAdminApp } from "./routes/admin.ts";
import { ChannelProxyTimeoutError, proxyChannelRequest } from "./channelProxy.ts";
import { errorResponse } from "./serviceAuth.ts";

export type SiteWorkerDeps = {
  config: SiteWorkerConfig;
  store: RouteStore;
  /** 测试注入；默认全局 fetch */
  fetchImpl?: typeof fetch;
};

const HOP_BY_HOP_REQUEST = new Set([
  "connection",
  "keep-alive",
  "proxy-authenticate",
  "proxy-authorization",
  "te",
  "trailer",
  "transfer-encoding",
  "upgrade",
  "host",
  "accept-encoding",
]);

const HOP_BY_HOP_RESPONSE = new Set([
  "connection",
  "keep-alive",
  "proxy-authenticate",
  "proxy-authorization",
  "te",
  "trailer",
  "transfer-encoding",
  "upgrade",
  "content-encoding",
  "content-length",
]);

function clientIp(c: import("hono").Context): string | null {
  const env = c.env as { incoming?: { socket?: { remoteAddress?: string } } } | undefined;
  return env?.incoming?.socket?.remoteAddress ?? null;
}

/** 目标 URL：保留上游 base path，拼接原请求 path 与查询串 */
export function buildTargetUrl(target: string, requestUrl: URL): URL {
  const base = new URL(target);
  const basePath = base.pathname.replace(/\/+$/, "");
  const incomingPath = requestUrl.pathname.startsWith("/") ? requestUrl.pathname : `/${requestUrl.pathname}`;
  base.pathname = `${basePath}${incomingPath}` || "/";
  base.search = requestUrl.search;
  base.hash = "";
  return base;
}

function htmlResponse(body: string, status: number): Response {
  return new Response(body, {
    status,
    headers: {
      "content-type": "text/html; charset=utf-8",
      "cache-control": "no-store",
      "x-content-type-options": "nosniff",
      "referrer-policy": "no-referrer",
    },
  });
}

function brandedError(status: number, title: string, message: string, host: string | null): Response {
  return htmlResponse(renderErrorPage({ status, title, message, host }), status);
}

function logRequest(entry: {
  requestId: string;
  host: string | null;
  method: string;
  path: string;
  status: number;
  durationMs: number;
  routeVersion?: number;
  targetKind?: string;
  ip: string | null;
}): void {
  console.log(
    JSON.stringify({
      ts: new Date().toISOString(),
      service: "site-worker",
      ...entry,
    }),
  );
}

export function createSiteWorkerApp(deps: SiteWorkerDeps): Hono {
  const app = new Hono();
  const fetchImpl = deps.fetchImpl ?? fetch;

  app.onError((err, c) => {
    console.error("[site-worker] 未处理异常：", err);
    if (c.req.path.startsWith("/api/routes")) {
      return errorResponse(c, 500, "E_INTERNAL", "服务器内部错误");
    }
    const host = c.req.header("host") ?? null;
    return brandedError(500, "服务异常", "请求处理失败，请稍后重试。", host);
  });

  app.get("/healthz", (c) => c.json({ ok: true }));

  // 管理 API（服务令牌；站点 Host 不可达）
  app.route("/api/routes", createRoutesAdminApp({ store: deps.store, config: deps.config }));

  // 网关：所有其余路径按 Host 路由
  app.all("*", async (c) => {
    const startedAt = performance.now();
    const requestId = randomUUID();
    const ip = clientIp(c);
    const hostHeader = c.req.header("host") ?? new URL(c.req.url).host;
    const parts = parseSiteHost(hostHeader);
    const path = c.req.path;
    const method = c.req.method;

    const finish = (
      response: Response,
      extra: { routeVersion?: number; targetKind?: string } = {},
    ): Response => {
      response.headers.set("x-request-id", requestId);
      logRequest({
        requestId,
        host: parts?.fqdn ?? hostHeader,
        method,
        path,
        status: response.status,
        durationMs: Math.round(performance.now() - startedAt),
        routeVersion: extra.routeVersion,
        targetKind: extra.targetKind,
        ip,
      });
      return response;
    };

    if (!parts) {
      void deps.store.recordEvent({
        host: hostHeader.slice(0, 200),
        type: "gateway.404",
        ip,
        meta: { reason: "invalid_host", method, path },
      });
      return finish(
        brandedError(404, "站点不存在", "该地址未绑定任何站点，或已被释放。", hostHeader.slice(0, 200)),
      );
    }

    const route = await deps.store.getActive(parts.fqdn);
    if (!route) {
      void deps.store.recordEvent({
        host: parts.fqdn,
        type: "gateway.404",
        ip,
        meta: { reason: "unregistered", method, path },
      });
      return finish(brandedError(404, "站点未开通", "该站点尚未注册或已停止服务。", parts.fqdn));
    }

    let targetUrl: URL;
    try {
      targetUrl = buildTargetUrl(route.target, new URL(c.req.url));
    } catch {
      return finish(brandedError(502, "上游配置异常", "站点目标地址配置无效。", parts.fqdn), {
        routeVersion: route.version,
        targetKind: route.targetKind,
      });
    }

    const headers = new Headers();
    for (const [name, value] of c.req.raw.headers.entries()) {
      if (HOP_BY_HOP_REQUEST.has(name.toLowerCase())) continue;
      headers.set(name, value);
    }
    const incomingXff = c.req.header("x-forwarded-for");
    headers.set(
      "x-forwarded-for",
      [incomingXff, ip].filter((value): value is string => Boolean(value)).join(", ") || "unknown",
    );
    headers.set("x-forwarded-host", hostHeader);
    headers.set("x-forwarded-proto", c.req.header("x-forwarded-proto") ?? "http");
    headers.set("x-request-id", requestId);

    const body = method !== "GET" && method !== "HEAD" ? (c.req.raw.body ?? null) : null;

    try {
      let response: Response;
      if (route.targetKind === "channel") {
        // channel：Host 必须是原始站点 Host（frps vhost 按 Host 选 proxy）；
        // target 只决定 TCP 连接（frps vhost 回环口）。
        headers.set("host", parts.fqdn);
        response = await proxyChannelRequest({
          target: targetUrl,
          originalHost: parts.fqdn,
          method,
          headers,
          body,
          timeoutMs: deps.config.upstreamTimeoutMs,
          signal: c.req.raw.signal,
        });
      } else {
        headers.set("host", targetUrl.host);
        const init: RequestInit & { duplex?: "half" } = {
          method,
          headers,
          redirect: "manual",
          signal: AbortSignal.timeout(deps.config.upstreamTimeoutMs),
        };
        if (body) {
          init.body = body;
          init.duplex = "half";
        }
        const upstream = await fetchImpl(targetUrl.toString(), init);
        const responseHeaders = new Headers();
        for (const [name, value] of upstream.headers.entries()) {
          if (HOP_BY_HOP_RESPONSE.has(name.toLowerCase())) continue;
          responseHeaders.set(name, value);
        }
        const noBody = upstream.status === 204 || upstream.status === 205 || upstream.status === 304;
        response = new Response(noBody ? null : upstream.body, {
          status: upstream.status,
          statusText: upstream.statusText,
          headers: responseHeaders,
        });
      }
      response.headers.set("x-site-route-version", String(route.version));
      return finish(response, { routeVersion: route.version, targetKind: route.targetKind });
    } catch (err) {
      const isTimeout =
        err instanceof ChannelProxyTimeoutError ||
        (err instanceof Error &&
          (err.name === "TimeoutError" || err.name === "AbortError" || /abort/i.test(err.message)));
      const status = isTimeout ? 504 : 502;
      void deps.store.recordEvent({
        host: parts.fqdn,
        type: status === 504 ? "gateway.504" : "gateway.502",
        ip,
        meta: { reason: isTimeout ? "timeout" : "upstream_error", method, path },
      });
      console.error("[site-worker] 上游代理失败：", {
        host: parts.fqdn,
        target: route.target,
        status,
        error: err instanceof Error ? err.message : String(err),
      });
      return finish(
        brandedError(
          status,
          status === 504 ? "上游超时" : "上游不可达",
          status === 504 ? "站点服务响应超时，请稍后重试。" : "站点服务暂时不可达。",
          parts.fqdn,
        ),
        { routeVersion: route.version, targetKind: route.targetKind },
      );
    }
  });

  return app;
}

/** 供测试/运维复用的路由快照信息（不经过网关） */
export function routeSummary(route: SiteRouteRow): string {
  return `${route.host} → ${route.targetKind}:${route.target} (v${route.version}, ${route.status})`;
}
