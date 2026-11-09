// FDE2E Hive web —— 服务端状态（TanStack Query 5）
//
// 会话态唯一信源＝GET /api/auth/me（mustChangePassword / capabilities 随行）；
// 登录、注册、改密、登出成功后统一失效 ["auth"] 命名空间，前端守卫据此重算。
import { useEffect, useState } from "react";
import {
  useMutation,
  useQuery,
  useQueryClient,
  type QueryClient,
} from "@tanstack/react-query";
import {
  api,
  isUnauthenticated,
  type AccountsPage,
  type AuthSettings,
  type AuthResult,
  type Capability,
  type Invite,
  type InvitesPage,
  type MeResponse,
  type RegisterInviteInput,
  type RegisterOpenInput,
  type RegistrationMode,
  type RegistrationPolicy,
  type UsernameAvailability,
} from "@/lib/api";

export const queryKeys = {
  auth: ["auth"] as const,
  policy: ["auth", "registration-policy"] as const,
  me: ["auth", "me"] as const,
  usernameAvailable: (username: string) => ["auth", "username-available", username] as const,
  adminAccounts: (page: number, pageSize: number, search: string) =>
    ["admin", "accounts", { page, pageSize, search }] as const,
  adminInvites: (page: number, pageSize: number) => ["admin", "invites", { page, pageSize }] as const,
  adminCapabilities: (accountId: string) => ["admin", "capabilities", accountId] as const,
  adminSettings: ["admin", "settings"] as const,
};

function invalidateAuth(queryClient: QueryClient): void {
  void queryClient.invalidateQueries({ queryKey: queryKeys.auth });
}

/** 注册策略（公开；注册页据此呈现 open / invite / closed 三态） */
export function useRegistrationPolicy() {
  return useQuery({
    queryKey: queryKeys.policy,
    queryFn: () => api.registrationPolicy(),
    staleTime: 30_000,
  });
}

/**
 * 当前会话：未登录（401）返回 null（不是错误态），其余错误照常抛出。
 * mustChangePassword=true 的会话由路由守卫强制留在 /change-password。
 */
export function useMe() {
  return useQuery({
    queryKey: queryKeys.me,
    queryFn: async (): Promise<MeResponse | null> => {
      try {
        return await api.me();
      } catch (error) {
        if (isUnauthenticated(error)) return null;
        throw error;
      }
    },
    retry: false,
    staleTime: 15_000,
  });
}

export function useDebouncedValue<T>(value: T, delayMs: number): T {
  const [debounced, setDebounced] = useState(value);
  useEffect(() => {
    const timer = window.setTimeout(() => setDebounced(value), delayMs);
    return () => window.clearTimeout(timer);
  }, [value, delayMs]);
  return debounced;
}

export type UsernameCheckState =
  | { state: "idle" }
  | { state: "checking" }
  | { state: "available"; username: string }
  | { state: "unavailable"; reason: "format" | "reserved" | "taken" };

/**
 * 用户名可用性预检（防抖 400ms；仅格式通过时才请求，避免噪声请求与错误提示闪动）。
 * 服务端放开高限流（宽松档），预检结果只做提示，最终以提交结果为准。
 */
export function useUsernameAvailability(raw: string, pattern: RegExp): UsernameCheckState {
  const username = raw.trim().toLowerCase();
  const debounced = useDebouncedValue(username, 400);
  const formatOk = pattern.test(debounced);
  const query = useQuery<UsernameAvailability>({
    queryKey: queryKeys.usernameAvailable(debounced),
    queryFn: () => api.usernameAvailable(debounced),
    enabled: formatOk,
    retry: false,
    staleTime: 15_000,
  });

  if (!debounced || !formatOk) return { state: "idle" };
  if (query.isFetching && !query.data) return { state: "checking" };
  if (query.data?.available) return { state: "available", username: query.data.username };
  if (query.data && !query.data.available) {
    return { state: "unavailable", reason: query.data.reason ?? "taken" };
  }
  return { state: query.isFetching ? "checking" : "idle" };
}

export function useRegisterOpen() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: RegisterOpenInput) => api.registerOpen(input),
    onSuccess: () => invalidateAuth(queryClient),
  });
}

export function useRegisterInvite() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: RegisterInviteInput) => api.registerInvite(input),
    onSuccess: () => invalidateAuth(queryClient),
  });
}

export function useLogin() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: { username: string; password: string }): Promise<AuthResult> =>
      api.login(input),
    onSuccess: () => invalidateAuth(queryClient),
  });
}

export function useLogout() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () => api.logout(),
    onSuccess: () => {
      queryClient.clear();
    },
  });
}

export function useChangePassword() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: { oldPassword: string; newPassword: string }) => api.changePassword(input),
    onSuccess: () => invalidateAuth(queryClient),
  });
}

// —— 管理面 hooks ——

export function useAdminAccounts(params: { page: number; pageSize: number; search: string }) {
  return useQuery<AccountsPage>({
    queryKey: queryKeys.adminAccounts(params.page, params.pageSize, params.search),
    queryFn: () => api.adminAccounts(params),
    placeholderData: (previous) => previous,
  });
}

export function useAdminInvites(params: { page: number; pageSize: number }) {
  return useQuery<InvitesPage>({
    queryKey: queryKeys.adminInvites(params.page, params.pageSize),
    queryFn: () => api.adminInvites(params),
    placeholderData: (previous) => previous,
  });
}

export function useAdminCapabilities(accountId: string | null) {
  return useQuery<{ items: Capability[] }>({
    queryKey: queryKeys.adminCapabilities(accountId ?? ""),
    queryFn: () => api.adminCapabilities(accountId as string),
    enabled: accountId !== null,
  });
}

export function useAdminSettings() {
  return useQuery<AuthSettings>({
    queryKey: queryKeys.adminSettings,
    queryFn: () => api.adminSettings(),
  });
}

/** 管理台动作统一失效 ["admin"] 命名空间（列表/详情/统计同步重取） */
function useAdminMutation<TInput, TResult>(mutationFn: (input: TInput) => Promise<TResult>) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn,
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["admin"] });
    },
  });
}

export function useAdminCreateAccount() {
  return useAdminMutation(api.adminCreateAccount);
}

export function useAdminBanAccount() {
  return useAdminMutation((input: { id: string; reason?: string }) =>
    api.adminBanAccount(input.id, input.reason),
  );
}

export function useAdminUnbanAccount() {
  return useAdminMutation((id: string) => api.adminUnbanAccount(id));
}

export function useAdminResetInitialPassword() {
  return useAdminMutation((id: string) => api.adminResetInitialPassword(id));
}

export function useAdminGrantCapability() {
  return useAdminMutation(
    (input: { accountId: string; capability: string; expiresAt?: string }) =>
      api.adminGrantCapability(input.accountId, {
        capability: input.capability,
        expiresAt: input.expiresAt,
      }),
  );
}

export function useAdminRevokeCapability() {
  return useAdminMutation((input: { accountId: string; capability: string }) =>
    api.adminRevokeCapability(input.accountId, input.capability),
  );
}

export function useAdminCreateInvite() {
  return useAdminMutation(api.adminCreateInvite);
}

export function useAdminRevokeInvite() {
  return useAdminMutation((id: string) => api.adminRevokeInvite(id));
}

export function useAdminUpdateSettings() {
  return useAdminMutation(api.adminUpdateSettings);
}

export type { Invite, RegistrationMode, RegistrationPolicy };
