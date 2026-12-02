// FDE2E Hive web —— 能力预设（change hive-console-ux-v2 W2.7；Owner 需求 2026-11-11）
//
// 原始需求：预设面向角色而不是权限位——用户真正想选的是「CI 部署」「运维」，
// 而不是 5 个 slug；点击后以详情块展示相对当前选择的增删。
//
// 正交意图（≤5）：
//   1. 四档预设（只读 / CI 部署 / 运维 / 全权）的唯一定义，成员来自 capability-catalog；
//   2. 预设套用只覆盖**可授予**项：继承/已过期/不可用不进入 grantable 集合；
//   3. 预设差异（added/removed）的纯函数，供选择器提示与摘要共用。
//
// 与 catalog 同源：`slugs` 全部取自 `CAPABILITY_CATALOG`，不手打第二份 slug 清单。

import {
  CAPABILITY_CATALOG,
  isRead,
  type CapabilityRisk,
  type CapabilityState,
} from "./capability-catalog";

export type PermissionPreset = {
  id: string;
  name: string;
  /** 一句话用途（预设按钮第二行）。 */
  description: string;
  /** 预设覆盖的 slug 全集（包含不可授予项，用于「含 N 项继承」提示）。 */
  slugs: readonly string[];
};

export const PERMISSION_PRESETS: readonly PermissionPreset[] = [
  {
    id: "read",
    name: "只读",
    description: "巡检排障，不改资源",
    slugs: CAPABILITY_CATALOG.filter(isRead).map((item) => item.slug),
  },
  {
    id: "ci",
    name: "CI 部署",
    description: "流水线发布域名与通道",
    slugs: [
      "domains:read",
      "domains:write",
      "tunnels:read",
      "tunnels:write",
      "tokens:write",
      "webrtc:issue",
    ],
  },
  {
    id: "ops",
    name: "运维",
    description: "日常处置隧道与账号",
    slugs: [
      "domains:read",
      "domains:write",
      "tunnels:read",
      "tunnels:write",
      "tunnels:release",
      "accounts:read",
      "accounts:write",
      "audit:read",
      "webrtc:read",
      "settings:read",
    ],
  },
  {
    id: "admin",
    name: "全权",
    description: "等同主账号，谨慎授予",
    slugs: CAPABILITY_CATALOG.map((item) => item.slug),
  },
];

export function permissionPreset(id: string): PermissionPreset | undefined {
  return PERMISSION_PRESETS.find((preset) => preset.id === id);
}

/** `presetSummary` 只需要能力的最小结构（允许调用方传远端目录的任意扩展对象）。 */
export type PresetCandidate = {
  slug: string;
  risk?: CapabilityRisk;
  state?: CapabilityState;
};

export type PermissionPresetSummary = {
  /** 预设中可授予（存在且 state 为 available/缺省）的 slug，保持预设声明顺序。 */
  grantableSlugs: string[];
  /**
   * 全局继承项（不限于预设成员）：继承项恒为生效，套用任何预设后都计入最终数量，
   * 所以「含 N 项继承」与设计稿 `presetCount` 同口径。
   */
  inheritedSlugs: string[];
  /** 套用后最终生效的项数 = 可授予 + 全部继承项（去重）。 */
  effectiveCount: number;
  inheritedCount: number;
};

function isSelectableCandidate(item: PresetCandidate | undefined): boolean {
  return item !== undefined && (item.state === undefined || item.state === "available");
}

/**
 * 计算预设相对某个能力目录的授予面。
 * 目录为空或缺少某 slug 时，该 slug 不计入任何集合（不假装可授予）。
 */
export function presetSummary(
  preset: PermissionPreset,
  items: readonly PresetCandidate[],
): PermissionPresetSummary {
  const bySlug = new Map(items.map((item) => [item.slug, item]));
  const grantableSlugs: string[] = [];

  for (const slug of preset.slugs) {
    const item = bySlug.get(slug);
    if (!item) continue;
    if (isSelectableCandidate(item)) grantableSlugs.push(slug);
  }

  const inheritedSlugs = items
    .filter((item) => item.state === "inherited")
    .map((item) => item.slug);
  const effectiveCount = new Set([...grantableSlugs, ...inheritedSlugs]).size;
  return {
    grantableSlugs,
    inheritedSlugs,
    effectiveCount,
    inheritedCount: inheritedSlugs.length,
  };
}

export type PermissionPresetDelta = {
  /** 套用后的可授予集合（直接作为选择器的 value 提交）。 */
  target: string[];
  added: string[];
  removed: string[];
};

/**
 * 预设相对当前可调整选择（`value` 不含继承项）的净差异。
 * 语义＝**替换**：预设未覆盖的可调整项会被回收，与设计稿「一键套用」一致。
 */
export function presetDelta(
  preset: PermissionPreset,
  items: readonly PresetCandidate[],
  value: readonly string[],
): PermissionPresetDelta {
  const target = presetSummary(preset, items).grantableSlugs;
  const targetSet = new Set(target);
  const valueSet = new Set(value);
  return {
    target,
    added: target.filter((slug) => !valueSet.has(slug)),
    removed: value.filter((slug) => !targetSet.has(slug)),
  };
}
