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
