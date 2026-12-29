// FDE2E Hive web —— 导航分组可见性单测（应用组 + 能力门，hive-app-integrations）
//
// 锁定三件事：
// ① 分组顺序＝总览 → 接入 → **应用** → 账户 → 管理（应用组落在接入之后、账户之前）；
// ② `item.capability` 的可见性＝`isAdmin || can(capability)`；未提供 `can` 时保守隐藏
//    （除 admin）——导航不得承诺页面可达；
// ③ 组标签只随「有可见条目」出现（空组整组消失），以及子路径面包屑回退到父项。
import { describe, expect, it } from "vitest";

import { matchNavItem, ROUTE_META, visibleNavGroups, type NavGroup } from "@/components/blocks/nav-items";

function groupLabels(groups: NavGroup[]): string[] {
  return groups.map((group) => group.label);
}

function itemTitles(groups: NavGroup[], label: string): string[] {
  return groups.find((group) => group.label === label)?.items.map((item) => item.title) ?? [];
}

describe("visibleNavGroups：应用能力可见性", () => {
  it("admin 直通：无任何能力也是完整分组（应用组在接入之后、业务组在应用之后）", () => {
    const groups = visibleNavGroups({ isAdmin: true, isSub: false });

    expect(groupLabels(groups)).toEqual(["总览", "接入", "应用", "业务", "账户", "管理"]);
    expect(itemTitles(groups, "应用")).toEqual([
      "错误监控",
      "技能库",
      "Dive 远程配置",
      "模型管理",
      "Token API",
      "Chat 应用",
      "Magpie 服务",
      "积分管理",
    ]);
    expect(itemTitles(groups, "业务")).toEqual(["联系线索"]);
  });

  it("业务组按 contact:read 可见：非 admin 被授予能力后也能看到入口", () => {
    const groups = visibleNavGroups({
      isAdmin: false,
      isSub: false,
      can: (need) => need === "contact:read",
    });

    expect(itemTitles(groups, "业务")).toEqual(["联系线索"]);
    expect(
      groups.flatMap((group) => group.items.map((item) => item.url)),
    ).toContain("/contact");
  });

  it("没有 contact:read 时业务组整组消失（管理组仍仅 admin）", () => {
    const groups = visibleNavGroups({ isAdmin: false, isSub: false, can: () => false });

    expect(groupLabels(groups)).not.toContain("业务");
    expect(groupLabels(groups)).not.toContain("管理");
  });

  it("非 admin 具备 bugtracker:read：只看到错误监控与公开的 Dive 入口", () => {
    const groups = visibleNavGroups({
      isAdmin: false,
      isSub: false,
      can: (need) => need === "bugtracker:read",
    });

    expect(itemTitles(groups, "应用")).toEqual(["错误监控", "Dive 远程配置", "模型管理", "Token API"]);
    expect(groupLabels(groups)).not.toContain("管理");
  });

  it("非 admin 两项应用能力齐备：错误监控与技能库都可见", () => {
    const groups = visibleNavGroups({ isAdmin: false, isSub: false, can: () => true });

    expect(itemTitles(groups, "应用")).toEqual(["错误监控", "技能库", "Dive 远程配置", "模型管理", "Token API"]);
  });

  it("非 admin 无能力：能力门应用隐藏，公开的 Dive 入口仍在", () => {
    const groups = visibleNavGroups({ isAdmin: false, isSub: false, can: () => false });

    expect(itemTitles(groups, "应用")).toEqual(["Dive 远程配置", "模型管理", "Token API"]);
    expect(groups.flatMap((group) => group.items.map((item) => item.url))).not.toContain(
      "/apps/bugsink",
    );
  });

  it("未提供 can 时保守隐藏能力门应用（除 admin）", () => {
    const anonymousCapabilities = visibleNavGroups({ isAdmin: false, isSub: false });

    expect(itemTitles(anonymousCapabilities, "应用")).toEqual(["Dive 远程配置", "模型管理", "Token API"]);
    expect(groupLabels(visibleNavGroups({ isAdmin: true, isSub: false }))).toContain("应用");
  });

  it("子账号同样按能力可见（hideForSub 不影响应用条目）", () => {
    const groups = visibleNavGroups({
      isAdmin: false,
      isSub: true,
      can: (need) => need === "skills:read",
    });

    expect(itemTitles(groups, "应用")).toEqual(["技能库", "Dive 远程配置", "模型管理", "Token API"]);
    expect(itemTitles(groups, "账户")).not.toContain("子账号");
  });
});

describe("ROUTE_META：应用路由的标题与分组", () => {
  it("/apps/bugsink、/apps/skills、/apps/dive 与 /apps/token-api 落在「应用」组", () => {
    expect(ROUTE_META["/apps/bugsink"]).toEqual({ title: "错误监控", group: "应用" });
    expect(ROUTE_META["/apps/skills"]).toEqual({ title: "技能库", group: "应用" });
    expect(ROUTE_META["/apps/dive"]).toEqual({ title: "Dive 远程配置", group: "应用" });
    expect(ROUTE_META["/apps/models"]).toEqual({ title: "模型管理", group: "应用" });
    expect(ROUTE_META["/apps/token-api"]).toEqual({ title: "Token API", group: "应用" });
  });

  it("积分管理落在「应用」组且仅管理员可见，Magpie 关键词同步为积分", () => {
    const adminGroups = visibleNavGroups({ isAdmin: true, isSub: false });
    const points = adminGroups
      .find((group) => group.label === "应用")
      ?.items.find((item) => item.url === "/apps/points");
    expect(points?.title).toBe("积分管理");
    expect(points?.admin).toBe(true);
    expect(points?.keywords).toContain("积分");
    const magpie = adminGroups
      .find((group) => group.label === "应用")
      ?.items.find((item) => item.url === "/apps/magpie");
    expect(magpie?.keywords).toContain("积分");
    expect(magpie?.keywords).not.toContain("余额");
    expect(ROUTE_META["/apps/points"]).toEqual({ title: "积分管理", group: "应用" });
    expect(matchNavItem("/apps/points")?.title).toBe("积分管理");

    const userGroups = visibleNavGroups({ isAdmin: false, isSub: false, can: () => true });
    expect(itemTitles(userGroups, "应用")).not.toContain("积分管理");
  });

  it("/contact 落在「业务」组，面包屑与命令面板同源", () => {
    expect(ROUTE_META["/contact"]).toEqual({ title: "联系线索", group: "业务" });
    expect(matchNavItem("/contact")?.title).toBe("联系线索");
  });

  it("子路径面包屑回退到父项（壳层用 matchNavItem 的最长前缀）", () => {
    const bugsink = matchNavItem("/apps/bugsink/issues/42");
    const skills = matchNavItem("/apps/skills/example-skill");

    expect(bugsink?.url).toBe("/apps/bugsink");
    expect(skills?.url).toBe("/apps/skills");
    expect(bugsink ? ROUTE_META[bugsink.url] : undefined).toEqual({
      title: "错误监控",
      group: "应用",
    });
    expect(skills ? ROUTE_META[skills.url] : undefined).toEqual({ title: "技能库", group: "应用" });
  });
});

describe("已授权应用导航：父路径不吞子路径", () => {
  it("/account/authorized-apps 取最长前缀，不回退到「我的账户」", () => {
    expect(matchNavItem("/account/authorized-apps")?.title).toBe("已授权应用");
    expect(matchNavItem("/account")?.title).toBe("我的账户");
    expect(ROUTE_META["/account/authorized-apps"]).toEqual({
      title: "已授权应用",
      group: "账户",
    });
  });

  it("管理组 OIDC 应用条目挂 canonical 路径与权限面", () => {
    const groups = visibleNavGroups({ isAdmin: true, isSub: false });
    const item = groups
      .find((group) => group.label === "管理")
      ?.items.find((entry) => entry.url === "/oauth-clients");

    expect(item?.title).toBe("OIDC 应用");
    expect(matchNavItem("/oauth-clients")?.title).toBe("OIDC 应用");
  });
});

describe("邀请注册导航：功能名与凭证名分离", () => {
  it("管理组条目使用「邀请注册」/ 英文关键词与 canonical 路径", () => {
    const groups = visibleNavGroups({ isAdmin: true, isSub: false });
    const item = groups
      .find((group) => group.label === "管理")
      ?.items.find((entry) => entry.url === "/invite-registrations");

    expect(item?.title).toBe("邀请注册");
    expect(item?.keywords).toContain("Invite registration");
    expect(ROUTE_META["/invite-registrations"]).toEqual({ title: "邀请注册", group: "管理" });
    expect(matchNavItem("/invite-registrations")?.title).toBe("邀请注册");
  });
});
