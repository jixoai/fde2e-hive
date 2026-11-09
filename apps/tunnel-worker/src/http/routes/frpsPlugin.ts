import { Hono } from "hono";
import type { TunnelWorkerDeps } from "../app.ts";
import { writeTunnelEvent } from "../../domain/audit.ts";
import { getChannelById } from "../../domain/channels.ts";
import { channelTokenMatches } from "../../domain/tokens.ts";

type PluginRequest = {
  version?: unknown;
  op?: unknown;
  content?: unknown;
};

function asRecord(value: unknown): Record<string, unknown> | null {
  return value !== null && typeof value === "object" && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : null;
}

function readMetas(op: string, content: Record<string, unknown>): Record<string, unknown> | null {
  if (op === "Login") return asRecord(content.metas);
  if (op === "NewProxy") {
    const user = asRecord(content.user);
    return user ? asRecord(user.metas) : null;
  }
  return null;
}

function stringOf(value: unknown): string | null {
  return typeof value === "string" && value.trim() !== "" ? value : null;
}

/**
 * frps server plugin（§2.2）：Login/NewProxy 的每通道鉴权。
 * - 从 metas 取 channelId/channelToken，查库校验 active/未过期/哈希一致；
 * - Login：合法即放行（frps 不设全局 token；TLS 承担传输加密）；
 * - NewProxy：校验 proxy_name/subdomain/proxy_type 属于该通道。
 * 路径秘密段由 FRPS_PLUGIN_SECRET 控制（空=不加段，仅回环/E2E）。
 */
export function createFrpsPluginApp(deps: TunnelWorkerDeps): Hono {
  const app = new Hono();

  async function reject(
    c: import("hono").Context,
    op: string,
    reason: string,
    channelId: string | null,
  ) {
    void writeTunnelEvent(deps.pool, {
      type: "tunnel.plugin.reject",
      channelId,
      userId: null,
      meta: { op, reason, channelId },
    }).catch((err: unknown) => {
      console.error("[tunnel-worker] plugin 拒绝审计写入失败：", err);
    });
    return c.json({ reject: true, reject_reason: reason });
  }

  app.post("/:secret?", async (c) => {
    const expected = deps.config.frpsPluginSecret;
    if (expected) {
      const provided = c.req.param("secret") ?? "";
      if (provided !== expected) {
        return c.json({ reject: true, reject_reason: "plugin path unauthorized" }, 404);
      }
    }

    let body: PluginRequest;
    try {
      body = (await c.req.json()) as PluginRequest;
    } catch {
      return c.json({ reject: true, reject_reason: "invalid json" }, 400);
    }
    const op = stringOf(body.op);
    const content = asRecord(body.content);
    if (!op || !content) {
      return c.json({ reject: true, reject_reason: "invalid plugin request" }, 400);
    }
    if (op !== "Login" && op !== "NewProxy") {
      return reject(c, op, "unsupported op", null);
    }

    const metas = readMetas(op, content);
    const channelId = metas ? stringOf(metas.channelId) : null;
    const channelToken = metas ? stringOf(metas.channelToken) : null;
    if (!channelId || !channelToken) {
      return reject(c, op, "missing channel credentials", channelId);
    }

    const channel = await getChannelById(deps.pool, channelId).catch((err: unknown) => {
      console.error("[tunnel-worker] plugin 查库失败：", err);
      return null;
    });
    if (!channel) return reject(c, op, "unknown channel", channelId);
    if (channel.status !== "active") return reject(c, op, "channel inactive", channelId);
    if (channel.expiresAt.getTime() <= Date.now()) return reject(c, op, "channel expired", channelId);
    if (!channelTokenMatches(channelToken, channel.tokenHash)) {
      return reject(c, op, "invalid channel token", channelId);
    }

    if (op === "Login") {
      const user = stringOf(content.user);
      if (user !== null && user !== channel.proxyName) {
        return reject(c, op, "user mismatch", channelId);
      }
      // frps 不设全局 token（auth.token 为空，控制消息由 TLS 保护）；认证完全由本 plugin
      // 的通道令牌校验完成，Login 原样放行（frps 随后用空 token 校验 privilege_key）。
      return c.json({ reject: false, unchange: true });
    }

    // NewProxy
    if (content.proxy_type !== "http") {
      return reject(c, op, "proxy type must be http", channelId);
    }
    if (content.proxy_name !== channel.proxyName) {
      return reject(c, op, "proxy name mismatch", channelId);
    }
    if (content.subdomain !== channel.subdomain) {
      return reject(c, op, "subdomain mismatch", channelId);
    }
    if (Array.isArray(content.custom_domains) && content.custom_domains.length > 0) {
      return reject(c, op, "custom_domains not allowed", channelId);
    }
    return c.json({ reject: false, unchange: true });
  });

  return app;
}
