// FDE2E Hive web —— 导航分组可见性单测（能力门，fix-hive-nav-capability-gating）
//
// 锁定：
// ① 分组顺序＝总览 → 接入 → 应用 → 业务 → 账户 → 管理；
// ② 未挂能力的条目（总览/账户）恒可见；挂了能力的模块（隧道/WebRTC/Dive/模型管理/
//    Token API/短信服务/错误监控/技能库/联系线索/邮件）必须 isAdmin || can(capability)；
// ③ 组标签只随「有可见条目」出现（空组整组消失），以及子路径面包屑回退到父项。
import { describe, expect, it } from "vitest";

import { matchNavItem, ROUTE_META, visibleNavGroups, type NavGroup } from "@/components/blocks/nav-items";

function groupLabels(groups: NavGroup[]): string[] {
  return groups.map((group) => group.label);
}

function itemTitles(groups: NavGroup[], label: string): string[] {
  return groups.find((group) => group.label === label)?.items.map((item) => item.title) ?? [];
}

describe("visibleNavGroups：能力可见性", () => {
  it("admin 直通：无任何能力也是完整分组", () => {
    const groups = visibleNavGroups({ isAdmin: true, isSub: false });

    expect(groupLabels(groups)).toEqual(["总览", "接入", "应用", "业务", "账户", "管理"]);
    expect(itemTitles(groups, "接入")).toEqual(["隧道", "WebRTC", "域名管理"]);
    expect(itemTitles(groups, "应用")).toEqual([
      "错误监控",
      "技能库",
      "Dive 远程配置",
      "模型管理",
      "Token API",
      "短信服务",
      "阿里云 RAM",
      "Chat 应用",
      "Magpie 服务",
      "积分管理",
    ]);
    expect(itemTitles(groups, "业务")).toEqual(["联系线索"]);
  });

  it("非 admin 无能力：所有能力门条目隐藏，接入/应用/业务组整组消失，仅剩总览与账户", () => {
    const groups = visibleNavGroups({ isAdmin: false, isSub: false, can: () => false });

    expect(groupLabels(groups)).toEqual(["总览", "账户"]);
    expect(groups.flatMap((group) => group.items.map((item) => item.url))).toEqual([
      "/",
      "/account",
      "/account/authorized-apps",
      "/subaccounts",
    ]);
  });

  it("未提供 can 时保守隐藏能力门条目（除 admin）", () => {
    const anonymous = visibleNavGroups({ isAdmin: false, isSub: false });

    expect(groupLabels(anonymous)).toEqual(["总览", "账户"]);
    expect(groupLabels(visibleNavGroups({ isAdmin: true, isSub: false }))).toContain("应用");
  });

  it("接入组按 tunnels:read / webrtc:read / domains:read 分别可见", () => {
    const tunnels = visibleNavGroups({ isAdmin: false, isSub: false, can: (need) => need === "tunnels:read" });
    expect(itemTitles(tunnels, "接入")).toEqual(["隧道"]);

    const webrtc = visibleNavGroups({ isAdmin: false, isSub: false, can: (need) => need === "webrtc:read" });
    expect(itemTitles(webrtc, "接入")).toEqual(["WebRTC"]);

    const domains = visibleNavGroups({ isAdmin: false, isSub: false, can: (need) => need === "domains:read" });
    expect(itemTitles(domains, "接入")).toEqual(["域名管理"]);
  });

  it("应用组按各自能力门可见（bugtracker:read / skills:read / dive:read / models:read / tokenapi:read / sms:read）", () => {
    const onlyBug = visibleNavGroups({ isAdmin: false, isSub: false, can: (need) => need === "bugtracker:read" });
    expect(itemTitles(onlyBug, "应用")).toEqual(["错误监控"]);

    const all = visibleNavGroups({
      isAdmin: false,
      isSub: false,
      can: (need) =>
        ["skills:read", "dive:read", "models:read", "tokenapi:read", "sms:read"].includes(need),
    });
    expect(itemTitles(all, "应用")).toEqual([
      "技能库",
      "Dive 远程配置",
      "模型管理",
      "Token API",
      "短信服务",
    ]);
  });

  it("业务组按 contact:read 可见；管理组仍仅 admin", () => {
    const groups = visibleNavGroups({
      isAdmin: false,
      isSub: false,
      can: (need) => need === "contact:read",
    });
    expect(itemTitles(groups, "业务")).toEqual(["联系线索"]);
    expect(groupLabels(groups)).not.toContain("管理");
  });

  it("子账号同样按能力可见（hideForSub 只影响子账号条目）", () => {
    const groups = visibleNavGroups({
      isAdmin: false,
      isSub: true,
      can: (need) => need === "skills:read" || need === "sms:read",
    });
    expect(itemTitles(groups, "应用")).toEqual(["技能库", "短信服务"]);
    expect(itemTitles(groups, "账户")).not.toContain("子账号");
  });
});

describe("ROUTE_META：应用路由的标题与分组", () => {
  it("/apps/bugsink、/apps/skills、/apps/dive、/apps/models、/apps/token-api、/sms 落在「应用」组", () => {
    expect(ROUTE_META["/apps/bugsink"]).toEqual({ title: "错误监控", group: "应用" });
    expect(ROUTE_META["/apps/skills"]).toEqual({ title: "技能库", group: "应用" });
    expect(ROUTE_META["/apps/dive"]).toEqual({ title: "Dive 远程配置", group: "应用" });
    expect(ROUTE_META["/apps/models"]).toEqual({ title: "模型管理", group: "应用" });
    expect(ROUTE_META["/apps/token-api"]).toEqual({ title: "Token API", group: "应用" });
    expect(ROUTE_META["/sms"]).toEqual({ title: "短信服务", group: "应用" });
    expect(ROUTE_META["/domains"]).toEqual({ title: "域名管理", group: "接入" });
    expect(matchNavItem("/domains")?.title).toBe("域名管理");
    expect(ROUTE_META["/aliyun-ram"]).toEqual({ title: "阿里云 RAM", group: "应用" });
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
