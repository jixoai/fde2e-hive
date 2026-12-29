// FDE2E Hive web —— 管理端共享：主体/组织候选（应用名单/授权与模板套用目标）
//
// 只做数据加载与统一展示标签，不含 UI；应用目录与权限模板页共用同一查询键，
// 候选来源 = 内部账号 + 外部客户（账号）与组织列表（组织）。
import { api } from "@/lib/api";

export type AdminAccountOption = {
  id: string;
  username: string | null;
  displayName: string;
  label: string;
};

export type AdminOrgOption = {
  id: string;
  label: string;
};

export const adminAccountOptionsKey = ["admin", "subject-options", "accounts"] as const;
export const adminOrgOptionsKey = ["admin", "subject-options", "orgs"] as const;

export async function loadAdminAccountOptions(): Promise<AdminAccountOption[]> {
  const [internal, external] = await Promise.all([
    api.adminAccounts({ page: 1, pageSize: 100 }),
    api.adminCustomers({ page: 1, pageSize: 100 }),
  ]);
  const map = new Map<string, AdminAccountOption>();
  for (const account of [...internal.items, ...external.items]) {
    if (map.has(account.id)) continue;
    map.set(account.id, {
      id: account.id,
      username: account.username,
      displayName: account.displayName,
      label: `${account.displayName || account.username || account.id}（${account.username ?? account.id}）`,
    });
  }
  return [...map.values()];
}

export async function loadAdminOrgOptions(): Promise<AdminOrgOption[]> {
  const page = await api.adminOrgs({ page: 1, pageSize: 100 });
  return page.items.map((org) => ({ id: org.id, label: org.name }));
}
