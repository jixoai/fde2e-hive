// FDE2E Hive web —— 导航分组可见性单测（hive-account-domains）
//
// 锁定：
// ① hive 管理端分组＝员工管理/客户管理/企业管理/应用/权限模板/系统，全部 admin-only；
// ② 无「子账号」「账户管理」旧导航名；
// ③ accounts 用户端扁平一级导航（首页/我的应用/账号信息/登录与安全/关联的应用/我的组织），
//    不出现管理导航；「我的组织」仅组织成员可见；
// ④ 能力门条目须 admin 或 can(capability)；
// ⑤ 面包屑最长前缀匹配与入口覆盖。
import { describe, expect, it } from "vitest";

import {
  ACCOUNTS_NAV_GROUPS,
  HIVE_NAV_GROUPS,
  matchNavItem,
  navGroupsFor,
  routeMetaFor,
  ROUTE_META,
  visibleNavGroups,
  type NavGroup,
} from "@/components/blocks/nav-items";

function groupLabels(groups: NavGroup[]): string[] {
  return groups.map((group) => group.label);
}

function itemTitles(groups: NavGroup[], label: string): string[] {
  return groups.find((group) => group.label === label)?.items.map((item) => item.title) ?? [];
}

describe("hive 管理端导航分组", () => {
  it("admin 可见 6 分组（顺序固定），员工管理含四个二级入口", () => {
    const groups = visibleNavGroups({ isAdmin: true });
    expect(groupLabels(groups)).toEqual(["员工管理", "客户管理", "企业管理", "应用", "权限模板", "系统"]);
    expect(itemTitles(groups, "员工管理")).toEqual(["员工列表", "能力分配", "邮箱管理", "邀请注册"]);
    expect(itemTitles(groups, "客户管理")).toEqual(["客户列表"]);
    expect(itemTitles(groups, "企业管理")).toEqual(["组织列表", "创建申请审核"]);
    expect(itemTitles(groups, "权限模板")).toEqual(["权限模板"]);
    expect(itemTitles(groups, "系统")).toEqual(["OIDC 应用", "API 令牌", "审计日志", "注册策略"]);
    const appTitles = itemTitles(groups, "应用");
    expect(appTitles).toContain("应用目录");
    expect(appTitles).toContain("联系线索");
    expect(appTitles).toContain("错误监控");
    expect(appTitles).toContain("域名管理");
    expect(appTitles).toContain("交易");
  });

  it("/pay 落在「应用」组且仅 admin 或 capabilityAny 命中时可见", () => {
    const admin = visibleNavGroups({ isAdmin: true });
    expect(itemTitles(admin, "应用")).toContain("交易");
    // 非 admin 在 hive 入口无管理导航（含交易）。
    expect(visibleNavGroups({ isAdmin: false, can: () => true })).toEqual([]);
    // 入口能力 OR：pay:read 或分配派生的 pay.app:* 任一命中即可见（accounts 用户端）。
    expect(
      visibleNavGroups({ isAdmin: false, entry: "accounts", can: (need) => need === "pay:read" }).flatMap((g) =>
        g.items.map((i) => i.title),
      ),
    ).toContain("交易");
    expect(
      visibleNavGroups({ isAdmin: false, entry: "accounts", can: (need) => need === "pay.app:*" }).flatMap((g) =>
        g.items.map((i) => i.title),
      ),
    ).toContain("交易");
    expect(
      visibleNavGroups({ isAdmin: false, entry: "accounts", can: () => false }).flatMap((g) =>
        g.items.map((i) => i.title),
      ),
    ).not.toContain("交易");
  });

  it("应用组里 短信服务 → 阿里云 RAM → 域名管理 相邻成组（管理端）", () => {
    const apps = HIVE_NAV_GROUPS.find((group) => group.label === "应用")?.items.map((item) => item.url) ?? [];
    const sms = apps.indexOf("/sms");
    const ram = apps.indexOf("/aliyun-ram");
    const domains = apps.indexOf("/domains");
    expect(sms).toBeGreaterThanOrEqual(0);
    expect(ram).toBe(sms + 1);
    expect(domains).toBe(ram + 1);
  });

  it("非 admin 在 hive 入口看不到任何管理导航", () => {
    const groups = visibleNavGroups({ isAdmin: false, can: () => true });
    expect(groups).toEqual([]);
  });

  it("不存在「子账号」「账户管理」旧导航名", () => {
    const allTitles = HIVE_NAV_GROUPS.flatMap((group) => group.items.map((item) => item.title));
    expect(allTitles).not.toContain("子账号");
    expect(allTitles).not.toContain("账户管理");
    expect(allTitles).toContain("员工列表");
  });

  it("能力门条目 admin 直通；未挂能力的目录入口恒可见", () => {
    const groups = visibleNavGroups({ isAdmin: true });
    const apps = itemTitles(groups, "应用");
    expect(apps).toContain("错误监控");
    expect(apps).toContain("Dive 远程配置");
    expect(apps).toContain("Token API");
    // 主分支新增应用（阿里云 RAM、积分管理）仍在「应用」组
    expect(apps).toContain("阿里云 RAM");
    expect(apps).toContain("积分管理");
  });

  it("Magpie 搜索关键词用「余额/额度」口径，积分关键词只归 /apps/points", () => {
    const appsGroup = HIVE_NAV_GROUPS.find((group) => group.label === "应用");
    const magpie = appsGroup?.items.find((item) => item.url === "/apps/magpie");
    const points = appsGroup?.items.find((item) => item.url === "/apps/points");
    expect(magpie?.keywords).toContain("余额");
    expect(magpie?.keywords).not.toContain("积分");
    expect(points?.keywords).toContain("积分");
  });
});

describe("域名管理入口（主分支 domains 功能 × 双入口）", () => {
  it("hive 管理端：admin 直通见域名管理；非 admin 无管理导航", () => {
    const admin = visibleNavGroups({ isAdmin: true });
    expect(admin.flatMap((g) => g.items.map((i) => i.title))).toContain("域名管理");
    const nonAdmin = visibleNavGroups({ isAdmin: false, can: () => true });
    expect(nonAdmin).toEqual([]);
  });

  it("accounts 用户端：域名管理按 domains:read 显隐", () => {
    const denied = visibleNavGroups({ isAdmin: false, entry: "accounts", can: () => false });
    expect(denied.flatMap((g) => g.items.map((i) => i.title))).not.toContain("域名管理");
    const granted = visibleNavGroups({
      isAdmin: false,
      entry: "accounts",
      can: (need) => need === "domains:read",
    });
    expect(granted.flatMap((g) => g.items.map((i) => i.title))).toContain("域名管理");
  });
});

describe("accounts 用户端扁平导航", () => {
  it("扁平一级导航（无分组标签）含 首页/我的应用/账号信息/登录与安全/关联的应用/我的组织", () => {
    expect(ACCOUNTS_NAV_GROUPS).toHaveLength(1);
    expect(ACCOUNTS_NAV_GROUPS[0].hideLabel).toBe(true);
    const titles = ACCOUNTS_NAV_GROUPS[0].items.map((item) => item.title);
    for (const label of ["首页", "我的应用", "账号信息", "登录与安全", "关联的应用", "我的组织"]) {
      expect(titles).toContain(label);
    }
  });

  it("组织成员才看到「我的组织」；无成员关系时隐藏", () => {
    const member = visibleNavGroups({ isAdmin: true, entry: "accounts", hasOrgMembership: true });
    expect(member.flatMap((group) => group.items.map((item) => item.title))).toContain("我的组织");
    const plain = visibleNavGroups({ isAdmin: true, entry: "accounts", hasOrgMembership: false });
    expect(plain.flatMap((group) => group.items.map((item) => item.title))).not.toContain("我的组织");
  });

  it("用户端不出现管理导航与作用域切换器语义", () => {
    const titles = visibleNavGroups({
      isAdmin: true,
      entry: "accounts",
      hasOrgMembership: true,
      can: () => true,
    }).flatMap((group) => group.items.map((item) => item.title));
    for (const forbidden of ["员工列表", "客户列表", "组织列表", "权限模板", "审计日志", "注册策略"]) {
      expect(titles).not.toContain(forbidden);
    }
  });

  it("能力门在用户端按 can(capability) 过滤（隧道/WebRTC/域名管理/工作邮箱/访问令牌）", () => {
    const plain = visibleNavGroups({
      isAdmin: false,
      entry: "accounts",
      can: () => false,
    }).flatMap((group) => group.items.map((item) => item.title));
    expect(plain).not.toContain("隧道");
    expect(plain).not.toContain("域名管理");
    expect(plain).not.toContain("访问令牌");
    const granted = visibleNavGroups({
      isAdmin: false,
      entry: "accounts",
      can: (need) => need === "tokens:read",
    }).flatMap((group) => group.items.map((item) => item.title));
    expect(granted).toContain("访问令牌");
  });

  it("navGroupsFor 按入口返回对应导航", () => {
    expect(navGroupsFor("hive")).toBe(HIVE_NAV_GROUPS);
    expect(navGroupsFor("accounts")).toBe(ACCOUNTS_NAV_GROUPS);
  });
});

describe("ROUTE_META 与最长前缀匹配", () => {
  it("hive 路径落对应分组标题", () => {
    expect(ROUTE_META["/users"]).toEqual({ title: "员工列表", group: "员工管理" });
    expect(ROUTE_META["/customers"]).toEqual({ title: "客户列表", group: "客户管理" });
    expect(ROUTE_META["/orgs"]).toEqual({ title: "组织列表", group: "企业管理" });
    expect(ROUTE_META["/apps"]).toEqual({ title: "应用目录", group: "应用" });
    expect(ROUTE_META["/permission-templates"]).toEqual({ title: "权限模板", group: "权限模板" });
    expect(ROUTE_META["/oauth-clients"]).toEqual({ title: "OIDC 应用", group: "系统" });
    expect(ROUTE_META["/contact"]).toEqual({ title: "联系线索", group: "应用" });
    expect(ROUTE_META["/aliyun-ram"]).toEqual({ title: "阿里云 RAM", group: "应用" });
    expect(ROUTE_META["/apps/points"]).toEqual({ title: "积分管理", group: "应用" });
    expect(ROUTE_META["/org-requests"]).toEqual({ title: "创建申请审核", group: "企业管理" });
    expect(ROUTE_META["/domains"]).toEqual({ title: "域名管理", group: "应用" });
    expect(matchNavItem("/domains", "hive")?.title).toBe("域名管理");
    expect(routeMetaFor("/domains", "hive")).toEqual({ title: "域名管理", group: "应用" });
    expect(routeMetaFor("/domains", "accounts")).toEqual({ title: "域名管理", group: "我的应用" });
  });

  it("子路径面包屑回退到父项（最长前缀）", () => {
    const bugsink = matchNavItem("/apps/bugsink/issues/42", "hive");
    expect(bugsink?.url).toBe("/apps/bugsink");
    expect(routeMetaFor("/apps/bugsink/issues/42", "hive")).toEqual({
      title: "错误监控",
      group: "应用",
    });
  });

  it("accounts 入口路径标题（首页/我的应用/我的组织等）", () => {
    expect(routeMetaFor("/", "accounts")).toEqual({ title: "首页", group: "首页" });
    expect(routeMetaFor("/apps", "accounts")).toEqual({ title: "我的应用", group: "我的应用" });
    expect(routeMetaFor("/account", "accounts")).toEqual({ title: "账号信息", group: "账号信息" });
    expect(routeMetaFor("/account/security", "accounts")).toEqual({ title: "登录与安全", group: "登录与安全" });
    expect(routeMetaFor("/account/authorized-apps", "accounts")).toEqual({
      title: "关联的应用",
      group: "关联的应用",
    });
    expect(routeMetaFor("/orgs", "accounts")).toEqual({ title: "我的组织", group: "我的组织" });
  });

  it("已授权应用取最长前缀，不回退到账号页", () => {
    expect(matchNavItem("/account/authorized-apps", "accounts")?.title).toBe("关联的应用");
    expect(matchNavItem("/account", "accounts")?.title).toBe("账号信息");
  });

  it("/pay 路由元信息与动态详情页面包屑", () => {
    expect(ROUTE_META["/pay"]).toEqual({ title: "交易", group: "应用" });
    expect(matchNavItem("/pay", "hive")?.title).toBe("交易");
    expect(matchNavItem("/pay/orders/abc", "hive")?.url).toBe("/pay");
    expect(ROUTE_META["/pay/apps"]).toEqual({ title: "交易应用", group: "应用" });
    expect(ROUTE_META["/pay/orders/:id"]).toEqual({ title: "订单详情", group: "应用" });
    expect(routeMetaFor("/pay", "hive")).toEqual({ title: "交易", group: "应用" });
    expect(routeMetaFor("/pay/apps", "hive")).toEqual({ title: "交易应用", group: "应用" });
    expect(routeMetaFor("/pay/apps/11111111-1111-1111-1111-111111111111", "hive")).toEqual({ title: "应用详情", group: "应用" });
    expect(routeMetaFor("/pay/orders/abc", "hive")).toEqual({ title: "订单详情", group: "应用" });
    expect(routeMetaFor("/pay/channels/abc", "hive")).toEqual({ title: "渠道详情", group: "应用" });
    // 未知子路径按 main 的最长前缀语义回退到父导航项（/pay）。
    expect(routeMetaFor("/pay/unknown", "hive")).toEqual({ title: "交易", group: "应用" });
    expect(routeMetaFor("/pay", "accounts")).toEqual({ title: "交易", group: "我的应用" });
    expect(routeMetaFor("/pay/orders/abc", "accounts")).toEqual({ title: "订单详情", group: "我的应用" });
  });

  it("应用目录 /apps 精确匹配，不吞 /apps/bugsink 子路由", () => {
    expect(matchNavItem("/apps", "hive")?.url).toBe("/apps");
    expect(matchNavItem("/apps/bugsink", "hive")?.url).toBe("/apps/bugsink");
  });
});
