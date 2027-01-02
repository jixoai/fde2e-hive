// FDE2E Hive web —— 导航分组可见性单测（hive-account-domains）
//
// 锁定：
// ① hive 管理端分组＝员工管理/客户管理/企业管理/应用/权限模板/系统；管理分组与管理性条目 admin-only，
//    「应用」组自助条目对任意 internal 账号按能力门显示（admin 直通）；
// ② 无「子账号」「账户管理」旧导航名；
// ③ accounts 用户端扁平一级导航（首页/订单/我的应用/账号信息/登录与安全/关联的应用/我的组织），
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
    expect(appTitles).toContain("应用中心");
    expect(appTitles).toContain("联系线索");
    expect(appTitles).toContain("错误监控");
    expect(appTitles).toContain("域名管理");
    expect(appTitles).toContain("交易");
  });

  it("应用组补齐隧道/WebRTC/工作邮箱，且顺序在域名管理之后、Chat 应用之前", () => {
    const apps = HIVE_NAV_GROUPS.find((group) => group.label === "应用")?.items.map((item) => item.title) ?? [];
    const domains = apps.indexOf("域名管理");
    const tunnels = apps.indexOf("隧道");
    const webrtc = apps.indexOf("WebRTC");
    const mail = apps.indexOf("工作邮箱");
    const chat = apps.indexOf("Chat 应用");
    expect(domains).toBeGreaterThanOrEqual(0);
    expect(tunnels).toBe(domains + 1);
    expect(webrtc).toBe(tunnels + 1);
    expect(mail).toBe(webrtc + 1);
    expect(chat).toBe(mail + 1);
  });

  it("应用组的能力门条目（隧道/WebRTC/工作邮箱/域名管理）带 capability", () => {
    const apps = HIVE_NAV_GROUPS.find((group) => group.label === "应用")?.items ?? [];
    const byTitle = (title: string) => apps.find((item) => item.title === title);
    expect(byTitle("隧道")?.capability).toBe("tunnels:read");
    expect(byTitle("WebRTC")?.capability).toBe("webrtc:read");
    expect(byTitle("工作邮箱")?.capability).toBe("mail.basic");
    expect(byTitle("域名管理")?.capability).toBe("domains:read");
  });

  it("/pay 落在「应用」组且仅 admin 或 capabilityAny 命中时可见", () => {
    const admin = visibleNavGroups({ isAdmin: true });
    expect(itemTitles(admin, "应用")).toContain("交易");
    // 非 admin「应用」组只保留自助条目（能力门命中才可见；管理性条目 adminOnly 隐藏）。
    const none = visibleNavGroups({ isAdmin: false, can: () => false });
    expect(none).toEqual([]);
    const pay = visibleNavGroups({ isAdmin: false, can: (need) => need === "pay:read" });
    expect(groupLabels(pay)).toEqual(["应用"]);
    expect(itemTitles(pay, "应用")).toEqual(["交易"]);
    const payAppWildcard = visibleNavGroups({
      isAdmin: false,
      can: (need) => need === "pay.app:*",
    });
    expect(itemTitles(payAppWildcard, "应用")).toEqual(["交易"]);
  });

  it("应用组里 短信服务 → 阿里云 RAM → 云资源 → 域名管理 相邻成组（管理端）", () => {
    const apps = HIVE_NAV_GROUPS.find((group) => group.label === "应用")?.items.map((item) => item.url) ?? [];
    const sms = apps.indexOf("/sms");
    const ram = apps.indexOf("/aliyun-ram");
    const cloud = apps.indexOf("/cloud");
    const domains = apps.indexOf("/domains");
    expect(sms).toBeGreaterThanOrEqual(0);
    expect(ram).toBe(sms + 1);
    expect(cloud).toBe(ram + 1);
    expect(domains).toBe(cloud + 1);
  });

  it("云资源条目标记 adminOnly 与 cloud:read 能力门，ROUTE_META 归「应用」组", () => {
    const apps = HIVE_NAV_GROUPS.find((group) => group.label === "应用")?.items ?? [];
    const cloud = apps.find((item) => item.url === "/cloud");
    expect(cloud?.title).toBe("云资源");
    expect(cloud?.adminOnly).toBe(true);
    expect(cloud?.capability).toBe("cloud:read");
    expect(ROUTE_META["/cloud"]).toEqual({ title: "云资源", group: "应用" });
    expect(routeMetaFor("/cloud", "hive")).toEqual({ title: "云资源", group: "应用" });
  });

  it("非 admin 在 hive 入口看不到任何管理组与管理性条目，只按能力显示应用自助条目", () => {
    const groups = visibleNavGroups({ isAdmin: false, can: () => true });
    expect(groupLabels(groups)).toEqual(["应用"]);
    expect(itemTitles(groups, "应用")).toEqual(["交易", "域名管理", "隧道", "WebRTC", "工作邮箱"]);
  });

  it("非 admin 仅持 tunnels:read：只见「应用」组中的隧道（+ 其他能力命中项）", () => {
    const groups = visibleNavGroups({ isAdmin: false, can: (need) => need === "tunnels:read" });
    expect(groupLabels(groups)).toEqual(["应用"]);
    expect(itemTitles(groups, "应用")).toEqual(["隧道"]);
    const allTitles = groups.flatMap((g) => g.items.map((i) => i.title));
    for (const hidden of [
      "员工列表",
      "能力分配",
      "邮箱管理",
      "邀请注册",
      "客户列表",
      "组织列表",
      "创建申请审核",
      "应用目录",
      "联系线索",
      "错误监控",
      "技能库",
      "Dive 远程配置",
      "模型管理",
      "Token API",
      "短信服务",
      "阿里云 RAM",
      "云资源",
      "Chat 应用",
      "Magpie 服务",
      "积分管理",
      "权限模板",
      "OIDC 应用",
      "API 令牌",
      "审计日志",
      "注册策略",
    ]) {
      expect(allTitles).not.toContain(hidden);
    }
  });

  it("accounts 入口不因 adminOnly 泄露管理条目；admin 直通全部自助条目", () => {
    const admin = visibleNavGroups({ isAdmin: true, entry: "accounts", can: () => false });
    expect(groupLabels(admin)).toEqual(["导航"]);
    expect(itemTitles(admin, "导航")).not.toContain("隧道");
    const nonAdmin = visibleNavGroups({
      isAdmin: false,
      entry: "accounts",
      hasOrgMembership: true,
      can: () => true,
    });
    expect(groupLabels(nonAdmin)).toEqual(["导航"]);
    expect(itemTitles(nonAdmin, "导航")).not.toContain("交易");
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

describe("AI 员工直达导航入口（requiresAgentAttachments，按挂靠关系而非 admin）", () => {
  it("无挂靠时（无论 admin）隐藏；有挂靠时 admin 与非 admin internal 均可见", () => {
    const adminNoAttach = visibleNavGroups({ isAdmin: true });
    expect(itemTitles(adminNoAttach, "员工管理")).toEqual(["员工列表", "能力分配", "邮箱管理", "邀请注册"]);
    expect(itemTitles(adminNoAttach, "员工管理")).not.toContain("AI 员工直达");

    const adminWithAttach = visibleNavGroups({ isAdmin: true, hasAgentAttachments: true });
    expect(itemTitles(adminWithAttach, "员工管理")).toEqual([
      "员工列表",
      "能力分配",
      "邮箱管理",
      "邀请注册",
      "AI 员工直达",
    ]);

    const nonAdminWithAttach = visibleNavGroups({
      isAdmin: false,
      internal: true,
      hasAgentAttachments: true,
      can: () => false,
    });
    // 员工管理组排最前，其后无能力时只剩空组被过滤（「应用」组 AI 员工挂靠 requiresInternal 可见）。
    expect(groupLabels(nonAdminWithAttach)).toEqual(["员工管理", "应用"]);
    expect(itemTitles(nonAdminWithAttach, "员工管理")).toEqual(["AI 员工直达"]);
    expect(itemTitles(nonAdminWithAttach, "应用")).toEqual(["AI 员工挂靠"]);
  });

  it("非 admin 无挂靠或 hasAgentAttachments=false 时看不到员工管理组（其余可见组不变）", () => {
    for (const groups of [
      visibleNavGroups({ isAdmin: false, internal: true, can: () => true }),
      visibleNavGroups({ isAdmin: false, internal: true, hasAgentAttachments: false, can: () => true }),
    ]) {
      expect(groupLabels(groups)).toEqual(["应用"]);
      expect(itemTitles(groups, "员工管理")).toEqual([]);
    }
  });

  it("外部账号即使标记有挂靠也不可见该条目（requiresInternal）", () => {
    const external = visibleNavGroups({
      isAdmin: false,
      internal: false,
      hasAgentAttachments: true,
      can: () => true,
    });
    expect(itemTitles(external, "员工管理")).not.toContain("AI 员工直达");
  });

  it("ROUTE_META 与面包屑分组：/agent-quick-access 归员工管理", () => {
    expect(ROUTE_META["/agent-quick-access"]).toEqual({ title: "AI 员工直达", group: "员工管理" });
    expect(matchNavItem("/agent-quick-access", "hive")?.title).toBe("AI 员工直达");
    expect(routeMetaFor("/agent-quick-access", "hive")).toEqual({ title: "AI 员工直达", group: "员工管理" });
  });
});

describe("AI 员工挂靠导航入口（requiresInternal）", () => {
  it("internal 非 admin 可见；非 internal 或未传 internal 时隐藏；admin 直通", () => {
    const internal = visibleNavGroups({ isAdmin: false, internal: true, can: () => false });
    expect(itemTitles(internal, "应用")).toContain("AI 员工挂靠");
    const external = visibleNavGroups({ isAdmin: false, internal: false, can: () => true });
    expect(itemTitles(external, "应用")).not.toContain("AI 员工挂靠");
    const admin = visibleNavGroups({ isAdmin: true, can: () => false });
    expect(itemTitles(admin, "应用")).toContain("AI 员工挂靠");
  });
});

describe("域名管理入口（主分支 domains 功能 × 双入口）", () => {
  it("hive 管理端：admin 直通见域名管理/隧道/WebRTC/工作邮箱；非 admin 仅能力门命中时见自助条目", () => {
    const admin = visibleNavGroups({ isAdmin: true });
    const titles = admin.flatMap((g) => g.items.map((i) => i.title));
    expect(titles).toContain("域名管理");
    expect(titles).toContain("隧道");
    expect(titles).toContain("WebRTC");
    expect(titles).toContain("工作邮箱");
    const nonAdmin = visibleNavGroups({ isAdmin: false, can: (need) => need === "domains:read" });
    expect(groupLabels(nonAdmin)).toEqual(["应用"]);
    expect(itemTitles(nonAdmin, "应用")).toEqual(["域名管理"]);
  });

  it("hive 管理端控制台条目按 capability 过滤（非 admin 只按能力显示自助条目；admin 直通）", () => {
    const admin = visibleNavGroups({ isAdmin: true });
    expect(admin.flatMap((g) => g.items.map((i) => i.title))).toEqual(
      expect.arrayContaining(["隧道", "WebRTC", "域名管理", "工作邮箱", "交易"]),
    );
    const nonAdmin = visibleNavGroups({ isAdmin: false, can: () => false });
    expect(nonAdmin).toEqual([]);
    const granted = visibleNavGroups({
      isAdmin: false,
      can: (need) => need === "webrtc:read" || need === "mail.basic",
    });
    expect(itemTitles(granted, "应用")).toEqual(["WebRTC", "工作邮箱"]);
  });

  it("accounts 用户端：控制台 6 项（交易/隧道/WebRTC/域名管理/工作邮箱/访问令牌）不在导航中出现", () => {
    const titles = visibleNavGroups({
      isAdmin: false,
      entry: "accounts",
      hasOrgMembership: true,
      can: () => true,
    }).flatMap((g) => g.items.map((i) => i.title));
    for (const hidden of ["交易", "隧道", "WebRTC", "域名管理", "工作邮箱", "访问令牌"]) {
      expect(titles).not.toContain(hidden);
    }
  });
});

describe("accounts 用户端扁平导航", () => {
  it("扁平一级导航（无分组标签）含 7 项消费级入口，订单位于首页之后、我的应用之前", () => {
    expect(ACCOUNTS_NAV_GROUPS).toHaveLength(1);
    expect(ACCOUNTS_NAV_GROUPS[0].hideLabel).toBe(true);
    expect(ACCOUNTS_NAV_GROUPS[0].items.map((item) => item.title)).toEqual([
      "首页",
      "订单",
      "我的应用",
      "账号信息",
      "登录与安全",
      "关联的应用",
      "我的组织",
    ]);
    const orders = ACCOUNTS_NAV_GROUPS[0].items[1];
    expect(orders.url).toBe("/orders");
    expect(orders.end).toBe(true);
    expect(orders.keywords).toContain("订单");
    expect(orders.keywords).toContain("orders");
    // 消费级导航不挂能力门（能力门条目已回 hive 管理端）。
    expect(ACCOUNTS_NAV_GROUPS[0].items.every((item) => item.capability === undefined)).toBe(true);
  });

  it("订单导航项对所有人类账号可见（含 admin，无组织成员关系也可见）", () => {
    const plain = visibleNavGroups({ isAdmin: false, entry: "accounts" });
    expect(plain.flatMap((g) => g.items.map((i) => i.title))).toContain("订单");
    const admin = visibleNavGroups({ isAdmin: true, entry: "accounts" });
    expect(admin.flatMap((g) => g.items.map((i) => i.title))).toContain("订单");
    expect(matchNavItem("/orders", "accounts")?.title).toBe("订单");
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

  it("能力门条目已回 hive 管理端：accounts 侧恒不显示访问令牌/隧道等", () => {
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
      can: () => true,
    }).flatMap((group) => group.items.map((item) => item.title));
    expect(granted).not.toContain("访问令牌");
    expect(granted).not.toContain("隧道");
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
    expect(ROUTE_META["/apps/manage"]).toEqual({ title: "应用管理", group: "应用" });
    expect(ROUTE_META["/apps/center"]).toEqual({ title: "应用中心", group: "应用" });
    /* 应用组含「应用管理」入口（/apps/manage）：adminOnly、独立条目、面包屑按路由命中「应用」分组。 */
    const appGroup = visibleNavGroups({ isAdmin: true }).find((g) => g.label === "应用");
    const manageItem = appGroup?.items.find((item) => item.url === "/apps/manage");
    expect(manageItem?.title).toBe("应用管理");
    expect(manageItem?.adminOnly).toBe(true);
    expect(manageItem?.end).toBe(true);
    expect(routeMetaFor("/apps/manage", "hive")).toEqual({ title: "应用管理", group: "应用" });
    expect(routeMetaFor("/apps", "hive")).toEqual({ title: "应用目录", group: "应用" });
    expect(ROUTE_META["/permission-templates"]).toEqual({ title: "权限模板", group: "权限模板" });
    expect(ROUTE_META["/oauth-clients"]).toEqual({ title: "OIDC 应用", group: "系统" });
    expect(ROUTE_META["/contact"]).toEqual({ title: "联系线索", group: "应用" });
    expect(ROUTE_META["/aliyun-ram"]).toEqual({ title: "阿里云 RAM", group: "应用" });
    expect(ROUTE_META["/apps/points"]).toEqual({ title: "积分管理", group: "应用" });
    expect(ROUTE_META["/org-requests"]).toEqual({ title: "创建申请审核", group: "企业管理" });
    expect(ROUTE_META["/domains"]).toEqual({ title: "域名管理", group: "应用" });
    expect(matchNavItem("/domains", "hive")?.title).toBe("域名管理");
    expect(routeMetaFor("/domains", "hive")).toEqual({ title: "域名管理", group: "应用" });
    // accounts 域已无控制台路由覆盖：不再有「我的应用」元信息。
    expect(routeMetaFor("/domains", "accounts")).toEqual({ title: "域名管理", group: "应用" });
  });

  it("隧道/WebRTC/工作邮箱回到 hive「应用」分组；accounts 域无控制台路由覆盖", () => {
    expect(ROUTE_META["/tunnels"]).toEqual({ title: "隧道", group: "应用" });
    expect(ROUTE_META["/webrtc"]).toEqual({ title: "WebRTC", group: "应用" });
    expect(ROUTE_META["/mail"]).toEqual({ title: "邮件", group: "应用" });
    expect(ROUTE_META["/mail/settings"]).toEqual({ title: "邮箱设置", group: "应用" });
    expect(routeMetaFor("/tunnels", "hive")).toEqual({ title: "隧道", group: "应用" });
    expect(routeMetaFor("/mail/settings", "hive")).toEqual({ title: "邮箱设置", group: "应用" });
    expect(routeMetaFor("/tunnels", "accounts")).toEqual({ title: "隧道", group: "应用" });
    expect(routeMetaFor("/mail/settings", "accounts")).toEqual({ title: "邮箱设置", group: "应用" });
  });

  it("子路径面包屑回退到父项（最长前缀）", () => {
    const bugsink = matchNavItem("/apps/bugsink/issues/42", "hive");
    expect(bugsink?.url).toBe("/apps/bugsink");
    expect(routeMetaFor("/apps/bugsink/issues/42", "hive")).toEqual({
      title: "错误监控",
      group: "应用",
    });
  });

  it("accounts 入口路径标题（首页/订单/我的应用/我的组织等）", () => {
    expect(routeMetaFor("/", "accounts")).toEqual({ title: "首页", group: "首页" });
    expect(routeMetaFor("/orders", "accounts")).toEqual({ title: "订单", group: "订单" });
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
    expect(ROUTE_META["/pay/products"]).toEqual({ title: "商品", group: "应用" });
    expect(ROUTE_META["/pay/products/:id"]).toEqual({ title: "商品详情", group: "应用" });
    expect(routeMetaFor("/pay", "hive")).toEqual({ title: "交易", group: "应用" });
    expect(routeMetaFor("/pay/apps", "hive")).toEqual({ title: "交易应用", group: "应用" });
    expect(routeMetaFor("/pay/products", "hive")).toEqual({ title: "商品", group: "应用" });
    expect(routeMetaFor("/pay/products/abc", "hive")).toEqual({ title: "商品详情", group: "应用" });
    /* accounts 域已无 /pay 路由覆盖：回退到 hive ROUTE_META 的「应用」分组。 */
    expect(routeMetaFor("/pay/products", "accounts")).toEqual({ title: "商品", group: "应用" });
    expect(routeMetaFor("/pay/apps/11111111-1111-1111-1111-111111111111", "hive")).toEqual({ title: "应用详情", group: "应用" });
    expect(routeMetaFor("/pay/orders/abc", "hive")).toEqual({ title: "订单详情", group: "应用" });
    expect(routeMetaFor("/pay/channels/abc", "hive")).toEqual({ title: "渠道详情", group: "应用" });
    // 未知子路径按 main 的最长前缀语义回退到父导航项（/pay）。
    expect(routeMetaFor("/pay/unknown", "hive")).toEqual({ title: "交易", group: "应用" });
    expect(routeMetaFor("/pay/channels/abc", "hive")).toEqual({ title: "渠道详情", group: "应用" });
    // accounts 域已无 /pay 路由覆盖。
    expect(routeMetaFor("/pay", "accounts")).toEqual({ title: "交易", group: "应用" });
    expect(routeMetaFor("/pay/orders/abc", "accounts")).toEqual({ title: "订单详情", group: "应用" });
  });

  it("应用目录 /apps 精确匹配，不吞 /apps/bugsink 子路由", () => {
    expect(matchNavItem("/apps", "hive")?.url).toBe("/apps");
    expect(matchNavItem("/apps/bugsink", "hive")?.url).toBe("/apps/bugsink");
  });
});
