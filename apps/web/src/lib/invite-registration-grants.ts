// FDE2E Hive web —— 邀请注册预置能力 ↔ 权限选择器适配层（change hive-console-ux-v2 W2.7）
//
// 原始需求：/invite-registrations 创建对话框的 grants 选择改用 22 项能力目录的 PermissionPicker；
// 请求形状仍是 `grants: string[]`（后端契约不变）。
//
// 正交意图（≤3）：
//   1. 22 项目录 → 选择器项的唯一次映射（不复制清单）；
//   2. 邀请注册预设排除 CI 档（「CI 部署」不是给成员的能力组合）；
//   3. 提交往返原样保留。

import { CAPABILITY_CATALOG, type CapabilityCatalogItem } from "./capability-catalog";
import type { PermissionItem } from "./permission-picker-model";
import { PERMISSION_PRESETS, type PermissionPreset } from "./permission-presets";

/** 能力目录 → 选择器项（字段一一对应，不做任何改写）。 */
export function toGrantItems(
  catalog: readonly CapabilityCatalogItem[] = CAPABILITY_CATALOG,
): PermissionItem[] {
  return catalog.map((item) => ({
    slug: item.slug,
    name: item.name,
    group: item.group,
    risk: item.risk,
    description: item.description,
  }));
}

export const INVITE_REGISTRATION_GRANT_ITEMS: readonly PermissionItem[] = toGrantItems();

/** 邀请注册预设＝能力预设去掉 CI 档（只读 / 运维 / 全权）。 */
export const INVITE_REGISTRATION_GRANT_PRESETS: readonly PermissionPreset[] = PERMISSION_PRESETS.filter(
  (preset) => preset.id !== "ci",
);

/** 选择器值 → 创建请求的 `grants`。原样提交。 */
export function toInviteRegistrationGrantsPayload(value: readonly string[]): string[] {
  return [...value];
}
