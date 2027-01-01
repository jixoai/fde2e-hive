// FDE2E Hive web —— API 客户端（薄封装契约 /api/*，design §4）
//
// 契约：HTTP 状态码 + { code, message } 错误信封；cookie 会话（fetch credentials）。
// 错误映射为 ApiError：code 机器可读（E_*）、message 中文人话、429 带 Retry-After 秒数。
import { urlTokenHeaders } from "@/lib/url-token";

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
  const headers = urlTokenHeaders(init.headers);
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
  /** 旧 schema 字段（realm/actor_kind 迁移后由服务端移除）；前端不再据此分支。 */
  kind?: string;
  parentAccountId?: string | null;
  createdVia: string | null;
  mustChangePassword: boolean;
  initialPasswordExpiresAt: string | null;
  createdAt: string;
  /** 新 schema：账号域与主体类型（服务端就绪后下发；未知时缺省）。 */
  realm?: "internal" | "external";
  actorKind?: "human" | "agent";
  /** 所属组织数量（accounts 用户端「我的组织」可见性；服务端就绪后下发）。 */
  orgCount?: number;
  /** 组织创建申请数量（有待审核/被拒申请时也显示「我的组织」）。 */
  orgRequestCount?: number;
  /** 工作邮箱地址（仅确有工作邮箱的账号下发；无则不出现）。 */
  workMailbox?: string | null;
  /** 密码凭证最近更新时间（ISO RFC3339；无密码凭证时为 null，仅 /api/auth/me 填充）。 */
  passwordUpdatedAt?: string | null;
  /** 头像基础路径（`/api/avatars/{accountId}`，拼 `/64`、`/128`、`/256` 取图）；无头像为 null。 */
  avatarUrl?: string | null;
  /** 头像最近更新时间（ISO RFC3339）；无头像为 null。 */
  avatarUpdatedAt?: string | null;
};

export type Capability = {
  capability: string;
  source: string;
  grantedAt?: string;
  expiresAt: string | null;
  /** 子账号继承自父账号（/me 与能力管理返回） */
  inheritedFromParent?: boolean;
  inheritedFromUserId?: string | null;
  /** 域名范围授权（仅受限 domains:* 能力出现；只读字段，无写入 UI） */
  domainScopes?: string[];
};

export type EmailIdentity = {
  id: string;
  address: string;
  source: "mailbox" | "username" | "manual" | "registration";
  isPrimary: boolean;
  verified: boolean;
  verifiedAt?: string;
};

export type MeResponse = {
  account: Account;
  mustChangePassword: boolean;
  capabilities: Capability[];
  primaryEmail: string | null;
  emails: EmailIdentity[];
  /** 会话受众：accounts＝账号中心/用户端；hive＝Hive 管理端；机器凭据为 null。可选以兼容旧夹具。 */
  sessionAudience?: "accounts" | "hive" | null;
  /** 当前请求是否以 URL 令牌身份访问（壳层「令牌登录」标识）。 */
  tokenLogin?: boolean;
};

export type AuthResult = { account: Account; mustChangePassword: boolean };

/** GET /api/auth/token/validate 成功响应：URL 令牌身份校验结果（无会话、无 Cookie）。 */
export type TokenValidateResult = {
  account: Account;
  mustChangePassword: boolean;
  tokenLogin: boolean;
  audience: "accounts" | "hive";
};

// —— AI 员工挂靠（change feat-agent-attachment-token-login）——
export type AgentAttachmentStatus = "active" | "revoked" | "expired";
export type AgentAttachmentTokenStatus = "active" | "revoked" | "expired";

export type AgentAttachmentToken = {
  id: string;
  prefix: string;
  scopes: string[];
  status: AgentAttachmentTokenStatus;
  statusLabel: string;
  createdAt: string;
  expiresAt: string | null;
  lastUsedAt: string | null;
  revokedAt: string | null;
};

export type AgentAttachment = {
  id: string;
  agentAccountId: string;
  agentUsername: string;
  agentDisplayName: string;
  mentorAccountId: string;
  mentorUsername: string;
  mentorDisplayName: string;
  mentorActorKind: "human" | "agent";
  mentorActorKindLabel: string;
  expiresAt: string | null;
  revokedAt: string | null;
  createdAt: string;
  status: AgentAttachmentStatus;
  statusLabel: string;
  token?: AgentAttachmentToken | null;
};

export type AgentAttachmentsPage = {
  total: number;
  page: number;
  pageSize: number;
  items: AgentAttachment[];
};

/** AI 员工直达（change feat-agent-default-quick-access）：受托方挂靠 + 可推导快速登录令牌。 */
export type AgentQuickAccessItem = {
  id: string;
  agentAccountId: string;
  agentUsername: string;
  agentDisplayName: string;
  createdAt: string;
  expiresAt: string | null;
  quickLoginToken: string;
  quickLoginTokenPrefix: string;
  quickLoginTokenExpiresAt: string | null;
};

export type AgentQuickAccessResponse = {
  items: AgentQuickAccessItem[];
};

export type AgentAttachmentCreateInput = {
  agentAccountId: string;
  mentorAccountId: string;
  expiresAt?: string;
};

export type AgentAttachmentTokenIssueInput = {
  scopes?: string[];
  expiresInDays?: number;
};

export type AgentAttachmentTokenIssueResponse = {
  token: string;
  attachment: AgentAttachment;
};

/** 已挂载的 accounts 账户（GET /api/auth/accounts；只含公开档案，不含邮箱/能力）。 */
export type AuthAccountSummary = {
  accountId: string;
  username: string;
  displayName: string;
  active: boolean;
};

// —— Passkeys / WebAuthn（change phase2-hive-auth）——
export type WebAuthnCredential = {
  id: string;
  name: string;
  createdAt: string;
  lastUsedAt?: string;
  transports: string[];
  backupEligible: boolean;
  backupState: boolean;
  aaguid?: string;
  credentialIdPrefix: string;
};

export type WebAuthnCredentialsResponse = { items: WebAuthnCredential[] };

export type WebAuthnCeremony = {
  ceremonyId: string;
  options: Record<string, unknown>;
};

export type WebAuthnLoginResult = AuthResult;

export type AdminAccountCapability = {
  capability: string;
  source: string;
  expiresAt: string | null;
  name?: string;
  description?: string;
  sourceLabel?: string;
  group?: string;
};

export type AdminAccount = Account & {
  banReason: string | null;
  banExpires: string | null;
  capabilities: AdminAccountCapability[];
  /** 联系方式（可选；服务端脱敏 email）。 */
  contactName?: string | null;
  contactEmail?: string | null;
  contactPhone?: string | null;
};

export type AdminAccountDetailResponse = {
  account: AdminAccount;
  effectiveCapabilities?: AdminCapability[];
  effectiveCount?: number;
};

export type AdminCapability = {
  capability: string;
  name?: string;
  description?: string;
  group?: string;
  source: string;
  sourceLabel?: string;
  grantedAt?: string;
  expiresAt: string | null;
  inheritedFromOrg?: boolean;
  /** 域名范围授权（仅受限 domains:* 能力出现；只读字段） */
  domainScopes?: string[];
};

export type AccountsPage = {
  total: number;
  page: number;
  pageSize: number;
  items: AdminAccount[];
};

/**
 * 管理面邮箱身份行（change feat-hive-email-identity 任务 3.3；对齐后端
 * `AdminAccountEmailDTO`）。`status` 是库内原值，`active` 是它的布尔投影；
 * 停用行保留为登录身份历史，不代表地址已被删除。
 */
export type AdminAccountEmail = {
  id: string;
  address: string;
  source: EmailIdentity["source"];
  isPrimary: boolean;
  active: boolean;
  status: "active" | "disabled";
  verified: boolean;
  verifiedAt?: string;
};

/** 读写共用载荷：任何变更都返回完整列表（停用可能顺带提升主邮箱）。 */
export type AdminAccountEmailsResponse = {
  items: AdminAccountEmail[];
  primaryEmail: string | null;
};

export type InviteRegistrationStatus = "active" | "revoked" | "expired" | "exhausted";

export type InviteRegistration = {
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
  status: InviteRegistrationStatus;
};

export type InviteRegistrationsPage = {
  total: number;
  page: number;
  pageSize: number;
  items: InviteRegistration[];
};

export type AuthSettings = {
  registrationMode: RegistrationMode;
  initialPasswordTtlHours: number;
};

// —— Chat 应用（/apps/chat）：chat.fde2e.com 运行时配置 ——
export type ThinkingEffort = "low" | "medium" | "high" | "xhigh" | "max";

export type ChatModelConfig = {
  id: string;
  displayName: string;
  thinkingEffort: ThinkingEffort | null;
  maxContextTokens: number | null;
  /** 采样温度 0..1（0 为合法显式值）；null 未设置 */
  temperature: number | null;
  /** 最大思考量 thinking.budget_tokens（1024..1000000）；null 未设置 */
  thinkingBudgetTokens: number | null;
};

export type ChatGroupOverrideMode = "inherit" | "append" | "overwrite";

export type ChatGroupOverride = {
  mode: ChatGroupOverrideMode;
  model?: string | null;
  models?: ChatModelConfig[];
};

export type ChatAppConfig = {
  enabled: boolean;
  magpieServiceId: string;
  magpieServiceName?: string;
  baseUrl: string;
  showModelSelector: boolean;
  model: string;
  models: ChatModelConfig[];
  systemPrompt: string;
  groupOverrides: Record<string, ChatGroupOverride>;
  updatedAt: string | null;
  updatedBy: string;
};

export type ChatAppConfigInput = {
  enabled: boolean;
  magpieServiceId: string;
  showModelSelector?: boolean;
  model: string;
  models?: ChatModelConfig[];
  systemPrompt?: string;
  groupOverrides?: Record<string, ChatGroupOverride>;
};

export type ChatRechargeConfig = {
  enabled: boolean;
  payAppId: string;
  updatedBy?: string;
};

export type ChatRechargeConfigInput = {
  enabled: boolean;
  payAppId?: string;
};

export type ChatGatewayModel = { id: string; displayName: string };

export type ChatGatewayTestResult = {
  ok: boolean;
  baseUrl: string;
  models: ChatGatewayModel[];
  count: number;
  latencyMs: number;
};

// —— Hive Magpie 服务管理（/apps/magpie）——
export type MagpieService = {
  id: string;
  slug: string;
  name: string;
  baseUrl: string;
  enabled: boolean;
  isDefault: boolean;
  webKeyConfigured: boolean;
  webKeyMask: string;
  userKeyCount: number;
  createdAt: string;
  updatedAt: string;
};

export type MagpieServiceCreateInput = {
  slug: string;
  name: string;
  baseUrl: string;
  webKey: string;
  enabled?: boolean;
  isDefault?: boolean;
};

export type MagpieServiceUpdateInput = {
  name?: string;
  baseUrl?: string;
  webKey?: string;
  clearWebKey?: boolean;
  enabled?: boolean;
  isDefault?: boolean;
};

export type MagpieServiceTestResult = {
  ok: boolean;
  baseUrl: string;
  keyCount: number;
  latencyMs: number;
};

export type MagpieGroup = {
  key: string;
  name: string;
  defaultBalanceCents: number;
  concurrency: number;
  sortOrder: number;
  memberCount: number;
  updatedAt: string;
};

export type MagpieGroupApplyFailure = {
  accountId: string;
  username: string;
  error: string;
};

export type MagpieGroupApplyResult = {
  total: number;
  succeeded: number;
  failed: MagpieGroupApplyFailure[];
};

export type MagpieGroupUpdateResult = {
  group: MagpieGroup;
  apply?: MagpieGroupApplyResult | null;
};

export type MagpieBinding = {
  accountId: string;
  username: string;
  displayName: string;
  serviceId: string;
  serviceSlug: string;
  serviceName: string;
  baseUrl: string;
  magpieKeyId: string;
  magpieKeyName: string;
  magpieKeyMasked: string;
  groupKey: string;
  groupName: string;
  concurrency: number;
  /** 下发的 Magpie total cost 上限（不等于当前余额）。 */
  balanceCents: number;
  /** 以下为 Magpie 用量/余额缓存字段（服务端同步；旧响应可能缺省）。 */
  quotasEnabled?: boolean;
  usedCents?: number;
  remainingCents?: number | null;
  usageSyncedAt?: string | null;
  createdAt: string;
  updatedAt: string;
};

export type MagpieAccountOption = {
  id: string;
  username: string;
  displayName: string;
  role: string;
  status: string;
  bound: boolean;
  groupKey?: string;
  balanceCents?: number;
  quotasEnabled?: boolean;
  usedCents?: number;
  remainingCents?: number | null;
  usageSyncedAt?: string | null;
};

export type MagpieGrantResult = {
  mode: string;
  amountCents: number;
  total: number;
  succeeded: number;
  failed: Array<{ accountId: string; username: string; error: string }>;
};

// —— 积分管理（/apps/points，管理员；零存储通讯契约 §2）——
// 金额一律整数分（balanceCents / deltaCents / *Cents）；显示名「积分」。
export type PointsAccount = {
  accountId: string;
  username: string;
  displayName: string;
  role: string;
  status: string;
  groupKey: string;
  groupName: string;
  balanceCents: number;
  transferredInCents: number;
  transferredOutCents: number;
  transactionCount: number;
  updatedAt: string;
};

export type PointsAccountsPage = {
  items: PointsAccount[];
  total: number;
  page: number;
  pageSize: number;
};

export type PointsTransactionReason = "transfer" | "payment" | "recharge";

export type PointsTransaction = {
  id: string;
  accountId: string;
  accountUsername: string;
  accountDisplayName: string;
  deltaCents: number;
  balanceAfterCents: number;
  counterpartyAccountId: string;
  counterpartyUsername: string;
  reason: PointsTransactionReason;
  refId: string;
  memo: string;
  createdAt: string;
};

export type PointsTransactionsPage = {
  items: PointsTransaction[];
  total: number;
  page: number;
  pageSize: number;
};

export type PointsStatsDayBucket = {
  day: string;
  count: number;
  inflowCents: number;
  outflowCents: number;
};

export type PointsStatsRangeSummary = {
  count: number;
  inflowCents: number;
  outflowCents: number;
};

export type PointsStatsQuery = {
  bucket?: "day";
  from?: string;
  to?: string;
};

export type PointsStats = {
  accountsTotal: number;
  accountsBound: number;
  totalPointsCents: number;
  transferredInCents: number;
  transferredOutCents: number;
  transactionsTotal: number;
  /** `bucket=day` 时的按 UTC 日分桶流水序列（空桶省略、升序）；缺省无。 */
  series?: PointsStatsDayBucket[];
  /** `bucket=day` 时同窗口求和（与 series 各桶之和一致）；缺省无。 */
  rangeSummary?: PointsStatsRangeSummary;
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

export type OAuthConsentScope = {
  scope: string;
  title: string;
  description: string;
};

export type OAuthConsentView = {
  requestId: string;
  clientId: string;
  clientName: string;
  redirectUri: string;
  scopes: OAuthConsentScope[];
  expiresAt: string;
  alreadyApproved: boolean;
};

export type OIDCClientKind = "public" | "confidential";

export type OIDCClient = {
  clientId: string;
  name: string;
  kind: OIDCClientKind;
  redirectUris: string[];
  postLogoutRedirectUris: string[];
  backchannelLogoutUri?: string;
  scopes: string[];
  requirePkce: boolean;
  hasSecret: boolean;
  disabled: boolean;
  createdAt: string;
  updatedAt: string;
  createdBy?: string;
  secretRotatedAt?: string;
};

export type OIDCClientSecretResponse = {
  client: OIDCClient;
  secret?: string | null;
};

export type OIDCConsent = {
  clientId: string;
  clientName: string;
  scopes: string[];
  grantedAt: string;
  updatedAt: string;
};

export type OIDCClientInput = {
  clientId?: string;
  name?: string;
  kind?: OIDCClientKind;
  redirectUris?: string[];
  postLogoutRedirectUris?: string[];
  backchannelLogoutUri?: string;
  scopes?: string[];
  requirePkce?: boolean;
  disabled?: boolean;
};

export type CreateSubAccountResponse = {
  account: Account;
  initialPassword: string;
  generated: boolean;
  parentAccountId: string;
};

// —— 隧道（change feat-hive-cli-tunnel；后端 server/internal/httpapi/resources_tunnels.go）——
//
// 域名（/api/domains）与通道（/api/tunnels）在 Wave 1 合并为单一资源「隧道」：
// - proxy：把公网 URL 经 Hive 转发到线上服务（可带 path 与自定义请求头）；
// - tunnel：把本机 Omni 等服务经 frpc 穿透到公网（令牌在创建/轮换响应出现，也可经凭据接口受控回显）。
// 台账恒不含令牌与自定义头值：headerNames 只回显名称。

export type TunnelMode = "proxy" | "tunnel";
export type TunnelStatus = "active" | "revoked" | "expired";
export type TunnelProtocol = "http" | "https" | "tcp";
export type TunnelPathMode = "prefix" | "strip";
/** 带宽分配模式：fixed＝固定预留（独占额度）；elastic＝按权重共享剩余池（不占额度）。 */
export type TunnelBandwidthMode = "fixed" | "elastic";
/** 客户端形态：隧道由官方 frpc 驱动；代理没有客户端（空串）。 */
export type TunnelClient = "" | "frpc";

export type TunnelFrps = {
  serverAddr: string;
  serverPort: number;
  tls: boolean;
};

/** 隧道连接参数（不含凭据；HTTP 隧道（代理）为 undefined）。 */
export type TunnelFrpc = TunnelFrps & {
  fqdn: string;
  subdomain: string;
  subdomainHost: string;
  proxyName: string;
  targetHost: string;
  targetPort: number;
};

export type Tunnel = {
  id: string;
  userId: string;
  username: string | null;
  label: string;
  fqdn: string;
  url: string;
  mode: TunnelMode;
  protocol: TunnelProtocol;
  /**
   * 客户端形态（产品口径的「客户端」列）：隧道＝`frpc`，代理＝空串。
   * 隧道必须按客户端展示 FRPC，不能把 protocol（frp 代理类型）当成客户端。
   */
  client: TunnelClient;
  status: TunnelStatus;
  targetUrl: string | null;
  upstreamPathMode: TunnelPathMode;
  targetHost: string | null;
  targetPort: number | null;
  /** 自定义请求头名称（值永不回显） */
  headerNames: string[];
  /** 固定预留值（kbps）；elastic 模式恒为 0，实际可用量见 effectiveBandwidthKbps */
  bandwidthKbps: number;
  bandwidthMode: TunnelBandwidthMode;
  /** 弹性权重（1–maxBandwidthWeight）；固定模式恒为 1 */
  bandwidthWeight: number;
  /** 当前生效带宽（kbps）：fixed＝固定值；elastic＝共享池按权重的份额（随其它隧道变化） */
  effectiveBandwidthKbps: number;
  expiresAt: string | null;
  createdAt: string;
  revokedAt: string | null;
  lastSeenAt: string | null;
  frpc?: TunnelFrpc;
  /**
   * Wave 1b（TCP 隧道）契约字段：公网入口地址与 frps 动态端口。
   * 后端未就绪时缺省——前端不拼假地址，按「待后端提供」呈现。
   */
  publicUrl?: string | null;
  remotePort?: number | null;
};

export type TunnelsPageType = {
  total: number;
  page: number;
  pageSize: number;
  items: Tunnel[];
};

export type TunnelsOptions = {
  siteDomain: string;
  labelPattern: string;
  maxLabelLength: number;
  reservedLabels: string[];
  modes: TunnelMode[];
  protocols: TunnelProtocol[];
  pathModes: TunnelPathMode[];
  /** 带宽分配模式（fixed / elastic）；前端按此渲染，不硬编码两种模式都可用。 */
  bandwidthModes: TunnelBandwidthMode[];
  defaultBandwidthKbps: number;
  minBandwidthKbps: number;
  maxBandwidthKbps: number;
  /** 弹性模式默认权重与权重上限（1–maxBandwidthWeight）。 */
  defaultBandwidthWeight: number;
  maxBandwidthWeight: number;
  accountBandwidthKbps: number;
  turnBandwidthKbps: number;
  /** 已固定预留（＝fixedAllocatedKbps，保留字段）。 */
  allocatedKbps: number;
  /** 已固定预留的带宽（弹性隧道不占额度）。 */
  fixedAllocatedKbps: number;
  /** 弹性共享池＝总额度 − TURN 预留 − 固定预留（最小 0）。 */
  elasticPoolKbps: number;
  /** 当前生效弹性隧道的权重之和。 */
  elasticWeightTotal: number;
  /** 剩余可固定预留（＝elasticPoolKbps）。 */
  availableKbps: number;
  maxHeaders: number;
  maxHeaderValueBytes: number;
  defaultTarget: { host: string; port: number };
  frps: TunnelFrps;
  username: string;
  /** label 后自动追加的账号后缀（如 `-hiveowner`）：公网地址＝label ＋ 后缀 ＋ "." ＋ 站点根域。 */
  labelSuffix: string;
  /** fqdn 预览示例（已含账号后缀）。 */
  example: string;
  /**
   * Wave 1b 契约（后端并行开发）：隧道可用协议与 frps 动态端口段。
   * 字段暂缺时前端只提供 HTTP 隧道，不假装 TCP 可用。
   */
  tunnelProtocols?: TunnelProtocol[] | null;
  tcpPortRange?: { min: number; max: number } | null;
};

export type TunnelBandwidth = {
  limitKbps: number;
  /** 已固定预留（＝fixedKbps，保留字段）。 */
  allocatedKbps: number;
  /** 已固定预留的带宽（弹性隧道不占额度）。 */
  fixedKbps: number;
  /** 弹性共享池＝总额度 − TURN 预留 − 固定预留（最小 0）。 */
  elasticPoolKbps: number;
  /** 当前生效弹性隧道的权重之和。 */
  elasticWeightTotal: number;
  turnKbps: number;
  /** 剩余可固定预留（＝elasticPoolKbps）。 */
  availableKbps: number;
};

export type CreateTunnelInput = {
  mode: TunnelMode;
  label: string;
  protocol?: TunnelProtocol;
  targetUrl?: string;
  upstreamPathMode?: TunnelPathMode;
  targetHost?: string;
  targetPort?: number;
  headers?: Record<string, string>;
  /** 带宽分配模式（省略＝fixed）。 */
  bandwidthMode?: TunnelBandwidthMode;
  /** 固定预留带宽（fixed 专用；elastic 必须省略或为 0）。 */
  bandwidthKbps?: number;
  /** 弹性权重（elastic 专用，默认 1；fixed 只能省略或为 1）。 */
  bandwidthWeight?: number;
  /** 省略/null＝永不过期；过去时间服务端拒绝 */
  expiresAt?: string | null;
};

export type UpdateTunnelInput = {
  protocol?: TunnelProtocol;
  targetUrl?: string;
  upstreamPathMode?: TunnelPathMode;
  targetHost?: string;
  targetPort?: number;
  /** 整体替换（{} 清空；省略不改） */
  headers?: Record<string, string>;
  /** 模式切换可只改模式（转固定未给带宽＝默认值；转弹性固定值清零）。 */
  bandwidthMode?: TunnelBandwidthMode;
  bandwidthKbps?: number;
  bandwidthWeight?: number;
  /** null＝永不过期；字段省略＝保持不变 */
  expiresAt?: string | null;
};

export type UpdateTunnelResponse = {
  tunnel: Tunnel;
  /** 隧道配置已变，需重启 frpc 才在数据面生效。 */
  clientRestartRequired?: boolean;
};

/** 受控回显的隧道凭据（每次成功查看都写审计；响应禁止缓存）。 */
export type TunnelCredentialsResponse = {
  /** 隧道令牌明文 */
  token: string;
  /** 可直接粘贴的 frpc 配置（含令牌） */
  frpcToml: string;
};

export type CreateTunnelResponse = {
  tunnel: Tunnel;
  /** 一次性隧道令牌（仅 tunnel 模式、仅本次响应） */
  token?: string;
  /** 可粘贴的 frpc 配置（含令牌，只显示一次） */
  frpcToml?: string;
};

export type RotateTunnelTokenResponse = {
  tunnel: Tunnel;
  token: string;
  frpcToml: string;
};

export type RevokeTunnelResponse = {
  ok: true;
  revoked: boolean;
  tunnel: Tunnel;
};

// —— 公共 TURN 自助凭证（change feat-hive-turn-selfservice）——

export type WebrtcIceServer = {
  urls: string[];
  username?: string;
  credential?: string;
};

export type WebrtcIceResponse = {
  iceServers: WebrtcIceServer[];
  /** 兼容字段：long 模式下为距 2100 的秒数，UI 不再当倒计时展示 */
  ttl: number;
  /** 绝对到期时间（long 模式为 2100-01-01） */
  expiresAt: string;
  /** long＝产品默认的长期凭证；ttl＝显式配置的短 TTL 兼容模式 */
  mode?: "long" | "ttl";
  /** 带宽快照：带宽是 TURN 的唯一限制（不限签发次数/并发凭据数） */
  quota: {
    /** TURN 带宽预留（kbps） */
    bandwidthKbps: number;
    /** 账号带宽总额度（kbps）；隧道与 TURN 共用 */
    accountBandwidthKbps: number;
    /** 已分配给生效隧道的带宽（kbps） */
    allocatedKbps: number;
    /** 剩余可分配带宽（kbps） */
    availableKbps: number;
    /** 当前未吊销的有效凭据数 */
    activeCredentials: number;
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

// —— 工作邮箱（change feat-hive-mail-service）——

export type MailboxStatus = "pending" | "active" | "suspended" | "deleted";
/** 邮箱归属收敛为 account（关联标准账号，含 AI 员工账号）。 */
export type MailboxOwnerType = "account";

export type MailboxClientSettings = {
  imapHost: string;
  imapPort: number;
  imapSecure: boolean;
  smtpHost: string;
  smtpPort: number;
  smtpSecure: boolean;
  submissionPort: number;
  /** 登录名＝完整邮箱地址 */
  username: string;
};

export type MailboxAlias = {
  id: string;
  address: string;
  status: string;
  createdAt: string;
};

export type Mailbox = {
  id: string;
  address: string;
  localPart: string;
  domain: string;
  ownerType: MailboxOwnerType;
  ownerAccountId: string | null;
  ownerUsername: string | null;
  ownerDisplayName: string | null;
  displayName: string;
  status: MailboxStatus;
  quotaBytes: number;
  usedBytes: number;
  passwordSetAt: string | null;
  createdAt: string;
  webmailUrl?: string;
  aliases?: MailboxAlias[];
  client?: MailboxClientSettings;
};

export type MailboxesPage = {
  total: number;
  page: number;
  pageSize: number;
  items: Mailbox[];
};

export type MailHealth = {
  enabled: boolean;
  engineOk: boolean;
  engineError?: string;
  mxHost?: string;
  mxError?: string;
  spfOk: boolean;
  dmarcOk: boolean;
  relayHost?: string;
  relayConfigured: boolean;
  relayOk: boolean;
  relayError?: string;
  pendingJobs: number;
  failedJobs: number;
  dailySendLimit?: number;
  /** 当前进程已分配内存（字节；旧服务端可能不下发）。 */
  memoryAllocBytes?: number;
  /** 进程实际使用内存（字节；旧服务端可能不下发）。 */
  memoryUsedBytes?: number;
  /** 进程从系统取得的内存（字节；旧服务端可能不下发）。 */
  memorySysBytes?: number;
  /** cgroup/主机内存上限（字节；旧服务端可能不下发）。 */
  memoryLimitBytes?: number;
  /** 服务端判定内存接近上限时为 true。 */
  memoryWarning?: boolean;
};

// —— Dive 远程配置（账号共享/设备私有配置档 + 设备绑定）——

export type DiveProfileConfig = {
  provider?: string;
  decider?: string;
  live_provider?: string;
  stt?: string;
  grounder?: string;
  base_urls?: Record<string, string>;
  /** 服务端返回掩码；编辑提交时掩码/省略＝不改，null 或空串＝删除，新值＝覆盖。 */
  api_keys?: Record<string, string | null>;
  settings?: Record<string, unknown>;
  [key: string]: unknown;
};

export type DiveProfile = {
  id: string;
  name: string;
  description: string;
  scope: "shared" | "device";
  deviceId: string | null;
  version: number;
  config: DiveProfileConfig;
  createdAt: string;
  updatedAt: string;
};

export type DiveDevice = {
  deviceId: string;
  name: string;
  platform: string;
  appVersion: string;
  online: boolean;
  activeProfileId: string | null;
  lastSeenAt: string | null;
  createdAt: string;
  updatedAt: string;
};

export type DiveCreateProfileInput = {
  name: string;
  description?: string;
  config: DiveProfileConfig;
};

export type DiveUpdateProfileInput = {
  name?: string;
  description?: string;
  config?: DiveProfileConfig;
};

export type DiveCopyProfileInput = {
  deviceId: string;
  name?: string;
};

// —— 模型管理（app 无关，Keel v2 归一模型文档 + 设备同步）——

export type ModelsProviderWire = {
  type: string;
  baseUrl?: string;
  headers?: Record<string, string>;
  job?: string;
};

export type ModelsProvider = {
  id: string;
  name?: string;
  access: { type: "api-key" | "none"; env?: string; ref?: string };
  wire: Record<string, ModelsProviderWire>;
  capabilities?: Record<string, unknown>;
  [key: string]: unknown;
};

export type ModelsModel = {
  id: string;
  providerId: string;
  kind: string;
  name?: string;
  capabilities: Record<string, unknown>;
  [key: string]: unknown;
};

export type ModelsProfileConfig = {
  schemaVersion?: number;
  providers?: ModelsProvider[];
  models?: ModelsModel[];
  routes?: Record<string, string>;
  /** 服务端返回掩码；编辑提交时掩码/省略＝不改，null＝清空，新值＝覆盖。 */
  credentials?: Record<string, string | null>;
  [key: string]: unknown;
};

export type ModelsProfile = {
  id: string;
  name: string;
  description: string;
  scope: "shared" | "device";
  deviceId: string | null;
  version: number;
  config: ModelsProfileConfig;
  createdAt: string;
  updatedAt: string;
};

export type ModelsDevice = {
  deviceId: string;
  name: string;
  platform: string;
  appVersion: string;
  online: boolean;
  activeProfileId: string | null;
  lastSeenAt: string | null;
  createdAt: string;
  updatedAt: string;
};

export type ModelsCreateProfileInput = {
  name: string;
  description?: string;
  config: ModelsProfileConfig;
};

export type ModelsUpdateProfileInput = {
  name?: string;
  description?: string;
  config?: ModelsProfileConfig;
};

export type ModelsCopyProfileInput = {
  deviceId: string;
  name?: string;
};

// —— Token API（授权码 / 配置模板 / 设备席位）——

export type TokenAPITemplateParam = {
  key: string;
  label: string;
  description?: string;
  secret: boolean;
  placeholder?: string;
};

export type TokenAPITemplateParamInput = {
  key: string;
  label?: string;
  description?: string;
  placeholder?: string;
  secret?: boolean;
};

export type TokenAPITemplate = {
  id: string;
  accountId: string;
  name: string;
  description: string;
  body: string;
  params: TokenAPITemplateParam[];
  version: number;
  usedBy: number;
  createdAt: string;
  updatedAt: string;
};

export type TokenAPICreateTemplateInput = {
  name: string;
  description?: string;
  body: string;
  params?: TokenAPITemplateParamInput[];
};

export type TokenAPIUpdateTemplateInput = {
  name?: string;
  description?: string;
  body?: string;
  params?: TokenAPITemplateParamInput[];
};

export type TokenAPITemplateRef = {
  id: string;
  name: string;
  version: number;
};

export type TokenAPIDevice = {
  deviceId: string;
  name: string;
  platform: string;
  appVersion: string;
  online: boolean;
  self?: boolean;
  lastSeenAt: string | null;
  createdAt: string;
  updatedAt: string;
};

export type TokenAPICodeStatus = "active" | "revoked";

/** Token API 授权主体：guest＝访客授权码（TK 码） / member＝企业成员账号（账号密码登录）。 */
export type TokenAPICodeKind = "guest" | "member";

/** 成员主体摘要（kind=member 时有值，否则 null）。 */
export type TokenAPIMemberRef = {
  accountId: string;
  username: string;
  displayName: string;
};

export type TokenAPICode = {
  id: string;
  accountId: string;
  kind: TokenAPICodeKind;
  member: TokenAPIMemberRef | null;
  name: string;
  codeMasked: string;
  status: TokenAPICodeStatus;
  maxDevices: number;
  deviceCount: number;
  onlineCount: number;
  template: TokenAPITemplateRef | null;
  params: Record<string, string>;
  appliedAt: string | null;
  revokedAt: string | null;
  createdAt: string;
  updatedAt: string;
  devices?: TokenAPIDevice[];
};

export type TokenAPICreateCodeInput = {
  name: string;
  maxDevices?: number;
};

export type TokenAPIUpdateCodeInput = {
  name?: string;
  maxDevices?: number;
};

export type TokenAPICodeCreateResult = {
  code: TokenAPICode;
  plaintext: string;
};

export type TokenAPICreateMemberInput = {
  username: string;
  name?: string;
  maxDevices?: number;
};

export type TokenAPIUpdateMemberInput = {
  name?: string;
  maxDevices?: number;
};

export type TokenAPIApplyItem = {
  codeId: string;
  params: Record<string, string>;
};

export type TokenAPITemplateApplyInput = {
  items: TokenAPIApplyItem[];
};

export type TokenAPITemplateApplyResult = {
  count: number;
  items: TokenAPICode[];
};

// —— 应用目录 / 用户端（hive-account-domains；后端切片提供，契约先行）——
export type AppState = "internal_only" | "beta" | "public_on" | "public_off";

export type AppCategory = "product" | "integration" | "module" | "access";

export type MyApp = {
  key: string;
  name: string;
  category?: string;
  state: AppState;
  entryUrl?: string | null;
  description?: string | null;
};

/** 用户端订单状态（对齐服务端 meOrderDTO.status）。 */
export type MeOrderStatus = "queued" | "pending" | "credited" | "cancelled" | "expired";

/** `GET /api/me/orders` 的行（对齐服务端 meOrderDTO；只含当前登录用户自己的订单）。 */
export type MeOrder = {
  id: string;
  productId: string;
  productName: string;
  productCategory: string;
  creditsCents: number;
  priceCents: number;
  requestedCents?: number;
  payableCents?: number;
  tailCents?: number;
  status: MeOrderStatus;
  activatedAt?: string;
  recycleAt?: string;
  expiresAt?: string;
  createdAt: string;
  cancelledAt?: string;
  closedReason?: string;
  creditedAt?: string;
  checkoutUrl?: string;
  canCancel: boolean;
  canPay: boolean;
};

export type MyOrderList = {
  items: MeOrder[];
  total: number;
  limit: number;
  offset: number;
};

/** 管理端应用目录条目（GET /api/admin/apps；字段对齐服务端 adminAppDTO）。 */
export type AdminApp = {
  key: string;
  name: string;
  description?: string | null;
  category: AppCategory;
  entryRoute?: string | null;
  state: AppState;
  visibleRealms?: string[];
  defaultTemplateId?: string | null;
  allowedCapabilities?: string[];
  betaSubjectCount?: number;
  authorizationCount?: number;
  updatedAt?: string;
};

export type AppBetaSubjectType = "account" | "org";

export type AppBetaSubject = {
  appKey: string;
  subjectType: AppBetaSubjectType;
  subjectId: string;
  username?: string | null;
  displayName?: string | null;
  orgName?: string | null;
  createdAt?: string | null;
};

export type AppAuthorization = {
  id: string;
  appKey: string;
  subjectType: AppBetaSubjectType;
  accountId?: string | null;
  orgId?: string | null;
  status: string;
  source: string;
  templateId?: string | null;
  grantedBy?: string | null;
  createdAt?: string | null;
  revokedAt?: string | null;
};


// —— 应用中心（center.fde2e.com）管理面（change feat-hive-center-management）——

export type CenterPublishState = "none" | "unpublished" | "published" | "stale";

export type CenterAppCategory = "hub" | "automation" | "browser" | "desktop" | "dev-tools" | "voice";
export type CenterAppKind = "app" | "plugin" | "tool" | "extension";

export type CenterLocalApp = {
  key: string;
  name: string;
  summary: string;
  description: string;
  category: CenterAppCategory;
  kind: CenterAppKind;
  publisherId: string;
  keywords: string[];
  updatedBy: string;
  updatedAt: string;
  publishedAt?: string | null;
};

export type CenterApp = {
  key: string;
  name: string;
  summary: string;
  description: string;
  category: string;
  kind: string;
  publisherId: string;
  keywords: string[];
  inCenter: boolean;
  inIconLibrary: boolean;
  iconOwnedByCi: boolean;
  latestVersion: string;
  availability: string;
  iconSha256: string;
  iconMasterSha256: string;
  iconSizes: number[];
  hasLocal: boolean;
  localUpdatedAt?: string | null;
  localUpdatedBy: string;
  localPublishedAt?: string | null;
  publishState: CenterPublishState;
  local?: CenterLocalApp;
};

export type CenterAppsResponse = {
  items: CenterApp[];
  degraded: string[];
  centerOrigin: string;
  publishConfigured: boolean;
  revision: string;
  generatedAt: string;
};

export type CenterIcon = {
  key: string;
  name: string;
  sha256: string;
  masterSha256: string;
  sizes: number[];
  inCenter: boolean;
  iconOwnedByCi: boolean;
  hasLocal: boolean;
  localSha256: string;
  localMasterSha256: string;
  width: number;
  height: number;
  localUpdatedAt?: string | null;
  localPublishedAt?: string | null;
  localUpdatedBy: string;
  publishState: CenterPublishState;
  previewUrl: string;
};

export type CenterIconsResponse = {
  items: CenterIcon[];
  degraded: string[];
  centerOrigin: string;
  publishConfigured: boolean;
};

export type CenterAppPublicInput = {
  name: string;
  summary: string;
  description: string;
  category: CenterAppCategory;
  kind?: CenterAppKind;
  publisherId?: string;
  keywords?: string[];
};

export type CenterPublishResult = {
  ok: true;
  key: string;
  publishPath: string;
  bytes: number;
  publishedAt: string;
};

export type OrgRole = "owner" | "admin" | "member";
export type OrgStatus = "active" | "suspended" | "dissolved";

export type OrgSummary = {
  id: string;
  name: string;
  slug?: string | null;
  role: OrgRole;
  status: OrgStatus;
  seatLimit: number | null;
  seatsUsed: number;
  memberCount?: number;
  appCount?: number;
};

/** 组织创建申请（用户提交 → Hive 管理员审核）。 */
export type OrgCreationRequest = {
  id: string;
  name: string;
  note?: string | null;
  status: "pending" | "approved" | "rejected" | "withdrawn";
  rejectReason?: string | null;
  orgId?: string | null;
  createdAt: string;
  reviewedAt?: string | null;
  requesterAccountId?: string;
  requesterName?: string;
  requesterUsername?: string;
  requesterEmail?: string | null;
  reviewedBy?: string | null;
  reviewedByUsername?: string | null;
};

export type OrgMember = {
  accountId: string;
  username: string | null;
  displayName: string;
  role: OrgRole;
  status: "active" | "suspended";
  joinedAt: string | null;
};

export type OrgInvitation = {
  id: string;
  target?: string | null;
  role: OrgRole;
  status: "active" | "expired" | "revoked" | "used";
  expiresAt?: string | null;
  createdAt?: string | null;
};

export type OrgAppGrant = {
  key: string;
  name: string;
  state: AppState;
  grantedAt?: string | null;
};

/** 管理端组织摘要（含所有者与计数）。 */
export type AdminOrgSummary = {
  id: string;
  name: string;
  slug: string | null;
  status: OrgStatus;
  ownerAccountId: string;
  ownerUsername: string;
  ownerDisplayName: string;
  seatLimit: number | null;
  seatsUsed: number;
  memberCount?: number;
  appCount?: number;
  createdAt?: string;
};

export type OrgCapabilityGrant = {
  slug: string;
  name: string;
  source: string;
  templateId?: string | null;
  appKey?: string | null;
  grantedAt?: string | null;
};

export type AdminOrgDetail = {
  org: AdminOrgSummary;
  members: OrgMember[];
  invitations: OrgInvitation[];
  grants: OrgCapabilityGrant[];
  authorizations: AppAuthorization[];
};

export type AdminOrgMemberAddResponse = {
  ok: boolean;
  account?: Account;
  initialPassword?: string;
  generated?: boolean;
  member?: OrgMember;
};

export type AdminOrgInvitationCreateResponse = {
  invitation: OrgInvitation;
  code?: string;
};

/** 权限模板套用（dryRun 预览 / confirmed 写入）通用结果。 */
export type TemplateApplyResultItem = {
  targetType: "account" | "org";
  targetId: string;
  added: string[];
  removed: string[];
  unchanged: string[];
  skipped?: string[];
  previewHash?: string;
  applied?: boolean;
  error?: string;
};

export type TemplateApplyResponse = {
  templateId: string;
  mode: "replace" | "append";
  results: TemplateApplyResultItem[];
  applied: number;
  preview: boolean;
};

export type CustomerOrg = {
  id: string;
  name: string;
  status: OrgStatus;
  role: OrgRole;
  memberStatus: string;
  isOwner: boolean;
};

export type CustomerDetail = {
  customer: CustomerSummary;
  orgs: CustomerOrg[];
  directCapabilities: string[];
  effectiveCapabilities: string[];
  appAuthorizations: AppAuthorization[];
  contactPhone?: string | null;
  contactEmail?: string | null;
  contactName?: string | null;
};

export type ConvertLeadInput = {
  submissionId: string;
  username?: string;
  displayName?: string;
  password?: string;
  linkedAccountId?: string;
};

export type ConvertLeadResponse = {
  submissionId: string;
  accountId: string;
  created: boolean;
  alreadyLinked: boolean;
  createdVia?: string;
  initialPassword?: string | null;
};

export type CustomerSummary = {
  id: string;
  username: string | null;
  displayName: string;
  banned: boolean;
  kind?: "personal" | "enterprise";
  orgCount?: number;
  createdAt?: string;
};

export type CustomersPage = {
  total: number;
  page: number;
  pageSize: number;
  items: CustomerSummary[];
};

export type PermissionTemplate = {
  id: string;
  name: string;
  description?: string | null;
  scope: "internal" | "external" | "both";
  slugs: string[];
  builtin: boolean;
};

export type PermissionTemplateInput = {
  name: string;
  description?: string;
  scope: PermissionTemplate["scope"];
  slugs: string[];
};

export type PermissionTemplateApplyMode = "replace" | "append";

export type PermissionTemplateApplyInput = {
  dryRun?: boolean;
  mode?: PermissionTemplateApplyMode;
  accountIds?: string[];
  orgId?: string;
  confirmed?: boolean;
  previewHash?: string;
};

export type PermissionTemplateBatchApplyInput = {
  dryRun?: boolean;
  mode?: PermissionTemplateApplyMode;
  accountIds?: string[];
  orgIds?: string[];
  confirmed?: boolean;
  previewHash?: string;
};

export type PermissionTemplateApplyItem = {
  targetType: "account" | "org";
  targetId: string;
  added: string[];
  removed: string[];
  unchanged: string[];
  skipped?: string[];
  previewHash?: string;
  applied?: boolean;
  error?: string;
};

export type PermissionTemplateApplyResult = {
  templateId: string;
  mode: string;
  results: PermissionTemplateApplyItem[];
  applied: number;
  preview: boolean;
};

export type CapabilityCatalogEntry = {
  slug: string;
  name: string;
  group: string;
  risk: "read" | "write" | "danger";
  description: string;
};

export type CapabilityCatalog = {
  groups: Array<{ id: string; name: string }>;
  items: CapabilityCatalogEntry[];
};

// —— 端点 ——

export type RegisterOpenInput = { username: string; password: string; displayName?: string };
export type RegisterInviteRegistrationInput = RegisterOpenInput & { inviteCode: string };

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

  registerInviteRegistration: (input: RegisterInviteRegistrationInput) =>
    apiFetch<AuthResult>("/api/auth/register/invite", { method: "POST", body: JSON.stringify(input) }),

  login: (input: { identifier: string; password: string }) =>
    apiFetch<AuthResult>("/api/auth/login", { method: "POST", body: JSON.stringify(input) }),

  /** 已挂载的 accounts 账户列表（读 hive_accounts Cookie；无挂载返回空数组）。 */
  myAccounts: () => apiFetch<{ items: AuthAccountSummary[] }>("/api/auth/accounts"),

  /** 切换当前活跃账户（仅可切到已挂载的有效账户）。 */
  switchAccount: (accountId: string) =>
    apiFetch<{ ok: true }>("/api/auth/switch", {
      method: "POST",
      body: JSON.stringify({ accountId }),
    }),

  /** 用户显式「允许」后签发一次性 sso_code（accounts 会话；403=当前账号不能进入 Hive 管理端）。 */
  ssoConsent: (redirectTo: string) =>
    apiFetch<{ ssoCode: string }>("/api/auth/sso/consent", {
      method: "POST",
      body: JSON.stringify({ redirectTo }),
    }),

  /** 用户「取消」授权：写拒绝审计，不签发 sso_code。 */
  ssoConsentDeny: (redirectTo: string) =>
    apiFetch<{ ok: true }>("/api/auth/sso/consent/deny", {
      method: "POST",
      body: JSON.stringify({ redirectTo }),
    }),

  /** 用一次性 sso_code 换取 hive host-only 管理会话（匿名白名单、no-store）。 */
  ssoExchange: (code: string) =>
    apiFetch<AuthResult>("/api/auth/sso/exchange", {
      method: "POST",
      body: JSON.stringify({ code }),
    }),

  /** URL 令牌登录校验：X-Hive-Token 头由 apiFetch 自动注入（匿名、no-store，不建会话/不发 Cookie）。 */
  tokenValidate: () => apiFetch<TokenValidateResult>("/api/auth/token/validate"),

  // —— AI 员工挂靠（管理面 + 受托人自助）——
  adminAgentAttachments: (params: {
    page?: number;
    pageSize?: number;
    agentAccountId?: string;
    mentorAccountId?: string;
  } = {}) => {
    const search = new URLSearchParams();
    if (params.page !== undefined) search.set("page", String(params.page));
    if (params.pageSize !== undefined) search.set("pageSize", String(params.pageSize));
    if (params.agentAccountId) search.set("agentAccountId", params.agentAccountId);
    if (params.mentorAccountId) search.set("mentorAccountId", params.mentorAccountId);
    const qs = search.toString();
    return apiFetch<AgentAttachmentsPage>(`/api/admin/agent-attachments${qs ? `?${qs}` : ""}`);
  },

  createAgentAttachment: (input: AgentAttachmentCreateInput) =>
    apiFetch<{ attachment: AgentAttachment }>("/api/admin/agent-attachments", {
      method: "POST",
      body: JSON.stringify(input),
    }),

  revokeAgentAttachment: (id: string) =>
    apiFetch<{ ok: true; revoked: boolean }>(
      `/api/admin/agent-attachments/${encodeURIComponent(id)}`,
      { method: "DELETE" },
    ),

  issueAgentAttachmentToken: (id: string, input: AgentAttachmentTokenIssueInput = {}) =>
    apiFetch<AgentAttachmentTokenIssueResponse>(
      `/api/admin/agent-attachments/${encodeURIComponent(id)}/token`,
      { method: "POST", body: JSON.stringify(input) },
    ),

  rotateAgentAttachmentToken: (id: string, input: AgentAttachmentTokenIssueInput = {}) =>
    apiFetch<AgentAttachmentTokenIssueResponse>(
      `/api/admin/agent-attachments/${encodeURIComponent(id)}/token/rotate`,
      { method: "POST", body: JSON.stringify(input) },
    ),

  revokeAgentAttachmentToken: (id: string) =>
    apiFetch<{ ok: true; revoked: boolean }>(
      `/api/admin/agent-attachments/${encodeURIComponent(id)}/token`,
      { method: "DELETE" },
    ),

  /** GET /api/agent-quick-access：仅 internal 浏览器会话（返回可推导令牌明文，no-store）。 */
  agentQuickAccess: () => apiFetch<AgentQuickAccessResponse>("/api/agent-quick-access"),

  myAgentAttachments: (params: { page?: number; pageSize?: number } = {}) => {
    const search = new URLSearchParams();
    if (params.page !== undefined) search.set("page", String(params.page));
    if (params.pageSize !== undefined) search.set("pageSize", String(params.pageSize));
    const qs = search.toString();
    return apiFetch<AgentAttachmentsPage>(`/api/agent-attachments${qs ? `?${qs}` : ""}`);
  },

  selfIssueAgentAttachmentToken: (id: string, input: AgentAttachmentTokenIssueInput = {}) =>
    apiFetch<AgentAttachmentTokenIssueResponse>(
      `/api/agent-attachments/${encodeURIComponent(id)}/token`,
      { method: "POST", body: JSON.stringify(input) },
    ),

  selfRotateAgentAttachmentToken: (id: string, input: AgentAttachmentTokenIssueInput = {}) =>
    apiFetch<AgentAttachmentTokenIssueResponse>(
      `/api/agent-attachments/${encodeURIComponent(id)}/token/rotate`,
      { method: "POST", body: JSON.stringify(input) },
    ),

  selfRevokeAgentAttachmentToken: (id: string) =>
    apiFetch<{ ok: true; revoked: boolean }>(
      `/api/agent-attachments/${encodeURIComponent(id)}/token`,
      { method: "DELETE" },
    ),

  selfRevokeAgentAttachment: (id: string) =>
    apiFetch<{ ok: true; revoked: boolean }>(
      `/api/agent-attachments/${encodeURIComponent(id)}`,
      { method: "DELETE" },
    ),

  emailCodeStart: (email: string) =>
    apiFetch<{ ok: true; expiresInSeconds: number }>("/api/auth/email/start", {
      method: "POST",
      body: JSON.stringify({ email }),
    }),

  emailCodeVerify: (input: { email: string; code: string }) =>
    apiFetch<AuthResult>("/api/auth/email/verify", { method: "POST", body: JSON.stringify(input) }),

  passwordEmailStart: (email: string) =>
    apiFetch<{ ok: true; expiresInSeconds: number }>("/api/auth/password/email/start", {
      method: "POST",
      body: JSON.stringify({ email }),
    }),

  passwordEmailVerify: (input: { email: string; code: string; newPassword: string }) =>
    apiFetch<{ ok: true }>("/api/auth/password/email/verify", {
      method: "POST",
      body: JSON.stringify(input),
    }),

  /** 用户端：我的应用（只返回当前账号可用的应用）。 */
  myApps: () => apiFetch<{ items: MyApp[] }>("/api/me/apps"),

  /** 用户端：我的订单（只读本人订单，按创建时间倒序；limit 默认 20、最大 50）。 */
  myOrders: (query: { limit?: number; offset?: number } = {}) => {
    const params = new URLSearchParams();
    if (query.limit !== undefined) params.set("limit", String(query.limit));
    if (query.offset !== undefined) params.set("offset", String(query.offset));
    const search = params.toString();
    return apiFetch<MyOrderList>(`/api/me/orders${search ? `?${search}` : ""}`);
  },

  /** 用户端：取消本人的支付中订单（queued/pending）；成功返回取消后的订单投影。 */
  cancelMyOrder: (id: string) =>
    apiFetch<{ order: MeOrder }>(`/api/me/orders/${encodeURIComponent(id)}/cancel`, {
      method: "POST",
    }),

  /** 用户端：我所属的组织。 */
  myOrgs: () => apiFetch<{ items: OrgSummary[] }>("/api/me/orgs"),

  /** 用户端：我的组织创建申请（待审核/已拒绝等）。 */
  myOrgCreationRequests: () =>
    apiFetch<{ items: OrgCreationRequest[] }>("/api/me/org-creation-requests"),

  /** 用户端：提交创建组织申请（不直接建组织，等待 Hive 管理员审核）。 */
  createOrgCreationRequest: (input: { name: string; note?: string }) =>
    apiFetch<OrgCreationRequest | { request: OrgCreationRequest }>("/api/me/org-creation-requests", {
      method: "POST",
      body: JSON.stringify(input),
    }),

  /** 用户端：撤销自己的待审核创建申请。 */
  withdrawOrgCreationRequest: (id: string) =>
    apiFetch<{ ok: true }>(`/api/me/org-creation-requests/${encodeURIComponent(id)}/withdraw`, {
      method: "POST",
      body: JSON.stringify({}),
    }),

  orgMembers: (orgId: string) =>
    apiFetch<{ items: OrgMember[] }>(`/api/me/orgs/${encodeURIComponent(orgId)}/members`),

  setOrgMemberRole: (orgId: string, accountId: string, role: OrgRole) =>
    apiFetch<{ ok: true }>(
      `/api/me/orgs/${encodeURIComponent(orgId)}/members/${encodeURIComponent(accountId)}/role`,
      { method: "POST", body: JSON.stringify({ role }) },
    ),

  removeOrgMember: (orgId: string, accountId: string) =>
    apiFetch<{ ok: true }>(
      `/api/me/orgs/${encodeURIComponent(orgId)}/members/${encodeURIComponent(accountId)}`,
      { method: "DELETE" },
    ),

  orgInvitations: (orgId: string) =>
    apiFetch<{ items: OrgInvitation[] }>(`/api/me/orgs/${encodeURIComponent(orgId)}/invitations`),

  createOrgInvitation: (
    orgId: string,
    input: {
      target?: string;
      role?: OrgRole;
      expiresAt?: string;
      maxUses?: number;
      templateId?: string;
    },
  ) =>
    apiFetch<{ invitation: OrgInvitation; code?: string }>(
      `/api/me/orgs/${encodeURIComponent(orgId)}/invitations`,
      { method: "POST", body: JSON.stringify(input) },
    ),

  revokeOrgInvitation: (orgId: string, invitationId: string) =>
    apiFetch<{ ok: true }>(
      `/api/me/orgs/${encodeURIComponent(orgId)}/invitations/${encodeURIComponent(invitationId)}/revoke`,
      { method: "POST", body: JSON.stringify({}) },
    ),

  /** 用户端：接受组织邀请码（核销后成为组织成员）。 */
  acceptOrgInvitation: (code: string) =>
    apiFetch<{
      ok: boolean;
      orgId: string;
      role: OrgRole;
      memberStatus: "active";
      idempotent?: boolean;
    }>("/api/me/org-invitations/accept", {
      method: "POST",
      body: JSON.stringify({ code }),
    }),

  orgApps: (orgId: string) =>
    apiFetch<{ items: OrgAppGrant[] }>(`/api/me/orgs/${encodeURIComponent(orgId)}/apps`),

  grantOrgApp: (orgId: string, key: string) =>
    apiFetch<{ ok: true }>(
      `/api/me/orgs/${encodeURIComponent(orgId)}/apps/${encodeURIComponent(key)}`,
      { method: "POST", body: JSON.stringify({}) },
    ),

  revokeOrgApp: (orgId: string, key: string) =>
    apiFetch<{ ok: true }>(
      `/api/me/orgs/${encodeURIComponent(orgId)}/apps/${encodeURIComponent(key)}`,
      { method: "DELETE" },
    ),

  renameOrg: (orgId: string, name: string) =>
    apiFetch<{ ok: true }>(`/api/me/orgs/${encodeURIComponent(orgId)}`, {
      method: "PATCH",
      body: JSON.stringify({ name }),
    }),

  transferOrgOwner: (orgId: string, accountId: string) =>
    apiFetch<{ ok: true }>(`/api/me/orgs/${encodeURIComponent(orgId)}/owner`, {
      method: "POST",
      body: JSON.stringify({ accountId }),
    }),

  leaveOrg: (orgId: string) =>
    apiFetch<{ ok: true }>(`/api/me/orgs/${encodeURIComponent(orgId)}/leave`, {
      method: "POST",
      body: JSON.stringify({}),
    }),

  dissolveOrg: (orgId: string, confirmName: string) =>
    apiFetch<{ ok: true }>(`/api/me/orgs/${encodeURIComponent(orgId)}`, {
      method: "DELETE",
      body: JSON.stringify({ confirmName }),
    }),

  adminCustomers: (params: { page: number; pageSize: number; search?: string }) =>
    apiFetch<CustomersPage>(`/api/admin/customers?${pageQuery(params)}`),

  adminCustomerGet: (id: string) =>
    apiFetch<CustomerDetail>(`/api/admin/customers/${encodeURIComponent(id)}`),

  adminCustomerConvertLead: (input: ConvertLeadInput) =>
    apiFetch<ConvertLeadResponse>("/api/admin/customers/convert-lead", {
      method: "POST",
      body: JSON.stringify(input),
    }),

  adminCustomerApplyTemplate: (
    id: string,
    input: { templateId: string; mode?: "replace" | "append"; dryRun?: boolean; confirmed?: boolean },
  ) =>
    apiFetch<TemplateApplyResponse>(`/api/admin/customers/${encodeURIComponent(id)}/template`, {
      method: "POST",
      body: JSON.stringify(input),
    }),

  adminPermissionTemplates: () =>
    apiFetch<{ items: PermissionTemplate[] }>("/api/admin/permission-templates"),

  adminCreatePermissionTemplate: (input: PermissionTemplateInput) =>
    apiFetch<{ template: PermissionTemplate }>("/api/admin/permission-templates", {
      method: "POST",
      body: JSON.stringify(input),
    }),

  adminUpdatePermissionTemplate: (id: string, input: PermissionTemplateInput) =>
    apiFetch<{ template: PermissionTemplate }>(
      `/api/admin/permission-templates/${encodeURIComponent(id)}`,
      { method: "PUT", body: JSON.stringify(input) },
    ),

  adminDeletePermissionTemplate: (id: string) =>
    apiFetch<{ ok: true }>(`/api/admin/permission-templates/${encodeURIComponent(id)}`, {
      method: "DELETE",
    }),

  adminApplyPermissionTemplate: (id: string, input: PermissionTemplateApplyInput) =>
    apiFetch<PermissionTemplateApplyResult>(
      `/api/admin/permission-templates/${encodeURIComponent(id)}/apply`,
      { method: "POST", body: JSON.stringify(input) },
    ),

  adminBatchApplyPermissionTemplate: (id: string, input: PermissionTemplateBatchApplyInput) =>
    apiFetch<PermissionTemplateApplyResult>(
      `/api/admin/permission-templates/${encodeURIComponent(id)}/batch-apply`,
      { method: "POST", body: JSON.stringify(input) },
    ),

  capabilitiesCatalog: () => apiFetch<CapabilityCatalog>("/api/capabilities/catalog"),

  adminApps: () => apiFetch<{ items: AdminApp[] }>("/api/admin/apps"),

  adminSetAppState: (key: string, state: AppState) =>
    apiFetch<{ app: AdminApp }>(`/api/admin/apps/${encodeURIComponent(key)}`, {
      method: "PATCH",
      body: JSON.stringify({ state }),
    }),

  adminAppBetaSubjects: (key: string) =>
    apiFetch<{ items: AppBetaSubject[] }>(
      `/api/admin/apps/${encodeURIComponent(key)}/beta-subjects`,
    ),

  adminAppBetaSubjectAdd: (
    key: string,
    input: { subjectType: AppBetaSubjectType; subjectId: string },
  ) =>
    apiFetch<{ ok: true }>(`/api/admin/apps/${encodeURIComponent(key)}/beta-subjects`, {
      method: "POST",
      body: JSON.stringify(input),
    }),

  adminAppBetaSubjectRemove: (key: string, subjectType: AppBetaSubjectType, subjectId: string) =>
    apiFetch<{ ok: true }>(
      `/api/admin/apps/${encodeURIComponent(key)}/beta-subjects/${encodeURIComponent(subjectType)}/${encodeURIComponent(subjectId)}`,
      { method: "DELETE" },
    ),

  adminAppAuthorizations: (key: string) =>
    apiFetch<{ items: AppAuthorization[] }>(
      `/api/admin/apps/${encodeURIComponent(key)}/authorizations`,
    ),

  adminAppAuthorizationGrant: (key: string, input: { accountId?: string; orgId?: string }) =>
    apiFetch<{ ok: true }>(`/api/admin/apps/${encodeURIComponent(key)}/authorizations`, {
      method: "POST",
      body: JSON.stringify(input),
    }),

  adminAppAuthorizationRevoke: (key: string, input: { accountId?: string; orgId?: string }) =>
    apiFetch<{ ok: true }>(`/api/admin/apps/${encodeURIComponent(key)}/authorizations`, {
      method: "DELETE",
      body: JSON.stringify(input),
    }),


  adminCenterApps: () => apiFetch<CenterAppsResponse>("/api/admin/center/apps"),

  adminCenterIcons: () => apiFetch<CenterIconsResponse>("/api/admin/center/icons"),

  adminCenterPutApp: (key: string, input: CenterAppPublicInput) =>
    apiFetch<{ ok: true; app: CenterLocalApp }>(
      `/api/admin/center/apps/${encodeURIComponent(key)}`,
      { method: "PUT", body: JSON.stringify(input) },
    ),

  adminCenterPublishApp: (key: string) =>
    apiFetch<CenterPublishResult>(
      `/api/admin/center/apps/${encodeURIComponent(key)}/publish`,
      { method: "POST" },
    ),

  adminCenterUploadIcon: (key: string, file: File, name?: string) => {
    const query = name ? `?name=${encodeURIComponent(name)}` : "";
    return apiFetch<{ ok: true; key: string; icon: CenterIcon }>(
      `/api/admin/center/icons/${encodeURIComponent(key)}${query}`,
      {
        method: "POST",
        headers: { "Content-Type": "image/png" },
        body: file,
      },
    );
  },

  adminCenterPublishIcon: (key: string) =>
    apiFetch<CenterPublishResult>(
      `/api/admin/center/icons/${encodeURIComponent(key)}/publish`,
      { method: "POST" },
    ),

  adminOrgs: (params: { page: number; pageSize: number; search?: string; status?: string }) => {
    const query = new URLSearchParams({ page: String(params.page), pageSize: String(params.pageSize) });
    if (params.search) query.set("search", params.search);
    if (params.status) query.set("status", params.status);
    return apiFetch<{ total: number; page: number; pageSize: number; items: AdminOrgSummary[] }>(
      `/api/admin/orgs?${query.toString()}`,
    );
  },

  // —— 管理端组织详情 / 成员 / 授权 / 邀请 / 应用授权（hive-account-domains P1-1/P1-10）——
  adminOrgGet: (id: string) =>
    apiFetch<AdminOrgDetail>(`/api/admin/orgs/${encodeURIComponent(id)}`),

  adminOrgUpdate: (
    id: string,
    input: {
      name?: string;
      slug?: string;
      seatLimit?: number;
      status?: "active" | "suspended";
      reason?: string;
    },
  ) =>
    apiFetch<AdminOrgSummary>(`/api/admin/orgs/${encodeURIComponent(id)}`, {
      method: "PATCH",
      body: JSON.stringify(input),
    }),

  adminOrgMemberAdd: (
    id: string,
    input: { username?: string; accountId?: string; role?: OrgRole; displayName?: string; password?: string; expiresAt?: string },
  ) =>
    apiFetch<AdminOrgMemberAddResponse>(`/api/admin/orgs/${encodeURIComponent(id)}/members`, {
      method: "POST",
      body: JSON.stringify(input),
    }),

  adminOrgMemberRole: (id: string, accountId: string, role: OrgRole) =>
    apiFetch<{ ok: true }>(
      `/api/admin/orgs/${encodeURIComponent(id)}/members/${encodeURIComponent(accountId)}/role`,
      { method: "POST", body: JSON.stringify({ role }) },
    ),

  adminOrgMemberRemove: (id: string, accountId: string) =>
    apiFetch<{ ok: true }>(
      `/api/admin/orgs/${encodeURIComponent(id)}/members/${encodeURIComponent(accountId)}`,
      { method: "DELETE" },
    ),

  adminOrgGrants: (id: string) =>
    apiFetch<{ items: OrgCapabilityGrant[] }>(`/api/admin/orgs/${encodeURIComponent(id)}/grants`),

  adminOrgGrantAdd: (id: string, input: { slug: string; expiresAt?: string }) =>
    apiFetch<{ ok: true }>(`/api/admin/orgs/${encodeURIComponent(id)}/grants`, {
      method: "POST",
      body: JSON.stringify(input),
    }),

  adminOrgGrantRemove: (id: string, slug: string) =>
    apiFetch<{ ok: true }>(
      `/api/admin/orgs/${encodeURIComponent(id)}/grants/${encodeURIComponent(slug)}`,
      { method: "DELETE" },
    ),

  adminOrgGrantApplyTemplate: (
    id: string,
    input: { templateId: string; mode?: "replace" | "append"; dryRun?: boolean; confirmed?: boolean; previewHash?: string },
  ) =>
    apiFetch<TemplateApplyResponse>(`/api/admin/orgs/${encodeURIComponent(id)}/grants/apply-template`, {
      method: "POST",
      body: JSON.stringify(input),
    }),

  adminOrgInvitations: (id: string) =>
    apiFetch<{ items: OrgInvitation[] }>(`/api/admin/orgs/${encodeURIComponent(id)}/invitations`),

  adminOrgInvitationCreate: (
    id: string,
    input: { target?: string; role?: "admin" | "member"; maxUses?: number; expiresAt?: string; templateId?: string },
  ) =>
    apiFetch<AdminOrgInvitationCreateResponse>(
      `/api/admin/orgs/${encodeURIComponent(id)}/invitations`,
      { method: "POST", body: JSON.stringify(input) },
    ),

  adminOrgInvitationRevoke: (id: string, invitationId: string) =>
    apiFetch<{ ok: true }>(
      `/api/admin/orgs/${encodeURIComponent(id)}/invitations/${encodeURIComponent(invitationId)}/revoke`,
      { method: "POST", body: JSON.stringify({}) },
    ),

  adminOrgAppAuthorizationGrant: (appKey: string, input: { orgId?: string; accountId?: string }) =>
    apiFetch<{ ok: true }>(`/api/admin/apps/${encodeURIComponent(appKey)}/authorizations`, {
      method: "POST",
      body: JSON.stringify(input),
    }),

  adminOrgAppAuthorizationRevoke: (appKey: string, input: { orgId?: string; accountId?: string }) =>
    apiFetch<{ ok: true }>(`/api/admin/apps/${encodeURIComponent(appKey)}/authorizations`, {
      method: "DELETE",
      body: JSON.stringify(input),
    }),

  /** 管理端：组织创建申请列表（待审核/已通过/已拒绝/全部）。 */
  adminOrgCreationRequests: (params: {
    status?: "pending" | "approved" | "rejected" | "withdrawn" | "all";
    page?: number;
    pageSize?: number;
    search?: string;
  }) => {
    const query = new URLSearchParams();
    if (params.status && params.status !== "all") query.set("status", params.status);
    query.set("page", String(params.page ?? 1));
    query.set("pageSize", String(params.pageSize ?? 100));
    if (params.search) query.set("search", params.search);
    return apiFetch<
      | { total?: number; page?: number; pageSize?: number; items: OrgCreationRequest[] }
      | OrgCreationRequest[]
    >(`/api/admin/org-creation-requests?${query.toString()}`);
  },

  /** 管理端：批准创建申请（同事务建组织，默认席位上限 5）。 */
  approveOrgCreationRequest: (id: string, input: { seatLimit?: number } = {}) =>
    apiFetch<OrgCreationRequest | { request: OrgCreationRequest; org?: OrgSummary }>(
      `/api/admin/org-creation-requests/${encodeURIComponent(id)}/approve`,
      { method: "POST", body: JSON.stringify(input) },
    ),

  /** 管理端：拒绝创建申请（原因必填，申请人可见）。 */
  rejectOrgCreationRequest: (id: string, input: { reason: string }) =>
    apiFetch<OrgCreationRequest | { request: OrgCreationRequest }>(
      `/api/admin/org-creation-requests/${encodeURIComponent(id)}/reject`,
      { method: "POST", body: JSON.stringify(input) },
    ),

  /** 管理端：直接创建组织（视为已审核，默认席位上限 5）。 */
  adminCreateOrg: (input: { name: string; ownerAccountId: string; seatLimit?: number }) =>
    apiFetch<OrgSummary>("/api/admin/orgs", { method: "POST", body: JSON.stringify(input) }),

  logout: () => apiFetch<{ ok: true }>("/api/auth/logout", { method: "POST" }),

  me: () => apiFetch<MeResponse>("/api/auth/me"),

  changePassword: (input: { oldPassword: string; newPassword: string }) =>
    apiFetch<{ ok: true; mustChangePassword: false }>("/api/auth/password", {
      method: "POST",
      body: JSON.stringify(input),
    }),

  // —— 账号头像（本人；原始二进制 WebP ≤ 50 KiB / 256×256）——

  /** 上传头像：请求体为原始 WebP Blob（显式 Content-Type，不走 JSON）。 */
  uploadAvatar: (blob: Blob) =>
    apiFetch<{ ok: true; avatarUrl: string; avatarUpdatedAt: string }>("/api/me/avatar", {
      method: "PUT",
      headers: { "Content-Type": "image/webp" },
      body: blob,
    }),

  /** 移除头像（幂等）：成功后 /me 的 avatarUrl/avatarUpdatedAt 为 null。 */
  removeAvatar: () =>
    apiFetch<{ ok: true; avatarUrl: null; avatarUpdatedAt: null }>("/api/me/avatar", {
      method: "DELETE",
    }),

  // —— Passkeys / WebAuthn（本人账号；浏览器安全面）——
  webauthnLoginBegin: (identifier?: string) =>
    apiFetch<WebAuthnCeremony>("/api/auth/webauthn/login/begin", {
      method: "POST",
      body: JSON.stringify(identifier ? { identifier } : {}),
    }),

  webauthnLoginFinish: (input: {
    ceremonyId: string;
    credential: Record<string, unknown>;
    identifier?: string;
  }) =>
    apiFetch<WebAuthnLoginResult>("/api/auth/webauthn/login/finish", {
      method: "POST",
      body: JSON.stringify(input),
    }),

  webauthnCredentials: () => apiFetch<WebAuthnCredentialsResponse>("/api/auth/webauthn/credentials"),

  webauthnRegisterBegin: () =>
    apiFetch<WebAuthnCeremony>("/api/auth/webauthn/register/begin", {
      method: "POST",
      body: JSON.stringify({}),
    }),

  webauthnRegisterFinish: (input: {
    ceremonyId: string;
    credential: Record<string, unknown>;
    name?: string;
  }) =>
    apiFetch<WebAuthnCredential>("/api/auth/webauthn/register/finish", {
      method: "POST",
      body: JSON.stringify(input),
    }),

  webauthnCredentialRename: (id: string, name: string) =>
    apiFetch<WebAuthnCredential>(`/api/auth/webauthn/credentials/${encodeURIComponent(id)}/rename`, {
      method: "POST",
      body: JSON.stringify({ name }),
    }),

  webauthnCredentialRemove: (id: string) =>
    apiFetch<{ ok: true }>(`/api/auth/webauthn/credentials/${encodeURIComponent(id)}`, {
      method: "DELETE",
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

  // —— 隧道（域名 + 通道合并后的单一资源）——

  tunnelsOptions: () => apiFetch<TunnelsOptions>("/api/tunnels/options"),

  tunnels: (params: {
    page: number;
    pageSize: number;
    status?: TunnelStatus;
    mode?: TunnelMode;
    search?: string;
    all?: boolean;
    userId?: string;
  }) => {
    const query = new URLSearchParams({ page: String(params.page), pageSize: String(params.pageSize) });
    if (params.status) query.set("status", params.status);
    if (params.mode) query.set("mode", params.mode);
    if (params.search) query.set("search", params.search);
    if (params.all) query.set("all", "true");
    if (params.userId) query.set("userId", params.userId);
    return apiFetch<TunnelsPageType>(`/api/tunnels?${query.toString()}`);
  },

  tunnel: (id: string) => apiFetch<{ tunnel: Tunnel }>(`/api/tunnels/${encodeURIComponent(id)}`),

  createTunnel: (input: CreateTunnelInput) =>
    apiFetch<CreateTunnelResponse>("/api/tunnels", {
      method: "POST",
      body: JSON.stringify(input),
    }),

  updateTunnel: (id: string, input: UpdateTunnelInput) =>
    apiFetch<UpdateTunnelResponse>(`/api/tunnels/${encodeURIComponent(id)}`, {
      method: "PATCH",
      body: JSON.stringify(input),
    }),

  /**
   * 受控回显隧道凭据（属主或 admin；proxy 400；旧行 409 E_CREDENTIAL_NOT_REVEALABLE）。
   * 每次成功调用服务端都会写审计，调用方不要把结果放进长期缓存。
   */
  tunnelCredentials: (id: string) =>
    apiFetch<TunnelCredentialsResponse>(`/api/tunnels/${encodeURIComponent(id)}/credentials`),

  /** 停用（幂等）：立即停公网路由与隧道令牌登录，记录保留供审计。 */
  revokeTunnel: (id: string) =>
    apiFetch<RevokeTunnelResponse>(`/api/tunnels/${encodeURIComponent(id)}/revoke`, {
      method: "POST",
    }),

  /** 轮换隧道令牌：旧令牌立即失效，新令牌与 frpc 配置仅本次响应出现。 */
  rotateTunnelToken: (id: string) =>
    apiFetch<RotateTunnelTokenResponse>(
      `/api/tunnels/${encodeURIComponent(id)}/rotate-token`,
      { method: "POST" },
    ),

  tunnelBandwidth: () => apiFetch<TunnelBandwidth>("/api/tunnels/bandwidth"),

  /** 调整 TURN 预留（0–最大带宽）；Σ(生效隧道)+预留 ≤ 额度，超额 409。 */
  updateTunnelBandwidth: (turnBandwidthKbps: number) =>
    apiFetch<TunnelBandwidth>("/api/tunnels/bandwidth", {
      method: "PUT",
      body: JSON.stringify({ turnBandwidthKbps }),
    }),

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

  adminAccounts: (params: {
    page: number;
    pageSize: number;
    search?: string;
    actorKind?: "human" | "agent";
    status?: "active" | "banned";
    role?: "user" | "admin";
    realm?: "internal" | "external";
  }) => {
    const query = new URLSearchParams({ page: String(params.page), pageSize: String(params.pageSize) });
    if (params.search) query.set("search", params.search);
    if (params.actorKind) query.set("actorKind", params.actorKind);
    if (params.status) query.set("status", params.status);
    if (params.role) query.set("role", params.role);
    if (params.realm) query.set("realm", params.realm);
    return apiFetch<AccountsPage>(`/api/admin/accounts?${query.toString()}`);
  },

  adminAccountGet: (id: string) =>
    apiFetch<AdminAccountDetailResponse>(`/api/admin/accounts/${encodeURIComponent(id)}`),

  adminCreateAccount: (input: {
    username: string;
    displayName?: string;
    password?: string;
    realm?: "internal" | "external";
    actorKind?: "human" | "agent";
    contactName?: string;
    contactEmail?: string;
    contactPhone?: string;
  }) =>
    apiFetch<CreateAccountResponse>("/api/admin/accounts", {
      method: "POST",
      body: JSON.stringify(input),
    }),

  adminSetAccountRole: (id: string, role: "admin" | "user") =>
    apiFetch<AdminAccountDetailResponse>(`/api/admin/accounts/${encodeURIComponent(id)}/role`, {
      method: "PATCH",
      body: JSON.stringify({ role }),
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

  /**
   * 账号邮箱身份（管理面）。「删除」在服务端是**软停用**：行保留为登录身份历史，
   * 可再次启用；停用最后一个 active 身份会 409。
   */
  adminAccountEmails: (id: string) =>
    apiFetch<AdminAccountEmailsResponse>(
      `/api/admin/accounts/${encodeURIComponent(id)}/emails`,
    ),

  adminAddAccountEmail: (
    id: string,
    input: { email: string; primary?: boolean },
  ) =>
    apiFetch<AdminAccountEmailsResponse>(
      `/api/admin/accounts/${encodeURIComponent(id)}/emails`,
      { method: "POST", body: JSON.stringify(input) },
    ),

  adminUpdateAccountEmail: (
    id: string,
    emailId: string,
    patch: { isPrimary?: true; active?: boolean },
  ) =>
    apiFetch<AdminAccountEmailsResponse>(
      `/api/admin/accounts/${encodeURIComponent(id)}/emails/${encodeURIComponent(emailId)}`,
      { method: "PATCH", body: JSON.stringify(patch) },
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

  adminInviteRegistrations: (params: { page: number; pageSize: number }) =>
    apiFetch<InviteRegistrationsPage>(`/api/admin/invite-registrations?${pageQuery(params)}`),

  adminCreateInviteRegistration: (input: {
    note?: string;
    maxUses?: number;
    expiresAt?: string;
    grants?: string[];
  }) =>
    apiFetch<{ inviteRegistration: InviteRegistration }>("/api/admin/invite-registrations", {
      method: "POST",
      body: JSON.stringify(input),
    }),

  adminRevokeInviteRegistration: (id: string) =>
    apiFetch<{ ok: true; inviteRegistration: InviteRegistration }>(
      `/api/admin/invite-registrations/${encodeURIComponent(id)}/revoke`,
      { method: "POST" },
    ),

  adminSettings: () => apiFetch<AuthSettings>("/api/admin/settings/auth"),

  adminUpdateSettings: (input: { registrationMode?: RegistrationMode; initialPasswordTtlHours?: number }) =>
    apiFetch<AuthSettings>("/api/admin/settings/auth", {
      method: "PUT",
      body: JSON.stringify(input),
    }),

  // —— Chat 应用管理 ——
  chatAppConfig: () => apiFetch<ChatAppConfig>("/api/apps/chat/config"),

  saveChatAppConfig: (input: ChatAppConfigInput) =>
    apiFetch<ChatAppConfig>("/api/apps/chat/config", {
      method: "PUT",
      body: JSON.stringify(input),
    }),

  testChatGateway: (input: { magpieServiceId?: string; apiKey?: string }) =>
    apiFetch<ChatGatewayTestResult>("/api/apps/chat/test", {
      method: "POST",
      body: JSON.stringify(input),
    }),

  chatRechargeConfig: () => apiFetch<ChatRechargeConfig>("/api/apps/chat/recharge-config"),

  saveChatRechargeConfig: (input: ChatRechargeConfigInput) =>
    apiFetch<ChatRechargeConfig>("/api/apps/chat/recharge-config", {
      method: "PUT",
      body: JSON.stringify(input),
    }),

  // —— Hive Magpie 服务管理 ——
  magpieServices: () =>
    apiFetch<{ items: MagpieService[] }>("/api/apps/magpie/services"),

  createMagpieService: (input: MagpieServiceCreateInput) =>
    apiFetch<{ service: MagpieService }>("/api/apps/magpie/services", {
      method: "POST",
      body: JSON.stringify(input),
    }),

  updateMagpieService: (id: string, input: MagpieServiceUpdateInput) =>
    apiFetch<{ service: MagpieService }>(
      `/api/apps/magpie/services/${encodeURIComponent(id)}`,
      { method: "PUT", body: JSON.stringify(input) },
    ),

  deleteMagpieService: (id: string) =>
    apiFetch<{ ok: boolean }>(`/api/apps/magpie/services/${encodeURIComponent(id)}`, {
      method: "DELETE",
    }),

  testMagpieService: (id: string) =>
    apiFetch<MagpieServiceTestResult>(
      `/api/apps/magpie/services/${encodeURIComponent(id)}/test`,
      { method: "POST", body: JSON.stringify({}) },
    ),

  magpieGroups: () =>
    apiFetch<{ items: MagpieGroup[] }>("/api/apps/magpie/groups"),

  updateMagpieGroup: (
    key: string,
    input: { name?: string; defaultBalanceCents?: number; concurrency?: number },
  ) =>
    apiFetch<MagpieGroupUpdateResult>(`/api/apps/magpie/groups/${encodeURIComponent(key)}`, {
      method: "PUT",
      body: JSON.stringify(input),
    }),

  magpieBindings: (query?: { q?: string; groupKey?: string }) => {
    const params = new URLSearchParams();
    if (query?.q) params.set("q", query.q);
    if (query?.groupKey) params.set("groupKey", query.groupKey);
    const suffix = params.toString();
    return apiFetch<{ items: MagpieBinding[] }>(
      `/api/apps/magpie/bindings${suffix ? `?${suffix}` : ""}`,
    );
  },

  updateMagpieBinding: (
    accountId: string,
    input: { groupKey?: string; balanceCents?: number },
  ) =>
    apiFetch<{ binding: MagpieBinding }>(
      `/api/apps/magpie/bindings/${encodeURIComponent(accountId)}`,
      { method: "PUT", body: JSON.stringify(input) },
    ),

  magpieAccounts: () =>
    apiFetch<{ items: MagpieAccountOption[] }>("/api/apps/magpie/accounts"),

  grantMagpieBalances: (input: {
    groupKey?: string;
    accountIds?: string[];
    amountCents: number;
    mode: "add" | "set";
  }) =>
    apiFetch<MagpieGrantResult>("/api/apps/magpie/balances/grant", {
      method: "POST",
      body: JSON.stringify(input),
    }),

  // —— 积分管理（/apps/points，管理员）——
  pointsAccounts: (params: { q?: string; page?: number; pageSize?: number }) => {
    const query = new URLSearchParams();
    if (params.q) query.set("q", params.q);
    query.set("page", String(params.page ?? 1));
    query.set("pageSize", String(params.pageSize ?? 20));
    return apiFetch<PointsAccountsPage>(`/api/apps/points/accounts?${query.toString()}`);
  },

  pointsTransactions: (params: {
    q?: string;
    accountId?: string;
    reason?: PointsTransactionReason;
    page?: number;
    pageSize?: number;
  }) => {
    const query = new URLSearchParams();
    if (params.q) query.set("q", params.q);
    if (params.accountId) query.set("accountId", params.accountId);
    if (params.reason) query.set("reason", params.reason);
    query.set("page", String(params.page ?? 1));
    query.set("pageSize", String(params.pageSize ?? 20));
    return apiFetch<PointsTransactionsPage>(
      `/api/apps/points/transactions?${query.toString()}`,
    );
  },

  pointsStats: (params: PointsStatsQuery = {}) => {
    const query = new URLSearchParams();
    if (params.bucket) query.set("bucket", params.bucket);
    if (params.from) query.set("from", params.from);
    if (params.to) query.set("to", params.to);
    const text = query.toString();
    return apiFetch<PointsStats>(`/api/apps/points/stats${text ? `?${text}` : ""}`);
  },

  // —— 工作邮箱 ——

  mailMe: () => apiFetch<Mailbox>("/api/mail/me"),

  resetMailPassword: (input: {
    currentPassword: string;
    mode?: "random" | "manual";
    newPassword?: string;
    confirmPassword?: string;
  }) =>
    apiFetch<{
      ok: true;
      mode: "random" | "manual";
      password?: string;
      passwordSetAt?: string;
    }>("/api/mail/me/password", {
      method: "POST",
      body: JSON.stringify(input),
    }),

  adminMailboxes: (params: {
    page: number;
    pageSize: number;
    status?: string;
    q?: string;
  }) => {
    const query = new URLSearchParams({
      page: String(params.page),
      pageSize: String(params.pageSize),
    });
    if (params.status) query.set("status", params.status);
    if (params.q) query.set("q", params.q);
    return apiFetch<MailboxesPage>(`/api/admin/mailboxes?${query.toString()}`);
  },

  adminCreateMailbox: (input: {
    ownerType: MailboxOwnerType;
    ownerAccountId?: string;
    localPart?: string;
    displayName?: string;
    quotaBytes?: number;
  }) =>
    apiFetch<{ mailbox: Mailbox }>("/api/admin/mailboxes", {
      method: "POST",
      body: JSON.stringify(input),
    }),

  adminUpdateMailbox: (
    id: string,
    input: { displayName?: string; quotaBytes?: number; status?: "active" | "suspended" },
  ) =>
    apiFetch<Mailbox>(`/api/admin/mailboxes/${encodeURIComponent(id)}`, {
      method: "PATCH",
      body: JSON.stringify(input),
    }),

  adminDeleteMailbox: (id: string, confirmAddress: string) =>
    apiFetch<{ ok: true }>(`/api/admin/mailboxes/${encodeURIComponent(id)}`, {
      method: "DELETE",
      body: JSON.stringify({ confirmAddress }),
    }),

  adminResetMailboxPassword: (
    id: string,
    input?: {
      mode?: "random" | "manual";
      newPassword?: string;
      confirmPassword?: string;
    },
  ) =>
    apiFetch<{
      ok: true;
      mode: "random" | "manual";
      password?: string;
    }>(`/api/admin/mailboxes/${encodeURIComponent(id)}/reset-password`, {
      method: "POST",
      body: JSON.stringify(input ?? {}),
    }),

  adminMailAliases: (mailboxId: string) =>
    apiFetch<{ total: number; items: MailboxAlias[] }>(
      `/api/admin/mail-aliases?mailboxId=${encodeURIComponent(mailboxId)}`,
    ),

  adminCreateMailAlias: (input: { mailboxId: string; address: string }) =>
    apiFetch<{ alias: MailboxAlias }>("/api/admin/mail-aliases", {
      method: "POST",
      body: JSON.stringify(input),
    }),

  adminDeleteMailAlias: (id: string) =>
    apiFetch<{ ok: true }>(`/api/admin/mail-aliases/${encodeURIComponent(id)}`, {
      method: "DELETE",
    }),

  adminMailHealth: () => apiFetch<MailHealth>("/api/admin/mail/health"),

  adminReconcileMail: () =>
    apiFetch<{ ok: true }>("/api/admin/mail/reconcile", { method: "POST" }),

  adminRetryMailJobs: (mailboxId?: string) =>
    apiFetch<{ retried: number }>("/api/admin/mail/jobs/retry", {
      method: "POST",
      body: JSON.stringify({ mailboxId: mailboxId || undefined }),
    }),

  // —— OIDC 同意页（change feat-hive-oidc-provider）——
  oauthConsentGet: (requestId: string) =>
    apiFetch<OAuthConsentView>(`/api/oauth/consent/${encodeURIComponent(requestId)}`),

  oauthConsentDecide: (requestId: string, decision: "approve" | "deny") =>
    apiFetch<{ redirectUrl: string; decision: "approve" | "deny" }>(
      `/api/oauth/consent/${encodeURIComponent(requestId)}`,
      { method: "POST", body: JSON.stringify({ decision }) },
    ),

  oauthConsentRevoke: (clientId: string) =>
    apiFetch<{ ok: true }>(`/api/oauth/consents/${encodeURIComponent(clientId)}`, {
      method: "DELETE",
    }),

  oauthConsents: () => apiFetch<{ items: OIDCConsent[] }>("/api/oauth/consents"),

  // —— OIDC 应用管理（admin，change feat-hive-oidc-admin-ui）——
  adminOIDCClients: () =>
    apiFetch<{ total: number; items: OIDCClient[] }>("/api/admin/oauth/clients"),

  adminOIDCClient: (clientId: string) =>
    apiFetch<OIDCClient>(`/api/admin/oauth/clients/${encodeURIComponent(clientId)}`),

  adminCreateOIDCClient: (input: OIDCClientInput) =>
    apiFetch<OIDCClientSecretResponse>("/api/admin/oauth/clients", {
      method: "POST",
      body: JSON.stringify(input),
    }),

  adminUpdateOIDCClient: (clientId: string, input: OIDCClientInput) =>
    apiFetch<OIDCClientSecretResponse>(`/api/admin/oauth/clients/${encodeURIComponent(clientId)}`, {
      method: "PATCH",
      body: JSON.stringify(input),
    }),

  adminDisableOIDCClient: (clientId: string) =>
    apiFetch<{ ok: true }>(`/api/admin/oauth/clients/${encodeURIComponent(clientId)}/disable`, {
      method: "POST",
    }),

  adminRotateOIDCClientSecret: (clientId: string) =>
    apiFetch<OIDCClientSecretResponse>(
      `/api/admin/oauth/clients/${encodeURIComponent(clientId)}/rotate-secret`,
      { method: "POST" },
    ),

  // —— Dive 远程配置（浏览器会话即可；按账号隔离）——

  diveProfiles: () =>
    apiFetch<{ items: DiveProfile[] }>("/api/dive/profiles"),

  diveProfile: (id: string) =>
    apiFetch<{ profile: DiveProfile }>(`/api/dive/profiles/${encodeURIComponent(id)}`),

  createDiveProfile: (input: DiveCreateProfileInput) =>
    apiFetch<{ profile: DiveProfile }>("/api/dive/profiles", {
      method: "POST",
      body: JSON.stringify(input),
    }),

  updateDiveProfile: (id: string, input: DiveUpdateProfileInput) =>
    apiFetch<{ profile: DiveProfile }>(`/api/dive/profiles/${encodeURIComponent(id)}`, {
      method: "PUT",
      body: JSON.stringify(input),
    }),

  deleteDiveProfile: (id: string) =>
    apiFetch<{ ok: boolean }>(`/api/dive/profiles/${encodeURIComponent(id)}`, {
      method: "DELETE",
    }),

  copyDiveProfile: (id: string, input: DiveCopyProfileInput) =>
    apiFetch<{ profile: DiveProfile }>(`/api/dive/profiles/${encodeURIComponent(id)}/copy`, {
      method: "POST",
      body: JSON.stringify(input),
    }),

  diveDevices: () => apiFetch<{ items: DiveDevice[] }>("/api/dive/devices"),

  setDiveActiveProfile: (deviceId: string, profileId: string) =>
    apiFetch<{ device: DiveDevice }>(
      `/api/dive/devices/${encodeURIComponent(deviceId)}/active-profile`,
      { method: "POST", body: JSON.stringify({ profileId }) },
    ),

  // —— 模型管理（浏览器会话即可；按账号隔离）——

  modelsProfiles: () =>
    apiFetch<{ items: ModelsProfile[] }>("/api/models/profiles"),

  modelsProfile: (id: string) =>
    apiFetch<{ profile: ModelsProfile }>(`/api/models/profiles/${encodeURIComponent(id)}`),

  createModelsProfile: (input: ModelsCreateProfileInput) =>
    apiFetch<{ profile: ModelsProfile }>("/api/models/profiles", {
      method: "POST",
      body: JSON.stringify(input),
    }),

  updateModelsProfile: (id: string, input: ModelsUpdateProfileInput) =>
    apiFetch<{ profile: ModelsProfile }>(`/api/models/profiles/${encodeURIComponent(id)}`, {
      method: "PUT",
      body: JSON.stringify(input),
    }),

  deleteModelsProfile: (id: string) =>
    apiFetch<{ ok: boolean }>(`/api/models/profiles/${encodeURIComponent(id)}`, {
      method: "DELETE",
    }),

  copyModelsProfile: (id: string, input: ModelsCopyProfileInput) =>
    apiFetch<{ profile: ModelsProfile }>(`/api/models/profiles/${encodeURIComponent(id)}/copy`, {
      method: "POST",
      body: JSON.stringify(input),
    }),

  modelsDevices: () => apiFetch<{ items: ModelsDevice[] }>("/api/models/devices"),

  setModelsActiveProfile: (deviceId: string, profileId: string) =>
    apiFetch<{ device: ModelsDevice }>(
      `/api/models/devices/${encodeURIComponent(deviceId)}/active-profile`,
      { method: "POST", body: JSON.stringify({ profileId }) },
    ),

  // —— Token API（浏览器会话即可；按账号隔离）——

  tokenApiTemplates: () =>
    apiFetch<{ items: TokenAPITemplate[] }>("/api/token-api/templates"),

  createTokenApiTemplate: (input: TokenAPICreateTemplateInput) =>
    apiFetch<{ template: TokenAPITemplate }>("/api/token-api/templates", {
      method: "POST",
      body: JSON.stringify(input),
    }),

  updateTokenApiTemplate: (id: string, input: TokenAPIUpdateTemplateInput) =>
    apiFetch<{ template: TokenAPITemplate }>(
      `/api/token-api/templates/${encodeURIComponent(id)}`,
      { method: "PUT", body: JSON.stringify(input) },
    ),

  deleteTokenApiTemplate: (id: string) =>
    apiFetch<{ ok: boolean }>(`/api/token-api/templates/${encodeURIComponent(id)}`, {
      method: "DELETE",
    }),

  applyTokenApiTemplate: (id: string, input: TokenAPITemplateApplyInput) =>
    apiFetch<TokenAPITemplateApplyResult>(
      `/api/token-api/templates/${encodeURIComponent(id)}/apply`,
      { method: "POST", body: JSON.stringify(input) },
    ),

  tokenApiCodes: () => apiFetch<{ items: TokenAPICode[] }>("/api/token-api/codes"),

  tokenApiCode: (id: string) =>
    apiFetch<{ code: TokenAPICode }>(`/api/token-api/codes/${encodeURIComponent(id)}`),

  createTokenApiCode: (input: TokenAPICreateCodeInput) =>
    apiFetch<TokenAPICodeCreateResult>("/api/token-api/codes", {
      method: "POST",
      body: JSON.stringify(input),
    }),

  updateTokenApiCode: (id: string, input: TokenAPIUpdateCodeInput) =>
    apiFetch<{ code: TokenAPICode }>(`/api/token-api/codes/${encodeURIComponent(id)}`, {
      method: "PATCH",
      body: JSON.stringify(input),
    }),

  revokeTokenApiCode: (id: string) =>
    apiFetch<{ code: TokenAPICode }>(
      `/api/token-api/codes/${encodeURIComponent(id)}/revoke`,
      { method: "POST" },
    ),

  restoreTokenApiCode: (id: string) =>
    apiFetch<{ code: TokenAPICode }>(
      `/api/token-api/codes/${encodeURIComponent(id)}/restore`,
      { method: "POST" },
    ),

  revealTokenApiCode: (id: string) =>
    apiFetch<{ plaintext: string }>(
      `/api/token-api/codes/${encodeURIComponent(id)}/reveal`,
      { method: "POST" },
    ),

  deleteTokenApiCode: (id: string) =>
    apiFetch<{ ok: boolean }>(`/api/token-api/codes/${encodeURIComponent(id)}`, {
      method: "DELETE",
    }),

  detachTokenApiTemplate: (id: string) =>
    apiFetch<{ code: TokenAPICode }>(
      `/api/token-api/codes/${encodeURIComponent(id)}/template`,
      { method: "DELETE" },
    ),

  unbindTokenApiDevice: (id: string, deviceId: string) =>
    apiFetch<{ ok: boolean }>(
      `/api/token-api/codes/${encodeURIComponent(id)}/devices/${encodeURIComponent(deviceId)}`,
      { method: "DELETE" },
    ),

  // —— Token API 成员账号（企业成员用 FDE2E 账号密码直接登录；无授权码明文）——

  tokenApiMembers: (options: { all?: boolean } = {}) =>
    apiFetch<{ items: TokenAPICode[] }>(
      `/api/token-api/members${options.all ? "?all=1" : ""}`,
    ),

  tokenApiMember: (id: string) =>
    apiFetch<{ member: TokenAPICode }>(`/api/token-api/members/${encodeURIComponent(id)}`),

  createTokenApiMember: (input: TokenAPICreateMemberInput) =>
    apiFetch<{ member: TokenAPICode }>("/api/token-api/members", {
      method: "POST",
      body: JSON.stringify(input),
    }),

  updateTokenApiMember: (id: string, input: TokenAPIUpdateMemberInput) =>
    apiFetch<{ member: TokenAPICode }>(`/api/token-api/members/${encodeURIComponent(id)}`, {
      method: "PATCH",
      body: JSON.stringify(input),
    }),

  revokeTokenApiMember: (id: string) =>
    apiFetch<{ member: TokenAPICode }>(
      `/api/token-api/members/${encodeURIComponent(id)}/revoke`,
      { method: "POST" },
    ),

  restoreTokenApiMember: (id: string) =>
    apiFetch<{ member: TokenAPICode }>(
      `/api/token-api/members/${encodeURIComponent(id)}/restore`,
      { method: "POST" },
    ),

  deleteTokenApiMember: (id: string) =>
    apiFetch<{ ok: boolean }>(`/api/token-api/members/${encodeURIComponent(id)}`, {
      method: "DELETE",
    }),

  unbindTokenApiMemberDevice: (id: string, deviceId: string) =>
    apiFetch<{ ok: boolean }>(
      `/api/token-api/members/${encodeURIComponent(id)}/devices/${encodeURIComponent(deviceId)}`,
      { method: "DELETE" },
    ),
};
