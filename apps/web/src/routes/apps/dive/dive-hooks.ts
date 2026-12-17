// FDE2E Hive web —— Dive 查询/变更 hooks（放在应用路由目录内，不改全局 hooks.ts）
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import {
  api,
  type DiveCopyProfileInput,
  type DiveCreateProfileInput,
  type DiveUpdateProfileInput,
} from "@/lib/api";

export const diveQueryKeys = {
  all: ["dive"] as const,
  profiles: ["dive", "profiles"] as const,
  devices: ["dive", "devices"] as const,
};

export function useDiveProfiles() {
  return useQuery({
    queryKey: diveQueryKeys.profiles,
    queryFn: () => api.diveProfiles(),
  });
}

export function useDiveDevices() {
  return useQuery({
    queryKey: diveQueryKeys.devices,
    queryFn: () => api.diveDevices(),
  });
}

/** 写操作一律失效整个 ["dive"]：配置档变更会同时影响设备当前档与可选列表。 */
function useDiveMutation<TInput, TResult>(mutationFn: (input: TInput) => Promise<TResult>) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn,
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: diveQueryKeys.all });
    },
  });
}

export function useCreateDiveProfile() {
  return useDiveMutation((input: DiveCreateProfileInput) => api.createDiveProfile(input));
}

export function useUpdateDiveProfile() {
  return useDiveMutation((input: { id: string; patch: DiveUpdateProfileInput }) =>
    api.updateDiveProfile(input.id, input.patch),
  );
}

export function useDeleteDiveProfile() {
  return useDiveMutation((id: string) => api.deleteDiveProfile(id));
}

export function useCopyDiveProfile() {
  return useDiveMutation((input: { id: string; payload: DiveCopyProfileInput }) =>
    api.copyDiveProfile(input.id, input.payload),
  );
}

export function useSetDiveActiveProfile() {
  return useDiveMutation((input: { deviceId: string; profileId: string }) =>
    api.setDiveActiveProfile(input.deviceId, input.profileId),
  );
}
