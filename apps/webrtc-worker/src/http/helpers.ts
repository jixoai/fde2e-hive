import type { Context } from "hono";
import type { Pool } from "pg";
import type { WorkerConfig } from "../config.ts";
import { isTransientDbErrorDeep } from "../db/pool.ts";
import { sanitizeIp } from "../domain/audit.ts";

/**
 * 客户端 IP（信任边界唯一收口，同 hive）：
 * - trustProxy=false：只信 socket 地址（XFF 一律忽略）；
 * - trustProxy=true：取 XFF 最后一段（受信反代追加段），畸形则回退 socket；
 * - 结果只允许合法 IP 或 null。
 */
export function clientIp(c: Context, config: Pick<WorkerConfig, "trustProxy">): string | null {
  if (config.trustProxy) {
    const xff = c.req.header("x-forwarded-for");
    if (xff) {
      const segments = xff.split(",");
      const last = sanitizeIp(segments[segments.length - 1] ?? null);
      if (last) return last;
    }
  }
  const env = c.env as { incoming?: { socket?: { remoteAddress?: string } } } | undefined;
  return sanitizeIp(env?.incoming?.socket?.remoteAddress ?? null);
}

export function userAgentOf(c: Context): string | null {
  return c.req.header("user-agent") ?? null;
}

/** 健康检查的 DB 探针：限时返回，不让 /healthz 被池等待拖死。 */
export async function checkDb(pool: Pool, timeoutMs = 2_000): Promise<boolean> {
  return new Promise((resolve) => {
    let settled = false;
    const finish = (value: boolean): void => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      resolve(value);
    };
    const timer = setTimeout(() => finish(false), timeoutMs);
    pool
      .query("SELECT 1")
      .then(() => finish(true))
      .catch(() => finish(false));
  });
}

export { isTransientDbErrorDeep };
