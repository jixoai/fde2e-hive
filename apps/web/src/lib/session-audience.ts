// FDE2E Hive web —— 双入口会话受众判定（见 server/docs/contract.md §4.2）
//
// `/api/auth/me` 是双入口共用接口：hive 入口要求会话受众为 hive，accounts 入口要求
// accounts。过期/残留的跨入口 Cookie（如 hive.fde2e.com 上旧登录留下的 accounts
// 受众会话）会被视为未登录，由守卫跳登录页经统一授权重新换取对应受众会话。
import type { MeResponse } from "@/lib/api";

export type SessionAudience = "accounts" | "hive";

/** 入口判定所需的会话受众：hive 入口必须 hive；accounts 入口必须 accounts。 */
export function requiredAudience(entry: "hive" | "accounts"): SessionAudience {
  return entry === "hive" ? "hive" : "accounts";
}

/**
 * 受众是否不匹配：仅当 me 存在、`sessionAudience` 为非空字符串且不等于入口要求时为 true。
 * 缺失/undefined/null（旧夹具或机器凭据）视为匹配（fail-open）；后端始终返回该字段。
 */
export function audienceMismatch(
  entry: "hive" | "accounts",
  me: { sessionAudience?: SessionAudience | null } | null | undefined,
): boolean {
  if (!me) return false;
  const actual = me.sessionAudience;
  if (typeof actual !== "string" || actual.length === 0) return false;
  return actual !== requiredAudience(entry);
}

/** 守卫用：已拿到 /me 且受众与入口不匹配 → 视为未登录。 */
export function isMismatchedSession(
  meData: MeResponse | null | undefined,
  entry: "hive" | "accounts",
): boolean {
  return !!meData && audienceMismatch(entry, meData);
}
