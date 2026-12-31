// FDE2E Hive web —— 能力选择器的纯计算层（change hive-console-ux-v2 W2.7；Owner 需求 2026-11-11）
//
// 原始需求：选择器的三态、搜索、风险计数、继承/过期拦截必须可独立验证；
// 组件只负责渲染与事件接线，所有口径（尤其组头「已选 N/M」）集中在这里。
//
// 正交意图（≤5）：
//   1. 状态语义：available / inherited / expired / unavailable 的选中与可操作性判定；
//   2. 组级统计与三态（组头「已选 N/M」只数可调项，锁定项单列——评审必修 1）；
//   3. 搜索：名称/slug/说明/组名 三合一过滤 + 高亮切段 + 命中计数；
//   4. 集合差异：预设/保存提示共用的 added/removed 计算（保序、不丢未知 slug）。
//
// 本文件无 React 依赖，vitest/node 可直接消费。

import {
  CAPABILITY_GROUP_NAME,
  type CapabilityGroupWithItems,
  type CapabilityRisk,
  type CapabilityState,
  groupCapabilities,
} from "./capability-catalog";

/** 选择器消费的能力项：目录字段 + 主体上的状态。 */
export type PermissionItem = {
  slug: string;
  name: string;
  group: string;
  risk: CapabilityRisk;
  description?: string;
  /** 缺省 = available。 */
  state?: CapabilityState;
  /** 状态原因（继承来源 / 过期时间 / 不可用原因），展示并进入读屏描述。 */
  reason?: string;
};

export function isInherited(item: Pick<PermissionItem, "state">): boolean {
  return item.state === "inherited";
}

/** 已过期与不可用都不能被勾选/取消。 */
export function isBlocked(item: Pick<PermissionItem, "state">): boolean {
  return item.state === "expired" || item.state === "unavailable";
}

/** 可调整（可勾选、可移除）：无状态或显式 available。 */
export function isSelectable(item: Pick<PermissionItem, "state">): boolean {
  return item.state === undefined || item.state === "available";
}

/**
 * 行是否呈「选中」：继承项恒为选中（由父级决定），其余看可调整选择集。
 * 过期/不可用即使误出现在 value 里也不显示为选中（失败关闭）。
 */
export function isEffectiveChecked(
  item: Pick<PermissionItem, "slug" | "state">,
  selected: ReadonlySet<string>,
): boolean {
  if (isInherited(item)) return true;
  if (!isSelectable(item)) return false;
  return selected.has(item.slug);
}

/** 生效中的能力（继承 + 可调整已选），用于摘要/计数/chips。 */
export function effectiveSelection(
  items: readonly PermissionItem[],
  value: readonly string[],
): PermissionItem[] {
  const selected = new Set(value);
  return items.filter((item) => isEffectiveChecked(item, selected));
}

export type SelectionTotals = {
  /** 生效项总数（含继承）。 */
  total: number;
  read: number;
  write: number;
  danger: number;
  inherited: number;
  dangerItems: PermissionItem[];
};

/** 按风险聚合当前生效选择（继承项计入风险，因为它确实生效）。 */
export function selectionTotals(
  items: readonly PermissionItem[],
  value: readonly string[],
): SelectionTotals {
  const selected = effectiveSelection(items, value);
  return {
    total: selected.length,
    read: selected.filter((item) => item.risk === "read").length,
    write: selected.filter((item) => item.risk === "write").length,
    danger: selected.filter((item) => item.risk === "danger").length,
    inherited: selected.filter(isInherited).length,
    dangerItems: selected.filter((item) => item.risk === "danger"),
  };
}

/** 本次新授予（不在已保存 baseline、非继承）的破坏性能力：保存前必须确认。 */
export function pendingDangerAdditions(
  items: readonly PermissionItem[],
  baseline: readonly string[],
  value: readonly string[],
): PermissionItem[] {
  const baselineSet = new Set(baseline);
  return effectiveSelection(items, value).filter(
    (item) => item.risk === "danger" && !isInherited(item) && !baselineSet.has(item.slug),
  );
}

export type PermissionGroup = CapabilityGroupWithItems<PermissionItem>;

/** 按目录组顺序聚合选择器项；未知组按出现顺序追加。 */
export function buildPermissionGroups(
  items: readonly PermissionItem[],
  groupNames: Readonly<Record<string, string>> = CAPABILITY_GROUP_NAME,
): PermissionGroup[] {
  return groupCapabilities(items, groupNames);
}

export type GroupTriState = "true" | "false" | "mixed" | "none";

export type GroupSelectionStats = {
  total: number;
  /** 可调整项数（N/M 的分母）。 */
  eligible: number;
  /** 可调整项中已选数（N/M 的分子）。 */
  selectedEligible: number;
  /** 生效选中总数（含继承），仅用于全继承组的兜底文案。 */
  checked: number;
  /** 继承/过期/不可用项数（「N 项锁定」标签）。 */
  locked: number;
  triState: GroupTriState;
};

/**
 * 组级统计（评审必修 1 的口径）：
 * - `selectedEligible` 只数 `eligible && checked`，继承/锁定项不混进分子；
 * - `locked` 单独计数，由组头「N 项锁定」标签表达；
 * - 三态也只对 eligible 子集计算。
 */
export function groupSelectionStats(
  items: readonly PermissionItem[],
  value: readonly string[],
): GroupSelectionStats {
  const selected = new Set(value);
  const eligibleItems = items.filter(isSelectable);
  const selectedEligible = eligibleItems.filter((item) => selected.has(item.slug)).length;
  const checked = items.filter((item) => isEffectiveChecked(item, selected)).length;
  const locked = items.length - eligibleItems.length;

  let triState: GroupTriState = "none";
  if (eligibleItems.length > 0) {
    if (selectedEligible === 0) triState = "false";
    else if (selectedEligible === eligibleItems.length) triState = "true";
    else triState = "mixed";
  }

  return {
    total: items.length,
    eligible: eligibleItems.length,
    selectedEligible,
    checked,
    locked,
    triState,
  };
}

/** 组头计数文案：分母/分子只含可调项；无可调项的组退回「（继承）」或「无可调项」。 */
export function groupCountLabel(stats: GroupSelectionStats): string {
  if (stats.eligible > 0) return `已选 ${stats.selectedEligible}/${stats.eligible}`;
  if (stats.checked > 0) return `已选 ${stats.checked}（继承）`;
  return "无可调项";
}

/** 搜索三合一：中文名 / slug / 说明（组名由调用方做组级短路）。 */
export function matchesQuery(item: PermissionItem, query: string): boolean {
  const q = query.trim().toLowerCase();
  if (!q) return true;
  return (
    item.name.toLowerCase().includes(q) ||
    item.slug.toLowerCase().includes(q) ||
    (item.description ?? "").toLowerCase().includes(q)
  );
}

export type FilteredPermissionGroup = PermissionGroup & { groupMatched: boolean };

/**
 * 即时过滤：组名命中 → 整组保留；否则按项的三合一索引过滤。
 * 空查询返回全部；空组不返回。
 */
export function filterPermissionGroups(
  groups: readonly PermissionGroup[],
  query: string,
): { groups: FilteredPermissionGroup[]; hitCount: number } {
  const q = query.trim().toLowerCase();
  if (!q) {
    return {
      groups: groups.map((group) => ({ ...group, groupMatched: false })),
      hitCount: groups.reduce((sum, group) => sum + group.items.length, 0),
    };
  }

  const filtered: FilteredPermissionGroup[] = [];
  let hitCount = 0;
  for (const group of groups) {
    const groupMatched = group.name.toLowerCase().includes(q);
    const items = groupMatched ? group.items : group.items.filter((item) => matchesQuery(item, q));
    if (items.length === 0) continue;
    filtered.push({ ...group, items, groupMatched });
    hitCount += items.length;
  }
  return { groups: filtered, hitCount };
}

export type HighlightSegment = { text: string; matched: boolean };

function escapeRegExp(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

/** 把文本按查询切成「普通 / 命中」段，供 `<mark>` 渲染（大小写不敏感，全量命中）。 */
export function highlightSegments(text: string, query: string): HighlightSegment[] {
  const q = query.trim();
  if (!q || !text) return text ? [{ text, matched: false }] : [];

  let regex: RegExp;
  try {
    regex = new RegExp(escapeRegExp(q), "gi");
  } catch {
    return [{ text, matched: false }];
  }

  const segments: HighlightSegment[] = [];
  let lastIndex = 0;
  for (const match of text.matchAll(regex)) {
    const index = match.index ?? 0;
    if (index > lastIndex) segments.push({ text: text.slice(lastIndex, index), matched: false });
    segments.push({ text: match[0], matched: true });
    lastIndex = index + match[0].length;
  }
  if (lastIndex === 0) return [{ text, matched: false }];
  if (lastIndex < text.length) segments.push({ text: text.slice(lastIndex), matched: false });
  return segments;
}

/** 集合差异（保序）：added 按 after 顺序，removed 按 before 顺序。 */
export function diffSlugs(
  before: readonly string[],
  after: readonly string[],
): { added: string[]; removed: string[] } {
  const beforeSet = new Set(before);
  const afterSet = new Set(after);
  return {
    added: after.filter((slug) => !beforeSet.has(slug)),
    removed: before.filter((slug) => !afterSet.has(slug)),
  };
}

/** 追加并去重（保留原顺序），用于组全选/全选筛选结果。 */
export function appendSlugs(value: readonly string[], slugs: readonly string[]): string[] {
  const seen = new Set(value);
  const next = [...value];
  for (const slug of slugs) {
    if (seen.has(slug)) continue;
    seen.add(slug);
    next.push(slug);
  }
  return next;
}

/** 移除给定 slug（保留其余顺序）。 */
export function removeSlugs(value: readonly string[], slugs: readonly string[]): string[] {
  const drop = new Set(slugs);
  return value.filter((slug) => !drop.has(slug));
}

/** 切换单个 slug（未知 slug 原样保留，避免静默丢数据）。 */
export function toggleSlug(value: readonly string[], slug: string): string[] {
  return value.includes(slug) ? value.filter((item) => item !== slug) : appendSlugs(value, [slug]);
}
