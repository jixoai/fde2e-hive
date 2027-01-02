// FDE2E Hive web —— 能力目录与预设单测（change hive-console-ux-v2 W2.7）
//
// 锁住三件事：25 项 / 10 组的目录形状、风险分布、四档预设与目录同源；
// 预设授予面必须排除继承/过期/不可用（不把不可授予项算进 grantable）。
import { describe, expect, it } from "vitest";

import {
  CAPABILITY_CATALOG,
  CAPABILITY_CATALOG_BY_SLUG,
  CAPABILITY_GROUPS,
  CAPABILITY_GROUP_NAME,
  CAPABILITY_RISK_LABEL,
  capabilityBySlug,
  groupCapabilities,
  isDanger,
  isRead,
  isWrite,
} from "@/lib/capability-catalog";
import {
  PERMISSION_PRESETS,
  permissionPreset,
  presetDelta,
  presetSummary,
} from "@/lib/permission-presets";
import type { PermissionItem } from "@/lib/permission-picker-model";

/** 给目录加上主体状态：2 项继承、1 项过期、1 项不可用（与设计稿一致）。 */
function statefulItems(): PermissionItem[] {
  return CAPABILITY_CATALOG.map((item) => {
    if (item.slug === "tokens:read" || item.slug === "audit:read") {
      return { ...item, state: "inherited", reason: "继承自父账号 hive-platform，不可移除" };
    }
    if (item.slug === "webrtc:issue") {
      return {
        ...item,
        state: "expired",
        reason: "试用额度已于 2025-10-30 到期，续订后可重新启用",
      };
    }
    if (item.slug === "capabilities:write") {
      return { ...item, state: "unavailable", reason: "仅主账号 hive-platform 可操作" };
    }
    return { ...item };
  });
}

describe("capability-catalog", () => {
  it("目录为 43 项 / 16 组，slug 唯一且组 id 全部有中文名", () => {
    expect(CAPABILITY_CATALOG).toHaveLength(43);
    expect(CAPABILITY_GROUPS).toHaveLength(16);
    expect(new Set(CAPABILITY_CATALOG.map((item) => item.slug)).size).toBe(43);

    for (const item of CAPABILITY_CATALOG) {
      expect(item.name.length).toBeGreaterThan(0);
      expect(item.description.length).toBeGreaterThan(0);
      expect(CAPABILITY_GROUP_NAME[item.group]).toBeTruthy();
      expect(CAPABILITY_CATALOG_BY_SLUG.get(item.slug)).toBe(item);
      expect(capabilityBySlug(item.slug)).toBe(item);
    }
  });

  it("组顺序与每组项数固定（域名 3 / 隧道 3 / 令牌 2 / 账户 4 / 审计 1 / 音视频 2 / 邀请注册 3 / 能力 2 / 设置 2 / 联系线索 3 / 短信 4 / Dive 2 / 模型 2 / Token API 3 / 交易 5 / 云资源 2）", () => {
    const groups = groupCapabilities(CAPABILITY_CATALOG);
    expect(groups.map((group) => group.id)).toEqual(CAPABILITY_GROUPS.map((group) => group.id));
    expect(groups.map((group) => group.items.length)).toEqual([3, 3, 2, 4, 1, 2, 3, 2, 2, 3, 4, 2, 2, 3, 5, 2]);
    expect(groups.map((group) => group.name)).toEqual([
      "域名",
      "隧道",
      "令牌",
      "账户",
      "审计",
      "实时音视频",
      "邀请注册",
      "能力管理",
      "设置",
      "联系线索",
      "短信服务",
      "Dive 远程配置",
      "模型管理",
      "Token API",
      "交易",
      "云资源",
    ]);
    const pay = CAPABILITY_CATALOG.filter((item) => item.group === "pay");
    expect(pay.map((item) => item.slug)).toEqual([
      "pay:read",
      "pay:operate",
      "pay:reconcile",
      "pay:secrets",
      "pay:admin",
    ]);
    expect(pay.map((item) => item.risk)).toEqual(["read", "write", "write", "danger", "danger"]);
    const cloud = CAPABILITY_CATALOG.filter((item) => item.group === "cloud");
    expect(cloud.map((item) => item.slug)).toEqual(["cloud:read", "cloud:operate"]);
    expect(cloud.map((item) => item.risk)).toEqual(["read", "write"]);
  });

  it("风险分布 16 read / 18 write / 9 danger，三个谓词互斥", () => {
    const read = CAPABILITY_CATALOG.filter(isRead);
    const write = CAPABILITY_CATALOG.filter(isWrite);
    const danger = CAPABILITY_CATALOG.filter(isDanger);
    expect([read.length, write.length, danger.length]).toEqual([16, 18, 9]);
    expect(read.length + write.length + danger.length).toBe(CAPABILITY_CATALOG.length);
    for (const item of danger) {
      expect(isRead(item)).toBe(false);
      expect(isWrite(item)).toBe(false);
      expect(CAPABILITY_RISK_LABEL[item.risk]).toBe("危险");
    }
  });

  it("groupCapabilities 只返回有成员的组，未知组按出现顺序追加并用 groupNames 兜底", () => {
    const subset = groupCapabilities(CAPABILITY_CATALOG.filter((item) => item.slug.startsWith("tunnels:")));
    expect(subset).toHaveLength(1);
    expect(subset[0]?.id).toBe("tunnels");

    const custom = groupCapabilities(
      [
        { group: "settings", slug: "settings:read" },
        { group: "brand-new", slug: "custom:read" },
      ],
      { "brand-new": "新资源" },
    );
    expect(custom.map((group) => group.id)).toEqual(["settings", "brand-new"]);
    expect(custom[1]?.name).toBe("新资源");
  });
});

describe("permission-presets", () => {
  it("四档预设与目录同源：slug 全部存在、去重，只读/全权按风险与全集派生", () => {
    expect(PERMISSION_PRESETS.map((preset) => preset.id)).toEqual(["read", "ci", "ops", "admin"]);
    expect(PERMISSION_PRESETS.map((preset) => preset.name)).toEqual([
      "只读",
      "CI 部署",
      "运维",
      "全权",
    ]);

    for (const preset of PERMISSION_PRESETS) {
      expect(new Set(preset.slugs).size).toBe(preset.slugs.length);
      for (const slug of preset.slugs) expect(CAPABILITY_CATALOG_BY_SLUG.has(slug)).toBe(true);
      expect(permissionPreset(preset.id)).toBe(preset);
    }

    const read = permissionPreset("read");
    expect(new Set(read?.slugs)).toEqual(new Set(CAPABILITY_CATALOG.filter(isRead).map((item) => item.slug)));
    expect(permissionPreset("admin")?.slugs).toHaveLength(43);
    expect(permissionPreset("ci")?.slugs).toHaveLength(6);
    expect(permissionPreset("ops")?.slugs).toHaveLength(10);
  });

  it("预设授予面排除继承/过期/不可用，并把继承计入 effective（按钮「含 N 项继承」口径）", () => {
    const items = statefulItems();

    const read = presetSummary(permissionPreset("read")!, items);
    expect(read.grantableSlugs).not.toContain("tokens:read");
    expect(read.grantableSlugs).not.toContain("audit:read");
    expect(read.inheritedSlugs).toEqual(["tokens:read", "audit:read"]);
    expect(read.grantableSlugs).toHaveLength(14);
    expect(read.effectiveCount).toBe(16);

    const ci = presetSummary(permissionPreset("ci")!, items);
    expect(ci.grantableSlugs).not.toContain("webrtc:issue");
    expect(ci.grantableSlugs).toHaveLength(5);
    /* 继承项恒生效：即使不在预设成员里也计入最终数量（设计稿 presetCount 口径）。 */
    expect(ci.inheritedSlugs).toEqual(["tokens:read", "audit:read"]);
    expect(ci.inheritedCount).toBe(2);
    expect(ci.effectiveCount).toBe(7);

    const ops = presetSummary(permissionPreset("ops")!, items);
    expect(ops.grantableSlugs).not.toContain("audit:read");
    expect(ops.inheritedSlugs).toEqual(["tokens:read", "audit:read"]);
    expect(ops.grantableSlugs).toHaveLength(9);
    expect(ops.effectiveCount).toBe(11);

    const admin = presetSummary(permissionPreset("admin")!, items);
    expect(admin.grantableSlugs).toHaveLength(39);
    expect(admin.inheritedSlugs).toEqual(["tokens:read", "audit:read"]);
    expect(admin.effectiveCount).toBe(41);
  });

  it("presetDelta 是替换语义：新增按预设顺序、回收包含未知 slug", () => {
    const delta = presetDelta(permissionPreset("ci")!, statefulItems(), [
      "domains:read",
      "settings:write",
      "custom:unknown",
    ]);
    expect(delta.target).toEqual([
      "domains:read",
      "domains:write",
      "tunnels:read",
      "tunnels:write",
      "tokens:write",
    ]);
    expect(delta.added).toEqual([
      "domains:write",
      "tunnels:read",
      "tunnels:write",
      "tokens:write",
    ]);
    expect(delta.removed).toEqual(["settings:write", "custom:unknown"]);
  });
});
