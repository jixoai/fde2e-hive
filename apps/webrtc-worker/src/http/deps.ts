import type { Pool } from "pg";
import type { WorkerConfig } from "../config.ts";
import { NonceCache } from "../auth/serviceToken.ts";
import { probeCoturn, type CoturnProbeResult } from "../turn/probe.ts";

export type CoturnProbe = (
  host: string,
  port: number,
  timeoutMs: number,
) => Promise<CoturnProbeResult>;

export type AppDeps = {
  config: WorkerConfig;
  pool: Pool;
  nonceCache: NonceCache;
  probe: CoturnProbe;
};

export function createDeps(config: WorkerConfig, pool: Pool, probe: CoturnProbe = probeCoturn): AppDeps {
  return {
    config,
    pool,
    nonceCache: new NonceCache(Math.max(600, config.signatureWindowSeconds * 2)),
    probe,
  };
}
