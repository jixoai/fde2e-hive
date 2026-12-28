// FDE2E Hive web —— Hive Magpie 管理查询/变更 hooks（应用路由目录内）
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import {
  api,
  type MagpieServiceCreateInput,
  type MagpieServiceUpdateInput,
} from "@/lib/api";

export const magpieQueryKeys = {
  all: ["magpie"] as const,
  services: ["magpie", "services"] as const,
  groups: ["magpie", "groups"] as const,
  bindings: (query?: { q?: string; groupKey?: string }) =>
    ["magpie", "bindings", query?.q ?? "", query?.groupKey ?? ""] as const,
  accounts: ["magpie", "accounts"] as const,
};

export function useMagpieServices() {
  return useQuery({
    queryKey: magpieQueryKeys.services,
    queryFn: () => api.magpieServices(),
  });
}

export function useMagpieGroups() {
  return useQuery({
    queryKey: magpieQueryKeys.groups,
    queryFn: () => api.magpieGroups(),
  });
}

export function useMagpieBindings(query?: { q?: string; groupKey?: string }) {
  return useQuery({
    queryKey: magpieQueryKeys.bindings(query),
    queryFn: () => api.magpieBindings(query),
  });
}

export function useMagpieAccounts() {
  return useQuery({
    queryKey: magpieQueryKeys.accounts,
    queryFn: () => api.magpieAccounts(),
  });
}

function useMagpieMutation<TInput, TResult>(mutationFn: (input: TInput) => Promise<TResult>) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn,
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: magpieQueryKeys.all });
    },
  });
}

export function useCreateMagpieService() {
  return useMagpieMutation((input: MagpieServiceCreateInput) => api.createMagpieService(input));
}

export function useUpdateMagpieService() {
  return useMagpieMutation((input: { id: string; patch: MagpieServiceUpdateInput }) =>
    api.updateMagpieService(input.id, input.patch),
  );
}

export function useDeleteMagpieService() {
  return useMagpieMutation((id: string) => api.deleteMagpieService(id));
}

export function useTestMagpieService() {
  return useMutation({ mutationFn: (id: string) => api.testMagpieService(id) });
}

export function useUpdateMagpieGroup() {
  return useMagpieMutation(
    (input: { key: string; patch: { name?: string; defaultBalanceCents?: number; concurrency?: number } }) =>
      api.updateMagpieGroup(input.key, input.patch),
  );
}

export function useUpdateMagpieBinding() {
  return useMagpieMutation(
    (input: { accountId: string; patch: { groupKey?: string; balanceCents?: number } }) =>
      api.updateMagpieBinding(input.accountId, input.patch),
  );
}

export function useGrantMagpieBalances() {
  return useMagpieMutation(
    (input: { groupKey?: string; accountIds?: string[]; amountCents: number; mode: "add" | "set" }) =>
      api.grantMagpieBalances(input),
  );
}
