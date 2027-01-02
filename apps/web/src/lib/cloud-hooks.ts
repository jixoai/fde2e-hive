// FDE2E Hive web —— 云资源 TanStack Query hooks
//
// 列表扫描成本较高，前端 60 秒内复用缓存；用户点「刷新」时带 `refresh=1`
// 绕过缓存强制重新盘点。动作成功后先乐观更新单台状态，再强制刷新列表读取真实状态。
import { useCallback, useRef } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import type { QueryClient } from "@tanstack/react-query";

import {
  cloudApi,
  type CloudAction,
  type CloudActionInput,
  type CloudInstance,
  type CloudInventory,
  type CloudProviderList,
} from "@/lib/cloud-api";

export const cloudQueryKeys = {
  all: ["cloud"] as const,
  providers: ["cloud", "providers"] as const,
  instances: (provider: string) => ["cloud", "instances", provider] as const,
};

export function useCloudProviders(enabled = true) {
  return useQuery<CloudProviderList>({
    queryKey: cloudQueryKeys.providers,
    queryFn: () => cloudApi.providers(),
    enabled,
    retry: false,
  });
}

/** 乐观中间态：动作受理后先显示进行中的状态，随后的强制刷新用服务端结果覆盖。 */
export function optimisticState(action: CloudAction): CloudInstance["state"] {
  return action === "start" || action === "reboot" ? "starting" : "stopping";
}

/** 把动作的乐观状态写进当前列表缓存（下一次强制刷新覆盖）。 */
export function applyOptimisticState(queryClient: QueryClient, input: CloudActionInput): void {
  queryClient.setQueryData<CloudInventory>(
    cloudQueryKeys.instances(input.provider),
    (previous) => {
      if (!previous) return previous;
      return {
        ...previous,
        items: previous.items.map((item) =>
          item.id === input.id && item.kind === input.kind
            ? { ...item, state: optimisticState(input.action) }
            : item,
        ),
      };
    },
  );
}

export function useCloudInstances(provider: string | null, enabled = true) {
  const forceRefreshRef = useRef(false);
  const providerKey = provider ?? "";
  const query = useQuery<CloudInventory>({
    queryKey: cloudQueryKeys.instances(providerKey),
    queryFn: () => {
      const refresh = forceRefreshRef.current;
      forceRefreshRef.current = false;
      return cloudApi.instances(providerKey, { refresh });
    },
    enabled: enabled && Boolean(provider),
    staleTime: 60_000,
    retry: false,
  });
  const { refetch } = query;
  const refresh = useCallback(() => {
    forceRefreshRef.current = true;
    return refetch();
  }, [refetch]);
  return { query, refresh };
}

export function useCloudAction() {
  return useMutation({
    mutationFn: (input: CloudActionInput) => cloudApi.act(input),
  });
}
