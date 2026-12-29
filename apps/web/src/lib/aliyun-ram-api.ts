// FDE2E Hive web —— 阿里云 RAM 账户管理 API 适配（契约与 server/internal/httpapi/aliyun_ram.go 一致）
//
// 管理面（仅 admin）。AccessKeyId / AccessKeySecret 只写不读：请求可携带明文，
// 响应永远只回掩码（accessKeyIdMask / secretsConfigured），服务端 AES-256-GCM 加密落库。
import { apiFetch } from "@/lib/api";

export type AliyunRamStatus = "active" | "disabled";

export type AliyunRamAccount = {
  id: string;
  name: string;
  description: string;
  accessKeyIdMask: string;
  secretsConfigured: boolean;
  region: string;
  endpoint: string;
  status: AliyunRamStatus;
  channelCount: number;
  lastCheckedAt: string | null;
  lastCheckOk: boolean | null;
  createdAt: string;
  updatedAt: string;
};

export type AliyunRamAccountCreateInput = {
  name: string;
  description?: string;
  accessKeyId: string;
  accessKeySecret: string;
  region?: string;
  endpoint?: string;
  status?: AliyunRamStatus;
};

export type AliyunRamAccountUpdateInput = {
  name?: string;
  description?: string;
  accessKeyId?: string;
  accessKeySecret?: string;
  region?: string;
  endpoint?: string;
  status?: AliyunRamStatus;
};

export type AliyunRamAccountTestResult = {
  ok: boolean;
  provider: string;
  latencyMs: number;
  checkedAt: string;
};

const enc = encodeURIComponent;

export const aliyunRamApi = {
  accounts: () => apiFetch<{ items: AliyunRamAccount[] }>("/api/aliyun-ram/accounts"),
  account: (id: string) =>
    apiFetch<{ account: AliyunRamAccount }>(`/api/aliyun-ram/accounts/${enc(id)}`),
  createAccount: (input: AliyunRamAccountCreateInput) =>
    apiFetch<{ account: AliyunRamAccount }>("/api/aliyun-ram/accounts", {
      method: "POST",
      body: JSON.stringify(input),
    }),
  updateAccount: (id: string, input: AliyunRamAccountUpdateInput) =>
    apiFetch<{ account: AliyunRamAccount }>(`/api/aliyun-ram/accounts/${enc(id)}`, {
      method: "PUT",
      body: JSON.stringify(input),
    }),
  deleteAccount: (id: string) =>
    apiFetch<{ ok: boolean }>(`/api/aliyun-ram/accounts/${enc(id)}`, { method: "DELETE" }),
  testAccount: (id: string) =>
    apiFetch<AliyunRamAccountTestResult>(`/api/aliyun-ram/accounts/${enc(id)}/test`, {
      method: "POST",
    }),
};
