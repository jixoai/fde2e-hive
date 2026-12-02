// FDE2E Hive web —— 邀请注册预置能力适配层单测（22 项目录映射 / 预设去 CI / 往返）
import { describe, expect, it } from "vitest";

import { CAPABILITY_CATALOG } from "@/lib/capability-catalog";
import {
  INVITE_REGISTRATION_GRANT_ITEMS,
  INVITE_REGISTRATION_GRANT_PRESETS,
  toGrantItems,
  toInviteRegistrationGrantsPayload,
} from "@/lib/invite-registration-grants";

describe("邀请注册预置能力适配层", () => {
  it("22 项目录逐项映射，字段不改写", () => {
    expect(INVITE_REGISTRATION_GRANT_ITEMS).toHaveLength(22);
    expect(INVITE_REGISTRATION_GRANT_ITEMS.map((item) => item.slug)).toEqual(
      CAPABILITY_CATALOG.map((item) => item.slug),
    );
    for (const [index, item] of INVITE_REGISTRATION_GRANT_ITEMS.entries()) {
      const source = CAPABILITY_CATALOG[index];
      expect(item).toMatchObject({
        slug: source.slug,
        name: source.name,
        group: source.group,
        risk: source.risk,
        description: source.description,
      });
    }
  });

  it("只接受目录里存在的能力，自定义目录不会掺入旧清单", () => {
    const items = toGrantItems([
      { slug: "custom:read", name: "自定义", group: "custom", risk: "read", description: "x" },
    ]);
    expect(items).toEqual([
      {
        slug: "custom:read",
        name: "自定义",
        group: "custom",
        risk: "read",
        description: "x",
      },
    ]);
  });

  it("预设排除 CI 档，保留只读 / 运维 / 全权", () => {
    expect(INVITE_REGISTRATION_GRANT_PRESETS.map((preset) => preset.id)).toEqual(["read", "ops", "admin"]);
  });

  it("grants 往返原样提交", () => {
    const grants = ["domains:read", "tunnels:write"];
    expect(toInviteRegistrationGrantsPayload(grants)).toEqual(grants);
    expect(toInviteRegistrationGrantsPayload([])).toEqual([]);
  });
});
