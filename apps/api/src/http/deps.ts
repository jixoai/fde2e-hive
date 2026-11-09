import type { HiveAuth } from "../auth/index.ts";
import type { AppConfig } from "../config.ts";
import type { Pool } from "pg";
import type { SlidingWindowLimiter } from "./rateLimit.ts";

export type AppDeps = {
  config: AppConfig;
  pool: Pool;
  auth: HiveAuth;
  limiter: SlidingWindowLimiter;
};
