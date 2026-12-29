// FDE2E Hive web —— 域名管理 API 适配（契约与 server/internal/httpapi/domains.go 一致）
//
// 域名与解析记录实时从 AliDNS 读写（不落库）；域名通道绑定通用阿里云 RAM 账户
// （凭据只写不读，响应只回掩码）。
import { apiFetch } from "@/lib/api";

export type DomainChannelStatus = "active" | "disabled";

/** 域名通道可选的 RAM 账户摘要（GET /api/domains/ram-accounts；不含密钥）。 */
export type DomainRamAccount = {
  id: string;
  name: string;
  description: string;
  accessKeyIdMask: string;
  status: DomainChannelStatus;
};

export type DomainChannel = {
  id: string;
  name: string;
  provider: string;
  ramAccountId: string;
  ramAccountName: string;
  ramAccountStatus: DomainChannelStatus;
  accessKeyIdMask: string;
  secretsConfigured: boolean;
  endpoint: string;
  status: DomainChannelStatus;
  priority: number;
  lastCheckedAt: string | null;
  lastCheckOk: boolean | null;
  createdAt: string;
  updatedAt: string;
};

export type DomainChannelInput = {
  name: string;
  provider?: string;
  ramAccountId: string;
  endpoint?: string;
  status?: string;
  priority?: number;
};

export type DomainChannelPatch = Partial<DomainChannelInput>;

export type DomainChannelTestResult = {
  ok: boolean;
  provider: string;
  latencyMs: number;
  checkedAt?: string;
};

export type DnsDomain = {
  domainName: string;
  domainId: string;
  channelId: string;
  channelName: string;
};

export type DnsRecord = {
  recordId: string;
  domainName?: string;
  rr: string;
  type: string;
  value: string;
  ttl: number;
  priority: number;
  line: string;
  status: string;
};

export type DnsRecordInput = {
  channelId?: string;
  rr: string;
  type: string;
  value: string;
  ttl?: number;
  priority?: number;
  line?: string;
};

type Paged<T> = { items: T[]; total: number; page: number; pageSize: number };

export type DnsDomainQuery = {
  channelId?: string;
  keyword?: string;
  page?: number;
  pageSize?: number;
};

export type DnsRecordQuery = {
  channelId?: string;
  rrKeyword?: string;
  typeKeyword?: string;
  valueKeyword?: string;
  page?: number;
  pageSize?: number;
};

const enc = encodeURIComponent;

function pageParams(page: number | undefined, pageSize: number | undefined): URLSearchParams {
  const params = new URLSearchParams();
  params.set("page", String(page ?? 1));
  params.set("pageSize", String(pageSize ?? 20));
  return params;
}

export const domainsApi = {
  ramAccounts: () =>
    apiFetch<{ items: DomainRamAccount[] }>("/api/domains/ram-accounts"),

  channels: () => apiFetch<{ items: DomainChannel[] }>("/api/domains/channels"),
  createChannel: (input: DomainChannelInput) =>
    apiFetch<{ channel: DomainChannel }>("/api/domains/channels", {
      method: "POST",
      body: JSON.stringify(input),
    }),
  updateChannel: (id: string, input: DomainChannelPatch) =>
    apiFetch<{ channel: DomainChannel }>(`/api/domains/channels/${enc(id)}`, {
      method: "PUT",
      body: JSON.stringify(input),
    }),
  deleteChannel: (id: string) =>
    apiFetch<{ ok: boolean }>(`/api/domains/channels/${enc(id)}`, { method: "DELETE" }),
  testChannel: (id: string) =>
    apiFetch<DomainChannelTestResult>(`/api/domains/channels/${enc(id)}/test`, {
      method: "POST",
    }),

  domains: (query: DnsDomainQuery = {}) => {
    const params = pageParams(query.page, query.pageSize);
    if (query.channelId) params.set("channelId", query.channelId);
    if (query.keyword) params.set("keyword", query.keyword);
    return apiFetch<Paged<DnsDomain>>(`/api/domains?${params.toString()}`);
  },

  records: (domainName: string, query: DnsRecordQuery = {}) => {
    const params = pageParams(query.page, query.pageSize);
    if (query.channelId) params.set("channelId", query.channelId);
    if (query.rrKeyword) params.set("rrKeyword", query.rrKeyword);
    if (query.typeKeyword) params.set("typeKeyword", query.typeKeyword);
    if (query.valueKeyword) params.set("valueKeyword", query.valueKeyword);
    return apiFetch<Paged<DnsRecord>>(
      `/api/domains/${enc(domainName)}/records?${params.toString()}`,
    );
  },
  createRecord: (domainName: string, input: DnsRecordInput) =>
    apiFetch<{ record: DnsRecord }>(`/api/domains/${enc(domainName)}/records`, {
      method: "POST",
      body: JSON.stringify(input),
    }),
  updateRecord: (recordId: string, input: DnsRecordInput) =>
    apiFetch<{ record: DnsRecord }>(`/api/domains/records/${enc(recordId)}`, {
      method: "PUT",
      body: JSON.stringify(input),
    }),
  deleteRecord: (recordId: string, channelId?: string) => {
    const query = channelId ? `?channelId=${enc(channelId)}` : "";
    return apiFetch<{ ok: boolean }>(`/api/domains/records/${enc(recordId)}${query}`, {
      method: "DELETE",
    });
  },
};
