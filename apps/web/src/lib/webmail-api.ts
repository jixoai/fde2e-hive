// FDE2E Hive web —— Webmail BFF 客户端（change feat-hive-webmail-v2 §6）
//
// 独立于 `lib/api.ts`：Webmail 由 BFF 并行开发（L2/L3），这里只锁前端消费面，避免与
// 账户/能力接口的改动互相合并冲突。**所有** Webmail 请求都必须经过 BFF——前端永不
// 直连 JMAP，也不接受/传递 accountId；id 一律按 opaque string 处理。
//
// 契约（design.md §6）：
//   GET  /api/mail/webmail/session
//   GET  /api/mail/webmail/mailboxes
//   GET  /api/mail/webmail/emails?mailbox=&position=&limit=&search=&thread=
//   GET  /api/mail/webmail/emails/{id}
//   POST /api/mail/webmail/emails/{id}/keywords
//   POST /api/mail/webmail/emails/{id}/move
//   POST /api/mail/webmail/send
//   GET/POST /api/mail/webmail/attachments
//   GET  /api/mail/webmail/events（SSE）
//   GET  /api/mail/webmail/identities
//
// 前端为并行 BFF 保留最小归一化（`mailboxes`/`items`/`list`、JMAP keywords 等），
// 但归一化只做**读时容错**，不发明第二套语义；新字段仍应由 BFF 契约补齐。
//
// L4 消费的细节（BFF 对齐点）：
// - 列表过滤：`unread=1` → `notKeyword:$seen`；`starred=1` → `hasKeyword:$flagged`；
//   省略 `mailbox` → 跨邮箱（「全部邮件」搜索范围）。
// - 附件上传：multipart 字段名 `file`；响应 `{ attachment: { blobId,name,type,size } }`。
// - 附件下载：`GET /api/mail/webmail/attachments/{blobId}?name=<文件名>`（BFF 流式代理）。
// - 发送：JSON `{ to[], cc[], bcc[], subject, text, inReplyTo?, references[]?,
//   attachments[{blobId,name,type,size}]? }`；`Idempotency-Key` 由前端生成。
// - 远程图片：`GET /emails/{id}?remoteImages=1` 由 BFF 把外域图片重写为同源代理后返回。
// - SSE：BFF 以 `event: state` 转发 Stalwart `StateChange`；前端同时监听 `message`。
import { ApiError } from "@/lib/api";
import { urlTokenHeaders, withUrlTokenQuery } from "@/lib/url-token";

// —— 基础 DTO ——

export type WebmailAccountStatus = "pending" | "active" | "suspended" | "deleted";

export type WebmailAddress = {
  name?: string | null;
  email: string;
};

export type WebmailQuota = {
  usedBytes: number;
  limitBytes: number;
};

export type WebmailSendQuota = {
  limit: number;
  used: number;
  remaining: number;
  /** UTC 次日 00:00（RFC3339） */
  resetsAt?: string | null;
};

export type WebmailCapabilities = {
  /** 可发送（Stalwart submission 可用） */
  send?: boolean;
  /** 可上传/下载附件 */
  attachments?: boolean;
  /** 服务端全文搜索可用（索引可能滞后约 2 秒） */
  search?: boolean;
};

export type WebmailSession = {
  /** 当前 Hive 会话绑定的邮箱地址（BFF 解析，前端只读） */
  address: string;
  displayName?: string | null;
  status: WebmailAccountStatus;
  /** true＝邮箱地址跟随 Hive 控制面账号（当前唯一形态） */
  followsHive: boolean;
  quota?: WebmailQuota | null;
  sendQuota?: WebmailSendQuota | null;
  capabilities?: WebmailCapabilities | null;
};

export type WebmailMailbox = {
  id: string;
  name: string;
  /** JMAP role：inbox / drafts / sent / archive / junk / trash；自定义文件夹为 null */
  role?: string | null;
  parentId?: string | null;
  totalEmails?: number;
  unreadEmails?: number;
  sortOrder?: number;
};

export type WebmailMailboxResponse = {
  mailboxes: WebmailMailbox[];
  /** JMAP Mailbox state（BFF 透传；前端仅展示/调试，不作为缓存键） */
  state?: string | null;
};

export type WebmailEmailSummary = {
  id: string;
  threadId?: string | null;
  subject?: string | null;
  preview?: string | null;
  from?: WebmailAddress[];
  to?: WebmailAddress[];
  receivedAt: string;
  sentAt?: string | null;
  size?: number;
  hasAttachment?: boolean;
  /** 未读＝keywords 不含 $seen（BFF 已归一化） */
  unread?: boolean;
  /** 星标＝keywords 含 $flagged */
  starred?: boolean;
  /** 草稿＝keywords 含 $draft；点击后直接打开写信继续编辑 */
  draft?: boolean;
  /** 所在邮箱 id（可多邮箱；首版 UI 用第一个展示） */
  mailboxIds?: string[];
  /** 同会话邮件数（BFF 可选提供；列表用它做「会话」提示，不做聚合） */
  threadCount?: number | null;
};

export type WebmailAttachment = {
  /** JMAP blob id（opaque string） */
  blobId: string;
  name: string;
  type: string;
  size: number;
  disposition?: "attachment" | "inline" | string | null;
  /** inline 图片的 cid（BFF 已把正文 cid: 重写为附件代理 URL） */
  cid?: string | null;
};

export type WebmailRemoteImages = {
  /** 被拦截的远程图片数量（0＝无需提示） */
  blockedCount: number;
  /** 本次响应是否已允许加载（用户显式加载后为 true） */
  allowed: boolean;
};

export type WebmailEmail = WebmailEmailSummary & {
  cc?: WebmailAddress[];
  bcc?: WebmailAddress[];
  replyTo?: WebmailAddress[] | null;
  /** 纯文本正文（BFF 展平；可能为 null） */
  textBody?: string | null;
  /** 已由 BFF sanitize 的 HTML（客户端仍必须 sandbox iframe + CSP） */
  htmlBody?: string | null;
  attachments?: WebmailAttachment[];
  messageId?: string | null;
  inReplyTo?: string | null;
  references?: string[] | null;
  remoteImages?: WebmailRemoteImages | null;
};

export type WebmailEmailsResponse = {
  emails: WebmailEmailSummary[];
  /** 当前过滤条件下的总数（BFF 用 calculateTotal） */
  total: number;
  /** 本页起始位置 */
  position: number;
  queryState?: string | null;
  /** 全文索引可能尚未包含刚投递的邮件（spike：约 2 秒延迟） */
  indexing?: boolean;
};

export type WebmailIdentity = {
  id: string;
  name?: string | null;
  email: string;
  textSignature?: string | null;
  htmlSignature?: string | null;
};

export type WebmailIdentitiesResponse = {
  identities: WebmailIdentity[];
};

export type WebmailRecipient = {
  name?: string | null;
  email: string;
};

export type WebmailContact = {
  id: string;
  name?: string | null;
  emails: string[];
};

export type WebmailContactInput = {
  name?: string;
  email: string;
};

export type WebmailMailboxInput = {
  name: string;
  parentId?: string;
};

export type WebmailMailboxResult = {
  id: string;
  name: string;
  role?: string | null;
  parentId?: string | null;
};

export type WebmailEmailLabelsInput = {
  add?: string[];
  remove?: string[];
};

export type WebmailEmailQuery = {
  /** null/省略＝全部邮件（跨邮箱搜索）；首版由 UI 的「当前邮箱/全部」控制 */
  mailbox?: string | null;
  position?: number;
  limit?: number;
  search?: string;
  thread?: string;
  /** 只看未读（BFF 映射 notKeyword:$seen） */
  unread?: boolean;
  /** 只看星标（BFF 映射 hasKeyword:$flagged） */
  starred?: boolean;
};

export type WebmailKeywordInput = {
  add?: string[];
  remove?: string[];
};

export type WebmailMoveInput = {
  mailboxId: string;
};

export type WebmailDeliveryStatus = Record<
  string,
  {
    delivered?: string | null;
    smtpReply?: string | null;
    displayed?: string | null;
  }
>;

export type WebmailSendInput = {
  identityId?: string;
  to: string[];
  cc?: string[];
  bcc?: string[];
  subject: string;
  text: string;
  html?: string;
  /** 来自草稿箱的旧快照；发送成功后由 BFF 删除，避免草稿与已发送重复 */
  draftId?: string;
  inReplyTo?: string | null;
  references?: string[];
  attachments?: Array<Pick<WebmailAttachment, "blobId" | "name" | "type" | "size">>;
};

export type WebmailDraftInput = {
  /** 替换既有草稿时传入；BFF 创建新快照后删除旧草稿 */
  draftId?: string;
  identityId?: string;
  to: string[];
  cc?: string[];
  bcc?: string[];
  subject: string;
  text: string;
  html?: string;
  attachments?: Array<Pick<WebmailAttachment, "blobId" | "name" | "type" | "size">>;
};

export type WebmailDraftResult = {
  id: string;
  savedAt?: string;
};

export type WebmailSendResult = {
  emailId: string;
  submissionId: string;
  /** false＝SMTP 已接收但写入「已发送」失败；smtp 成败与 Sent 副本分开报告 */
  sent?: boolean;
  sentError?: string | null;
  sentAt?: string | null;
  deliveryStatus?: WebmailDeliveryStatus | null;
};

export type WebmailSendResponse = WebmailSendResult & { ok: true };

export type WebmailUploadResponse = {
  attachment: WebmailAttachment;
};

export type WebmailErrorPayload = {
  code?: string;
  message?: string;
  /** 请求级追踪 id：错误态「技术详情」可复制（BFF 可选） */
  requestId?: string;
  /** 发送失败时的 SMTP 投递明细（draft 仍保留，可重试） */
  deliveryStatus?: WebmailDeliveryStatus | null;
};

type JsonRecord = Record<string, unknown>;

function asRecord(value: unknown): JsonRecord | null {
  return value !== null && typeof value === "object" && !Array.isArray(value)
    ? (value as JsonRecord)
    : null;
}

function asString(value: unknown): string | null {
  return typeof value === "string" ? value : null;
}

function asNumber(value: unknown): number | null {
  return typeof value === "number" && Number.isFinite(value) ? value : null;
}

function asBoolean(value: unknown): boolean | null {
  return typeof value === "boolean" ? value : null;
}

function asArray(value: unknown): unknown[] {
  return Array.isArray(value) ? value : [];
}

function unwrap(payload: unknown, key: string): unknown {
  const record = asRecord(payload);
  if (!record) return payload;
  return record[key] ?? payload;
}

function pickArray(payload: unknown, keys: string[]): unknown[] {
  if (Array.isArray(payload)) return payload;
  const record = asRecord(payload);
  if (!record) return [];
  for (const key of keys) {
    if (Array.isArray(record[key])) return record[key] as unknown[];
  }
  return [];
}

// —— 错误 ——

/**
 * BFF 错误信封 + 发送投递明细。
 *
 * 继承 `ApiError`，因此 `isUnauthenticated()` 与现有 `errorInfo()` 分型可直接复用；
 * `requestId` / `deliveryStatus` 只用于 Webmail 错误详情（SMTP 5xx 不能当成功）。
 */
export class WebmailApiError extends ApiError {
  readonly requestId: string | null;
  readonly deliveryStatus: WebmailDeliveryStatus | null;

  constructor(
    status: number,
    code: string,
    message: string,
    options: {
      retryAfterSec?: number | null;
      requestId?: string | null;
      deliveryStatus?: WebmailDeliveryStatus | null;
    } = {},
  ) {
    super(status, code, message, options.retryAfterSec ?? null);
    this.name = "WebmailApiError";
    this.requestId = options.requestId ?? null;
    this.deliveryStatus = options.deliveryStatus ?? null;
  }
}

// —— 管理员代读作用域 ——

// `/mail?mailbox=<id>` 让管理员代读一个 agent 邮箱。作用域放在模块级而不是逐层
// 传参：SSE、附件 <a href>、远程图片 <img src> 都无法携带自定义头，统一用
// `mailboxId` 查询参数才能覆盖全部通道。
let mailboxScope: string | null = null;

/** 设置/清除代读作用域；`/mail` 路由进入与离开时调用。 */
export function setWebmailMailboxScope(id: string | null): void {
  const next = id?.trim() ?? "";
  mailboxScope = next === "" ? null : next;
}

export function getWebmailMailboxScope(): string | null {
  return mailboxScope;
}

/** 给 Webmail URL 追加当前代读作用域（幂等：已带 mailboxId 不再追加）。 */
export function withWebmailMailboxScope(path: string): string {
  if (!mailboxScope || /[?&]mailboxId=/.test(path)) return path;
  const separator = path.includes("?") ? "&" : "?";
  return `${path}${separator}mailboxId=${encodeURIComponent(mailboxScope)}`;
}

async function webmailFetch<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers = urlTokenHeaders(init.headers);
  headers.set("Accept", "application/json");
  if (init.body !== undefined && !(init.body instanceof FormData) && !headers.has("Content-Type")) {
    headers.set("Content-Type", "application/json");
  }
  const response = await fetch(withWebmailMailboxScope(path), {
    credentials: "include",
    cache: "no-store",
    ...init,
    headers,
  });
  if (!response.ok) {
    let payload: WebmailErrorPayload = {};
    try {
      payload = (await response.json()) as WebmailErrorPayload;
    } catch {
      payload = {};
    }
    const retryAfter = Number(response.headers.get("Retry-After"));
    throw new WebmailApiError(
      response.status,
      payload.code ?? "E_WEBMAIL_INTERNAL",
      payload.message ?? `邮件请求失败（${response.status}）`,
      {
        retryAfterSec: Number.isFinite(retryAfter) && retryAfter > 0 ? retryAfter : null,
        requestId: payload.requestId ?? response.headers.get("X-Request-Id"),
        deliveryStatus: payload.deliveryStatus ?? null,
      },
    );
  }
  if (response.status === 204) return undefined as T;
  return (await response.json()) as T;
}

// —— 归一化（只做读时容错）——

function normalizeAddress(value: unknown): WebmailAddress | null {
  if (typeof value === "string") {
    const email = value.trim();
    return email ? { email } : null;
  }
  const record = asRecord(value);
  if (!record) return null;
  const email = asString(record.email)?.trim();
  if (!email) return null;
  return { name: asString(record.name), email };
}

export function normalizeAddresses(value: unknown): WebmailAddress[] {
  const list = Array.isArray(value) ? value : value == null ? [] : [value];
  return list
    .map(normalizeAddress)
    .filter((address): address is WebmailAddress => address !== null);
}

function normalizeKeywords(value: unknown): Record<string, boolean> {
  const record = asRecord(value);
  if (!record) return {};
  const keywords: Record<string, boolean> = {};
  for (const [key, enabled] of Object.entries(record)) {
    if (enabled === true) keywords[key] = true;
  }
  return keywords;
}

function normalizeMailboxIds(value: unknown): string[] {
  if (Array.isArray(value)) {
    return value.filter((id): id is string => typeof id === "string");
  }
  const record = asRecord(value);
  if (!record) return [];
  return Object.entries(record)
    .filter(([, enabled]) => enabled === true)
    .map(([id]) => id);
}

function normalizeQuota(raw: JsonRecord): WebmailQuota | null {
  const quota = asRecord(raw.quota);
  const used =
    asNumber(quota?.usedBytes) ?? asNumber(quota?.used) ?? asNumber(raw.usedBytes) ?? 0;
  const limit =
    asNumber(quota?.limitBytes) ??
    asNumber(quota?.totalBytes) ??
    asNumber(quota?.limit) ??
    asNumber(raw.quotaBytes) ??
    asNumber(raw.limitBytes) ??
    0;
  if (limit <= 0) return null;
  return { usedBytes: Math.max(0, used), limitBytes: limit };
}

function normalizeSendQuota(raw: JsonRecord): WebmailSendQuota | null {
  const quota = asRecord(raw.sendQuota);
  if (!quota) return null;
  const limit = asNumber(quota.limit) ?? 0;
  if (limit <= 0) return null;
  const used = Math.max(0, asNumber(quota.used) ?? 0);
  return {
    limit,
    used,
    remaining: Math.max(0, asNumber(quota.remaining) ?? limit - used),
    resetsAt: asString(quota.resetsAt),
  };
}

export function normalizeSession(payload: unknown): WebmailSession {
  const raw = asRecord(unwrap(payload, "session")) ?? {};
  const status = asString(raw.status);
  const capabilities = asRecord(raw.capabilities);
  return {
    address: asString(raw.address) ?? "",
    displayName: asString(raw.displayName),
    status:
      status === "pending" || status === "suspended" || status === "deleted"
        ? status
        : "active",
    followsHive: asBoolean(raw.followsHive) ?? true,
    quota: normalizeQuota(raw),
    sendQuota: normalizeSendQuota(raw),
    capabilities: capabilities
      ? {
          send: asBoolean(capabilities.send) ?? true,
          attachments: asBoolean(capabilities.attachments) ?? true,
          search: asBoolean(capabilities.search) ?? true,
        }
      : null,
  };
}

export function normalizeMailboxes(payload: unknown): WebmailMailboxResponse {
  const items = pickArray(payload, ["mailboxes", "items", "list"]);
  const mailboxes = items
    .map((item, index): WebmailMailbox | null => {
      const raw = asRecord(item);
      if (!raw) return null;
      const id = asString(raw.id);
      if (!id) return null;
      return {
        id,
        name: asString(raw.name) ?? id,
        role: asString(raw.role),
        parentId: asString(raw.parentId),
        totalEmails: asNumber(raw.totalEmails) ?? 0,
        unreadEmails: asNumber(raw.unreadEmails) ?? 0,
        sortOrder: asNumber(raw.sortOrder) ?? index,
      };
    })
    .filter((mailbox): mailbox is WebmailMailbox => mailbox !== null);
  const raw = asRecord(payload);
  return { mailboxes, state: asString(raw?.state) };
}

function normalizeSummary(item: unknown): WebmailEmailSummary | null {
  const raw = asRecord(item);
  if (!raw) return null;
  const id = asString(raw.id);
  if (!id) return null;
  const keywords = normalizeKeywords(raw.keywords);
  const mailboxIds = normalizeMailboxIds(raw.mailboxIds);
  const unread = asBoolean(raw.unread) ?? !keywords.$seen;
  const starred = asBoolean(raw.starred) ?? Boolean(keywords.$flagged);
  const draft = asBoolean(raw.draft) ?? Boolean(keywords.$draft);
  const receivedAt =
    asString(raw.receivedAt) ?? asString(raw.sentAt) ?? asString(raw.createdAt) ?? "";
  return {
    id,
    threadId: asString(raw.threadId),
    subject: asString(raw.subject),
    preview: asString(raw.preview),
    from: normalizeAddresses(raw.from),
    to: normalizeAddresses(raw.to),
    receivedAt,
    sentAt: asString(raw.sentAt),
    size: asNumber(raw.size) ?? 0,
    hasAttachment: asBoolean(raw.hasAttachment) ?? asArray(raw.attachments).length > 0,
    unread,
    starred,
    draft,
    mailboxIds,
    threadCount: asNumber(raw.threadCount),
  };
}

export function normalizeEmails(payload: unknown): WebmailEmailsResponse {
  const raw = asRecord(payload) ?? {};
  const items = pickArray(payload, ["emails", "items", "list"]);
  const emails = items
    .map(normalizeSummary)
    .filter((email): email is WebmailEmailSummary => email !== null);
  const total =
    asNumber(raw.total) ??
    asNumber(raw.totalEmails) ??
    emails.length;
  return {
    emails,
    total,
    position: asNumber(raw.position) ?? 0,
    queryState: asString(raw.queryState),
    indexing: asBoolean(raw.indexing) ?? false,
  };
}

function normalizeAttachments(value: unknown): WebmailAttachment[] {
  return asArray(value)
    .map((item): WebmailAttachment | null => {
      const raw = asRecord(item);
      if (!raw) return null;
      const blobId = asString(raw.blobId) ?? asString(raw.id);
      if (!blobId) return null;
      return {
        blobId,
        name: asString(raw.name) ?? "附件",
        type: asString(raw.type) ?? "application/octet-stream",
        size: asNumber(raw.size) ?? 0,
        disposition: asString(raw.disposition),
        cid: asString(raw.cid),
      };
    })
    .filter((attachment): attachment is WebmailAttachment => attachment !== null);
}

function normalizeRemoteImages(raw: JsonRecord): WebmailRemoteImages | null {
  const record = asRecord(raw.remoteImages);
  if (record) {
    return {
      blockedCount:
        asNumber(record.blockedCount) ?? asNumber(record.count) ?? (asBoolean(record.blocked) ? 1 : 0),
      allowed: asBoolean(record.allowed) ?? false,
    };
  }
  const blocked = asBoolean(raw.remoteImagesBlocked);
  if (blocked === null) {
    const counted = asNumber(raw.remoteImagesBlocked);
    if (counted === null) return null;
    return { blockedCount: counted, allowed: asBoolean(raw.remoteImagesAllowed) ?? false };
  }
  return {
    blockedCount: blocked ? asNumber(raw.remoteImageCount) ?? 1 : 0,
    allowed: asBoolean(raw.remoteImagesAllowed) ?? false,
  };
}

export function normalizeEmail(payload: unknown): WebmailEmail {
  const raw = asRecord(unwrap(payload, "email")) ?? {};
  const summary = normalizeSummary(raw);
  if (!summary) {
    throw new WebmailApiError(502, "E_WEBMAIL_BAD_PAYLOAD", "邮件详情缺少 id，无法展示");
  }
  const text =
    asString(raw.textBody) ?? asString(raw.text) ?? asString(raw.bodyText) ?? null;
  const html =
    asString(raw.htmlBody) ?? asString(raw.html) ?? asString(raw.bodyHtml) ?? null;
  return {
    ...summary,
    cc: normalizeAddresses(raw.cc),
    bcc: normalizeAddresses(raw.bcc),
    replyTo: normalizeAddresses(raw.replyTo),
    textBody: text,
    htmlBody: html,
    attachments: normalizeAttachments(raw.attachments),
    messageId:
      asString(raw.messageId) ??
      asArray(raw.messageId).find((value): value is string => typeof value === "string") ??
      null,
    inReplyTo:
      asString(raw.inReplyTo) ??
      asArray(raw.inReplyTo).find((value): value is string => typeof value === "string") ??
      null,
    references: asArray(raw.references).filter(
      (reference): reference is string => typeof reference === "string",
    ),
    remoteImages: normalizeRemoteImages(raw),
  };
}

export function normalizeIdentities(payload: unknown): WebmailIdentity[] {
  return pickArray(payload, ["identities", "items", "list"])
    .map((item): WebmailIdentity | null => {
      const raw = asRecord(item);
      if (!raw) return null;
      const id = asString(raw.id);
      const email = asString(raw.email);
      if (!id || !email) return null;
      return {
        id,
        name: asString(raw.name),
        email,
        textSignature: asString(raw.textSignature),
        htmlSignature: asString(raw.htmlSignature),
      };
    })
    .filter((identity): identity is WebmailIdentity => identity !== null);
}

export function normalizeSendResponse(payload: unknown): WebmailSendResponse {
  const raw = asRecord(unwrap(payload, "result")) ?? {};
  return {
    ok: true,
    emailId: asString(raw.emailId) ?? "",
    submissionId: asString(raw.submissionId) ?? "",
    sent: asBoolean(raw.sent) ?? true,
    sentError: asString(raw.sentError),
    sentAt: asString(raw.sentAt),
    deliveryStatus:
      (asRecord(raw.deliveryStatus) as unknown as WebmailDeliveryStatus | null) ?? null,
  };
}

// —— URL ——

export function webmailEmailsQuery(query: WebmailEmailQuery): string {
  const params = new URLSearchParams();
  if (query.mailbox) params.set("mailbox", query.mailbox);
  params.set("position", String(query.position ?? 0));
  params.set("limit", String(query.limit ?? 30));
  if (query.search) params.set("search", query.search);
  if (query.thread) params.set("thread", query.thread);
  if (query.unread) params.set("unread", "1");
  if (query.starred) params.set("starred", "1");
  return params.toString();
}

export function webmailEmailPath(id: string, options: { remoteImages?: boolean } = {}): string {
  const path = `/api/mail/webmail/emails/${encodeURIComponent(id)}`;
  return withWebmailMailboxScope(options.remoteImages ? `${path}?remoteImages=1` : path);
}

/** 附件下载走 BFF 代理；`name` 让浏览器保存为原始文件名。URL 令牌模式下 <a href> 无法设头，追加 token 查询。 */
export function webmailAttachmentUrl(blobId: string, name?: string): string {
  const params = new URLSearchParams({ blobId });
  if (name) params.set("name", name);
  return withUrlTokenQuery(withWebmailMailboxScope(`/api/mail/webmail/attachments?${params.toString()}`));
}

export const webmailEventsPath = "/api/mail/webmail/events";

/** 当前作用域下的 SSE 地址（代读时带 `mailboxId`；URL 令牌模式下 EventSource 无法设头，追加 token 查询）。 */
export function webmailEventsUrl(): string {
  return withUrlTokenQuery(withWebmailMailboxScope(webmailEventsPath));
}

/** 客户端幂等键（失败重试复用；成功后换新）。 */
export function newIdempotencyKey(): string {
  if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") {
    return crypto.randomUUID();
  }
  return `webmail-${Date.now()}-${Math.random().toString(36).slice(2, 10)}`;
}

// —— API ——

export const webmailApi = {
  session: async (): Promise<WebmailSession> =>
    normalizeSession(await webmailFetch<unknown>("/api/mail/webmail/session")),

  mailboxes: async (): Promise<WebmailMailboxResponse> =>
    normalizeMailboxes(await webmailFetch<unknown>("/api/mail/webmail/mailboxes")),

  createMailbox: async (input: WebmailMailboxInput): Promise<WebmailMailboxResult> => {
    const payload = await webmailFetch<unknown>("/api/mail/webmail/mailboxes", {
      method: "POST",
      body: JSON.stringify(input),
    });
    const raw = asRecord(unwrap(payload, "mailbox")) ?? asRecord(payload) ?? {};
    const id = asString(raw.id);
    const name = asString(raw.name);
    if (!id || !name) {
      throw new WebmailApiError(502, "E_WEBMAIL_BAD_PAYLOAD", "标签创建响应缺少 id/name");
    }
    return { id, name, role: asString(raw.role), parentId: asString(raw.parentId) };
  },

  renameMailbox: async (id: string, name: string): Promise<WebmailMailboxResult> => {
    const payload = await webmailFetch<unknown>(
      `/api/mail/webmail/mailboxes/${encodeURIComponent(id)}`,
      { method: "PATCH", body: JSON.stringify({ name }) },
    );
    const raw = asRecord(unwrap(payload, "mailbox")) ?? asRecord(payload) ?? {};
    return {
      id: asString(raw.id) ?? id,
      name: asString(raw.name) ?? name,
      role: asString(raw.role),
      parentId: asString(raw.parentId),
    };
  },

  deleteMailbox: (id: string): Promise<{ ok: true }> =>
    webmailFetch<{ ok: true }>(`/api/mail/webmail/mailboxes/${encodeURIComponent(id)}`, {
      method: "DELETE",
    }),

  updateEmailLabels: (id: string, input: WebmailEmailLabelsInput): Promise<{ ok: true }> =>
    webmailFetch<{ ok: true }>(`/api/mail/webmail/emails/${encodeURIComponent(id)}/mailboxes`, {
      method: "POST",
      body: JSON.stringify(input),
    }),

  emails: async (query: WebmailEmailQuery): Promise<WebmailEmailsResponse> =>
    normalizeEmails(
      await webmailFetch<unknown>(`/api/mail/webmail/emails?${webmailEmailsQuery(query)}`),
    ),

  email: async (id: string, options: { remoteImages?: boolean } = {}): Promise<WebmailEmail> =>
    normalizeEmail(await webmailFetch<unknown>(webmailEmailPath(id, options))),

  identities: async (): Promise<WebmailIdentity[]> =>
    normalizeIdentities(await webmailFetch<unknown>("/api/mail/webmail/identities")),

  setKeywords: (id: string, input: WebmailKeywordInput): Promise<{ ok: true }> => {
    // BFF 接受 JMAP 风格的 keywords 映射；add/remove 在客户端归一，避免两套语义。
    const keywords: Record<string, boolean> = {};
    for (const keyword of input.add ?? []) keywords[keyword] = true;
    for (const keyword of input.remove ?? []) keywords[keyword] = false;
    return webmailFetch<{ ok: true }>(`/api/mail/webmail/emails/${encodeURIComponent(id)}/keywords`, {
      method: "POST",
      body: JSON.stringify({ keywords }),
    });
  },

  recipients: async (limit = 20): Promise<WebmailRecipient[]> => {
    const payload = await webmailFetch<{ items?: WebmailRecipient[] }>(
      `/api/mail/webmail/recipients?limit=${encodeURIComponent(String(limit))}`,
    );
    return (payload.items ?? [])
      .filter(
        (item): item is WebmailRecipient =>
          Boolean(item && typeof item.email === "string" && item.email.trim()),
      )
      .map((item) => ({ name: item.name ?? null, email: item.email.trim() }));
  },

  contacts: async (): Promise<WebmailContact[]> => {
    const payload = await webmailFetch<{ items?: unknown[] }>("/api/mail/webmail/contacts");
    return (payload.items ?? [])
      .map((item): WebmailContact | null => {
        const raw = asRecord(item);
        if (!raw) return null;
        const id = asString(raw.id);
        const emails = asArray(raw.emails)
          .map((email) => asString(email)?.trim() ?? "")
          .filter((email) => email.includes("@"));
        if (!id || emails.length === 0) return null;
        return { id, name: asString(raw.name) ?? null, emails };
      })
      .filter((contact): contact is WebmailContact => contact !== null);
  },

  createContact: async (input: WebmailContactInput): Promise<WebmailContact> => {
    const payload = await webmailFetch<unknown>("/api/mail/webmail/contacts", {
      method: "POST",
      body: JSON.stringify(input),
    });
    const raw = asRecord(unwrap(payload, "contact")) ?? asRecord(payload) ?? {};
    const id = asString(raw.id);
    const emails = asArray(raw.emails)
      .map((email) => asString(email)?.trim() ?? "")
      .filter(Boolean);
    if (!id) {
      throw new WebmailApiError(502, "E_WEBMAIL_BAD_PAYLOAD", "联系人创建响应缺少 id");
    }
    return { id, name: asString(raw.name) ?? null, emails };
  },

  deleteContact: (id: string): Promise<{ ok: true }> =>
    webmailFetch<{ ok: true }>(`/api/mail/webmail/contacts/${encodeURIComponent(id)}`, {
      method: "DELETE",
    }),

  updateIdentitySignature: (id: string, textSignature: string): Promise<{ ok: true }> =>
    webmailFetch<{ ok: true }>(`/api/mail/webmail/identities/${encodeURIComponent(id)}`, {
      method: "PATCH",
      body: JSON.stringify({ textSignature }),
    }),

  move: (id: string, input: WebmailMoveInput): Promise<{ ok: true }> =>
    webmailFetch<{ ok: true }>(`/api/mail/webmail/emails/${encodeURIComponent(id)}/move`, {
      method: "POST",
      body: JSON.stringify(input),
    }),

  send: async (
    input: WebmailSendInput,
    options: { idempotencyKey?: string } = {},
  ): Promise<WebmailSendResponse> => {
    const headers: Record<string, string> = {};
    if (options.idempotencyKey) headers["Idempotency-Key"] = options.idempotencyKey;
    // BFF 的收件人是 {name,email} 对象；UI 只收集地址，这里做一次结构转换。
    const body = {
      ...input,
      to: input.to.map((email) => ({ email })),
      cc: input.cc?.map((email) => ({ email })),
      bcc: input.bcc?.map((email) => ({ email })),
      inReplyTo: input.inReplyTo ? [input.inReplyTo] : undefined,
    };
    return normalizeSendResponse(
      await webmailFetch<unknown>("/api/mail/webmail/send", {
        method: "POST",
        headers,
        body: JSON.stringify(body),
      }),
    );
  },

  saveDraft: async (input: WebmailDraftInput): Promise<WebmailDraftResult> => {
    // The BFF replaces a draft by inserting a fresh snapshot and retiring the
    // previous id; callers must keep the returned id for the next save.
    const body = {
      ...input,
      draftId: input.draftId || undefined,
      to: input.to.map((email) => ({ email })),
      cc: input.cc?.map((email) => ({ email })),
      bcc: input.bcc?.map((email) => ({ email })),
    };
    const payload = await webmailFetch<unknown>("/api/mail/webmail/drafts", {
      method: "POST",
      body: JSON.stringify(body),
    });
    const raw = asRecord(unwrap(payload, "draft")) ?? asRecord(payload) ?? {};
    const id = asString(raw.id);
    if (!id) {
      throw new WebmailApiError(502, "E_WEBMAIL_BAD_PAYLOAD", "草稿保存响应缺少 id");
    }
    return { id, savedAt: asString(raw.savedAt) ?? undefined };
  },

  deleteDraft: (id: string): Promise<{ ok: true }> =>
    webmailFetch<{ ok: true }>(`/api/mail/webmail/drafts/${encodeURIComponent(id)}`, {
      method: "DELETE",
    }),

  uploadAttachment: async (file: File): Promise<WebmailAttachment> => {
    // BFF 以裸字节流接收附件（避免 multipart 在内存中复制 50MB），文件名/类型走 query。
    const params = new URLSearchParams({ name: file.name });
    if (file.type) params.set("type", file.type);
    const payload = await webmailFetch<unknown>(
      `/api/mail/webmail/attachments?${params.toString()}`,
      {
        method: "POST",
        headers: { "Content-Type": file.type || "application/octet-stream" },
        body: file,
      },
    );
    const raw = asRecord(unwrap(payload, "attachment")) ?? asRecord(payload) ?? {};
    const blobId = asString(raw.blobId) ?? asString(raw.id);
    if (!blobId) {
      throw new WebmailApiError(502, "E_WEBMAIL_BAD_PAYLOAD", "附件上传响应缺少 blobId");
    }
    return {
      blobId,
      name: asString(raw.name) ?? file.name,
      type: (asString(raw.type) ?? file.type) || "application/octet-stream",
      size: asNumber(raw.size) ?? file.size,
    };
  },
};
