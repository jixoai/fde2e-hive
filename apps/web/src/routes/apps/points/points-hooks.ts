// FDE2E Hive web —— 积分管理查询 hooks（/apps/points，管理员；零存储通讯契约 §2）
import { useQuery } from "@tanstack/react-query";

import { api, type PointsStatsQuery, type PointsTransactionReason } from "@/lib/api";

export const pointsQueryKeys = {
  all: ["points"] as const,
  /** 所有 stats 查询的前缀（可作失效入口）；具体 key 见 stats(params)。 */
  statsRoot: ["points", "stats"] as const,
  stats: (params: PointsStatsQuery = {}) =>
    ["points", "stats", params.bucket ?? "", params.from ?? "", params.to ?? ""] as const,
  accounts: (query: { q?: string; page?: number; pageSize?: number }) =>
    ["points", "accounts", query.q ?? "", query.page ?? 1, query.pageSize ?? 20] as const,
  transactions: (query: {
    q?: string;
    accountId?: string;
    reason?: PointsTransactionReason;
    page?: number;
    pageSize?: number;
  }) =>
    [
      "points",
      "transactions",
      query.accountId ?? "",
      query.reason ?? "",
      query.q ?? "",
      query.page ?? 1,
      query.pageSize ?? 20,
    ] as const,
};

export function usePointsStats(params: PointsStatsQuery = {}) {
  return useQuery({
    queryKey: pointsQueryKeys.stats(params),
    queryFn: () => api.pointsStats(params),
  });
}

export function usePointsAccounts(query: { q?: string; page?: number; pageSize?: number }) {
  return useQuery({
    queryKey: pointsQueryKeys.accounts(query),
    queryFn: () => api.pointsAccounts(query),
  });
}

export function usePointsTransactions(query: {
  q?: string;
  accountId?: string;
  reason?: PointsTransactionReason;
  page?: number;
  pageSize?: number;
}) {
  return useQuery({
    queryKey: pointsQueryKeys.transactions(query),
    queryFn: () => api.pointsTransactions(query),
  });
}
