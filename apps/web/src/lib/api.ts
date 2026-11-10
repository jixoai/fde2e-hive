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
  /** 子账号继承自父账号（/me 与能力管理返回） */
  inheritedFromParent?: boolean;
  inheritedFromUserId?: string | null;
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

// —— 子账号（change tenant-domains-and-site-worker）——

export type SubAccount = Account & { parentUsername: string | null };

export type SubAccountsPage = {
  total: number;
  page: number;
  pageSize: number;
  limit: number;
  items: SubAccount[];
};

export type CreateSubAccountResponse = {
  account: Account;
  initialPassword: string;
  generated: boolean;
  parentAccountId: string;
};

// —— 租户域名 ——

export type TargetKind = "channel" | "upstream";
export type DomainStatus = "active" | "released";

export type DomainOptions = {
  siteDomain: string;
  serviceSlugs: string[];
  targetKinds: TargetKind[];
  cooldownDays: number;
  maxTargetLength: number;
  username: string;
  example: string;
};

export type Domain = {
  id: string;
  userId: string;
  username: string | null;
  serviceSlug: string;
  fqdn: string;
  url: string;
  targetKind: TargetKind;
  target: string;
  status: DomainStatus;
  createdAt: string;
  releasedAt: string | null;
  cooldownUntil: string | null;
};

export type DomainsPage = {
  total: number;
  page: number;
  pageSize: number;
  items: Domain[];
};

// —— 网络传输服务（官方通道，change tunnel-worker-service）——

export type TunnelStatus = "active" | "revoked" | "expired";

export type TunnelFrpc = {
  serverAddr: string;
  serverPort: number;
  tls: boolean;
  customDomain: string;
  subdomain: string;
  subdomainHost: string;
  proxyName: string;
  targetHost: string;
  targetPort: number;
};

export type TunnelChannel = {
  id: string;
  userId: string;
  username: string;
  serviceSlug: string;
  subdomain: string;
  proxyName: string;
  fqdn: string;
  url: string;
  targetHost: string;
  targetPort: number;
  status: TunnelStatus;
  expiresAt: string;
  createdAt: string;
  revokedAt: string | null;
  frpc: TunnelFrpc;
};

export type TunnelsPage = {
  total: number;
  page: number;
  pageSize: number;
  items: TunnelChannel[];
};

export type TunnelOptions = {
  siteDomain: string;
  serviceSlugs: string[];
  maxActiveChannels: number;
  dailyCreateLimit: number;
  expiresDays: number;
  frps: { serverAddr: string; serverPort: number; tls: boolean };
  defaultTarget: { host: string; port: number };
  username: string;
  example: string;
};

export type CreateTunnelResponse = {
  channel: TunnelChannel;
  /** 明文令牌只在创建响应出现一次；列表永不回显 */
  token: string;
  frpcToml: string;
};

// —— 公共 TURN 自助凭证（change feat-hive-turn-selfservice）——

export type WebrtcIceServer = {
  urls: string[];
  username?: string;
  credential?: string;
};

export type WebrtcIceResponse = {
  iceServers: WebrtcIceServer[];
  /** 凭证剩余有效秒数 */
  ttl: number;
  /** 绝对到期时间（客户端倒计时以它为准） */
  expiresAt: string;
  quota: {
    /** 24h 滚动日额度已用/上限（今日配额） */
    used: number;
    limit: number;
    concurrentUsed: number;
    concurrentLimit: number;
  };
};

export type CapabilityAdminResponse = {
  items: Capability[];
  effective: Capability[];
  parentAccountId: string | null;
  inheritedFromParent: boolean;
};

// —— CLI 浏览器授权（/cli/authorize；后端 POST /api/cli/token 双模式，change hive-cli §5.3）——

export type CliAuthorizeDecision = "approve" | "deny";

export type CliAuthorizeInput = {
  state: string;
  codeChallenge: string;
  method?: "S256";
  redirectUri: string;
  deviceName?: string;
  decision: CliAuthorizeDecision;
};

export type CliAuthorizeResponse = {
  decision: CliAuthorizeDecision;
  /** 一次性授权码（仅 approve 时出现；回跳 URL 携带） */
  code: string | null;
  /** 拒绝时的错误码（回跳 URL 携带 error=access_denied） */
  error: "access_denied" | null;
  redirectUri: string;
  state: string;
  expiresAt: string | null;
};

// —— 审计读面（GET /api/audit；change hive-console-redesign G3.1）——

export type AuditActor = { id: string; username: string | null };

export type AuditEvent = {
  /** bigint 字符串（避免 JS 精度损失） */
  id: string;
  type: string;
  /** 系统事件（无操作者）为 null */
  actor: AuditActor | null;
  ip: string | null;
  /** 服务端已脱敏（白名单）：凭据类字段不会出现 */
  meta: Record<string, unknown>;
  createdAt: string;
};

export type AuditPage = { total: number; items: AuditEvent[] };

export type AuditQuery = {
  page: number;
  pageSize: number;
  /** 事件类型前缀（如 login / domain） */
  type?: string;
  /** ISO 8601 */
  since?: string;
  until?: string;
  /** admin：全站 */
  all?: boolean;
};

// —— API 令牌（change hive-console-redesign G3；后端 GET/POST/DELETE /api/tokens）——
//
// 列表 DTO **永不含明文/哈希**（后端 SELECT 面恒定排除 key 列）；明文只在创建响应出现一次。
// scope 取值见后端 auth/tokenScopes.ts 白名单（与创建对话框的选项表一一对应）。

export type ApiToken = {
  id: string;
  name: string | null;
  /** 可辨识前缀（非凭据），列表只回显它 */
  start: string | null;
  scopes: string[];
  expiresAt: string | null;
  createdAt: string;
  lastRequest: string | null;
};

export type TokensResponse = {
  total: number;
  items: ApiToken[];
};

export type CreateTokenInput = {
  name: string;
  scopes?: string[];
  expiresInDays?: number;
};

/** 创建响应：`token` 为一次性明文，仅此一次 */
export type CreateTokenResponse = {
  token: string;
  apiKey: ApiToken;
};

export type RevokeTokenResponse = {
  ok: true;
  revoked: boolean;
  apiKey: ApiToken | null;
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

  // —— 子账号（主账号或 admin；子账号自身 403）——

  subAccounts: (params: {
    page: number;
    pageSize: number;
    search?: string;
    parentAccountId?: string;
  }) => {
    const query = new URLSearchParams({ page: String(params.page), pageSize: String(params.pageSize) });
    if (params.search) query.set("search", params.search);
    if (params.parentAccountId) query.set("parentAccountId", params.parentAccountId);
    return apiFetch<SubAccountsPage>(`/api/accounts/sub?${query.toString()}`);
  },

  createSubAccount: (input: {
    username: string;
    displayName?: string;
    password?: string;
    parentAccountId?: string;
  }) =>
    apiFetch<CreateSubAccountResponse>("/api/accounts/sub", {
      method: "POST",
      body: JSON.stringify(input),
    }),

  // —— 租户域名 ——

  domainOptions: () => apiFetch<DomainOptions>("/api/domains/options"),

  domains: (params: {
    page: number;
    pageSize: number;
    status?: DomainStatus;
    all?: boolean;
    userId?: string;
  }) => {
    const query = new URLSearchParams({ page: String(params.page), pageSize: String(params.pageSize) });
    if (params.status) query.set("status", params.status);
    if (params.all) query.set("all", "true");
    if (params.userId) query.set("userId", params.userId);
    return apiFetch<DomainsPage>(`/api/domains?${query.toString()}`);
  },

  applyDomain: (input: { serviceSlug: string; targetKind: TargetKind; target: string }) =>
    apiFetch<{ domain: Domain }>("/api/domains", {
      method: "POST",
      body: JSON.stringify(input),
    }),

  releaseDomain: (id: string) =>
    apiFetch<{ ok: true; domain: Domain }>(`/api/domains/${encodeURIComponent(id)}/release`, {
      method: "POST",
    }),

  // —— 官方通道（tunnel.worker-service）——

  tunnelOptions: () => apiFetch<TunnelOptions>("/api/tunnels/options"),

  tunnels: (params: {
    page: number;
    pageSize: number;
    status?: TunnelStatus;
    all?: boolean;
    userId?: string;
  }) => {
    const query = new URLSearchParams({ page: String(params.page), pageSize: String(params.pageSize) });
    if (params.status) query.set("status", params.status);
    if (params.all) query.set("all", "true");
    if (params.userId) query.set("userId", params.userId);
    return apiFetch<TunnelsPage>(`/api/tunnels?${query.toString()}`);
  },

  createTunnel: (input: {
    serviceSlug: string;
    targetHost?: string;
    targetPort?: number;
    expiresInDays?: number;
  }) =>
    apiFetch<CreateTunnelResponse>("/api/tunnels", {
      method: "POST",
      body: JSON.stringify(input),
    }),

  revokeTunnel: (id: string) =>
    apiFetch<{ ok: true; revoked: boolean; channel: TunnelChannel }>(
      `/api/tunnels/${encodeURIComponent(id)}`,
      { method: "DELETE" },
    ),

  // —— 公共 TURN 自助凭证（只签当前登录账号；无参数）——

  webrtcIce: () => apiFetch<WebrtcIceResponse>("/api/webrtc/ice"),

  // —— 审计读面（只读；管理员可 all=1 读全站）——

  audit: (params: AuditQuery) => {
    const query = new URLSearchParams({
      page: String(params.page),
      pageSize: String(params.pageSize),
    });
    if (params.type) query.set("type", params.type);
    if (params.since) query.set("since", params.since);
    if (params.until) query.set("until", params.until);
    if (params.all) query.set("all", "1");
    return apiFetch<AuditPage>(`/api/audit?${query.toString()}`);
  },

  // —— CLI 浏览器授权（会话批准 → 一次性 code → CLI 换票；同一后端操作双模式）——

  cliAuthorize: (input: CliAuthorizeInput) =>
    apiFetch<CliAuthorizeResponse>("/api/cli/token", {
      method: "POST",
      body: JSON.stringify(input),
    }),

  // —— API 令牌（本人令牌；后端按账号隔离，无 all 参数）——

  tokens: () => apiFetch<TokensResponse>("/api/tokens"),

  createToken: (input: CreateTokenInput) =>
    apiFetch<CreateTokenResponse>("/api/tokens", {
      method: "POST",
      body: JSON.stringify(input),
    }),

  revokeToken: (id: string) =>
    apiFetch<RevokeTokenResponse>(`/api/tokens/${encodeURIComponent(id)}`, { method: "DELETE" }),

  /**
   * 令牌自测（design §6 对齐 Cloudflare「页内 verify」）：用明文令牌直调 `/api/auth/me`。
   * `credentials: "omit"` 保证**只凭令牌**验（不带同浏览器 cookie，否则会话会掩盖令牌真实状态）。
   */
  verifyToken: (token: string) =>
    apiFetch<MeResponse>("/api/auth/me", {
      headers: { Authorization: `Bearer ${token}` },
      credentials: "omit",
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
    apiFetch<CapabilityAdminResponse>(
      `/api/admin/accounts/${encodeURIComponent(id)}/capabilities`,
    ),

  adminPutCapabilities: (
    id: string,
    input: { grants: Array<{ capability: string; expiresAt?: string }> },
  ) =>
    apiFetch<CapabilityAdminResponse>(
      `/api/admin/accounts/${encodeURIComponent(id)}/capabilities`,
      { method: "PUT", body: JSON.stringify(input) },
    ),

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
