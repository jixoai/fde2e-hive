/**
 * FIFO 异步信号量（注册并发闸；复核 F6 收口）。
 *
 * 背景：单笔建号在 `withAuthTransaction` 内同时占用「引擎事务连接」+「引擎事务外读连接」
 * （better-auth 的预检读走基础池），即峰值约 2 条连接/笔。当并发笔数 ≥ 池上限时，
 * 全部连接被事务持有、各笔又在等第二条连接 → 自锁死（实测挂起，非 500）。
 * 闸门把在飞建号数钉在 `poolMax/2` 以下，保证「事务连接 + 读连接」永有裕量，
 * 超出部分在闸门排队（有界等待，随前序完成推进）。
 */
export class Semaphore {
  private available: number;
  private readonly waiters: Array<() => void> = [];

  constructor(permits: number) {
    if (!Number.isFinite(permits) || permits < 1) throw new Error("Semaphore 许可数须 ≥1");
    this.available = Math.floor(permits);
  }

  async acquire(): Promise<void> {
    if (this.available > 0) {
      this.available -= 1;
      return;
    }
    await new Promise<void>((resolve) => {
      this.waiters.push(resolve);
    });
  }

  release(): void {
    const next = this.waiters.shift();
    if (next) {
      next();
      return;
    }
    this.available += 1;
  }

  /** 在闸内执行（无论成功/失败都归还许可） */
  async run<T>(fn: () => Promise<T>): Promise<T> {
    await this.acquire();
    try {
      return await fn();
    } finally {
      this.release();
    }
  }

  /** 诊断/测试用：当前可用许可与排队数 */
  snapshot(): { available: number; queued: number } {
    return { available: this.available, queued: this.waiters.length };
  }
}
