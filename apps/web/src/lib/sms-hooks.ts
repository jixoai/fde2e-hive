// FDE2E Hive web —— 短信服务 TanStack Query hooks（所有写操作成功后失效 ["sms"]）。
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import {
  smsApi,
  type SmsChannelInput,
  type SmsChannelPatch,
  type SmsGroupInput,
  type SmsSendPayload,
  type SmsSignatureInput,
  type SmsTemplateInput,
} from "@/lib/sms-api";

export const smsQueryKeys = {
  all: ["sms"] as const,
  groups: ["sms", "groups"] as const,
  ramAccounts: ["sms", "ram-accounts"] as const,
  members: (groupId: string) => ["sms", "members", groupId] as const,
  channels: (groupId: string) => ["sms", "channels", groupId] as const,
  signatures: (groupId: string) => ["sms", "signatures", groupId] as const,
  templates: (groupId: string) => ["sms", "templates", groupId] as const,
  messages: (query: { groupId?: string; status?: string; requestId?: string; page?: number; pageSize?: number }) =>
    ["sms", "messages", query] as const,
  message: (id: string) => ["sms", "message", id] as const,
  usage: (query: { groupId?: string; from?: string; to?: string; bucket?: "day" }) =>
    ["sms", "usage", query] as const,
};

export function useSmsGroups(enabled = true) {
  return useQuery({
    queryKey: smsQueryKeys.groups,
    queryFn: () => smsApi.groups(),
    enabled,
  });
}

export function useCreateSmsGroup() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: SmsGroupInput) => smsApi.createGroup(input),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: smsQueryKeys.all }),
  });
}

export function useUpdateSmsGroup() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ id, input }: { id: string; input: { name?: string; description?: string; status?: string } }) =>
      smsApi.updateGroup(id, input),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: smsQueryKeys.all }),
  });
}

export function useDeleteSmsGroup() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => smsApi.deleteGroup(id),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: smsQueryKeys.all }),
  });
}

export function useSmsMembers(groupId: string | null) {
  return useQuery({
    queryKey: smsQueryKeys.members(groupId ?? ""),
    queryFn: () => smsApi.members(groupId ?? ""),
    enabled: Boolean(groupId),
  });
}

export function useSetSmsMember() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ groupId, accountId, role }: { groupId: string; accountId: string; role: string }) =>
      smsApi.setMember(groupId, accountId, role),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: smsQueryKeys.all }),
  });
}

export function useRemoveSmsMember() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ groupId, accountId }: { groupId: string; accountId: string }) =>
      smsApi.removeMember(groupId, accountId),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: smsQueryKeys.all }),
  });
}

export function useSmsRamAccounts(enabled = true) {
  return useQuery({
    queryKey: smsQueryKeys.ramAccounts,
    queryFn: () => smsApi.ramAccounts(),
    enabled,
  });
}

export function useSmsChannels(groupId: string | null) {
  return useQuery({
    queryKey: smsQueryKeys.channels(groupId ?? ""),
    queryFn: () => smsApi.channels(groupId ?? ""),
    enabled: Boolean(groupId),
  });
}

export function useCreateSmsChannel() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ groupId, input }: { groupId: string; input: SmsChannelInput }) =>
      smsApi.createChannel(groupId, input),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: smsQueryKeys.all }),
  });
}

export function useUpdateSmsChannel() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ id, input }: { id: string; input: SmsChannelPatch }) =>
      smsApi.updateChannel(id, input),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: smsQueryKeys.all }),
  });
}

export function useDeleteSmsChannel() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => smsApi.deleteChannel(id),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: smsQueryKeys.all }),
  });
}

export function useTestSmsChannel() {
  return useMutation({
    mutationFn: (id: string) => smsApi.testChannel(id),
  });
}

export function useSmsSignatures(groupId: string | null) {
  return useQuery({
    queryKey: smsQueryKeys.signatures(groupId ?? ""),
    queryFn: () => smsApi.signatures(groupId ?? ""),
    enabled: Boolean(groupId),
  });
}

export function useCreateSmsSignature() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ groupId, input }: { groupId: string; input: SmsSignatureInput }) =>
      smsApi.createSignature(groupId, input),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: smsQueryKeys.all }),
  });
}

export function useUpdateSmsSignature() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ id, input }: { id: string; input: { name?: string; status?: string; notes?: string } }) =>
      smsApi.updateSignature(id, input),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: smsQueryKeys.all }),
  });
}

export function useDeleteSmsSignature() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => smsApi.deleteSignature(id),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: smsQueryKeys.all }),
  });
}

export function useSmsTemplates(groupId: string | null) {
  return useQuery({
    queryKey: smsQueryKeys.templates(groupId ?? ""),
    queryFn: () => smsApi.templates(groupId ?? ""),
    enabled: Boolean(groupId),
  });
}

export function useCreateSmsTemplate() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ groupId, input }: { groupId: string; input: SmsTemplateInput }) =>
      smsApi.createTemplate(groupId, input),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: smsQueryKeys.all }),
  });
}

export function useUpdateSmsTemplate() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ id, input }: { id: string; input: Partial<SmsTemplateInput> }) =>
      smsApi.updateTemplate(id, input),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: smsQueryKeys.all }),
  });
}

export function useApproveSmsTemplate() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ id, templateCode }: { id: string; templateCode: string }) =>
      smsApi.approveTemplate(id, templateCode),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: smsQueryKeys.all }),
  });
}

export function useDeleteSmsTemplate() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => smsApi.deleteTemplate(id),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: smsQueryKeys.all }),
  });
}

export function useSmsSend() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (payload: SmsSendPayload) => smsApi.send(payload),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: smsQueryKeys.all }),
  });
}

export function useSmsMessages(
  query: { groupId?: string; status?: string; requestId?: string; page?: number; pageSize?: number },
  enabled = true,
) {
  return useQuery({
    queryKey: smsQueryKeys.messages(query),
    queryFn: () => smsApi.messages(query),
    enabled,
  });
}

export function useSmsMessage(id: string | null) {
  return useQuery({
    queryKey: smsQueryKeys.message(id ?? ""),
    queryFn: () => smsApi.message(id ?? ""),
    enabled: Boolean(id),
  });
}

export function useSyncSmsMessage() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => smsApi.syncMessage(id),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: smsQueryKeys.all }),
  });
}

export function useSmsUsage(
  query: { groupId?: string; from?: string; to?: string; bucket?: "day" },
  enabled = true,
) {
  return useQuery({
    queryKey: smsQueryKeys.usage(query),
    queryFn: () => smsApi.usage(query),
    enabled,
  });
}
