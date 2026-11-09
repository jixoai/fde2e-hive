// FDE2E Hive web —— API 客户端（薄封装契约 /api/*，design §4）
//
// 契约：HTTP 状态码 + { code, message } 错误信封；cookie 会话（fetch credentials）。
// 错误映射为 ApiError：code 机器可读（E_*）、message 中文人话、429 带 Retry-After 秒数。
export type ApiErrorPayload = { code: string; message: string };

export class ApiError extends Error {
  readonly code: string;
  readonly status: number;
  readonly retryAfterSec: number | null;

  constructor(status: number, code: string, message: string, retryAfterSec: number | null = null) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
    this.retryAfterSec = retryAfterSec;
  }
}

export function isUnauthenticated(error: unknown): boolean {
  return error instanceof ApiError && error.status === 401;
}

export async function apiFetch<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers);
  headers.set("Accept", "application/json");
  if (init.body !== undefined && !headers.has("Content-Type")) {
    headers.set("Content-Type", "application/json");
  }
  const response = await fetch(path, { credentials: "include", ...init, headers });
  if (!response.ok) {
    let payload: Partial<ApiErrorPayload> = {};
    try {
      payload = (await response.json()) as Partial<ApiErrorPayload>;
    } catch {
      payload = {};
    }
    const retryAfter = Number(response.headers.get("Retry-After"));
    throw new ApiError(
      response.status,
      payload.code ?? "E_INTERNAL",
      payload.message ?? `请求失败（${response.status}）`,
      Number.isFinite(retryAfter) && retryAfter > 0 ? retryAfter : null,
    );
  }
  if (response.status === 204) {
    return undefined as T;
  }
  return (await response.json()) as T;
}

// —— 类型（对齐 apps/api/src/http/helpers.ts 的 AccountDto 与各路由响应）——

export type RegistrationMode = "open" | "invite" | "closed";

export type RegistrationPolicy = {
  mode: RegistrationMode;
  usernamePattern: string;
  usernameMinLength: number;
  usernameMaxLength: number;
};

export type UsernameAvailability = {
  username: string;
  available: boolean;
  reason: "format" | "reserved" | "taken" | null;
};

export type Account = {
  id: string;
  username: string | null;
  displayName: string;
  email: string;
  role: string | null;
  banned: boolean;
  kind: string;
  parentAccountId: string | null;
  createdVia: string | null;
  mustChangePassword: boolean;
  initialPasswordExpiresAt: string | null;
  createdAt: string;
};

export type Capability = {
  capability: string;
  source: string;
  grantedAt?: string;
  expiresAt: string | null;
};

export type MeResponse = {
  account: Account;
  mustChangePassword: boolean;
  capabilities: Capability[];
};

export type AuthResult = { account: Account; mustChangePassword: boolean };

export type AdminAccount = Account & {
  banReason: string | null;
  banExpires: string | null;
  capabilities: Array<{ capability: string; source: string; expiresAt: string | null }>;
};

export type AccountsPage = {
  total: number;
  page: number;
  pageSize: number;
  items: AdminAccount[];
};

export type InviteStatus = "active" | "revoked" | "expired" | "exhausted";

export type Invite = {
  id: string;
  code: string;
  createdBy: string | null;
  note: string | null;
  maxUses: number;
  usedCount: number;
  grants: string[];
  expiresAt: string | null;
  revokedAt: string | null;
  createdAt: string;
  status: InviteStatus;
};

export type InvitesPage = {
  total: number;
  page: number;
  pageSize: number;
  items: Invite[];
};

export type AuthSettings = {
  registrationMode: RegistrationMode;
  initialPasswordTtlHours: number;
};

export type CreateAccountResponse = {
  account: Account;
  initialPassword: string;
  generated: boolean;
};

export type ResetInitialPasswordResponse = {
  initialPassword: string;
  mustChangePassword: boolean;
};

// —— 端点 ——

export type RegisterOpenInput = { username: string; password: string; displayName?: string };
export type RegisterInviteInput = RegisterOpenInput & { inviteCode: string };

function pageQuery(params: { page: number; pageSize: number; search?: string }): string {
  const query = new URLSearchParams({ page: String(params.page), pageSize: String(params.pageSize) });
  if (params.search) query.set("search", params.search);
  return query.toString();
}

export const api = {
  registrationPolicy: () => apiFetch<RegistrationPolicy>("/api/auth/registration-policy"),

  usernameAvailable: (username: string) =>
    apiFetch<UsernameAvailability>(
      `/api/auth/username-available?username=${encodeURIComponent(username)}`,
    ),

  registerOpen: (input: RegisterOpenInput) =>
    apiFetch<AuthResult>("/api/auth/register/open", { method: "POST", body: JSON.stringify(input) }),

  registerInvite: (input: RegisterInviteInput) =>
    apiFetch<AuthResult>("/api/auth/register/invite", { method: "POST", body: JSON.stringify(input) }),

  login: (input: { username: string; password: string }) =>
    apiFetch<AuthResult>("/api/auth/login", { method: "POST", body: JSON.stringify(input) }),

  logout: () => apiFetch<{ ok: true }>("/api/auth/logout", { method: "POST" }),

  me: () => apiFetch<MeResponse>("/api/auth/me"),

  changePassword: (input: { oldPassword: string; newPassword: string }) =>
    apiFetch<{ ok: true; mustChangePassword: false }>("/api/auth/password", {
      method: "POST",
      body: JSON.stringify(input),
    }),

  // —— 管理面（admin 会话；非 admin 一律 403）——

  adminAccounts: (params: { page: number; pageSize: number; search?: string }) =>
    apiFetch<AccountsPage>(`/api/admin/accounts?${pageQuery(params)}`),

  adminCreateAccount: (input: {
    username: string;
    displayName?: string;
    password?: string;
    kind?: "personal" | "sub";
    parentAccountId?: string;
  }) =>
    apiFetch<CreateAccountResponse>("/api/admin/accounts", {
      method: "POST",
      body: JSON.stringify(input),
    }),

  adminBanAccount: (id: string, reason?: string) =>
    apiFetch<{ ok: true }>(`/api/admin/accounts/${encodeURIComponent(id)}/ban`, {
      method: "POST",
      body: JSON.stringify(reason ? { reason } : {}),
    }),

  adminUnbanAccount: (id: string) =>
    apiFetch<{ ok: true }>(`/api/admin/accounts/${encodeURIComponent(id)}/unban`, { method: "POST" }),

  adminResetInitialPassword: (id: string) =>
    apiFetch<ResetInitialPasswordResponse>(
      `/api/admin/accounts/${encodeURIComponent(id)}/reset-initial-password`,
      { method: "POST" },
    ),

  adminCapabilities: (id: string) =>
    apiFetch<{ items: Capability[] }>(`/api/admin/accounts/${encodeURIComponent(id)}/capabilities`),

  adminGrantCapability: (id: string, input: { capability: string; expiresAt?: string }) =>
    apiFetch<{ capability: Capability }>(
      `/api/admin/accounts/${encodeURIComponent(id)}/capabilities`,
      { method: "POST", body: JSON.stringify(input) },
    ),

  adminRevokeCapability: (id: string, capability: string) =>
    apiFetch<{ ok: true }>(
      `/api/admin/accounts/${encodeURIComponent(id)}/capabilities/${encodeURIComponent(capability)}`,
      { method: "DELETE" },
    ),

  adminInvites: (params: { page: number; pageSize: number }) =>
    apiFetch<InvitesPage>(`/api/admin/invites?${pageQuery(params)}`),

  adminCreateInvite: (input: {
    note?: string;
    maxUses?: number;
    expiresAt?: string;
    grants?: string[];
  }) =>
    apiFetch<{ invite: Invite }>("/api/admin/invites", {
      method: "POST",
      body: JSON.stringify(input),
    }),

  adminRevokeInvite: (id: string) =>
    apiFetch<{ ok: true; invite: Invite }>(`/api/admin/invites/${encodeURIComponent(id)}/revoke`, {
      method: "POST",
    }),

  adminSettings: () => apiFetch<AuthSettings>("/api/admin/settings/auth"),

  adminUpdateSettings: (input: { registrationMode?: RegistrationMode; initialPasswordTtlHours?: number }) =>
    apiFetch<AuthSettings>("/api/admin/settings/auth", {
      method: "PUT",
      body: JSON.stringify(input),
    }),
};
