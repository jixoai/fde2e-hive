// FDE2E Hive web —— 积分管理查询 hooks（/apps/points，管理员；契约 trade-points-p2p §4）
import { useQuery } from "@tanstack/react-query";

import {
  api,
  type PointsTransactionKind,
  type PointsTransactionStatus,
} from "@/lib/api";

export const pointsQueryKeys = {
  all: ["points"] as const,
  stats: ["points", "stats"] as const,
  accounts: (query: { q?: string; page?: number; pageSize?: number }) =>
    ["points", "accounts", query.q ?? "", query.page ?? 1, query.pageSize ?? 20] as const,
  transactions: (query: {
    type?: PointsTransactionKind;
    status?: PointsTransactionStatus;
    q?: string;
    page?: number;
    pageSize?: number;
  }) =>
    [
      "points",
      "transactions",
      query.type ?? "",
      query.status ?? "",
      query.q ?? "",
      query.page ?? 1,
      query.pageSize ?? 20,
    ] as const,
};

export function usePointsStats() {
  return useQuery({
    queryKey: pointsQueryKeys.stats,
    queryFn: () => api.pointsStats(),
  });
}

export function usePointsAccounts(query: { q?: string; page?: number; pageSize?: number }) {
  return useQuery({
    queryKey: pointsQueryKeys.accounts(query),
    queryFn: () => api.pointsAccounts(query),
  });
}

export function usePointsTransactions(query: {
  type?: PointsTransactionKind;
  status?: PointsTransactionStatus;
  q?: string;
  page?: number;
  pageSize?: number;
}) {
  return useQuery({
    queryKey: pointsQueryKeys.transactions(query),
    queryFn: () => api.pointsTransactions(query),
  });
}
