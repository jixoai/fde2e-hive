// FDE2E Hive web —— 联系线索管理 API（change 2026-12-17-contact-hub）
//
// 契约（与 `server/internal/httpapi/contact*.go` 对齐）：
// - 列表 `GET /api/admin/contact/submissions?status=&type=&q=&page=&pageSize=`
//   → `{ items, total, page, pageSize }`
// - 状态流转 `PATCH /api/admin/contact/submissions/{id}` body `{status}` → `{ok:true}`
// - 导出 `GET /api/admin/contact/export` → CSV Blob（错误体仍是 JSON 错误信封）
// - 订阅 `GET/POST /api/admin/contact/subscriptions`、`DELETE /{id}`
//
// 鉴权只用 Hive 会话 Cookie（`credentials: "include"`），**不再**有独立 admin token；
// 页面/动作的能力门见 `CapabilityGate`（contact:read / write / manage）。
import { ApiError, apiFetch, type ApiErrorPayload } from "@/lib/api";
import type { StatusTone } from "@/lib/status";

export const CONTACT_STATUS_VALUES = ["new", "reached", "won", "archived"] as const;

export type ContactStatus = (typeof CONTACT_STATUS_VALUES)[number];

export type ContactSource = "form" | "email";

export type ContactStatusMeta = {
  tone: StatusTone;
  label: string;
  description: string;
};

/** 线索跟进状态 → 中文标签 + 语义色调（本模块单一映射，页面不写三元/颜色类）。 */
export const CONTACT_STATUS_META: Record<ContactStatus, ContactStatusMeta> = {
  new: { tone: "warning", label: "未处理", description: "新提交，尚未跟进。" },
  reached: { tone: "info", label: "已跟进", description: "已联系或正在推进。" },
  won: { tone: "success", label: "已成交", description: "已转化为客户。" },
  archived: { tone: "neutral", label: "已归档", description: "不再跟进，记录保留供追溯。" },
};

/** 未知状态不直出英文：回退「未知状态」，原始值进 description。 */
export function contactStatusMeta(value: string): ContactStatusMeta {
  return (
    CONTACT_STATUS_META[value as ContactStatus] ?? {
      tone: "neutral",
      label: "未知状态",
      description: `原始状态：${value}`,
    }
  );
}

/** 个人/企业二分：个人线索以 `industry === "个人联系"` 或 `openB` 的 page 标记为准。
 *  API 的 `type` 取值沿用后端契约：`personal` / `company`。 */
export type ContactKind = "personal" | "company";

export type ContactDepartment = {
  name?: string;
  headcount?: number | string | null;
  /** 意向登记表 v2 的部门职责（v1 未发送）。 */
  work?: string;
};

export type ContactPainPoint = {
  task?: string;
  freq?: string;
  hours?: string;
  note?: string;
};

/**
 * 表单 payload（jsonb 对象）。8 基础键 + 3 画像键是本期契约；`departments` 等
 * 更早意向登记表的键保留为可选，避免迁移后的历史线索显示为空。
 */
export type ContactPayload = {
  depts?: ContactDepartment[];
  painPoints?: ContactPainPoint[];
  humanReview?: string;
  expectation?: string;
  scale?: string;
  topics?: string[];
  openA?: string;
  openB?: string;
  profileCompany?: string;
  profileRole?: string;
  profileIndustry?: string;
  departments?: ContactDepartment[];
  [key: string]: unknown;
};

export type ContactSubmission = {
  id: string;
  source: ContactSource;
  company: string;
  industry: string;
  contactName: string;
  contact: string;
  payload: ContactPayload;
  status: ContactStatus;
  createdAt: string;
};

export type ContactSubmissionsPage = {
  total: number;
  page: number;
  pageSize: number;
  items: ContactSubmission[];
};

export type ContactSubscription = {
  id: string;
  email: string;
  active: boolean;
  createdAt: string;
  createdByName?: string;
};

export type ContactSubscriptionsResponse = {
  items: ContactSubscription[];
};

export type ContactListParams = {
  page: number;
  pageSize: number;
  status?: ContactStatus;
  kind?: ContactKind;
  q?: string;
};

export type ContactExportParams = {
  status?: ContactStatus;
  kind?: ContactKind;
  q?: string;
  ids?: string[];
};

export function isContactStatus(value: unknown): value is ContactStatus {
  return (CONTACT_STATUS_VALUES as readonly unknown[]).includes(value);
}

/** jsonb 对象按原样使用；历史迁移行若把 payload 存成字符串则安全解析，坏数据回退空对象。 */
export function contactPayloadOf(
  submission: Pick<ContactSubmission, "payload"> | null | undefined,
): ContactPayload {
  const raw: unknown = submission?.payload;
  if (typeof raw === "string") {
    try {
      const parsed: unknown = JSON.parse(raw);
      return parsed !== null && typeof parsed === "object" ? (parsed as ContactPayload) : {};
    } catch {
      return {};
    }
  }
  return raw !== null && typeof raw === "object" ? (raw as ContactPayload) : {};
}

/** 个人线索标记：沿用官网表单的 `industry=个人联系` 与 `openB` 的 page 标记。 */
export function isPersonalSubmission(
  submission: Pick<ContactSubmission, "industry" | "payload">,
): boolean {
  if (submission.industry.trim() === "个人联系") return true;
  const payload = contactPayloadOf(submission);
  if (payload.mode === "personal") return true;
  const openB = String(payload.openB ?? "").replace(/\s+/g, "");
  return /(^|;)page=contact-personal(;|$)/.test(openB);
}

export function contactKindOf(
  submission: Pick<ContactSubmission, "industry" | "payload">,
): ContactKind {
  return isPersonalSubmission(submission) ? "personal" : "company";
}

/** 列表标题：企业取公司名，个人取昵称；都没有时给不撒谎的占位。 */
export function contactDisplayName(
  submission: Pick<ContactSubmission, "company" | "contactName" | "industry" | "payload">,
): string {
  const company = submission.company?.trim();
  if (company) return company;
  const name = submission.contactName?.trim();
  if (name) return name;
  return isPersonalSubmission(submission) ? "未留昵称" : "未留公司名";
}

function listQuery(params: ContactListParams): string {
  const query = new URLSearchParams({
    page: String(params.page),
    pageSize: String(params.pageSize),
  });
  if (params.status) query.set("status", params.status);
  if (params.kind) query.set("type", params.kind);
  if (params.q) query.set("q", params.q);
  return query.toString();
}

function filterQuery(params: ContactExportParams): string {
  const query = new URLSearchParams();
  if (params.status) query.set("status", params.status);
  if (params.kind) query.set("type", params.kind);
  if (params.q) query.set("q", params.q);
  if (params.ids && params.ids.length > 0) query.set("ids", params.ids.join(","));
  const value = query.toString();
  return value ? `?${value}` : "";
}

/** CSV 导出不是 JSON，不能走 apiFetch；错误体仍按同一 {code,message} 信封映射。 */
async function exportError(response: Response): Promise<ApiError> {
  let payload: Partial<ApiErrorPayload> = {};
  try {
    payload = (await response.json()) as Partial<ApiErrorPayload>;
  } catch {
    payload = {};
  }
  const retryAfter = Number(response.headers.get("Retry-After"));
  return new ApiError(
    response.status,
    payload.code ?? "E_INTERNAL",
    payload.message ?? `请求失败（${response.status}）`,
    Number.isFinite(retryAfter) && retryAfter > 0 ? retryAfter : null,
  );
}

export const contactApi = {
  listSubmissions: (params: ContactListParams) =>
    apiFetch<ContactSubmissionsPage>(
      `/api/admin/contact/submissions?${listQuery(params)}`,
    ),

  updateSubmissionStatus: (id: string, status: ContactStatus) =>
    apiFetch<{ ok: true }>(
      `/api/admin/contact/submissions/${encodeURIComponent(id)}`,
      { method: "PATCH", body: JSON.stringify({ status }) },
    ),

  /** 导出是 text/csv（不是 JSON）：只复用错误信封映射，成功时返回 Blob。
   *  带上当前筛选，导出的 CSV 与列表看到的是同一批线索。 */
  exportSubmissionsCsv: async (params: ContactExportParams = {}): Promise<Blob> => {
    const response = await fetch(`/api/admin/contact/export${filterQuery(params)}`, {
      credentials: "include",
      headers: { Accept: "text/csv" },
    });
    if (!response.ok) {
      throw await exportError(response);
    }
    return response.blob();
  },

  listSubscriptions: () =>
    apiFetch<ContactSubscriptionsResponse>("/api/admin/contact/subscriptions"),

  addSubscription: (email: string) =>
    apiFetch<ContactSubscription>("/api/admin/contact/subscriptions", {
      method: "POST",
      body: JSON.stringify({ email }),
    }),

  deleteSubscription: (id: string) =>
    apiFetch<{ ok: true }>(
      `/api/admin/contact/subscriptions/${encodeURIComponent(id)}`,
      { method: "DELETE" },
    ),
};
