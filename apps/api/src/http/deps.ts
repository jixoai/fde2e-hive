import type { HiveAuth } from "../auth/index.ts";
import type { AppConfig } from "../config.ts";
import type { SiteWorkerClient } from "../domain/siteWorker.ts";
import type { TunnelWorkerClient } from "../domain/tunnelWorker.ts";
import type { WebrtcWorkerClient } from "../domain/webrtcWorker.ts";
import type { Pool } from "pg";
import type { SlidingWindowLimiter } from "./rateLimit.ts";
import type { Semaphore } from "./semaphore.ts";

export type AppDeps = {
  config: AppConfig;
  /** 引擎（better-auth/Kysely）与域查询共享池 */
  pool: Pool;
  /** 邀请核销专用小池（行锁串行化；与共享池分离防连接互等，复核 F6） */
  invitePool: Pool;
  auth: HiveAuth;
  limiter: SlidingWindowLimiter;
  /** 建号并发闸（复核 F6：防「事务连接 + 读连接」自锁死） */
  registrationGate: Semaphore;
  /** site-worker 服务客户端（HMAC 签名；测试可注入 fake） */
  siteWorker: SiteWorkerClient;
  /** tunnel.worker 服务客户端（HMAC 签名；测试可注入 fake） */
  tunnelWorker: TunnelWorkerClient;
  /** webrtc-worker 服务客户端（`X-FDE2E-*` HMAC；测试可注入 fake） */
  webrtcWorker: WebrtcWorkerClient;
};
