// FDE2E Hive web —— Token API 查询/变更 hooks（放在应用路由目录内，不改全局 hooks.ts）
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import {
  api,
  type TokenAPICreateCodeInput,
  type TokenAPICreateTemplateInput,
  type TokenAPITemplateApplyInput,
  type TokenAPIUpdateCodeInput,
  type TokenAPIUpdateTemplateInput,
} from "@/lib/api";

export const tokenApiQueryKeys = {
  all: ["token-api"] as const,
  templates: ["token-api", "templates"] as const,
  codes: ["token-api", "codes"] as const,
  code: (id: string) => ["token-api", "codes", id] as const,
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

/** 写操作一律失效整个 ["token-api"]：模板变更会影响授权码的模板版本/usedBy，反之亦然。 */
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
