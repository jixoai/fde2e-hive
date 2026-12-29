// FDE2E Hive web —— 阿里云 RAM 账户 TanStack Query hooks
//
// 写操作成功后同时失效 ["aliyun-ram"]、["sms"] 与 ["domains"]：短信/域名通道列表内嵌了
// 绑定账户的名称/掩码/状态，账户改名或停用后通道视图需要跟着刷新。
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import {
  aliyunRamApi,
  type AliyunRamAccountCreateInput,
  type AliyunRamAccountUpdateInput,
} from "@/lib/aliyun-ram-api";

export const aliyunRamQueryKeys = {
  all: ["aliyun-ram"] as const,
  accounts: ["aliyun-ram", "accounts"] as const,
  account: (id: string) => ["aliyun-ram", "account", id] as const,
};

function useInvalidateAliyunRam() {
  const queryClient = useQueryClient();
  return () => {
    void queryClient.invalidateQueries({ queryKey: aliyunRamQueryKeys.all });
    void queryClient.invalidateQueries({ queryKey: ["sms"] });
    void queryClient.invalidateQueries({ queryKey: ["domains"] });
  };
}

export function useAliyunRamAccounts(enabled = true) {
  return useQuery({
    queryKey: aliyunRamQueryKeys.accounts,
    queryFn: () => aliyunRamApi.accounts(),
    enabled,
  });
}

export function useCreateAliyunRamAccount() {
  const invalidate = useInvalidateAliyunRam();
  return useMutation({
    mutationFn: (input: AliyunRamAccountCreateInput) => aliyunRamApi.createAccount(input),
    onSuccess: invalidate,
  });
}

export function useUpdateAliyunRamAccount() {
  const invalidate = useInvalidateAliyunRam();
  return useMutation({
    mutationFn: ({ id, input }: { id: string; input: AliyunRamAccountUpdateInput }) =>
      aliyunRamApi.updateAccount(id, input),
    onSuccess: invalidate,
  });
}

export function useDeleteAliyunRamAccount() {
  const invalidate = useInvalidateAliyunRam();
  return useMutation({
    mutationFn: (id: string) => aliyunRamApi.deleteAccount(id),
    onSuccess: invalidate,
  });
}

export function useTestAliyunRamAccount() {
  const invalidate = useInvalidateAliyunRam();
  return useMutation({
    mutationFn: (id: string) => aliyunRamApi.testAccount(id),
    // 成功/失败都会持久化 lastCheckedAt / lastCheckOk，因此落定后统一失效列表。
    onSettled: () => invalidate(),
  });
}
