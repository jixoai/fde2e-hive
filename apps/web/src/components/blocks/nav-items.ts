// FDE2E Hive web —— 导航与路由元信息单源（spec console-ux「统一全局壳层」/ design §2.2）
//
// 侧栏分组、路由 canonical 表与面包屑标题都从这里取——**禁**在壳层与页面里各写一份
// 导航（那正是「双壳双入口」的 IA 病灶）。
//
// 图标＝lucide 单色族（家族锁定）。
import {
  CableIcon,
  CircleUserRoundIcon,
  GlobeIcon,
  KeyRoundIcon,
  LayoutDashboardIcon,
  RadioTowerIcon,
  ScrollTextIcon,
  Settings2Icon,
  SparklesIcon,
  TicketIcon,
  UsersIcon,
  type LucideIcon,
} from "lucide-react";

export type NavItem = {
  /** 侧栏与命令面板显示名 */
  title: string;
  /** canonical 路径（旧 `/admin/*` 一律 308 收敛到这里） */
  url: string;
  icon: LucideIcon;
  /** 仅 admin 可见 */
  admin?: boolean;
  /** 仅非子账号可见（子账号不可再嵌套） */
  hideForSub?: boolean;
  /** 路径完全匹配才算激活（`/` 必须） */
  end?: boolean;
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

// 分组＝「我用什么 / 我管什么」：总览 → 接入（对外暴露）→ 应用（内部工具）→ 账户（我是谁）
// → 管理（对整个 Hive 的治理）。API 令牌能控制全部能力、审计是全局事实，二者属管理面，
// 不随“我的账户”落在账户组。`应用` 组由 hive-app-integrations 在 Bugsink/Skills 页面落地时加入。
export const NAV_GROUPS: NavGroup[] = [
  {
    label: "总览",
    hideLabel: true,
    items: [{ title: "总览", url: "/", icon: LayoutDashboardIcon, end: true }],
  },
  {
    label: "接入",
    items: [
      { title: "域名", url: "/domains", icon: GlobeIcon },
      { title: "通道", url: "/tunnels", icon: CableIcon },
      { title: "WebRTC", url: "/webrtc", icon: RadioTowerIcon },
    ],
  },
  {
    label: "账户",
    items: [
      { title: "我的账户", url: "/account", icon: CircleUserRoundIcon },
      { title: "子账号", url: "/subaccounts", icon: UsersIcon, hideForSub: true },
    ],
  },
  {
    label: "管理",
    admin: true,
    items: [
      { title: "账户管理", url: "/users", icon: UsersIcon },
      { title: "能力分配", url: "/capabilities", icon: SparklesIcon },
      { title: "邀请码", url: "/invites", icon: TicketIcon },
      { title: "API 令牌", url: "/tokens", icon: KeyRoundIcon },
      { title: "审计日志", url: "/audit", icon: ScrollTextIcon },
      { title: "注册策略", url: "/settings", icon: Settings2Icon },
    ],
  },
];

/** 路由元信息（面包屑标题 + 分组标签）；键＝canonical 路径。 */
export const ROUTE_META: Record<string, { title: string; group: string }> = {
  "/": { title: "总览", group: "总览" },
  "/domains": { title: "域名", group: "接入" },
  "/tunnels": { title: "通道", group: "接入" },
  "/webrtc": { title: "WebRTC", group: "接入" },
  "/subaccounts": { title: "子账号", group: "账户" },
  "/tokens": { title: "API 令牌", group: "管理" },
  "/audit": { title: "审计日志", group: "管理" },
  "/account": { title: "我的账户", group: "账户" },
  "/users": { title: "账户管理", group: "管理" },
  "/invites": { title: "邀请码", group: "管理" },
  "/capabilities": { title: "能力分配", group: "管理" },
  "/settings": { title: "注册策略", group: "管理" },
};

/** 按可见性过滤导航分组（admin / 子账号维度）。 */
export function visibleNavGroups(options: { isAdmin: boolean; isSub: boolean }): NavGroup[] {
  return NAV_GROUPS.filter((group) => !group.admin || options.isAdmin)
    .map((group) => ({
      ...group,
      items: group.items.filter((item) => {
        if (item.admin && !options.isAdmin) return false;
        if (item.hideForSub && options.isSub) return false;
        return true;
      }),
    }))
    .filter((group) => group.items.length > 0);
}

/** 当前路径的导航项（最长前缀匹配；`/` 用精确匹配）。 */
export function matchNavItem(pathname: string): NavItem | null {
  for (const group of NAV_GROUPS) {
    for (const item of group.items) {
      if (item.end ? pathname === item.url : pathname === item.url || pathname.startsWith(`${item.url}/`)) {
        return item;
      }
    }
  }
  return null;
}
