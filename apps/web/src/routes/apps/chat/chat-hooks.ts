// FDE2E Hive web —— Chat 应用配置查询/变更 hooks（放在应用路由目录内，不改全局 hooks.ts）
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import {
  api,
  type ChatAppConfig,
  type ChatAppConfigInput,
  type ChatGatewayTestResult,
  type ChatRechargeConfig,
  type ChatRechargeConfigInput,
} from "@/lib/api";

export const chatQueryKeys = {
  config: ["chat", "config"] as const,
  recharge: ["chat", "recharge"] as const,
  services: ["magpie", "services"] as const,
};

export function useChatAppConfig() {
  return useQuery({
    queryKey: chatQueryKeys.config,
    queryFn: () => api.chatAppConfig(),
    staleTime: Infinity,
    refetchOnWindowFocus: false,
  });
}

export function useChatMagpieServices() {
  return useQuery({
    queryKey: chatQueryKeys.services,
    queryFn: () => api.magpieServices(),
  });
}

export function useSaveChatAppConfig() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: ChatAppConfigInput) => api.saveChatAppConfig(input),
    onSuccess: (data: ChatAppConfig) => {
      queryClient.setQueryData(chatQueryKeys.config, data);
    },
  });
}

export function useTestChatGateway() {
  return useMutation({
    mutationFn: (input: { magpieServiceId?: string; apiKey?: string }) => api.testChatGateway(input),
  });
}

export function useChatRechargeConfig() {
  return useQuery({
    queryKey: chatQueryKeys.recharge,
    queryFn: () => api.chatRechargeConfig(),
    staleTime: Infinity,
    refetchOnWindowFocus: false,
  });
}

export function useSaveChatRechargeConfig() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: ChatRechargeConfigInput) => api.saveChatRechargeConfig(input),
    onSuccess: (data: ChatRechargeConfig) => {
      queryClient.setQueryData(chatQueryKeys.recharge, data);
    },
  });
}

export type { ChatGatewayTestResult };
