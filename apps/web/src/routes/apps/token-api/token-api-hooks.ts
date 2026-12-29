// FDE2E Hive web —— Token API 查询/变更 hooks（放在应用路由目录内，不改全局 hooks.ts）
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import {
  api,
  type TokenAPICreateCodeInput,
  type TokenAPICreateMemberInput,
  type TokenAPICreateTemplateInput,
  type TokenAPITemplateApplyInput,
  type TokenAPIUpdateCodeInput,
  type TokenAPIUpdateMemberInput,
  type TokenAPIUpdateTemplateInput,
} from "@/lib/api";

export const tokenApiQueryKeys = {
  all: ["token-api"] as const,
  templates: ["token-api", "templates"] as const,
  codes: ["token-api", "codes"] as const,
  code: (id: string) => ["token-api", "codes", id] as const,
  members: ["token-api", "members"] as const,
  member: (id: string) => ["token-api", "members", id] as const,
};

export function useTokenApiTemplates() {
  return useQuery({
    queryKey: tokenApiQueryKeys.templates,
    queryFn: () => api.tokenApiTemplates(),
  });
}

export function useTokenApiCodes() {
  return useQuery({
    queryKey: tokenApiQueryKeys.codes,
    queryFn: () => api.tokenApiCodes(),
  });
}

export function useTokenApiCodeDetail(id: string | null) {
  return useQuery({
    queryKey: tokenApiQueryKeys.code(id ?? ""),
    queryFn: () => api.tokenApiCode(id ?? ""),
    enabled: Boolean(id),
  });
}

export function useTokenApiMembers() {
  return useQuery({
    queryKey: tokenApiQueryKeys.members,
    queryFn: () => api.tokenApiMembers(),
  });
}

export function useTokenApiMemberDetail(id: string | null) {
  return useQuery({
    queryKey: tokenApiQueryKeys.member(id ?? ""),
    queryFn: () => api.tokenApiMember(id ?? ""),
    enabled: Boolean(id),
  });
}

/** 名下组织成员候选（启用成员对话框快捷填入；仅对话框打开时读取，失败由调用方静默降级）。 */
export function useSubAccountsQuery(enabled: boolean) {
  return useQuery({
    queryKey: ["accounts", "sub", "token-api-member-picker"],
    queryFn: () => api.subAccounts({ page: 1, pageSize: 100 }),
    enabled,
    retry: false,
  });
}

/** 写操作一律失效整个 ["token-api"]：模板/授权码/成员互相影响数（usedBy、席位、模板版本）。 */
function useTokenApiMutation<TInput, TResult>(mutationFn: (input: TInput) => Promise<TResult>) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn,
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: tokenApiQueryKeys.all });
    },
  });
}

export function useCreateTokenApiTemplate() {
  return useTokenApiMutation((input: TokenAPICreateTemplateInput) =>
    api.createTokenApiTemplate(input),
  );
}

export function useUpdateTokenApiTemplate() {
  return useTokenApiMutation((input: { id: string; patch: TokenAPIUpdateTemplateInput }) =>
    api.updateTokenApiTemplate(input.id, input.patch),
  );
}

export function useDeleteTokenApiTemplate() {
  return useTokenApiMutation((id: string) => api.deleteTokenApiTemplate(id));
}

export function useApplyTokenApiTemplate() {
  return useTokenApiMutation(
    (input: { templateId: string; payload: TokenAPITemplateApplyInput }) =>
      api.applyTokenApiTemplate(input.templateId, input.payload),
  );
}

export function useCreateTokenApiCode() {
  return useTokenApiMutation((input: TokenAPICreateCodeInput) => api.createTokenApiCode(input));
}

export function useUpdateTokenApiCode() {
  return useTokenApiMutation((input: { id: string; patch: TokenAPIUpdateCodeInput }) =>
    api.updateTokenApiCode(input.id, input.patch),
  );
}

export function useRevokeTokenApiCode() {
  return useTokenApiMutation((id: string) => api.revokeTokenApiCode(id));
}

export function useRestoreTokenApiCode() {
  return useTokenApiMutation((id: string) => api.restoreTokenApiCode(id));
}

export function useRevealTokenApiCode() {
  return useMutation({
    mutationFn: (id: string) => api.revealTokenApiCode(id),
  });
}

export function useDeleteTokenApiCode() {
  return useTokenApiMutation((id: string) => api.deleteTokenApiCode(id));
}

export function useDetachTokenApiTemplate() {
  return useTokenApiMutation((id: string) => api.detachTokenApiTemplate(id));
}

export function useUnbindTokenApiDevice() {
  return useTokenApiMutation((input: { codeId: string; deviceId: string }) =>
    api.unbindTokenApiDevice(input.codeId, input.deviceId),
  );
}

export function useCreateTokenApiMember() {
  return useTokenApiMutation((input: TokenAPICreateMemberInput) =>
    api.createTokenApiMember(input),
  );
}

export function useUpdateTokenApiMember() {
  return useTokenApiMutation((input: { id: string; patch: TokenAPIUpdateMemberInput }) =>
    api.updateTokenApiMember(input.id, input.patch),
  );
}

export function useRevokeTokenApiMember() {
  return useTokenApiMutation((id: string) => api.revokeTokenApiMember(id));
}

export function useRestoreTokenApiMember() {
  return useTokenApiMutation((id: string) => api.restoreTokenApiMember(id));
}

export function useDeleteTokenApiMember() {
  return useTokenApiMutation((id: string) => api.deleteTokenApiMember(id));
}

/** 解绑设备：按主体类型分派 guest / member 端点。 */
export function useUnbindTokenApiSubjectDevice() {
  return useTokenApiMutation(
    (input: { kind: "guest" | "member"; subjectId: string; deviceId: string }) =>
      input.kind === "member"
        ? api.unbindTokenApiMemberDevice(input.subjectId, input.deviceId)
        : api.unbindTokenApiDevice(input.subjectId, input.deviceId),
  );
}
