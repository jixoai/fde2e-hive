// FDE2E Hive web —— 枚举 → 中文短标签单一映射表（design §5「术语定则」）
//
// 界面**禁**英文枚举直出（如 `internal`）：一律经此表呈现。未知值回退原值（便于暴露遗漏），
// 空值呈现为占位破折号。
export const CREATED_VIA_LABEL: Record<string, string> = {
  open: "开放注册",
  invite: "邀请注册",
  internal: "管理员代开",
};

export function createdViaLabel(value: string | null | undefined): string {
  if (!value) return "—";
  return CREATED_VIA_LABEL[value] ?? value;
}

/** 角色枚举中文化（管理面主视图与详情共用；未知角色归为「自定义角色」，不直出原始值）。 */
export const ROLE_LABELS: Record<string, string> = {
  admin: "管理员",
  user: "普通用户",
};

export function roleLabel(role: string | null | undefined): string {
  const roles = String(role ?? "")
    .split(",")
    .map((entry) => entry.trim())
    .filter(Boolean);
  if (roles.length === 0) return ROLE_LABELS.user;
  const labels = roles.map((entry) => ROLE_LABELS[entry]);
  if (labels.some((label) => label === undefined)) return "自定义角色";
  return labels.join("、");
}
