// FDE2E Hive web —— 能力分配页 ↔ PermissionPicker 的纯映射层
// （change hive-console-ux-v2 W2.7 接线；Owner 需求 2026-11-11）
//
// 页面只做接线：把 `CapabilityAdminResponse` 翻成选择器的 `items/value/baseline`，
// 把选择结果翻回 `PUT .../capabilities` 的 `{ grants }`。所有口径集中在这里，
// 页面与单测消费同一份实现。
//
// 正交意图（≤5）：
//   1. 三态来源：直接授予（含过期）优先于父账号继承；两者并存时以「是否仍生效」为准；
//   2. 目录并集：标准 22 项目录恒在（可新授予），主体上的目录外 slug 也不丢
//      （不丢＝不静默回收；名字回退能力字典，仍标「目录外」）；
//   3. 可调整面：`value/baseline` 只含「直接授予且未过期」的 slug；
//   4. 保存语义：继承项不提交；既有项保留原 `expiresAt`；未到期集合之外的直接项
//      （已过期）原样保留，避免「只改 UI」变成「顺手回收历史授予」；
//   5. 破坏性检测：以「被移除的 danger 项」为准（不是「选中里有 danger」），供二次确认门用。
//
// 无 React 依赖，vitest/node 可直接消费。

import type { Capability, CapabilityAdminResponse } from "./api";
import {
  CAPABILITY_CATALOG,
  CAPABILITY_CATALOG_BY_SLUG,
  CAPABILITY_GROUP_NAME,
  type CapabilityRisk,
} from "./capability-catalog";
import { capabilityLabelInfo } from "./capability-labels";
import type { PermissionItem } from "./permission-picker-model";
import { formatDateTime } from "./format";

/** 目录外 slug 的兜底资源组（组名由 `PICKER_GROUP_NAMES` 提供）。 */
export const CATALOG_OTHER_GROUP = "other";

/** 选择器组名：标准 9 组 + 目录外兜底。 */
export const PICKER_GROUP_NAMES: Readonly<Record<string, string>> = {
  ...CAPABILITY_GROUP_NAME,
  [CATALOG_OTHER_GROUP]: "目录外能力",
};

/** 是否父账号继承（`inheritedFromParent` 优先，兼容 `source === "parent"`）。 */
export function isInheritedCapability(capability: Capability): boolean {
  return capability.inheritedFromParent === true || capability.source === "parent";
}

/** 是否已过有效期（无 `expiresAt` = 永久有效）。 */
export function isExpiredCapability(capability: Capability, now: number = Date.now()): boolean {
  if (!capability.expiresAt) return false;
  const expiresAt = new Date(capability.expiresAt).getTime();
  return Number.isFinite(expiresAt) && expiresAt < now;
}

/**
 * 目录外 slug 的风险保守估计：读族显式是 read，吊销/释放族显式是 danger，
 * 其余按 write（敏感）处理——宁可高估，不把未知能力伪装成只读。
 */
export function inferCatalogRisk(slug: string): CapabilityRisk {
  const action = slug.split(/[:.]/).at(-1)?.toLowerCase() ?? "";
  if (action === "read" || action === "list" || action === "view") return "read";
  if (
    action === "revoke" ||
    action === "release" ||
    action === "delete" ||
    action === "remove" ||
    action === "ban" ||
    action === "reset"
  ) {
    return "danger";
  }
  return "write";
}

/**
 * 人话名称（明细/回收确认/提示共用）：标准目录 → 中文名；能力字典 → 字典名；
 * 两者都没有时才回退原始 slug（此时调用方应标注「目录外」）。
 */
export function capabilityHumanName(slug: string): string {
  const catalog = CAPABILITY_CATALOG_BY_SLUG.get(slug);
  if (catalog) return catalog.name;
  return capabilityLabelInfo(slug).label;
}

export type CapabilityPickerModel = {
  /** 选择器项：标准目录全量 + 主体上的目录外 slug（目录序优先）。 */
  items: PermissionItem[];
  /** 可调整选择（直接授予且未过期）；继承/过期/目录外仍未授予项都不在内。 */
  value: string[];
  /** 与 `value` 同源的「已保存」快照，用于 diff 提示。 */
  baseline: string[];
  /** 直接授予的 slug 数（含已过期）——「已保存 · 共 N」用可调整数更贴近提交面。 */
  directCount: number;
  inheritedCount: number;
  expiredCount: number;
  /** 子账号时返回父账号 id（主体面板展示），否则 null。 */
  parentAccountId: string | null;
};

type SubjectState = {
  direct?: Capability;
  inherited?: Capability;
};

function extraSlugs(response: CapabilityAdminResponse): string[] {
  const seen = new Set<string>();
  const slugs: string[] = [];
  for (const capability of [...response.items, ...response.effective]) {
    if (CAPABILITY_CATALOG_BY_SLUG.has(capability.capability)) continue;
    if (seen.has(capability.capability)) continue;
    seen.add(capability.capability);
    slugs.push(capability.capability);
  }
  return slugs;
}

function subjectState(response: CapabilityAdminResponse): Map<string, SubjectState> {
  const state = new Map<string, SubjectState>();
  const ensure = (slug: string): SubjectState => {
    const existing = state.get(slug);
    if (existing) return existing;
    const created: SubjectState = {};
    state.set(slug, created);
    return created;
  };
  for (const capability of response.items) {
    const entry = ensure(capability.capability);
    // 直接授予里同名重复（理论上不该出现）时保留第一条，失败关闭。
    if (!entry.direct) entry.direct = capability;
  }
  for (const capability of response.effective) {
    if (isInheritedCapability(capability)) {
      ensure(capability.capability).inherited = capability;
    }
  }
  return state;
}

function catalogItemFor(slug: string) {
  return CAPABILITY_CATALOG_BY_SLUG.get(slug);
}

function itemFromCatalogSlug(slug: string, subject: SubjectState, now: number): PermissionItem {
  const catalog = catalogItemFor(slug);
  if (!catalog) throw new Error(`目录外 slug 不应走目录映射：${slug}`);

  const direct = subject.direct;
  const inherited = subject.inherited;
  const directExpired = direct ? isExpiredCapability(direct, now) : false;

  if (direct && !directExpired) {
    return { ...catalog, state: "available" };
  }
  if (direct && directExpired && inherited) {
    return {
      ...catalog,
      state: "inherited",
      reason: `本账号的直接授予已于 ${formatDateTime(direct.expiresAt)} 过期；当前由父账号继承生效`,
    };
  }
  if (direct && directExpired) {
    return {
      ...catalog,
      state: "expired",
      reason: `已于 ${formatDateTime(direct.expiresAt)} 过期，如需继续使用请重新授予`,
    };
  }
  if (inherited) {
    return { ...catalog, state: "inherited", reason: "继承自父账号，不可在此移除" };
  }
  return { ...catalog, state: "available" };
}

function itemFromExtraSlug(slug: string, subject: SubjectState, now: number): PermissionItem {
  const label = capabilityLabelInfo(slug);
  const base = {
    slug,
    name: label.known ? label.label : "目录外能力",
    group: CATALOG_OTHER_GROUP,
    risk: inferCatalogRisk(slug),
    description: label.known
      ? "标准目录未收录；按历史分配保留，用途以技术标识为准。"
      : "标准目录未收录；技术标识见右侧代码标记，请勿在未确认用途时调整。",
  };

  const direct = subject.direct;
  const inherited = subject.inherited;
  const directExpired = direct ? isExpiredCapability(direct, now) : false;

  if (direct && !directExpired) return { ...base, state: "available" };
  if (direct && directExpired && inherited) {
    return {
      ...base,
      state: "inherited",
      reason: `本账号的直接授予已于 ${formatDateTime(direct.expiresAt)} 过期；当前由父账号继承生效`,
    };
  }
  if (direct && directExpired) {
    return {
      ...base,
      state: "expired",
      reason: `已于 ${formatDateTime(direct.expiresAt)} 过期，如需继续使用请重新授予`,
    };
  }
  if (inherited) return { ...base, state: "inherited", reason: "继承自父账号，不可在此移除" };
  return { ...base, state: "available" };
}

/**
 * `CapabilityAdminResponse` → 选择器模型。
 *
 * 目录并集（而不是只列主体已有项）：页面的目的是「授予」，只列已授予项会让选择器
 * 无事可做；标准目录项一律可勾选，主体上的目录外 slug 也会出现（可取消＝显式回收）。
 */
export function buildCapabilityPickerModel(
  response: CapabilityAdminResponse,
  now: number = Date.now(),
): CapabilityPickerModel {
  const subjects = subjectState(response);
  const slugs = [
    ...CAPABILITY_CATALOG.map((item) => item.slug),
    ...extraSlugs(response),
  ];

  const items = slugs.map((slug) => {
    const subject = subjects.get(slug) ?? {};
    return catalogItemFor(slug)
      ? itemFromCatalogSlug(slug, subject, now)
      : itemFromExtraSlug(slug, subject, now);
  });

  const adjustable = new Set(
    response.items
      .filter((capability) => !isExpiredCapability(capability, now))
      .map((capability) => capability.capability),
  );
  const value: string[] = [];
  const seen = new Set<string>();
  for (const capability of response.items) {
    if (!adjustable.has(capability.capability) || seen.has(capability.capability)) continue;
    seen.add(capability.capability);
    value.push(capability.capability);
  }

  return {
    items,
    value,
    baseline: [...value],
    directCount: response.items.length,
    inheritedCount: response.effective.filter(isInheritedCapability).length,
    expiredCount: response.items.filter((capability) => isExpiredCapability(capability, now))
      .length,
    parentAccountId: response.parentAccountId,
  };
}

export type GrantInput = { capability: string; expiresAt?: string };

/**
 * 选择结果 → `PUT /api/admin/accounts/{id}/capabilities` 的 grants。
 *
 * - 继承项不在 `next`（选择器的 value 只含可调整项），因此天然不提交；
 * - 既有直接项保留原 `expiresAt`（含永久项的「无 expiresAt」）；
 * - 已过期的直接项不可调整，保存时**原样保留**：本 change 只换 UI，不改「保存即回收
 *   未勾选项」的旧语义边界，过期授予的清理走能力明细里的单项「回收」。
 */
export function buildGrantPayload(
  next: readonly string[],
  direct: readonly Capability[],
  now: number = Date.now(),
): GrantInput[] {
  const expiry = new Map<string, string>();
  const preserved: string[] = [];
  for (const capability of direct) {
    if (capability.expiresAt) expiry.set(capability.capability, capability.expiresAt);
    if (isExpiredCapability(capability, now)) preserved.push(capability.capability);
  }

  const slugs = [...new Set([...next, ...preserved])].sort();
  return slugs.map((capability) => {
    const expiresAt = expiry.get(capability);
    return expiresAt ? { capability, expiresAt } : { capability };
  });
}

/**
 * 本次保存会移除的破坏性能力（danger）。空数组＝不需要额外确认。
 * 口径是「被移除」而不是「选中里有」——保留已有 danger 项不该反复弹确认。
 */
export function findDangerRemovals(
  items: readonly PermissionItem[],
  baseline: readonly string[],
  next: readonly string[],
): PermissionItem[] {
  const nextSet = new Set(next);
  const bySlug = new Map(items.map((item) => [item.slug, item]));
  const removals: PermissionItem[] = [];
  for (const slug of baseline) {
    if (nextSet.has(slug)) continue;
    const item = bySlug.get(slug);
    if (item && item.risk === "danger") removals.push(item);
  }
  return removals;
}
