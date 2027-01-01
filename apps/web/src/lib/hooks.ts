// FDE2E Hive web —— 服务端状态（TanStack Query 5）
//
// 会话态唯一信源＝GET /api/auth/me（mustChangePassword / capabilities 随行）；
// 登录、注册、改密、登出成功后统一失效 ["auth"] 命名空间，前端守卫据此重算。
import { useEffect, useState } from "react";
import {
  keepPreviousData,
  queryOptions,
  useMutation,
  useQuery,
  useQueryClient,
  type QueryClient,
} from "@tanstack/react-query";
import { toast } from "sonner";
import {
  api,
  isUnauthenticated,
  type AdminAccountEmailsResponse,
  type AccountsPage,
  type AuditPage,
  type AuditQuery,
  type AuthSettings,
  type AuthAccountSummary,
  type AuthResult,
  type CapabilityAdminResponse,
  type CreateSubAccountResponse,
  type CreateTunnelInput,
  type CreateTunnelResponse,
  type CreateTokenInput,
  type CreateTokenResponse,
  type Tunnel,
  type TunnelBandwidth,
  type TunnelCredentialsResponse,
  type TunnelMode,
  type TunnelsOptions,
  type TunnelsPageType,
  type TunnelStatus,
  type InviteRegistration,
  type InviteRegistrationsPage,
  type Mailbox,
  type MailboxAlias,
  type MailboxesPage,
  type MailHealth,
  type MeResponse,
  type OIDCClientInput,
  type RegisterInviteRegistrationInput,
  type RegisterOpenInput,
  type RegistrationMode,
  type RegistrationPolicy,
  type RevokeTunnelResponse,
  type RotateTunnelTokenResponse,
  type SubAccountsPage,
  type TokensResponse,
  type UpdateTunnelInput,
  type UpdateTunnelResponse,
  type UsernameAvailability,
  type WebrtcIceResponse,
  type AgentAttachmentCreateInput,
  type AgentAttachmentTokenIssueInput,
  type AgentAttachmentTokenIssueResponse,
  type AgentAttachmentsPage,
  type AgentQuickAccessResponse,
} from "@/lib/api";
import { errorMessage } from "@/lib/errors";
import { formatCents } from "@/routes/pay/pay-format";

export const queryKeys = {
  auth: ["auth"] as const,
  accounts: ["auth", "accounts"] as const,
  policy: ["auth", "registration-policy"] as const,
  me: ["auth", "me"] as const,
  usernameAvailable: (username: string) => ["auth", "username-available", username] as const,
  adminAccounts: (params: {
    page: number;
    pageSize: number;
    search: string;
    actorKind?: string;
    status?: string;
  }) => ["admin", "accounts", params] as const,
  adminAccountDetail: (accountId: string) => ["admin", "account-detail", accountId] as const,
  adminInviteRegistrations: (page: number, pageSize: number) =>
    ["admin", "invite-registrations", { page, pageSize }] as const,
  adminCapabilities: (accountId: string) => ["admin", "capabilities", accountId] as const,
  adminAccountEmails: (accountId: string) =>
    ["admin", "account-emails", accountId] as const,
  adminSettings: ["admin", "settings"] as const,
  subAccounts: (params: { page: number; pageSize: number; search: string; parentAccountId: string }) =>
    ["admin", "subaccounts", params] as const,
  tunnels: (params: {
    page: number;
    pageSize: number;
    status: string;
    mode: string;
    search: string;
    all: boolean;
    userId: string;
  }) => ["tunnels", "list", params] as const,
  tunnelDetail: (id: string) => ["tunnels", "detail", id] as const,
  tunnelOptions: ["tunnels", "options"] as const,
  tunnelBandwidth: ["tunnels", "bandwidth"] as const,
  audit: (params: AuditQuery) => ["audit", params] as const,
  tokens: ["tokens"] as const,
  mailMe: ["mail", "me"] as const,
  adminMailboxes: (params: {
    page: number;
    pageSize: number;
    status: string;
    q: string;
  }) => ["admin", "mailboxes", params] as const,
  adminMailAliases: (mailboxId: string) => ["admin", "mail-aliases", mailboxId] as const,
  adminMailHealth: ["admin", "mail-health"] as const,
  adminOIDCClients: ["admin", "oidc-clients"] as const,
  oidcConsents: ["oidc-consents"] as const,
  webauthnCredentials: ["auth", "webauthn-credentials"] as const,
  /** 用户端订单（列出与取消成功后按此前缀失效；分页子键见 `myOrdersQueryOptions`）。 */
  myOrders: ["me", "orders"] as const,
  adminAgentAttachments: (params: {
    page: number;
    pageSize: number;
    agentAccountId: string;
    mentorAccountId: string;
  }) => ["admin", "agent-attachments", params] as const,
  myAgentAttachments: (params: { page: number; pageSize: number }) =>
    ["agent-attachments", "self", params] as const,
  /** AI 员工直达前缀键（attachments/账户创建变更时按前缀失效两个变体）。 */
  agentQuickAccess: ["agent-quick-access"] as const,
  /** 导航侧（静默：错误兜底为空，focus 不重查）。 */
  agentQuickAccessNav: ["agent-quick-access", "nav"] as const,
  /** 页面侧（响亮：错误抛出供 403/错误态判定）。 */
  agentQuickAccessPage: ["agent-quick-access", "page"] as const,
};

function invalidateAuth(queryClient: QueryClient): void {
  // Remove (not just invalidate) the session snapshot: after login the next
  // route must start a fresh /auth/me request instead of briefly rendering the
  // cached unauthenticated null and bouncing back to /login (OIDC authorize
  // returnTo regression).
  queryClient.removeQueries({ queryKey: queryKeys.me });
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

export function useRegisterInviteRegistration() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: RegisterInviteRegistrationInput) => api.registerInviteRegistration(input),
    onSuccess: () => invalidateAuth(queryClient),
  });
}

export function useLogin() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: { identifier: string; password: string }): Promise<AuthResult> =>
      api.login(input),
    onSuccess: () => invalidateAuth(queryClient),
  });
}

export function useEmailCodeStart() {
  return useMutation({
    mutationFn: (email: string) => api.emailCodeStart(email),
  });
}

export function useEmailCodeVerify() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: { email: string; code: string }) => api.emailCodeVerify(input),
    onSuccess: () => invalidateAuth(queryClient),
  });
}

// —— Passkeys / WebAuthn（本人账号）——

/** Passkey 登录（begin/finish 由组件驱动；这里只提供 finish 的 mutation）。 */
export function useWebAuthnLoginBegin() {
  return useMutation({
    mutationFn: (identifier?: string) => api.webauthnLoginBegin(identifier),
  });
}

export function useWebAuthnLoginFinish() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: {
      ceremonyId: string;
      credential: Record<string, unknown>;
      identifier?: string;
    }) => api.webauthnLoginFinish(input),
    onSuccess: () => invalidateAuth(queryClient),
  });
}

export function useWebAuthnCredentials() {
  return useQuery({
    queryKey: queryKeys.webauthnCredentials,
    queryFn: () => api.webauthnCredentials(),
    retry: false,
  });
}

export function useWebAuthnRegisterBegin() {
  return useMutation({
    mutationFn: () => api.webauthnRegisterBegin(),
  });
}

export function useWebAuthnRegisterFinish() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: {
      ceremonyId: string;
      credential: Record<string, unknown>;
      name?: string;
    }) => api.webauthnRegisterFinish(input),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.webauthnCredentials });
    },
  });
}

export function useWebAuthnCredentialRename() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: { id: string; name: string }) =>
      api.webauthnCredentialRename(input.id, input.name),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.webauthnCredentials });
    },
  });
}

export function useWebAuthnCredentialRemove() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.webauthnCredentialRemove(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.webauthnCredentials });
    },
  });
}

/** 已挂载的 accounts 账户（GET /api/auth/accounts）。属于 ["auth"] 命名空间：登录/登出/切换后统一失效。 */
export function useMyAccounts() {
  return useQuery<{ items: AuthAccountSummary[] }>({
    queryKey: queryKeys.accounts,
    queryFn: () => api.myAccounts(),
    staleTime: 0,
    retry: false,
  });
}

/** 切换活跃账户：成功后清除 me 快照并重取，保证 /api/auth/me 反映新账户。 */
export function useSwitchAccount() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (accountId: string) => api.switchAccount(accountId),
    onSuccess: () => {
      queryClient.removeQueries({ queryKey: queryKeys.me });
      void queryClient.invalidateQueries({ queryKey: queryKeys.auth });
    },
  });
}

/** 用户显式「允许」后签发一次性 sso_code（仅在授权确认页按钮点击时调用）。 */
export function useSsoConsent() {
  return useMutation({
    mutationFn: (redirectTo: string) => api.ssoConsent(redirectTo),
  });
}

/** 用户「取消」授权（写拒绝审计、不签发 sso_code）。 */
export function useSsoConsentDeny() {
  return useMutation({
    mutationFn: (redirectTo: string) => api.ssoConsentDeny(redirectTo),
  });
}

/** hive 域用 sso_code 换取 host-only 管理会话。 */
export function useSsoExchange() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (code: string) => api.ssoExchange(code),
    onSuccess: () => invalidateAuth(queryClient),
  });
}

/** 令牌快速登录：以 AI 员工 API 令牌换取 host-only 浏览器会话（成功清缓存并失效 auth）。 */
export function useTokenExchange() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (token: string) => api.tokenExchange(token),
    onSuccess: () => {
      queryClient.clear();
    },
  });
}

// —— AI 员工挂靠（admin + 受托人自助）——

export function useAdminAgentAttachments(params: {
  page: number;
  pageSize: number;
  agentAccountId: string;
  mentorAccountId: string;
}) {
  return useQuery<AgentAttachmentsPage>({
    queryKey: queryKeys.adminAgentAttachments(params),
    queryFn: () =>
      api.adminAgentAttachments({
        page: params.page,
        pageSize: params.pageSize,
        agentAccountId: params.agentAccountId || undefined,
        mentorAccountId: params.mentorAccountId || undefined,
      }),
    retry: false,
  });
}

export function useMyAgentAttachments(params: { page: number; pageSize: number }) {
  return useQuery<AgentAttachmentsPage>({
    queryKey: queryKeys.myAgentAttachments(params),
    queryFn: () => api.myAgentAttachments({ page: params.page, pageSize: params.pageSize }),
    retry: false,
  });
}

/** AI 员工直达（导航侧，change feat-agent-default-quick-access）：侧栏 / 命令面板 / 首页落地用。
 *  与页面版本使用**独立 queryKey**（`["agent-quick-access","nav"]`）：错误吞成空列表
 *  （导航按「无挂靠」隐藏，不崩溃），且窗口聚焦不重查（避免每次 focus 对每个挂靠做 ensure 查询）。 */
export function useAgentQuickAccessNav({ enabled = true }: { enabled?: boolean } = {}) {
  return useQuery<AgentQuickAccessResponse>({
    queryKey: queryKeys.agentQuickAccessNav,
    queryFn: async (): Promise<AgentQuickAccessResponse> => {
      try {
        return await api.agentQuickAccess();
      } catch {
        return { items: [] };
      }
    },
    enabled,
    retry: false,
    refetchOnWindowFocus: false,
  });
}

/** AI 员工直达页面版（change feat-agent-default-quick-access）：不吞错（403/错误态由页面呈现）。
 *  与导航版使用**独立 queryKey**（`["agent-quick-access","page"]`），避免导航先缓存到
 *  静默成功值后页面在 staleTime 内不再请求、把 403/错误态永远显示成空态。 */
export function useAgentQuickAccess({ enabled = true }: { enabled?: boolean } = {}) {
  return useQuery<AgentQuickAccessResponse>({
    queryKey: queryKeys.agentQuickAccessPage,
    queryFn: () => api.agentQuickAccess(),
    enabled,
    retry: false,
  });
}

function invalidateAgentAttachments(queryClient: QueryClient): void {
  void queryClient.invalidateQueries({ queryKey: ["admin", "agent-attachments"] });
  void queryClient.invalidateQueries({ queryKey: ["agent-attachments", "self"] });
  void queryClient.invalidateQueries({ queryKey: ["agent-quick-access"] });
}

/** 新建 AI 员工会自动挂靠到 HiveOwner（默认管理员），导航/页面侧直达查询需立即失效。 */
function invalidateAgentQuickAccess(queryClient: QueryClient): void {
  void queryClient.invalidateQueries({ queryKey: ["agent-quick-access"] });
}

export function useCreateAgentAttachment() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: AgentAttachmentCreateInput) => api.createAgentAttachment(input),
    onSuccess: () => invalidateAgentAttachments(queryClient),
  });
}

export function useRevokeAgentAttachment(mode: "admin" | "self" = "admin") {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (id: string) =>
      mode === "admin" ? api.revokeAgentAttachment(id) : api.selfRevokeAgentAttachment(id),
    onSuccess: () => invalidateAgentAttachments(queryClient),
  });
}

export function useIssueAgentAttachmentToken(mode: "admin" | "self" = "admin") {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ id, input }: { id: string; input?: AgentAttachmentTokenIssueInput }) =>
      mode === "admin"
        ? api.issueAgentAttachmentToken(id, input ?? {})
        : api.selfIssueAgentAttachmentToken(id, input ?? {}),
    onSuccess: () => invalidateAgentAttachments(queryClient),
  });
}

export function useRotateAgentAttachmentToken(mode: "admin" | "self" = "admin") {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ id, input }: { id: string; input?: AgentAttachmentTokenIssueInput }) =>
      mode === "admin"
        ? api.rotateAgentAttachmentToken(id, input ?? {})
        : api.selfRotateAgentAttachmentToken(id, input ?? {}),
    onSuccess: () => invalidateAgentAttachments(queryClient),
  });
}

export function useRevokeAgentAttachmentToken(mode: "admin" | "self" = "admin") {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (id: string) =>
      mode === "admin" ? api.revokeAgentAttachmentToken(id) : api.selfRevokeAgentAttachmentToken(id),
    onSuccess: () => invalidateAgentAttachments(queryClient),
  });
}

export type { AgentAttachmentTokenIssueResponse };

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

/**
 * 本人资料变更（头像）后刷新会话快照：只 invalidate 不 remove。
 * 与 `invalidateAuth` 的 removeQueries 不同，invalidate 会通知已挂载的 useMe() 观察者
 * 立即重取；否则 header/sidebar/菜单在缓存被删后不会自动更新。
 */
function invalidateMe(queryClient: QueryClient): Promise<void> {
  return queryClient.invalidateQueries({ queryKey: queryKeys.me });
}

/** 上传头像（原始 WebP Blob）；成功后刷新 /me 缓存（账号页/菜单/首页头像即时更新）。 */
export function useUploadAvatar() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (blob: Blob) => api.uploadAvatar(blob),
    onSuccess: () => invalidateMe(queryClient),
  });
}

/** 移除头像（幂等）；成功后刷新 /me 缓存，各处回退首字母占位。 */
export function useRemoveAvatar() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () => api.removeAvatar(),
    onSuccess: () => invalidateMe(queryClient),
  });
}

// —— 管理面 hooks ——

export function useAdminAccounts(
  params: {
    page: number;
    pageSize: number;
    search: string;
    actorKind?: "human" | "agent";
    status?: "active" | "banned";
  },
  enabled = true,
) {
  return useQuery<AccountsPage>({
    queryKey: queryKeys.adminAccounts(params),
    queryFn: () => api.adminAccounts(params),
    enabled,
    placeholderData: (previous) => previous,
  });
}

export function useAdminAccountDetail(accountId: string | null) {
  return useQuery({
    queryKey: queryKeys.adminAccountDetail(accountId ?? ""),
    queryFn: () => api.adminAccountGet(accountId as string),
    enabled: accountId !== null,
  });
}

export function useAdminInviteRegistrations(params: { page: number; pageSize: number }) {
  return useQuery<InviteRegistrationsPage>({
    queryKey: queryKeys.adminInviteRegistrations(params.page, params.pageSize),
    queryFn: () => api.adminInviteRegistrations(params),
    placeholderData: (previous) => previous,
  });
}

export function useAdminCapabilities(accountId: string | null) {
  return useQuery<CapabilityAdminResponse>({
    queryKey: queryKeys.adminCapabilities(accountId ?? ""),
    queryFn: () => api.adminCapabilities(accountId as string),
    enabled: accountId !== null,
  });
}

/**
 * 账号邮箱身份（管理面）。tenant 只在目标账号非空时请求；详情面板关闭即不挂查询。
 * 变更（新增/停用/启用/设 primary）由 useAdminMutation 统一失效 ["admin"] 命名空间。
 */
export function useAdminAccountEmails(accountId: string | null) {
  return useQuery<AdminAccountEmailsResponse>({
    queryKey: queryKeys.adminAccountEmails(accountId ?? ""),
    queryFn: () => api.adminAccountEmails(accountId as string),
    enabled: accountId !== null,
  });
}

export function useAdminAddAccountEmail() {
  return useAdminMutation(
    (input: { accountId: string; email: string; primary?: boolean }) =>
      api.adminAddAccountEmail(input.accountId, {
        email: input.email,
        primary: input.primary,
      }),
  );
}

export function useAdminUpdateAccountEmail() {
  return useAdminMutation(
    (input: {
      accountId: string;
      emailId: string;
      patch: { isPrimary?: true; active?: boolean };
    }) => api.adminUpdateAccountEmail(input.accountId, input.emailId, input.patch),
  );
}

export function useAdminSettings() {
  return useQuery<AuthSettings>({
    queryKey: queryKeys.adminSettings,
    queryFn: () => api.adminSettings(),
  });
}

/** 子账号列表（主账号看自己的孩子；admin 看全部） */
export function useSubAccounts(
  params: {
    page: number;
    pageSize: number;
    search: string;
    parentAccountId: string;
  },
  enabled = true,
) {
  return useQuery<SubAccountsPage>({
    queryKey: queryKeys.subAccounts(params),
    queryFn: () => api.subAccounts({ ...params, parentAccountId: params.parentAccountId || undefined }),
    enabled,
    placeholderData: (previous) => previous,
  });
}

// —— 隧道（域名 + 通道合并后的单一资源）——

/** 隧道列表（`all`/`userId` 仅 admin 有效；筛选与分页均走服务端）。 */
export function useTunnels(params: {
  page: number;
  pageSize: number;
  status: TunnelStatus | "all";
  mode: TunnelMode | "all";
  search: string;
  all: boolean;
  userId: string;
}) {
  return useQuery<TunnelsPageType>({
    queryKey: queryKeys.tunnels(params),
    queryFn: () =>
      api.tunnels({
        page: params.page,
        pageSize: params.pageSize,
        status: params.status === "all" ? undefined : params.status,
        mode: params.mode === "all" ? undefined : params.mode,
        search: params.search || undefined,
        all: params.all,
        userId: params.userId || undefined,
      }),
    placeholderData: (previous) => previous,
  });
}

export function useTunnelsOptions() {
  return useQuery<TunnelsOptions>({
    queryKey: queryKeys.tunnelOptions,
    queryFn: () => api.tunnelsOptions(),
    staleTime: 60_000,
  });
}

/** 账号带宽分配总览（额度/已分配/TURN 预留/剩余）。 */
export function useTunnelBandwidth() {
  return useQuery<TunnelBandwidth>({
    queryKey: queryKeys.tunnelBandwidth,
    queryFn: () => api.tunnelBandwidth(),
    staleTime: 15_000,
  });
}

export function useTunnelDetail(id: string | null) {
  return useQuery<{ tunnel: Tunnel }>({
    queryKey: queryKeys.tunnelDetail(id ?? ""),
    queryFn: () => api.tunnel(id as string),
    enabled: id !== null,
    staleTime: 0,
  });
}

/** 隧道写动作统一失效 ["tunnels"]（列表/详情/配额同步重取）。 */
function useTunnelMutation<TInput, TResult>(mutationFn: (input: TInput) => Promise<TResult>) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn,
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["tunnels"] });
    },
  });
}

export function useCreateTunnel() {
  return useTunnelMutation<CreateTunnelInput, CreateTunnelResponse>(api.createTunnel);
}

export function useUpdateTunnel() {
  return useTunnelMutation<
    { id: string; input: UpdateTunnelInput },
    UpdateTunnelResponse
  >(({ id, input }) => api.updateTunnel(id, input));
}

/**
 * 查看隧道凭据（受控回显）。
 *
 * 用 mutation 而不是 query：每次「查看」都必须真的打一次请求（服务端按次写审计），
 * 不能被缓存吞掉；结果由调用方持有并按需打码，不全局缓存明文。
 */
export function useTunnelCredentials() {
  return useMutation<TunnelCredentialsResponse, Error, string>({
    mutationFn: (id: string) => api.tunnelCredentials(id),
  });
}

export function useRevokeTunnel() {
  return useTunnelMutation<string, RevokeTunnelResponse>((id) => api.revokeTunnel(id));
}

export function useRotateTunnelToken() {
  return useTunnelMutation<string, RotateTunnelTokenResponse>((id) =>
    api.rotateTunnelToken(id),
  );
}

/** 调整 TURN 预留；超额 409 由调用方就地解释（不吞错）。 */
export function useUpdateTunnelBandwidth() {
  return useTunnelMutation<{ turnBandwidthKbps: number }, TunnelBandwidth>(
    ({ turnBandwidthKbps }) => api.updateTunnelBandwidth(turnBandwidthKbps),
  );
}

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
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: api.adminCreateAccount,
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["admin"] });
      invalidateAgentQuickAccess(queryClient);
    },
  });
}

export function useAdminSetAccountRole() {
  return useAdminMutation(
    (input: { id: string; role: "admin" | "user" }) =>
      api.adminSetAccountRole(input.id, input.role),
  );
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

export function useAdminCreateInviteRegistration() {
  return useAdminMutation(api.adminCreateInviteRegistration);
}

export function useAdminRevokeInviteRegistration() {
  return useAdminMutation((id: string) => api.adminRevokeInviteRegistration(id));
}

export function useAdminUpdateSettings() {
  return useAdminMutation(api.adminUpdateSettings);
}

export function useAdminPutCapabilities() {
  return useAdminMutation(
    (input: {
      accountId: string;
      grants: Array<{ capability: string; expiresAt?: string }>;
    }) => api.adminPutCapabilities(input.accountId, { grants: input.grants }),
  );
}

export function useCreateSubAccount() {
  return useAdminMutation(
    (input: {
      username: string;
      displayName?: string;
      parentAccountId?: string;
    }): Promise<CreateSubAccountResponse> => api.createSubAccount(input),
  );
}

// —— 公共 TURN 自助凭证 ——

/**
 * 一键领取临时 TURN 凭证（显式动作，不在页面加载时自动签发——每次调用消耗一张配额）。
 * 凭证含短期 username/credential，只存组件内存，不写入 localStorage。
 */
export function useWebrtcIce() {
  return useMutation<WebrtcIceResponse, Error, void>({
    mutationFn: () => api.webrtcIce(),
  });
}

// —— 审计读面（只读事件流；change hive-console-redesign G3.1）——

/**
 * 审计事件分页（时间倒序）。`enabled` 供总览「最近活动」在会话就绪后再取数；
 * staleTime=0：审计是追加写事件流，切页/返回时总要拿最新事实。
 */
export function useAudit(params: AuditQuery, enabled = true) {
  return useQuery<AuditPage>({
    queryKey: queryKeys.audit(params),
    queryFn: () => api.audit(params),
    enabled,
    staleTime: 0,
    placeholderData: (previous) => previous,
  });
}

// —— API 令牌 ——

/** 本人令牌列表（后端一次返回全量、按账号隔离——页面筛选/搜索在完整数据集上做，非假筛选） */
export function useTokens() {
  return useQuery<TokensResponse>({
    queryKey: queryKeys.tokens,
    queryFn: () => api.tokens(),
  });
}

function useTokenMutation<TInput, TResult>(mutationFn: (input: TInput) => Promise<TResult>) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn,
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.tokens });
    },
  });
}

export function useCreateToken() {
  return useTokenMutation<CreateTokenInput, CreateTokenResponse>(api.createToken);
}

export function useRevokeToken() {
  return useTokenMutation<string, { ok: true; revoked: boolean }>((id) => api.revokeToken(id));
}

// —— 工作邮箱（change feat-hive-mail-service）——

/** 我的邮箱；404 由页面按空态处理。pending 时 5s 轮询直到开通。 */
export function useMailMe(enabled = true) {
  return useQuery<Mailbox>({
    queryKey: queryKeys.mailMe,
    queryFn: () => api.mailMe(),
    enabled,
    retry: false,
    refetchInterval: (query) => (query.state.data?.status === "pending" ? 5_000 : false),
  });
}

export function useResetMailPassword() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: {
      currentPassword: string;
      mode?: "random" | "manual";
      newPassword?: string;
      confirmPassword?: string;
    }) => api.resetMailPassword(input),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.mailMe });
    },
  });
}

export function useAdminMailboxes(params: {
  page: number;
  pageSize: number;
  status: string;
  q: string;
}) {
  return useQuery<MailboxesPage>({
    queryKey: queryKeys.adminMailboxes(params),
    queryFn: () => api.adminMailboxes(params),
    placeholderData: (previous) => previous,
    refetchInterval: (query) =>
      (query.state.data?.items ?? []).some((item) => item.status === "pending") ? 5_000 : false,
  });
}

export function useAdminMailAliases(mailboxId: string | null) {
  return useQuery<{ total: number; items: MailboxAlias[] }>({
    queryKey: queryKeys.adminMailAliases(mailboxId ?? ""),
    queryFn: () => api.adminMailAliases(mailboxId ?? ""),
    enabled: Boolean(mailboxId),
  });
}

export function useAdminMailHealth() {
  return useQuery<MailHealth>({
    queryKey: queryKeys.adminMailHealth,
    queryFn: () => api.adminMailHealth(),
  });
}

export function useAdminCreateMailbox() {
  return useAdminMutation(api.adminCreateMailbox);
}

export function useAdminUpdateMailbox() {
  return useAdminMutation(
    (input: {
      id: string;
      patch: { displayName?: string; quotaBytes?: number; status?: "active" | "suspended" };
    }) => api.adminUpdateMailbox(input.id, input.patch),
  );
}

export function useAdminDeleteMailbox() {
  return useAdminMutation((input: { id: string; confirmAddress: string }) =>
    api.adminDeleteMailbox(input.id, input.confirmAddress),
  );
}

export function useAdminResetMailboxPassword() {
  return useAdminMutation(
    (input: {
      id: string;
      mode?: "random" | "manual";
      newPassword?: string;
      confirmPassword?: string;
    }) =>
      api.adminResetMailboxPassword(input.id, {
        mode: input.mode,
        newPassword: input.newPassword,
        confirmPassword: input.confirmPassword,
      }),
  );
}

export function useAdminCreateMailAlias() {
  return useAdminMutation(api.adminCreateMailAlias);
}

export function useAdminDeleteMailAlias() {
  return useAdminMutation((id: string) => api.adminDeleteMailAlias(id));
}

export function useAdminReconcileMail() {
  return useAdminMutation(() => api.adminReconcileMail());
}

export function useAdminRetryMailJobs() {
  return useAdminMutation((mailboxId?: string) => api.adminRetryMailJobs(mailboxId));
}

export function useAdminOIDCClients() {
  return useQuery({
    queryKey: queryKeys.adminOIDCClients,
    queryFn: () => api.adminOIDCClients(),
  });
}

export function useAdminCreateOIDCClient() {
  return useAdminMutation(api.adminCreateOIDCClient);
}

export function useAdminUpdateOIDCClient() {
  return useAdminMutation((input: { clientId: string; body: OIDCClientInput }) =>
    api.adminUpdateOIDCClient(input.clientId, input.body),
  );
}

export function useAdminDisableOIDCClient() {
  return useAdminMutation((clientId: string) => api.adminDisableOIDCClient(clientId));
}

export function useAdminRotateOIDCClientSecret() {
  return useAdminMutation((clientId: string) => api.adminRotateOIDCClientSecret(clientId));
}

export function useOIDCConsents() {
  return useQuery({
    queryKey: queryKeys.oidcConsents,
    queryFn: () => api.oauthConsents(),
  });
}

export function useRevokeOIDCConsent() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (clientId: string) => api.oauthConsentRevoke(clientId),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.oidcConsents });
    },
  });
}

// —— 用户端订单（accounts /orders；feat-account-orders W1）——

export type MyOrdersParams = { limit?: number; offset?: number };

/** 用户端订单每页条数（服务端缺省 20，最大 50）。 */
export const MY_ORDERS_PAGE_SIZE = 20;

/**
 * 用户端订单单页查询选项：15s 轮询兜底 + 窗口聚焦刷新（操作后 invalidate）。
 * `queryKey` 以 `queryKeys.myOrders` 为前缀，取消成功/列表重取共用同一前缀。
 */
export function myOrdersQueryOptions(params: MyOrdersParams = {}) {
  const limit = params.limit ?? MY_ORDERS_PAGE_SIZE;
  const offset = params.offset ?? 0;
  return queryOptions({
    queryKey: [...queryKeys.myOrders, { limit, offset }] as const,
    queryFn: () => api.myOrders({ limit, offset }),
    refetchInterval: 15_000,
    refetchOnWindowFocus: true,
    staleTime: 10_000,
    retry: false,
    placeholderData: keepPreviousData,
  });
}

/** 当前登录用户的订单列表（只列本人订单；按创建时间倒序）。 */
export function useMyOrders(params: MyOrdersParams = {}) {
  return useQuery(myOrdersQueryOptions(params));
}

export type CancelMyOrderInput = {
  id: string;
  /** 取消前锁定的应付金额（分），用于回执文案「锁定的 ¥X 已释放」；缺省用响应订单金额。 */
  amountCents?: number;
};

/**
 * 取消本人的支付中订单：成功后 toast 回执并失效订单列表（即时刷新状态/时间/动作）；
 * 失败 toast 可读错误（409/404 等）；对话框内可另取 mutation 错误就地展示。
 */
export function useCancelMyOrder() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: CancelMyOrderInput) => api.cancelMyOrder(input.id),
    onSuccess: (result, input) => {
      const released =
        result?.order?.payableCents ??
        input.amountCents ??
        result?.order?.requestedCents ??
        result?.order?.priceCents;
      toast.success("订单已取消", {
        description: `锁定的 ${formatCents(released)} 已释放`,
      });
      void queryClient.invalidateQueries({ queryKey: queryKeys.myOrders });
    },
    onError: (error) => {
      toast.error(errorMessage(error));
    },
  });
}

/** 找回密码：发送邮箱验证码（服务端始终 202，前端不判断邮箱存在性）。 */
export function usePasswordEmailStart() {
  return useMutation({
    mutationFn: (email: string) => api.passwordEmailStart(email),
  });
}

/** 找回密码：验证码 + 新密码；成功后旧会话/令牌由服务端吊销。 */
export function usePasswordEmailVerify() {
  return useMutation({
    mutationFn: (input: { email: string; code: string; newPassword: string }) =>
      api.passwordEmailVerify(input),
  });
}

export type { InviteRegistration, RegistrationMode, RegistrationPolicy };
