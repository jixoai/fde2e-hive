import type { RateLimitPolicy } from "../config.ts";

/**
 * 内存滑动窗口限流（design §5）：单实例够用；多实例化时替换共享存储。
 * 键形如 `login:ip:<ip>` / `login:user:<username>` / `register:ip:<ip>` / `available:ip:<ip>`。
 */
export class SlidingWindowLimiter {
  private readonly hits = new Map<string, number[]>();
  private readonly now: () => number;

  constructor(now: () => number = Date.now) {
    this.now = now;
  }

  check(key: string, policy: RateLimitPolicy): { allowed: boolean; retryAfterSec: number } {
    const t = this.now();
    const windowStart = t - policy.windowMs;
    const previous = this.hits.get(key) ?? [];
    const fresh = previous.filter((at) => at > windowStart);
    if (fresh.length >= policy.limit) {
      this.hits.set(key, fresh);
      const earliest = fresh[0] ?? t;
      return { allowed: false, retryAfterSec: Math.max(1, Math.ceil((earliest + policy.windowMs - t) / 1000)) };
    }
    fresh.push(t);
    this.hits.set(key, fresh);
    return { allowed: true, retryAfterSec: 0 };
  }

  reset(): void {
    this.hits.clear();
  }
}
