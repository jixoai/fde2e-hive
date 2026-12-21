// FDE2E Hive web —— 模型管理查询/变更 hooks（放在应用路由目录内，不改全局 hooks.ts）
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import {
  api,
  type ModelsCopyProfileInput,
  type ModelsCreateProfileInput,
  type ModelsUpdateProfileInput,
} from "@/lib/api";

export const modelsQueryKeys = {
  all: ["models"] as const,
  profiles: ["models", "profiles"] as const,
  devices: ["models", "devices"] as const,
};

export function useModelsProfiles() {
  return useQuery({
    queryKey: modelsQueryKeys.profiles,
    queryFn: () => api.modelsProfiles(),
  });
}

export function useModelsDevices() {
  return useQuery({
    queryKey: modelsQueryKeys.devices,
    queryFn: () => api.modelsDevices(),
  });
}

function useModelsMutation<TInput, TResult>(mutationFn: (input: TInput) => Promise<TResult>) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn,
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: modelsQueryKeys.all });
    },
  });
}

export function useCreateModelsProfile() {
  return useModelsMutation((input: ModelsCreateProfileInput) => api.createModelsProfile(input));
}

export function useUpdateModelsProfile() {
  return useModelsMutation((input: { id: string; patch: ModelsUpdateProfileInput }) =>
    api.updateModelsProfile(input.id, input.patch),
  );
}

export function useDeleteModelsProfile() {
  return useModelsMutation((id: string) => api.deleteModelsProfile(id));
}

export function useCopyModelsProfile() {
  return useModelsMutation((input: { id: string; payload: ModelsCopyProfileInput }) =>
    api.copyModelsProfile(input.id, input.payload),
  );
}

export function useSetModelsActiveProfile() {
  return useModelsMutation((input: { deviceId: string; profileId: string }) =>
    api.setModelsActiveProfile(input.deviceId, input.profileId),
  );
}
