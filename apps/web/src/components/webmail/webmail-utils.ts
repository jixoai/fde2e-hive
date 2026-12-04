// FDE2E Hive web —— Webmail 纯展示辅助（无 React、无请求）
//
// 时间/地址/引用折叠/写信草稿都在这里，组件只做布局与交互。引用折叠是**展示层**
// 能力：BFF 已 sanitize HTML，这里只按 blockquote / Gmail 引用块把它折叠成纯文本，
// 不重新解释或渲染第二份 HTML。
import { differenceInCalendarDays, format, isToday, isYesterday } from "date-fns";
import { zhCN } from "date-fns/locale";

import { formatDateTime } from "@/lib/format";
import { humanizeErrorMessage } from "@/lib/errors";
import type {
  WebmailAddress,
  WebmailAttachment,
  WebmailEmail,
  WebmailMailbox,
} from "@/lib/webmail-api";

export const WEBMAIL_MAX_ATTACHMENT_BYTES = 50_000_000;

export type ComposeMode = "new" | "reply" | "replyAll" | "forward" | "draft";

export type ComposeDraft = {
  mode: ComposeMode;
  /** 逗号/分号分隔的收件人（发送前 parseRecipientList） */
  to: string;
  cc: string;
  bcc: string;
  subject: string;
  text: string;
  inReplyTo: string | null;
  references: string[];
  attachments: WebmailAttachment[];
};

export function senderOf(email: {
  from?: WebmailAddress[];
  replyTo?: WebmailAddress[] | null;
}): WebmailAddress | null {
  return email.replyTo?.[0] ?? email.from?.[0] ?? null;
}

export function formatAddress(address: WebmailAddress | null | undefined): string {
  if (!address) return "未知发件人";
  return address.name?.trim() ? `${address.name} <${address.email}>` : address.email;
}

export function formatAddressList(addresses: WebmailAddress[] | undefined | null): string {
  if (!addresses || addresses.length === 0) return "—";
  return addresses.map((address) => formatAddress(address)).join("、");
}

export function senderLabel(email: {
  from?: WebmailAddress[];
  replyTo?: WebmailAddress[] | null;
}): string {
  const address = senderOf(email);
  if (!address) return "未知发件人";
  return address.name?.trim() || address.email;
}

export function senderInitials(email: {
  from?: WebmailAddress[];
  replyTo?: WebmailAddress[] | null;
}): string {
  const address = senderOf(email);
  const source = address?.name?.trim() || address?.email || "?";
  return Array.from(source)[0]?.toUpperCase() ?? "?";
}

/** 列表时间：刚刚 / N 分钟前 / HH:mm / 昨天 / 周一 / M月d日。 */
export function formatMailTime(value: string | null | undefined, now: Date = new Date()): string {
  if (!value) return "—";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "—";
  const diffMs = now.getTime() - date.getTime();
  if (diffMs >= 0 && diffMs < 60_000) return "刚刚";
  if (diffMs >= 0 && diffMs < 60 * 60_000) {
    return `${Math.max(1, Math.floor(diffMs / 60_000))} 分钟前`;
  }
  if (isToday(date)) return format(date, "HH:mm");
  if (isYesterday(date)) return "昨天";
  const days = differenceInCalendarDays(now, date);
  if (days >= 0 && days < 7) return format(date, "EEE", { locale: zhCN });
  return format(date, "M月d日");
}

export function formatMailDateTime(value: string | null | undefined): string {
  return formatDateTime(value);
}

export function subjectOrPlaceholder(subject: string | null | undefined): string {
  return subject?.trim() || "（无主题）";
}

export function previewOrPlaceholder(preview: string | null | undefined): string {
  return preview?.trim() || "（无正文预览）";
}

export function unreadBadgeCount(count: number | null | undefined): string | null {
  const value = typeof count === "number" && Number.isFinite(count) ? count : 0;
  if (value <= 0) return null;
  return value > 99 ? "99+" : String(value);
}

export function attachmentExtension(name: string): string {
  const match = /\.([a-z0-9]{1,8})$/i.exec(name.trim());
  return match ? match[1].toUpperCase() : "FILE";
}

/** 邮箱排序：系统 role 在前（收件箱→草稿→已发送→归档→垃圾→已删除），自定义文件夹殿后。 */
const MAILBOX_ROLE_ORDER = ["inbox", "drafts", "sent", "archive", "junk", "trash"];

export function sortMailboxes(mailboxes: WebmailMailbox[]): WebmailMailbox[] {
  return [...mailboxes].sort((left, right) => {
    const leftIndex = left.role ? MAILBOX_ROLE_ORDER.indexOf(left.role) : -1;
    const rightIndex = right.role ? MAILBOX_ROLE_ORDER.indexOf(right.role) : -1;
    const leftRank = leftIndex >= 0 ? leftIndex : MAILBOX_ROLE_ORDER.length + 1;
    const rightRank = rightIndex >= 0 ? rightIndex : MAILBOX_ROLE_ORDER.length + 1;
    if (leftRank !== rightRank) return leftRank - rightRank;
    return (left.sortOrder ?? 0) - (right.sortOrder ?? 0);
  });
}

const MAILBOX_ROLE_LABELS: Record<string, string> = {
  inbox: "收件箱",
  drafts: "草稿箱",
  sent: "已发送",
  archive: "归档",
  junk: "垃圾邮件",
  trash: "已删除",
};

/** 系统文件夹用产品语言展示；自定义文件夹保留用户命名。 */
export function mailboxDisplayName(mailbox: WebmailMailbox): string {
  return (mailbox.role && MAILBOX_ROLE_LABELS[mailbox.role]) || mailbox.name || mailbox.id;
}

export function findMailboxByRole(
  mailboxes: WebmailMailbox[],
  role: string,
): WebmailMailbox | null {
  return mailboxes.find((mailbox) => mailbox.role === role) ?? null;
}

// —— 收件人 ——

const EMAIL_PATTERN = /^[^\s@<>{}]+@[^\s@<>{}]+\.[^\s@<>{}]+$/;

export function isValidEmail(value: string): boolean {
  return EMAIL_PATTERN.test(value.trim());
}

/** 逗号/分号/换行分隔 → 去重地址列表（保留用户输入顺序）。 */
export function parseRecipientList(value: string): string[] {
  const parts = value
    .split(/[,;，；\n]+/)
    .map((part) => part.trim())
    .filter(Boolean);
  const seen = new Set<string>();
  const result: string[] = [];
  for (const part of parts) {
    // 允许 `Name <a@b.com>` 形态，取尖括号内地址。
    const match = /<([^>]+)>/.exec(part);
    const email = (match?.[1] ?? part).trim();
    const key = email.toLowerCase();
    if (!email || seen.has(key)) continue;
    seen.add(key);
    result.push(email);
  }
  return result;
}

export function invalidRecipients(value: string): string[] {
  return parseRecipientList(value).filter((email) => !isValidEmail(email));
}

// —— 引用折叠 ——

function htmlToText(html: string): string {
  if (typeof DOMParser === "undefined") {
    return html.replace(/<[^>]*>/g, " ").replace(/\s+/g, " ").trim();
  }
  const doc = new DOMParser().parseFromString(html, "text/html");
  return (doc.body.textContent ?? "").replace(/\u00a0/g, " ").trim();
}

export type QuotedContent = {
  mainHtml: string | null;
  mainText: string;
  quoteText: string | null;
};

/** HTML 正文：剥离 blockquote/Gmail 引用块，主体进 sandbox iframe，引用折叠为纯文本。 */
export function splitQuotedHtml(html: string): { mainHtml: string; quoteText: string | null } {
  if (typeof DOMParser === "undefined") return { mainHtml: html, quoteText: null };
  const doc = new DOMParser().parseFromString(html, "text/html");
  const body = doc.body;
  const originalText = (body.textContent ?? "").trim();
  if (!originalText) return { mainHtml: html, quoteText: null };

  const quotes = Array.from(
    body.querySelectorAll("blockquote, .gmail_quote, .protonmail_quote, #divRplyFwdMsg"),
  );
  if (quotes.length === 0) return { mainHtml: html, quoteText: null };

  const quoteText = quotes
    .map((node) => htmlToText(node.outerHTML))
    .filter(Boolean)
    .join("\n\n");
  // 外层容器可能包住内层 blockquote；remove 幂等，已随父节点移除的子节点无副作用。
  for (const node of quotes) node.remove();

  const mainText = (body.textContent ?? "").replace(/\u00a0/g, " ").trim();
  if (!mainText) return { mainHtml: html, quoteText: null };
  return { mainHtml: body.innerHTML, quoteText: quoteText || null };
}

const QUOTE_START = /^\s*>|^On .+wrote:\s*$|^-{2,}\s*Original Message\s*-{2,}$|^在 .+ 写道[:：]\s*$/i;

/** 纯文本正文：首个引用标记之后折叠。 */
export function splitQuotedText(text: string): { mainText: string; quoteText: string | null } {
  const lines = text.split(/\r?\n/);
  const index = lines.findIndex((line) => QUOTE_START.test(line));
  if (index <= 0) return { mainText: text, quoteText: null };
  const mainText = lines.slice(0, index).join("\n").trimEnd();
  const quoteText = lines.slice(index).join("\n").trim();
  if (!mainText || !quoteText) return { mainText: text, quoteText: null };
  return { mainText, quoteText };
}

export function splitQuotedContent(email: {
  htmlBody?: string | null;
  textBody?: string | null;
}): QuotedContent {
  if (email.htmlBody) {
    const html = splitQuotedHtml(email.htmlBody);
    return {
      mainHtml: html.mainHtml,
      mainText: htmlToText(html.mainHtml),
      quoteText: html.quoteText,
    };
  }
  const text = splitQuotedText(email.textBody ?? "");
  return { mainHtml: null, mainText: text.mainText, quoteText: text.quoteText };
}

// —— 写信草稿 ——

function ensureSubjectPrefix(subject: string | null | undefined, mode: ComposeMode): string {
  const value = subject?.trim() ?? "";
  if (mode === "reply" || mode === "replyAll") {
    return /^re:/i.test(value) ? value : `Re: ${value}`.trim();
  }
  if (mode === "forward") {
    return /^fwd?:/i.test(value) ? value : `Fwd: ${value}`.trim();
  }
  return value;
}

function quoteForCompose(email: WebmailEmail): string {
  const body = email.textBody?.trim() || htmlToText(email.htmlBody ?? "");
  if (!body) return "";
  const max = 8000;
  const truncated = body.length > max ? `${body.slice(0, max)}\n…（引用已截断）` : body;
  const quoted = truncated
    .split(/\r?\n/)
    .map((line) => `> ${line}`)
    .join("\n");
  const attribution = `在 ${formatMailDateTime(email.receivedAt)}，${formatAddress(
    senderOf(email),
  )} 写道：`;
  return `\n\n${attribution}\n${quoted}`;
}

function uniqueAddressStrings(addresses: WebmailAddress[], exclude: string): string[] {
  const seen = new Set<string>([exclude.toLowerCase()]);
  const result: string[] = [];
  for (const address of addresses) {
    const key = address.email.toLowerCase();
    if (!key || seen.has(key)) continue;
    seen.add(key);
    result.push(address.email);
  }
  return result;
}

export function buildComposeDraft(options: {
  mode: ComposeMode;
  email?: WebmailEmail | null;
  selfAddress: string;
}): ComposeDraft {
  const { mode, email, selfAddress } = options;
  if (mode === "new" || !email) {
    return {
      mode,
      to: "",
      cc: "",
      bcc: "",
      subject: "",
      text: "",
      inReplyTo: null,
      references: [],
      attachments: [],
    };
  }

  if (mode === "draft") {
    return {
      mode,
      to: (email.to ?? []).map((address) => address.email).join(", "),
      cc: (email.cc ?? []).map((address) => address.email).join(", "),
      bcc: (email.bcc ?? []).map((address) => address.email).join(", "),
      subject: email.subject ?? "",
      // A saved draft already contains the signature (and any quote); do not
      // re-insert either when reopening it.
      text: email.textBody?.trim() || htmlToText(email.htmlBody ?? ""),
      inReplyTo: email.inReplyTo ?? null,
      references: email.references ?? [],
      attachments: (email.attachments ?? []).filter(
        (attachment) => attachment.disposition !== "inline",
      ),
    };
  }

  const sender = senderOf(email);
  const inReplyTo = email.messageId ?? null;
  const references = [...(email.references ?? []), email.messageId].filter(
    (reference): reference is string => Boolean(reference),
  );

  if (mode === "forward") {
    const header = [
      "---------- 转发邮件 ----------",
      `发件人：${formatAddress(sender)}`,
      `收件人：${formatAddressList(email.to)}`,
      `时间：${formatMailDateTime(email.receivedAt)}`,
      `主题：${subjectOrPlaceholder(email.subject)}`,
      "",
    ].join("\n");
    const body = email.textBody?.trim() || htmlToText(email.htmlBody ?? "");
    return {
      mode,
      to: "",
      cc: "",
      bcc: "",
      subject: ensureSubjectPrefix(email.subject, mode),
      text: `${header}${body}`,
      inReplyTo,
      references,
      attachments: (email.attachments ?? []).filter(
        (attachment) => attachment.disposition !== "inline",
      ),
    };
  }

  const to =
    mode === "reply"
      ? uniqueAddressStrings(sender ? [sender] : [], selfAddress)
      : uniqueAddressStrings([...(email.from ?? []), ...(email.to ?? [])], selfAddress);
  const cc =
    mode === "replyAll" ? uniqueAddressStrings(email.cc ?? [], selfAddress) : [];

  return {
    mode,
    to: to.join(", "),
    cc: cc.join(", "),
    bcc: "",
    subject: ensureSubjectPrefix(email.subject, mode),
    text: quoteForCompose(email),
    inReplyTo,
    references,
    attachments: [],
  };
}

/** Webmail 已知错误码的人话兜底：服务端已给中文时优先保留，否则用这里。 */
const WEBMAIL_ERROR_COPY: Readonly<Record<string, string>> = {
  E_WEBMAIL_UNAVAILABLE: "邮件服务暂时不可用，请稍后重试。",
  E_WEBMAIL_MAILBOX_MISSING: "当前账号还没有工作邮箱；管理员开通后会自动出现。",
  E_WEBMAIL_MAILBOX_PENDING: "邮箱正在开通，通常几秒内完成；请稍后刷新。",
  E_WEBMAIL_FORBIDDEN: "当前账号没有访问工作邮箱的权限；请联系管理员确认开通状态。",
  E_WEBMAIL_ACCOUNT_INVALID: "邮箱账号状态异常；请联系管理员处理。",
  E_WEBMAIL_NOT_FOUND: "这封邮件不存在或已被删除，请刷新列表后重试。",
  E_WEBMAIL_INVALID: "邮件请求内容有误，请检查后重试。",
  E_WEBMAIL_TOO_LARGE: "附件超过大小上限，请移除大文件或改用共享链接。",
  E_WEBMAIL_RATE_LIMITED: "请求过于频繁，请稍后再试。",
  E_WEBMAIL_SEND_LIMIT: "今日发送额度已用完，UTC 00:00 重置后再试。",
  E_WEBMAIL_SEND_FAILED: "邮件暂时无法提交，请稍后重试；草稿与附件已保留。",
  E_WEBMAIL_UPSTREAM: "邮件服务暂时不可用，请稍后重试。",
  E_WEBMAIL_AUTH: "邮箱登录凭据已失效；请联系管理员重新设置密码。",
  E_WEBMAIL_BAD_PAYLOAD: "邮件服务返回的数据不完整，请重试；持续出现请联系管理员。",
};

/**
 * Webmail 错误 → 一级视图人话。中文业务原句优先；英文原文、内部 slug 与
 * `E_*` 码只应出现在「技术详情」/错误码折叠行，不直接当主文案。
 */
export function webmailErrorMessage(error: unknown, fallback: string): string {
  const human = humanizeErrorMessage(error, "");
  if (human) return human;
  const code =
    error && typeof error === "object" && "code" in error
      ? String((error as { code?: unknown }).code ?? "")
      : "";
  return WEBMAIL_ERROR_COPY[code] ?? fallback;
}
