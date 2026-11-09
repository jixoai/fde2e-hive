import { request as httpRequest } from "node:http";
import { request as httpsRequest } from "node:https";
import { Readable } from "node:stream";

/**
 * channel 路由专用反向代理（change tunnel-worker-service §4.1）。
 *
 * 为什么不用 fetch：Node 内置 fetch（undici）会强制把 Host 改写为 URL 的 host，
 * 无法把原始站点 Host 透传给 frps vhost；frps 按 Host 选 proxy，必须字节级保真。
 * 这里用 node:http/https 流式转发：原 method/path/query/body、过滤 hop-by-hop、
 * 客户端 abort 透传、总超时 30s（可配）。
 */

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
]);

export class ChannelProxyTimeoutError extends Error {
  constructor(message = "channel upstream timeout") {
    super(message);
    this.name = "ChannelProxyTimeoutError";
  }
}

export class ChannelProxyError extends Error {
  constructor(message: string, options?: ErrorOptions) {
    super(message, options);
    this.name = "ChannelProxyError";
  }
}

export type ChannelProxyInput = {
  /** 只决定 TCP 连接目标（frps vhost 回环口） */
  target: URL;
  /** 原始站点 Host（<slug>-<username>.site.fde2e.com） */
  originalHost: string;
  method: string;
  headers: Headers;
  body: ReadableStream<Uint8Array> | null;
  timeoutMs: number;
  signal: AbortSignal;
};

function requestHeaders(input: ChannelProxyInput): Record<string, string> {
  const headers: Record<string, string> = {};
  for (const [name, value] of input.headers.entries()) {
    const lower = name.toLowerCase();
    if (HOP_BY_HOP_REQUEST.has(lower)) continue;
    headers[lower] = value;
  }
  headers.host = input.originalHost;
  return headers;
}

export async function proxyChannelRequest(input: ChannelProxyInput): Promise<Response> {
  const isHttps = input.target.protocol === "https:";
  const requestFn = isHttps ? httpsRequest : httpRequest;
  const port = input.target.port || (isHttps ? "443" : "80");

  return await new Promise<Response>((resolve, reject) => {
    let timer: NodeJS.Timeout | undefined;
    let settled = false;

    const cleanup = () => {
      if (timer) {
        clearTimeout(timer);
        timer = undefined;
      }
      input.signal.removeEventListener("abort", onAbort);
    };

    const req = requestFn(
      {
        protocol: input.target.protocol,
        hostname: input.target.hostname,
        port,
        path: `${input.target.pathname}${input.target.search}`,
        method: input.method,
        headers: requestHeaders(input),
      },
      (res) => {
        cleanup();
        const responseHeaders = new Headers();
        for (const [name, value] of Object.entries(res.headers)) {
          if (value === undefined) continue;
          if (HOP_BY_HOP_RESPONSE.has(name.toLowerCase())) continue;
          if (Array.isArray(value)) {
            for (const item of value) responseHeaders.append(name, item);
          } else {
            responseHeaders.set(name, value);
          }
        }
        const noBody =
          input.method === "HEAD" ||
          res.statusCode === 204 ||
          res.statusCode === 205 ||
          res.statusCode === 304;
        // 响应流也加 socket 超时护栏（总超时已覆盖到首包；大 body 中途挂死也要断）
        res.setTimeout(input.timeoutMs, () => {
          res.destroy(new ChannelProxyTimeoutError("channel upstream body timeout"));
        });
        settled = true;
        resolve(
          new Response(noBody ? null : Readable.toWeb(res), {
            status: res.statusCode ?? 502,
            statusText: res.statusMessage ?? "",
            headers: responseHeaders,
          }),
        );
      },
    );

    const onAbort = () => {
      req.destroy(new ChannelProxyError("client aborted"));
    };

    timer = setTimeout(() => {
      req.destroy(new ChannelProxyTimeoutError());
    }, input.timeoutMs);
    timer.unref?.();

    if (input.signal.aborted) {
      onAbort();
    } else {
      input.signal.addEventListener("abort", onAbort, { once: true });
    }

    req.on("error", (err) => {
      cleanup();
      if (settled) return; // 响应已开始，错误由流本身传播
      if (err instanceof ChannelProxyTimeoutError) reject(err);
      else reject(new ChannelProxyError(err.message, { cause: err }));
    });

    req.on("close", cleanup);

    if (input.body) {
      const source = Readable.fromWeb(
        input.body as unknown as import("node:stream/web").ReadableStream<Uint8Array>,
      );
      source.on("error", (err) => req.destroy(err));
      source.pipe(req);
    } else {
      req.end();
    }
  });
}
