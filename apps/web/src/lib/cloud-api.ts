// FDE2E Hive web —— 云资源 API 适配（契约与后端 feat-cloud-resource-ucloud 约定一致）
//
// V1 仅只读盘点 UCloud ULightHost / UHost 跨地域列表，以及非破坏性生命周期
// start/stop/reboot。错误信封走 apiFetch（ApiError），页面不直出上游原文。
import { apiFetch } from "@/lib/api";

export type CloudProvider = {
  id: string;
  name: string;
  configured: boolean;
  regions: string[];
};

export type CloudProviderList = { providers: CloudProvider[] };

export type CloudInstanceKind = "ulighthost" | "uhost";

export type CloudInstanceState =
  | "running"
  | "stopped"
  | "starting"
  | "stopping"
  | "unknown";

export type CloudSpecs = {
  cpu: number;
  memoryGb: number;
  diskGb: number;
  diskType: string;
};

export type CloudInstance = {
  id: string;
  name: string;
  provider: string;
  kind: CloudInstanceKind;
  region: string;
  zone: string;
  state: CloudInstanceState;
  privateIps: string[];
  publicIps: string[];
  specs: CloudSpecs;
  createdAt: string;
};

export type CloudRegionError = { region: string; code: string };

export type CloudInventory = {
  items: CloudInstance[];
  scannedRegions: number;
  errors: CloudRegionError[];
};

export type CloudAction = "start" | "stop" | "reboot";

export type CloudActionInput = {
  provider: string;
  kind: CloudInstanceKind;
  id: string;
  region: string;
  action: CloudAction;
};

export type CloudActionResponse = { ok: true; action: CloudAction };

const enc = encodeURIComponent;

export const cloudApi = {
  providers: () => apiFetch<CloudProviderList>("/api/cloud/providers"),
  instances: (provider: string, options: { refresh?: boolean } = {}) =>
    apiFetch<CloudInventory>(
      `/api/cloud/instances?provider=${enc(provider)}${options.refresh ? "&refresh=1" : ""}`,
    ),
  act: (input: CloudActionInput) =>
    apiFetch<CloudActionResponse>(
      `/api/cloud/instances/${enc(input.kind)}/${enc(input.id)}/actions`,
      {
        method: "POST",
        body: JSON.stringify({
          provider: input.provider,
          region: input.region,
          action: input.action,
          confirm: true,
        }),
      },
    ),
};
