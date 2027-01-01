// FDE2E Hive web —— 能力分配映射层单测（三态映射 / 目录并集 / 保存 payload / 破坏性移除）
import { describe, expect, it } from "vitest";

import type { CapabilityAdminResponse } from "@/lib/api";
import { CAPABILITY_CATALOG } from "@/lib/capability-catalog";
import { pendingDangerAdditions } from "@/lib/permission-picker-model";
import {
  buildCapabilityPickerModel,
  buildGrantPayload,
  capabilityHumanName,
  findDangerRemovals,
  inferCatalogRisk,
  isExpiredCapability,
} from "@/lib/capability-permission-map";

const NOW = Date.parse("2026-06-01T00:00:00.000Z");
const EXPIRED_AT = "2026-01-01T08:30:00.000Z";
const FUTURE_AT = "2026-12-31T08:30:00.000Z";

function response(overrides: Partial<CapabilityAdminResponse> = {}): CapabilityAdminResponse {
  return {
    items: [
      { capability: "domains:read", source: "manual", expiresAt: null },
      { capability: "tunnels:release", source: "manual", expiresAt: null },
      { capability: "tokens:read", source: "invite", expiresAt: EXPIRED_AT },
      { capability: "chat.basic", source: "manual", expiresAt: null },
      { capability: "legacy.thing", source: "manual", expiresAt: null },
    ],
    effective: [
      { capability: "domains:read", source: "manual", expiresAt: null },
      { capability: "tunnels:release", source: "manual", expiresAt: null },
      { capability: "tokens:read", source: "invite", expiresAt: EXPIRED_AT },
      { capability: "chat.basic", source: "manual", expiresAt: null },
      { capability: "legacy.thing", source: "manual", expiresAt: null },
      {
        capability: "audit:read",
        source: "parent",
        expiresAt: null,
        inheritedFromParent: true,
      },
    ],
    parentAccountId: "acct-parent",
    inheritedFromParent: true,
    ...overrides,
  };
}

describe("buildCapabilityPickerModel · 三态映射", () => {
  it("直接授予未过期 → available；过期 → expired（带时间原因）；父账号继承 → inherited", () => {
    const model = buildCapabilityPickerModel(response(), NOW);
    const bySlug = new Map(model.items.map((item) => [item.slug, item]));

    expect(bySlug.get("domains:read")).toMatchObject({ state: "available", risk: "read" });
    expect(bySlug.get("tunnels:release")).toMatchObject({ state: "available", risk: "danger" });
    expect(bySlug.get("tokens:read")?.state).toBe("expired");
    expect(bySlug.get("tokens:read")?.reason).toContain("2026-01-01");
    expect(bySlug.get("audit:read")?.state).toBe("inherited");
    expect(bySlug.get("audit:read")?.reason).toContain("继承自所属组织");
  });

  it("直接授予过期但父账号仍在继承 → 按「仍生效」记 inherited", () => {
    const model = buildCapabilityPickerModel(
      response({
        items: [{ capability: "domains:read", source: "manual", expiresAt: EXPIRED_AT }],
        effective: [
          { capability: "domains:read", source: "manual", expiresAt: EXPIRED_AT },
          {
            capability: "domains:read",
            source: "parent",
            expiresAt: null,
            inheritedFromParent: true,
          },
        ],
      }),
      NOW,
    );
    const item = model.items.find((candidate) => candidate.slug === "domains:read");
    expect(item?.state).toBe("inherited");
    expect(item?.reason).toContain("直接授予已于");
  });

  it("目录全量在列表里：主体未授予的标准能力也可勾选（页面目的是授予）", () => {
    const model = buildCapabilityPickerModel(response(), NOW);
    expect(model.items).toHaveLength(CAPABILITY_CATALOG.length + 2);
    const domainsWrite = model.items.find((item) => item.slug === "domains:write");
    expect(domainsWrite?.state).toBe("available");
    expect(domainsWrite?.group).toBe("domains");
  });

  it("目录外 slug 不丢：字典有名字用名字，没名字回退「目录外能力 + 技术标识」", () => {
    const model = buildCapabilityPickerModel(response(), NOW);
    const known = model.items.find((item) => item.slug === "chat.basic");
    const unknown = model.items.find((item) => item.slug === "legacy.thing");

    expect(known).toMatchObject({ name: "基础对话", group: "other", risk: "write" });
    expect(unknown?.name).toBe("目录外能力");
    expect(unknown?.group).toBe("other");
    expect(unknown?.description).toContain("标准目录未收录");
    expect(unknown?.state).toBe("available");
  });

  it("value/baseline 只含可调整项（直接授予且未过期），继承与过期都不在内", () => {
    const model = buildCapabilityPickerModel(response(), NOW);

    expect(model.value).toEqual(["domains:read", "tunnels:release", "chat.basic", "legacy.thing"]);
    expect(model.baseline).toEqual(model.value);
    expect(model.value).not.toContain("audit:read");
    expect(model.value).not.toContain("tokens:read");
    expect(model).toMatchObject({
      directCount: 5,
      inheritedCount: 1,
      expiredCount: 1,
      parentAccountId: "acct-parent",
    });
  });
});

describe("buildGrantPayload · 保存语义", () => {
  const direct = response().items;

  it("继承项不提交；新增项不带过期；既有项保留原 expiresAt", () => {
    const next = ["domains:read", "tunnels:release", "domains:write", "chat.basic", "legacy.thing"];
    const grants = buildGrantPayload(next, direct, NOW);

    expect(grants.map((grant) => grant.capability)).toEqual([
      "chat.basic",
      "domains:read",
      "domains:write",
      "legacy.thing",
      "tokens:read",
      "tunnels:release",
    ]);
    expect(grants).not.toContainEqual(expect.objectContaining({ capability: "audit:read" }));
    expect(grants.find((grant) => grant.capability === "domains:read")?.expiresAt).toBeUndefined();
    expect(grants.find((grant) => grant.capability === "domains:write")?.expiresAt).toBeUndefined();
  });

  it("保留既有到期时间（未来到期项不被整套保存清掉）", () => {
    const directWithExpiry = [
      { capability: "domains:read", source: "manual", expiresAt: FUTURE_AT },
      { capability: "tunnels:release", source: "manual", expiresAt: null },
    ];
    const grants = buildGrantPayload(["domains:read", "tunnels:release"], directWithExpiry, NOW);
    expect(grants.find((grant) => grant.capability === "domains:read")?.expiresAt).toBe(FUTURE_AT);
    expect(grants.find((grant) => grant.capability === "tunnels:release")?.expiresAt).toBeUndefined();
  });

  it("已过期项不可调整，保存时原样保留（只换 UI，不改整套回收边界）", () => {
    const grants = buildGrantPayload(["domains:read", "tunnels:release"], direct, NOW);
    expect(grants.find((grant) => grant.capability === "tokens:read")?.expiresAt).toBe(EXPIRED_AT);
  });

  it("空选择明确回收全部可调整项，但仍保留过期项", () => {
    const grants = buildGrantPayload([], direct, NOW);
    expect(grants).toEqual([{ capability: "tokens:read", expiresAt: EXPIRED_AT }]);
  });
});

describe("findDangerRemovals · 破坏性二次确认门", () => {
  const model = buildCapabilityPickerModel(response(), NOW);

  it("移除 danger 项 → 命中（用于弹确认）", () => {
    const removals = findDangerRemovals(
      model.items,
      model.baseline,
      model.baseline.filter((slug) => slug !== "tunnels:release"),
    );
    expect(removals.map((item) => item.name)).toEqual(["释放隧道"]);
  });

  it("保留 danger 项 → 不打扰", () => {
    const removals = findDangerRemovals(model.items, model.baseline, model.baseline);
    expect(removals).toEqual([]);
  });

  it("移除非 danger 项 → 不弹确认", () => {
    const removals = findDangerRemovals(
      model.items,
      model.baseline,
      model.baseline.filter((slug) => slug !== "domains:read"),
    );
    expect(removals).toEqual([]);
  });
});

describe("工具函数", () => {
  it("capabilityHumanName：目录 → 字典 → slug 回退", () => {
    expect(capabilityHumanName("domains:read")).toBe("查看域名");
    expect(capabilityHumanName("chat.basic")).toBe("基础对话");
    expect(capabilityHumanName("legacy.thing")).toBe("legacy.thing");
  });

  it("inferCatalogRisk：读族 read / 破坏族 danger / 其余保守 write", () => {
    expect(inferCatalogRisk("foo:read")).toBe("read");
    expect(inferCatalogRisk("foo:revoke")).toBe("danger");
    expect(inferCatalogRisk("foo:write")).toBe("write");
    expect(inferCatalogRisk("chat.basic")).toBe("write");
  });

  it("isExpiredCapability：无 expiresAt 视为永久有效；坏值不误判", () => {
    expect(isExpiredCapability({ capability: "x", source: "manual", expiresAt: null }, NOW)).toBe(
      false,
    );
    expect(
      isExpiredCapability({ capability: "x", source: "manual", expiresAt: "not-a-date" }, NOW),
    ).toBe(false);
  });
});

describe("pendingDangerAdditions · 危险授予确认门口径", () => {
  const model = buildCapabilityPickerModel(response(), NOW);

  it("新授予 danger 才算待确认（baseline 已有/继承的 danger 不算）", () => {
    const baseline = model.baseline; // 含 tunnels:release（danger）
    const withNewDanger = pendingDangerAdditions(model.items, baseline, [
      ...baseline,
      "domains:release",
    ]);
    expect(withNewDanger.map((item) => item.slug)).toEqual(["domains:release"]);

    /* 只保留既有 danger、不加新的 → 空（不打扰无关保存）。 */
    expect(pendingDangerAdditions(model.items, baseline, baseline)).toEqual([]);
  });

  it("危险项被移除后待确认清单随之变化；继承的 danger 永不计入", () => {
    const baseline = model.baseline;
    const next = baseline.filter((slug) => slug !== "tunnels:release");
    /* 移除危险不触发「授予确认」，由 findDangerRemovals 走二次确认。 */
    expect(pendingDangerAdditions(model.items, baseline, next)).toEqual([]);
    /* 初始无 danger 选入一个 danger → 命中；再选第二个 → 两个都列出。 */
    const two = pendingDangerAdditions(model.items, [], ["domains:release", "accounts:ban"]);
    expect(two.map((item) => item.slug).sort()).toEqual(["accounts:ban", "domains:release"]);
  });

  it("继承能力（state=inherited）即使是 danger 也不计入待确认", () => {
    const items = [
      { slug: "custom:release", name: "释放 X", group: "custom", risk: "danger" as const, state: "inherited" as const, reason: "继承" },
      { slug: "custom:delete", name: "删除 X", group: "custom", risk: "danger" as const, state: "available" as const },
    ];
    const pending = pendingDangerAdditions(items, [], ["custom:release", "custom:delete"]);
    expect(pending.map((item) => item.slug)).toEqual(["custom:delete"]);
  });
});
