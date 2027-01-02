// FDE2E Hive web —— 导航与路由元信息单源（spec console-ux / design §3）
//
// 两套入口各自的导航：
//   - hive（内部管理端）：员工管理 / 客户管理 / 企业管理 / 应用（含交易/隧道/WebRTC/工作邮箱/域名…）/
//     权限模板 / 系统；
//   - accounts（统一登录中心与用户端）：消费级扁平导航（首页/订单/我的应用/账号信息/登录与安全/
//     关联的应用/我的组织）。
// 分组与 canonical 路径只在此声明，壳层/命令面板/面包屑同源。
//
// 图标＝lucide 单色族（家族锁定）；「应用」组里对应真实应用的条目改为 `appKey`，侧栏/命令面板
// 统一用标准应用图标 `<AppIcon>`（超椭圆母图或 lucide 字形兜底），不再写 lucide `icon`
// （lint `agent-ui/require-app-nav-icon` 门禁）。
import {
  BadgeCheckIcon,
  Building2Icon,
  CircleUserRoundIcon,
  CloudIcon,
  CoinsIcon,
  FingerprintIcon,
  InboxIcon,
  KeyRoundIcon,
  LayersIcon,
  LayoutGridIcon,
  MailIcon,
  MessageSquareIcon,
  ReceiptTextIcon,
  ScrollTextIcon,
  Settings2Icon,
  ShieldCheckIcon,
  SquareArrowOutUpRightIcon,
  TicketIcon,
  UserCheckIcon,
  UserRoundIcon,
  UsersIcon,
  type LucideIcon,
} from "lucide-react";

import type { Entry } from "@/lib/entry";

export type NavItem = {
  /** 侧栏与命令面板显示名 */
  title: string;
  /** canonical 路径（旧路径一律 308/重定向收敛到这里） */
  url: string;
  /** 命令面板附加搜索词（中文别名 / 英文产品名）；与 title 同源参与检索。 */
  keywords?: string;
  /** lucide 单色图标（未设置 appKey 的条目必填）；与 appKey 互斥（有 appKey 时不写 icon）。 */
  icon?: LucideIcon;
  /**
   * 应用图标 key（官方图标库名称路由 + APP_GLYPHS 兜底）：仅「应用」组对应真实应用的条目设置，
   * 侧栏与命令面板用 `<AppIcon appKey inline />` 渲染标准应用图标。
   */
  appKey?: string;
  /** 仅 admin 可见 */
  admin?: boolean;
  /**
   * 仅 internal admin 可见的管理性条目（仅 hive 入口生效）：非 admin 时隐藏，
   * 自助条目不带该标记、按 `capability`/`capabilityAny` 控制（admin 直通）。
   */
  adminOnly?: boolean;
  /** 路径完全匹配才算激活（`/` 必须） */
  end?: boolean;
  /**
   * 应用能力门（如 `bugtracker:read`）：admin 直通，其余账号须 `can(capability)`。
   * 判定函数未提供时**保守隐藏**——导航不承诺页面可达（页面侧另有 `CapabilityGate` 兜底）。
   */
  capability?: string;
  /**
   * 任一能力满足即可见（OR）：如交易 `/pay` 可由全局 `pay:read` 或被分配应用的
   * `pay.app:*` 派生摘要进入。支持 `:*` 前缀通配（由 `can` 实现）。
   */
  capabilityAny?: string[];
  /** 用户端：仅组织成员可见（无组织归属时隐藏）。 */
  requiresOrgMembership?: boolean;
  /** 仅 internal 账号可见（hive 应用组自助页：任何 internal 账号可看，数据由服务端按 realm/关系过滤）。 */
  requiresInternal?: boolean;
  /**
   * 仅当前账号有有效 AI 员工挂靠时可见（与是否 admin 无关）：挂靠关系本身决定
   * 可见性，无挂靠 / 加载中 / 查询失败时隐藏。
   */
  requiresAgentAttachments?: boolean;
};

export type NavGroup = {
  /** 分组标签（侧栏展示） */
  label: string;
  /** 单条目分组（如「总览」）不渲染组标签，避免标签与条目同名 */
  hideLabel?: boolean;
  /** 该分组仅 admin 可见 */
  admin?: boolean;
  items: NavItem[];
};

// —— 管理端（hive.fde2e.com）分组：员工管理 / 客户管理 / 企业管理 / 应用 / 权限模板 / 系统 ——
// 管理分组（员工管理/客户管理/企业管理/权限模板/系统）整组 admin-only；「应用」组对 internal 员工
// 开放自助条目（域名管理/隧道/WebRTC/工作邮箱/交易，按能力门显隐）；管理性条目用 `adminOnly`
// 标记（应用目录/联系线索/错误监控/技能库/Dive/模型管理/Token API/短信服务/阿里云 RAM/Chat 应用/
// Magpie 服务/积分管理仅 internal admin 可见）。
export const HIVE_NAV_GROUPS: NavGroup[] = [
  {
    label: "员工管理",
    items: [
      {
        title: "员工列表",
        url: "/users",
        icon: UsersIcon,
        admin: true,
        keywords: "员工 账户 accounts employees",
      },
      {
        title: "能力分配",
        url: "/capabilities",
        icon: ShieldCheckIcon,
        admin: true,
        keywords: "能力 Capabilities",
      },
      {
        title: "邮箱管理",
        url: "/mailboxes",
        icon: MailIcon,
        admin: true,
        keywords: "邮箱 Mailboxes",
      },
      {
        title: "邀请注册",
        url: "/invite-registrations",
        icon: TicketIcon,
        admin: true,
        keywords: "Invite registration",
      },
      {
        title: "AI 员工直达",
        url: "/agent-quick-access",
        icon: SquareArrowOutUpRightIcon,
        keywords: "AI 员工 直达 快速访问 account hive mail 挂靠",
        requiresInternal: true,
        requiresAgentAttachments: true,
      },
    ],
  },
  {
    label: "客户管理",
    admin: true,
    items: [{ title: "客户列表", url: "/customers", icon: UserRoundIcon, keywords: "客户 customers 外部" }],
  },
  {
    label: "企业管理",
    admin: true,
    items: [
      { title: "组织列表", url: "/orgs", icon: Building2Icon, keywords: "组织 orgs 企业 席位" },
      {
        title: "创建申请审核",
        url: "/org-requests",
        icon: InboxIcon,
        keywords: "组织 申请 审核 org-requests",
      },
    ],
  },
  {
    label: "应用",
    items: [
      {
        title: "应用目录",
        url: "/apps",
        icon: LayoutGridIcon,
        end: true,
        adminOnly: true,
        keywords: "应用 目录 apps catalog 外部链接 打开",
      },
      {
        title: "应用管理",
        url: "/apps/manage",
        icon: Settings2Icon,
        end: true,
        adminOnly: true,
        keywords: "应用管理 apps manage 发布状态 灰度 授权",
      },
      {
        title: "应用中心",
        url: "/apps/center",
        appKey: "center",
        adminOnly: true,
        keywords: "应用中心 center 图标 图标库 公开信息 上架 catalog icon",
      },
      {
        title: "联系线索",
        url: "/contact",
        appKey: "contact",
        adminOnly: true,
        keywords: "contact leads 联系 线索 表单 订阅",
        capability: "contact:read",
      },
      {
        title: "交易",
        url: "/pay",
        appKey: "pay",
        keywords: "pay 交易 支付 订单 对账 通知 渠道 应用",
        capabilityAny: ["pay:read", "pay.app:*"],
      },
      { title: "错误监控", url: "/apps/bugsink", appKey: "bugsink", adminOnly: true, capability: "bugtracker:read" },
      { title: "技能库", url: "/apps/skills", appKey: "skills", adminOnly: true, capability: "skills:read" },
      {
        title: "Dive 远程配置",
        url: "/apps/dive",
        appKey: "dive",
        adminOnly: true,
        keywords: "Dive remote config profiles devices freefall",
        capability: "dive:read",
      },
      {
        title: "模型管理",
        url: "/apps/models",
        appKey: "models",
        adminOnly: true,
        keywords: "模型管理 model manager provider models routes hive sync void keel",
        capability: "models:read",
      },
      {
        title: "Token API",
        url: "/apps/token-api",
        appKey: "tokenapi",
        adminOnly: true,
        keywords: "Token API 授权码 配置模板 tokenapi",
        capability: "tokenapi:read",
      },
      {
        title: "短信服务",
        url: "/sms",
        icon: MessageSquareIcon,
        adminOnly: true,
        keywords: "SMS 短信 频道 模板 签名 通道 aliyun",
        capability: "sms:read",
      },
      {
        title: "阿里云 RAM",
        url: "/aliyun-ram",
        icon: KeyRoundIcon,
        admin: true,
        adminOnly: true,
        keywords: "阿里云 RAM AccessKey 账户 aliyun",
      },
      {
        title: "云资源",
        url: "/cloud",
        icon: CloudIcon,
        adminOnly: true,
        keywords: "云资源 云主机 UCloud ULightHost UHost cloud",
        capability: "cloud:read",
      },
      {
        title: "域名管理",
        url: "/domains",
        appKey: "domains",
        keywords: "域名 DNS 解析 domain alidns",
        capability: "domains:read",
      },
      {
        title: "隧道",
        url: "/tunnels",
        appKey: "tunnels",
        keywords: "隧道 tunnel tunnels 代理 frpc",
        capability: "tunnels:read",
      },
      {
        title: "WebRTC",
        url: "/webrtc",
        appKey: "webrtc",
        keywords: "WebRTC TURN STUN 音视频 webrtc",
        capability: "webrtc:read",
      },
      {
        title: "工作邮箱",
        url: "/mail",
        appKey: "mail",
        keywords: "工作邮箱 mail email 邮件 收发",
        capability: "mail.basic",
      },
      {
        title: "Chat 应用",
        url: "/apps/chat",
        appKey: "chat",
        adminOnly: true,
        keywords: "Chat chat.fde2e.com DeepSeek API Key 聊天 对话 小程序",
      },
      {
        title: "Magpie 服务",
        url: "/apps/magpie",
        appKey: "magpie",
        admin: true,
        adminOnly: true,
        keywords: "Magpie 网关 magpie.aiweb.xin fde2e.aiweb.xin 余额 并发 VIP SVIP key",
      },
      {
        title: "积分管理",
        url: "/apps/points",
        icon: CoinsIcon,
        admin: true,
        adminOnly: true,
        keywords: "积分管理 积分 points 转账 支付 交易 upstream trade ledger 分组 并发 VIP SVIP",
      },
      {
        title: "AI 员工挂靠",
        url: "/agent-attachments",
        icon: UserCheckIcon,
        keywords: "AI 员工 挂靠 受托 访问令牌 agent attachment",
        requiresInternal: true,
      },
    ],
  },
  {
    label: "权限模板",
    admin: true,
    items: [{ title: "权限模板", url: "/permission-templates", icon: BadgeCheckIcon, keywords: "模板 能力包 templates" }],
  },
  {
    label: "系统",
    admin: true,
    items: [
      {
        title: "OIDC 应用",
        url: "/oauth-clients",
        icon: FingerprintIcon,
        keywords: "OIDC SSO 第三方登录 应用",
      },
      { title: "API 令牌", url: "/tokens", appKey: "tokens", keywords: "tokens 令牌" },
      { title: "审计日志", url: "/audit", icon: ScrollTextIcon, keywords: "audit 审计" },
      { title: "注册策略", url: "/settings", icon: Settings2Icon, keywords: "settings 注册 策略" },
    ],
  },
];

// —— 用户端（account.fde2e.com）：消费级扁平一级导航（不做分组） ——
// 首页 / 订单 / 我的应用 / 账号信息 / 登录与安全 / 关联的应用 / 我的组织（仅组织成员或有申请时可见）。
// 原管理端控制台条目（交易/隧道/WebRTC/域名管理/工作邮箱/访问令牌）回到 hive 管理端「应用」组；
// accounts 域不再保留 `/pay`、`/tunnels`、`/webrtc`、`/domains`、`/mail`、`/tokens` 等控制台路由与链接，
// 控制台页面统一由 hive 管理端按能力承载（内部员工经「Hive」应用进入）。
export const ACCOUNTS_NAV_GROUPS: NavGroup[] = [
  {
    label: "导航",
    hideLabel: true,
    items: [
      { title: "首页", url: "/", icon: CircleUserRoundIcon, end: true },
      {
        title: "订单",
        url: "/orders",
        icon: ReceiptTextIcon,
        end: true,
        keywords: "订单 orders 支付 充值",
      },
      { title: "我的应用", url: "/apps", icon: LayersIcon, end: true, keywords: "apps 应用" },
      { title: "账号信息", url: "/account", icon: UserRoundIcon, end: true },
      { title: "登录与安全", url: "/account/security", icon: ShieldCheckIcon, end: true },
      {
        title: "关联的应用",
        url: "/account/authorized-apps",
        icon: FingerprintIcon,
        keywords: "授权 应用 登录",
      },
      {
        title: "我的组织",
        url: "/orgs",
        icon: Building2Icon,
        keywords: "组织 企业",
        requiresOrgMembership: true,
      },
    ],
  },
];

/** 兼容导出（管理端导航；既有测试/命令面板按 Hive 入口断言）。 */
export const NAV_GROUPS = HIVE_NAV_GROUPS;

/** 入口对应的导航分组。 */
export function navGroupsFor(entry: Entry): NavGroup[] {
  return entry === "accounts" ? ACCOUNTS_NAV_GROUPS : HIVE_NAV_GROUPS;
}

/** 路由元信息（面包屑标题 + 分组标签）；键＝canonical 路径。 */
export const ROUTE_META: Record<string, { title: string; group: string }> = {
  // `/` 只短暂存在（HiveIndexRedirect 立即按能力落地）；无分组，避免非 admin 空态/加载期
  // 面包屑误露「员工管理」。
  "/": { title: "Hive", group: "" },
  "/users": { title: "员工列表", group: "员工管理" },
  "/capabilities": { title: "能力分配", group: "员工管理" },
  "/mailboxes": { title: "邮箱管理", group: "员工管理" },
  "/invite-registrations": { title: "邀请注册", group: "员工管理" },
  "/agent-quick-access": { title: "AI 员工直达", group: "员工管理" },
  "/agent-attachments": { title: "AI 员工挂靠", group: "应用" },
  "/customers": { title: "客户列表", group: "客户管理" },
  "/orgs": { title: "组织列表", group: "企业管理" },
  "/org-requests": { title: "创建申请审核", group: "企业管理" },
  "/apps": { title: "应用目录", group: "应用" },
  "/apps/manage": { title: "应用管理", group: "应用" },
  "/apps/center": { title: "应用中心", group: "应用" },
  "/domains": { title: "域名管理", group: "应用" },
  "/apps/bugsink": { title: "错误监控", group: "应用" },
  "/apps/skills": { title: "技能库", group: "应用" },
  "/apps/dive": { title: "Dive 远程配置", group: "应用" },
  "/apps/models": { title: "模型管理", group: "应用" },
  "/apps/token-api": { title: "Token API", group: "应用" },
  "/sms": { title: "短信服务", group: "应用" },
  "/aliyun-ram": { title: "阿里云 RAM", group: "应用" },
  "/cloud": { title: "云资源", group: "应用" },
  "/apps/chat": { title: "Chat 应用", group: "应用" },
  "/apps/magpie": { title: "Magpie 服务", group: "应用" },
  "/apps/points": { title: "积分管理", group: "应用" },
  "/contact": { title: "联系线索", group: "应用" },
  "/pay": { title: "交易", group: "应用" },
  "/pay/apps": { title: "交易应用", group: "应用" },
  "/pay/apps/:id": { title: "应用详情", group: "应用" },
  "/pay/products": { title: "商品", group: "应用" },
  "/pay/products/:id": { title: "商品详情", group: "应用" },
  "/pay/channels": { title: "交易渠道", group: "应用" },
  "/pay/channels/:id": { title: "渠道详情", group: "应用" },
  "/pay/orders": { title: "交易订单", group: "应用" },
  "/pay/orders/:id": { title: "订单详情", group: "应用" },
  "/pay/reconciliation": { title: "对账中心", group: "应用" },
  "/pay/notifications": { title: "通知投递", group: "应用" },
  "/pay/system": { title: "交易系统", group: "应用" },
  "/permission-templates": { title: "权限模板", group: "权限模板" },
  "/oauth-clients": { title: "OIDC 应用", group: "系统" },
  "/tokens": { title: "API 令牌", group: "系统" },
  "/audit": { title: "审计日志", group: "系统" },
  "/settings": { title: "注册策略", group: "系统" },
  "/tunnels": { title: "隧道", group: "应用" },
  "/webrtc": { title: "WebRTC", group: "应用" },
  "/mail": { title: "邮件", group: "应用" },
  "/mail/settings": { title: "邮箱设置", group: "应用" },
  "/account": { title: "我的账号", group: "我的账号" },
  "/account/authorized-apps": { title: "已授权应用", group: "我的账号" },
};

/** 用户端（accounts）与共享路径的面包屑覆盖：同一路径在两入口的标题/分组不同。 */
export const ROUTE_META_BY_ENTRY: Partial<Record<Entry, Record<string, { title: string; group: string }>>> = {
  accounts: {
    "/": { title: "首页", group: "首页" },
    "/orders": { title: "订单", group: "订单" },
    "/account": { title: "账号信息", group: "账号信息" },
    "/account/security": { title: "登录与安全", group: "登录与安全" },
    "/account/authorized-apps": { title: "关联的应用", group: "关联的应用" },
    "/switch-account": { title: "切换账号", group: "账号信息" },
    "/authorize": { title: "授权", group: "授权" },
    "/apps": { title: "我的应用", group: "我的应用" },
    "/apps/token-api": { title: "Token API", group: "我的应用" },
    "/apps/:key/stopped": { title: "停止服务", group: "我的应用" },
    "/orgs": { title: "我的组织", group: "我的组织" },
  },
};

/**
 * 动态详情页（如 `/pay/apps/<uuid>`）按 `:param` 模板匹配：要求前缀吻合、
 * 剩余段为单个非空路径段（不含 `/`）。返回最长模板匹配。
 */
function matchDynamicRouteMeta(
  table: Record<string, { title: string; group: string }> | undefined,
  pathname: string,
): { title: string; group: string } | null {
  if (!table) return null;
  let bestTemplate = "";
  let bestMeta: { title: string; group: string } | null = null;
  for (const [template, meta] of Object.entries(table)) {
    const colon = template.indexOf(":");
    if (colon < 0) continue;
    const prefix = template.slice(0, colon);
    if (!pathname.startsWith(prefix)) continue;
    const rest = pathname.slice(prefix.length);
    if (rest.length === 0 || rest.includes("/")) continue;
    if (template.length > bestTemplate.length) {
      bestTemplate = template;
      bestMeta = meta;
    }
  }
  return bestMeta;
}

export function routeMetaFor(
  pathname: string,
  entry: Entry = "hive",
): { title: string; group: string } | null {
  const overrideTable = ROUTE_META_BY_ENTRY[entry];
  const override = overrideTable?.[pathname];
  if (override) return override;
  const dynamicOverride = matchDynamicRouteMeta(overrideTable, pathname);
  if (dynamicOverride) return dynamicOverride;
  if (ROUTE_META[pathname]) return ROUTE_META[pathname];
  const dynamicMeta = matchDynamicRouteMeta(ROUTE_META, pathname);
  if (dynamicMeta) return dynamicMeta;
  const item = matchNavItem(pathname, entry);
  if (!item) return null;
  return routeMetaFor(item.url, entry) ?? ROUTE_META[item.url] ?? null;
}

/**
 * 按入口与可见性过滤导航分组（admin / 应用能力维度）。
 *
 * - hive 入口：管理分组（员工管理/客户管理/企业管理/权限模板/系统）整组 admin-only；「应用」组
 *   对 internal 开放：管理性条目（`adminOnly`）仅 internal admin 可见，自助条目（域名管理/隧道/
 *   WebRTC/工作邮箱/交易）admin 直通、其余须 `can(capability)`/`can(capabilityAny)`。
 * - accounts 入口：不出现管理导航；能力门条目 admin 直通、其余须 `can(capability)`。
 */
export function visibleNavGroups(options: {
  isAdmin: boolean;
  /** 入口（缺省 hive，保持旧调用兼容）。 */
  entry?: Entry;
  /** 当前账号是否 internal（requiresInternal 条目的可见性；admin 直通）。 */
  internal?: boolean;
  /** 是否属于任一组织或有待审核/被拒创建申请（用户端「我的组织」可见性；缺省隐藏）。 */
  hasOrgMembership?: boolean;
  /** 当前账号是否有有效 AI 员工挂靠（requiresAgentAttachments 条目可见性；缺省隐藏）。 */
  hasAgentAttachments?: boolean;
  can?: (need: string) => boolean;
}): NavGroup[] {
  const entry = options.entry ?? "hive";
  const groups = navGroupsFor(entry);
  const isHiveAdmin = entry === "hive" && options.isAdmin;
  return groups
    .filter((group) => !group.admin || isHiveAdmin)
    .map((group) => ({
      ...group,
      items: group.items.filter((item) => {
        if (item.admin && !isHiveAdmin) return false;
        if (item.adminOnly && !isHiveAdmin) return false;
        if (item.requiresOrgMembership && !options.hasOrgMembership) return false;
        if (item.requiresInternal && !isHiveAdmin && !options.internal) return false;
        if (item.requiresAgentAttachments && options.hasAgentAttachments !== true) return false;
        if (item.capability && !options.isAdmin && !options.can?.(item.capability)) return false;
        if (
          item.capabilityAny &&
          item.capabilityAny.length > 0 &&
          !options.isAdmin &&
          !item.capabilityAny.some((need) => options.can?.(need))
        ) {
          return false;
        }
        return true;
      }),
    }))
    .filter((group) => group.items.length > 0);
}

/** 当前路径的导航项（最长前缀匹配；`/` 用精确匹配）。 */
export function matchNavItem(pathname: string, entry: Entry = "hive"): NavItem | null {
  let best: NavItem | null = null;
  for (const group of navGroupsFor(entry)) {
    for (const item of group.items) {
      const matched = item.end
        ? pathname === item.url
        : pathname === item.url || pathname.startsWith(`${item.url}/`);
      /* `/account` 与 `/account/authorized-apps` 并存：必须取最长前缀，否则面包屑回退到父项。 */
      if (matched && (best === null || item.url.length > best.url.length)) {
        best = item;
      }
    }
  }
  return best;
}
