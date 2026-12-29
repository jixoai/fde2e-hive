// FDE2E Hive web —— 导航与路由元信息单源（spec console-ux「统一全局壳层」/ design §2.2）
//
// 侧栏分组、路由 canonical 表与面包屑标题都从这里取——**禁**在壳层与页面里各写一份
// 导航（那正是「双壳双入口」的 IA 病灶）。
//
// 图标＝lucide 单色族（家族锁定）。
import {
  BugIcon,
  CoinsIcon,
  DatabaseIcon,
  CircleUserRoundIcon,
  FingerprintIcon,
  GlobeIcon,
  InboxIcon,
  KeyRoundIcon,
  KeySquareIcon,
  LayoutDashboardIcon,
  Link2Icon,
  MailIcon,
  MessageSquareIcon,
  NetworkIcon,
  PackageIcon,
  RadioTowerIcon,
  ScrollTextIcon,
  Settings2Icon,
  SlidersHorizontalIcon,
  SparklesIcon,
  TicketIcon,
  UsersIcon,
  WaypointsIcon,
  type LucideIcon,
} from "lucide-react";

export type NavItem = {
  /** 侧栏与命令面板显示名 */
  title: string;
  /** canonical 路径（旧 `/admin/*` 一律 308 收敛到这里） */
  url: string;
  /** 命令面板附加搜索词（中文别名 / 英文产品名）；与 title 同源参与检索。 */
  keywords?: string;
  icon: LucideIcon;
  /** 仅 admin 可见 */
  admin?: boolean;
  /** 仅非子账号可见（子账号不可再嵌套） */
  hideForSub?: boolean;
  /** 路径完全匹配才算激活（`/` 必须） */
  end?: boolean;
  /**
   * 应用能力门（如 `bugtracker:read`）：admin 直通，其余账号须 `can(capability)`。
   * 判定函数未提供时**保守隐藏**——导航不承诺页面可达（页面侧另有 `CapabilityGate` 兜底）。
   */
  capability?: string;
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

// 分组＝「我用什么 / 我管什么」：总览 → 接入（对外暴露）→ 应用（内部工具）→ 业务（可委派
// 的业务模块）→ 账户（我是谁）→ 管理（对整个 Hive 的治理）。API 令牌能控制全部能力、
// 审计是全局事实，二者属管理面，不随“我的账户”落在账户组。`应用`/`业务` 组条目按能力
// 可见（admin 直通；其余须 can(capability)）——业务组不放 `admin: true`，否则非 admin
// 即使被授予 contact:read 也看不到入口。
export const NAV_GROUPS: NavGroup[] = [
  {
    label: "总览",
    hideLabel: true,
    items: [{ title: "总览", url: "/", icon: LayoutDashboardIcon, end: true }],
  },
  {
    label: "接入",
    items: [
      { title: "隧道", url: "/tunnels", icon: GlobeIcon, capability: "tunnels:read" },
      { title: "WebRTC", url: "/webrtc", icon: RadioTowerIcon, capability: "webrtc:read" },
      {
        title: "域名管理",
        url: "/domains",
        icon: NetworkIcon,
        keywords: "域名 DNS 解析 domain alidns",
        capability: "domains:read",
      },
    ],
  },
  {
    label: "应用",
    items: [
      {
        title: "错误监控",
        url: "/apps/bugsink",
        icon: BugIcon,
        capability: "bugtracker:read",
      },
      {
        title: "技能库",
        url: "/apps/skills",
        icon: PackageIcon,
        capability: "skills:read",
      },
      {
        title: "Dive 远程配置",
        url: "/apps/dive",
        icon: SlidersHorizontalIcon,
        keywords: "Dive remote config profiles devices freefall",
        capability: "dive:read",
      },
      {
        title: "模型管理",
        url: "/apps/models",
        icon: WaypointsIcon,
        keywords: "模型管理 model manager provider models routes hive sync void keel",
        capability: "models:read",
      },
      {
        title: "Token API",
        url: "/apps/token-api",
        icon: KeySquareIcon,
        keywords: "Token API 授权码 配置模板 tokenapi",
        capability: "tokenapi:read",
      },
      {
        title: "短信服务",
        url: "/sms",
        icon: MessageSquareIcon,
        keywords: "SMS 短信 频道 模板 签名 通道 aliyun",
        capability: "sms:read",
      },
      {
        title: "阿里云 RAM",
        url: "/aliyun-ram",
        icon: KeyRoundIcon,
        admin: true,
        keywords: "阿里云 RAM AccessKey 账户 aliyun",
      },
      {
        title: "Chat 应用",
        url: "/apps/chat",
        icon: MessageSquareIcon,
        admin: true,
        keywords: "Chat chat.fde2e.com DeepSeek API Key 聊天 对话 小程序",
      },
      {
        title: "Magpie 服务",
        url: "/apps/magpie",
        icon: DatabaseIcon,
        admin: true,
        keywords: "Magpie 网关 magpie.aiweb.xin fde2e.aiweb.xin 积分 并发 VIP SVIP key",
      },
      {
        title: "积分管理",
        url: "/apps/points",
        icon: CoinsIcon,
        admin: true,
        keywords: "积分管理 积分 points 转账 支付 交易 upstream trade ledger 分组 并发 VIP SVIP",
      },
    ],
  },
  {
    label: "业务",
    items: [
      {
        title: "联系线索",
        url: "/contact",
        icon: InboxIcon,
        keywords: "contact leads 联系 线索 表单 订阅",
        capability: "contact:read",
      },
    ],
  },
  {
    label: "账户",
    items: [
      { title: "我的账户", url: "/account", icon: CircleUserRoundIcon, end: true },
      { title: "已授权应用", url: "/account/authorized-apps", icon: Link2Icon },
      { title: "邮件", url: "/mail", icon: MailIcon, capability: "mail.basic" },
      { title: "子账号", url: "/subaccounts", icon: UsersIcon, hideForSub: true },
    ],
  },
  {
    label: "管理",
    admin: true,
    items: [
      { title: "账户管理", url: "/users", icon: UsersIcon },
      { title: "邮箱管理", url: "/mailboxes", icon: MailIcon },
      { title: "能力分配", url: "/capabilities", icon: SparklesIcon },
      {
        title: "OIDC 应用",
        url: "/oauth-clients",
        icon: FingerprintIcon,
        keywords: "OIDC SSO 第三方登录 应用",
      },
      {
        title: "邀请注册",
        url: "/invite-registrations",
        icon: TicketIcon,
        keywords: "Invite registration",
      },
      { title: "API 令牌", url: "/tokens", icon: KeyRoundIcon },
      { title: "审计日志", url: "/audit", icon: ScrollTextIcon },
      { title: "注册策略", url: "/settings", icon: Settings2Icon },
    ],
  },
];

/** 路由元信息（面包屑标题 + 分组标签）；键＝canonical 路径。 */
export const ROUTE_META: Record<string, { title: string; group: string }> = {
  "/": { title: "总览", group: "总览" },
  "/tunnels": { title: "隧道", group: "接入" },
  "/webrtc": { title: "WebRTC", group: "接入" },
  "/domains": { title: "域名管理", group: "接入" },
  "/apps/bugsink": { title: "错误监控", group: "应用" },
  "/apps/skills": { title: "技能库", group: "应用" },
  "/apps/dive": { title: "Dive 远程配置", group: "应用" },
  "/apps/models": { title: "模型管理", group: "应用" },
  "/apps/token-api": { title: "Token API", group: "应用" },
  "/sms": { title: "短信服务", group: "应用" },
  "/aliyun-ram": { title: "阿里云 RAM", group: "应用" },
  "/apps/chat": { title: "Chat 应用", group: "应用" },
  "/apps/magpie": { title: "Magpie 服务", group: "应用" },
  "/apps/points": { title: "积分管理", group: "应用" },
  "/contact": { title: "联系线索", group: "业务" },
  "/subaccounts": { title: "子账号", group: "账户" },
  "/tokens": { title: "API 令牌", group: "管理" },
  "/audit": { title: "审计日志", group: "管理" },
  "/account": { title: "我的账户", group: "账户" },
  "/account/authorized-apps": { title: "已授权应用", group: "账户" },
  "/mail": { title: "邮件", group: "账户" },
  "/mail/settings": { title: "邮箱设置", group: "账户" },
  "/users": { title: "账户管理", group: "管理" },
  "/mailboxes": { title: "邮箱管理", group: "管理" },
  "/invite-registrations": { title: "邀请注册", group: "管理" },
  "/capabilities": { title: "能力分配", group: "管理" },
  "/oauth-clients": { title: "OIDC 应用", group: "管理" },
  "/settings": { title: "注册策略", group: "管理" },
};

/**
 * 按可见性过滤导航分组（admin / 子账号 / 应用能力维度）。
 *
 * `can`＝`useCapabilities().can` 原样传入（侧栏与命令面板同源）。带 `capability` 的条目
 * **admin 直通**，其余账号须 `can(capability)`；未提供 `can` 时保守隐藏（导航不承诺
 * 页面可达——页面侧另有 `CapabilityGate` 兜底，直接 URL 访问同样有权限态）。
 */
export function visibleNavGroups(options: {
  isAdmin: boolean;
  isSub: boolean;
  can?: (need: string) => boolean;
}): NavGroup[] {
  return NAV_GROUPS.filter((group) => !group.admin || options.isAdmin)
    .map((group) => ({
      ...group,
      items: group.items.filter((item) => {
        if (item.admin && !options.isAdmin) return false;
        if (item.hideForSub && options.isSub) return false;
        if (item.capability && !options.isAdmin && !options.can?.(item.capability)) return false;
        return true;
      }),
    }))
    .filter((group) => group.items.length > 0);
}

/** 当前路径的导航项（最长前缀匹配；`/` 用精确匹配）。 */
export function matchNavItem(pathname: string): NavItem | null {
  let best: NavItem | null = null;
  for (const group of NAV_GROUPS) {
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
