// FDE2E Hive web —— 短信标准服务 API 适配（契约与 server/internal/httpapi/sms.go 一致）
//
// 权限口径：只认全局能力 sms:read（查看）/sms:send（发送、消息状态同步）/
// sms:write（配置模板/签名、提交阿里云审核、从阿里云同步）/sms:admin（分组、通道管理）
// 与 admin 直通；不存在分组角色/成员。审核归阿里云，本地状态只由阿里云同步。
// 密钥/号码/正文/模板参数永远只回掩码。
import { apiFetch } from "@/lib/api";

export type SmsGroup = {
  id: string;
  slug: string;
  name: string;
  description: string;
  status: "active" | "disabled";
  channelCount: number;
  signatureCount: number;
  templateCount: number;
  createdAt: string;
  updatedAt: string;
};

export type SmsChannelConfig = {
  defaultSignName?: string;
};

export type SmsRamAccountStatus = "active" | "disabled";

/** 短信通道可选的 RAM 账户摘要（GET /api/sms/ram-accounts；不含 region/endpoint/密钥）。 */
export type SmsRamAccount = {
  id: string;
  name: string;
  description: string;
  accessKeyIdMask: string;
  status: SmsRamAccountStatus;
};

export type SmsChannel = {
  id: string;
  groupId: string;
  name: string;
  provider: string;
  region: string;
  endpoint: string;
  ramAccountId: string;
  ramAccountName: string;
  ramAccountStatus: SmsRamAccountStatus;
  config: SmsChannelConfig;
  secretsConfigured: boolean;
  accessKeyIdMask: string;
  status: "draft" | "active" | "disabled";
  priority: number;
  createdAt: string;
  updatedAt: string;
};

export type SmsSignature = {
  id: string;
  groupId: string;
  name: string;
  provider: string;
  status: "draft" | "submitted" | "approved" | "rejected" | "disabled";
  notes: string;
  createdAt: string;
  updatedAt: string;
};

export type SmsVariableSpec = {
  key: string;
  required: boolean;
  maxLength?: number;
};

export type SmsProviderRefs = {
  aliyun?: { templateCode?: string; signName?: string };
};

export type SmsTemplate = {
  id: string;
  groupId: string;
  name: string;
  description: string;
  category: "otp" | "notification" | "marketing";
  content: string;
  variables: SmsVariableSpec[];
  status: "draft" | "submitted" | "approved" | "rejected" | "disabled";
  providerRefs: SmsProviderRefs;
  version: number;
  createdAt: string;
  updatedAt: string;
};


export type SmsMessage = {
  id: string;
  groupId: string;
  channelId: string | null;
  signatureId: string | null;
  templateId: string | null;
  provider: string;
  providerMessageId: string | null;
  providerRequestId: string | null;
  toMasked: string;
  bodyMasked: string;
  status: "sent" | "delivered" | "failed" | "delivery_failed";
  errorCode: string | null;
  errorMessage: string | null;
  requestId: string | null;
  sentAt: string | null;
  deliveredAt: string | null;
  createdAt: string;
  updatedAt: string;
  attempts?: Array<{
    id: string;
    attempt: number;
    provider: string;
    status: string;
    errorCode: string | null;
    errorMessage: string | null;
    createdAt: string;
  }>;
};

export type SmsUsageSummary = {
  total: number;
  sent: number;
  delivered: number;
  failed: number;
  deliveryFailed: number;
  segments: number;
};

export type SmsUsageBreakdown = {
  provider: string;
  groupId: string;
  outcome: string;
  count: number;
  segments: number;
};

/** bucket=day 时后端返回的按 UTC 日分桶序列（空桶省略，升序；求和等于 summary）。 */
export type SmsUsageDayBucket = {
  day: string;
  total: number;
  sent: number;
  delivered: number;
  failed: number;
  deliveryFailed: number;
  segments: number;
};

export type SmsGroupInput = {
  slug: string;
  name: string;
  description?: string;
};

export type SmsChannelInput = {
  name: string;
  provider?: string;
  region?: string;
  endpoint?: string;
  ramAccountId: string;
  config?: SmsChannelConfig;
  status?: string;
  priority?: number;
};

export type SmsChannelPatch = Partial<SmsChannelInput>;

export type SmsSignatureInput = { name: string; provider?: string; notes?: string };

export type SmsTemplateInput = {
  name: string;
  description?: string;
  category?: string;
  content: string;
  providerRefs?: SmsProviderRefs;
};

/** 提交模板到阿里云审核（POST /api/sms/templates/{id}/submit）。 */
export type SmsTemplateSubmitInput = {
  signName?: string;
  remark?: string;
  templateRule?: string;
};

/** 提交签名到阿里云审核（POST /api/sms/signatures/{id}/submit）。 */
export type SmsSignatureSubmitInput = {
  qualificationId: number;
  signSource: number;
  signType?: number;
  remark?: string;
};

/** 从阿里云拉取列表对账的结果（sync-remote 模板/签名同形；明细只含安全字段）。 */
export type SmsRemoteSyncAction = "imported" | "updated" | "unchanged" | "skipped";
export type SmsRemoteSyncItem = {
  key: string;
  name: string;
  status: string;
  action: SmsRemoteSyncAction;
};
export type SmsRemoteSyncResult = {
  imported: number;
  updated: number;
  unchanged: number;
  skipped: number;
  items: SmsRemoteSyncItem[];
};

export type SmsSendPayload = {
  groupId: string;
  templateId: string;
  to: string;
  params?: Record<string, string>;
  requestId?: string;
  signatureId?: string;
  signatureName?: string;
  channelId?: string;
};

const enc = encodeURIComponent;

export const smsApi = {
  groups: () => apiFetch<{ items: SmsGroup[]; total: number }>("/api/sms/groups"),
  createGroup: (input: SmsGroupInput) =>
    apiFetch<{ group: SmsGroup }>("/api/sms/groups", {
      method: "POST",
      body: JSON.stringify(input),
    }),
  updateGroup: (id: string, input: { name?: string; description?: string; status?: string }) =>
    apiFetch<{ group: SmsGroup }>(`/api/sms/groups/${enc(id)}`, {
      method: "PATCH",
      body: JSON.stringify(input),
    }),
  deleteGroup: (id: string) =>
    apiFetch<{ ok: boolean }>(`/api/sms/groups/${enc(id)}`, { method: "DELETE" }),

  ramAccounts: () => apiFetch<{ items: SmsRamAccount[] }>("/api/sms/ram-accounts"),

  channels: (groupId: string) =>
    apiFetch<{ items: SmsChannel[] }>(`/api/sms/groups/${enc(groupId)}/channels`),
  createChannel: (groupId: string, input: SmsChannelInput) =>
    apiFetch<{ channel: SmsChannel }>(`/api/sms/groups/${enc(groupId)}/channels`, {
      method: "POST",
      body: JSON.stringify(input),
    }),
  updateChannel: (id: string, input: SmsChannelPatch) =>
    apiFetch<{ channel: SmsChannel }>(`/api/sms/channels/${enc(id)}`, {
      method: "PUT",
      body: JSON.stringify(input),
    }),
  deleteChannel: (id: string) =>
    apiFetch<{ ok: boolean }>(`/api/sms/channels/${enc(id)}`, { method: "DELETE" }),
  testChannel: (id: string) =>
    apiFetch<{ ok: boolean; provider: string; latencyMs: number }>(
      `/api/sms/channels/${enc(id)}/test`,
      { method: "POST" },
    ),

  signatures: (groupId: string) =>
    apiFetch<{ items: SmsSignature[] }>(`/api/sms/groups/${enc(groupId)}/signatures`),
  createSignature: (groupId: string, input: SmsSignatureInput) =>
    apiFetch<{ signature: SmsSignature }>(`/api/sms/groups/${enc(groupId)}/signatures`, {
      method: "POST",
      body: JSON.stringify(input),
    }),
  updateSignature: (id: string, input: { name?: string; notes?: string }) =>
    apiFetch<{ signature: SmsSignature }>(`/api/sms/signatures/${enc(id)}`, {
      method: "PUT",
      body: JSON.stringify(input),
    }),
  submitSignature: (id: string, input: SmsSignatureSubmitInput) =>
    apiFetch<{ signature: SmsSignature }>(`/api/sms/signatures/${enc(id)}/submit`, {
      method: "POST",
      body: JSON.stringify(input),
    }),
  syncSignature: (id: string) =>
    apiFetch<{ signature: SmsSignature; changed: boolean }>(
      `/api/sms/signatures/${enc(id)}/sync`,
      { method: "POST" },
    ),
  syncRemoteSignatures: (groupId: string) =>
    apiFetch<SmsRemoteSyncResult>(
      `/api/sms/groups/${enc(groupId)}/signatures/sync-remote`,
      { method: "POST" },
    ),
  deleteSignature: (id: string) =>
    apiFetch<{ ok: boolean }>(`/api/sms/signatures/${enc(id)}`, { method: "DELETE" }),

  templates: (groupId: string) =>
    apiFetch<{ items: SmsTemplate[] }>(`/api/sms/groups/${enc(groupId)}/templates`),
  createTemplate: (groupId: string, input: SmsTemplateInput) =>
    apiFetch<{ template: SmsTemplate }>(`/api/sms/groups/${enc(groupId)}/templates`, {
      method: "POST",
      body: JSON.stringify(input),
    }),
  updateTemplate: (id: string, input: Partial<SmsTemplateInput>) =>
    apiFetch<{ template: SmsTemplate }>(`/api/sms/templates/${enc(id)}`, {
      method: "PUT",
      body: JSON.stringify(input),
    }),
  submitTemplate: (id: string, input: SmsTemplateSubmitInput = {}) =>
    apiFetch<{ template: SmsTemplate; note?: string }>(`/api/sms/templates/${enc(id)}/submit`, {
      method: "POST",
      body: JSON.stringify(input),
    }),
  syncTemplate: (id: string) =>
    apiFetch<{ template: SmsTemplate; changed: boolean }>(
      `/api/sms/templates/${enc(id)}/sync`,
      { method: "POST" },
    ),
  syncRemoteTemplates: (groupId: string) =>
    apiFetch<SmsRemoteSyncResult>(
      `/api/sms/groups/${enc(groupId)}/templates/sync-remote`,
      { method: "POST" },
    ),
  deleteTemplate: (id: string) =>
    apiFetch<{ ok: boolean }>(`/api/sms/templates/${enc(id)}`, { method: "DELETE" }),

  send: (payload: SmsSendPayload) =>
    apiFetch<{ message: SmsMessage; duplicate: boolean }>("/api/sms/send", {
      method: "POST",
      body: JSON.stringify(payload),
    }),

  messages: (query: {
    groupId?: string;
    status?: string;
    requestId?: string;
    page?: number;
    pageSize?: number;
  }) => {
    const params = new URLSearchParams();
    if (query.groupId) params.set("groupId", query.groupId);
    if (query.status) params.set("status", query.status);
    if (query.requestId) params.set("requestId", query.requestId);
    params.set("page", String(query.page ?? 1));
    params.set("pageSize", String(query.pageSize ?? 20));
    return apiFetch<{ items: SmsMessage[]; total: number; page: number; pageSize: number }>(
      `/api/sms/messages?${params.toString()}`,
    );
  },
  message: (id: string) =>
    apiFetch<{ message: SmsMessage }>(`/api/sms/messages/${enc(id)}`),
  syncMessage: (id: string) =>
    apiFetch<{ message: SmsMessage; synced: boolean; changed: boolean }>(
      `/api/sms/messages/${enc(id)}/sync`,
      { method: "POST" },
    ),

  usage: (query: { groupId?: string; from?: string; to?: string; bucket?: "day" } = {}) => {
    const params = new URLSearchParams();
    if (query.groupId) params.set("groupId", query.groupId);
    if (query.from) params.set("from", query.from);
    if (query.to) params.set("to", query.to);
    if (query.bucket) params.set("bucket", query.bucket);
    const qs = params.toString();
    return apiFetch<{
      summary: SmsUsageSummary;
      items: SmsUsageBreakdown[];
      series?: SmsUsageDayBucket[];
    }>(`/api/sms/usage${qs ? `?${qs}` : ""}`);
  },
};
