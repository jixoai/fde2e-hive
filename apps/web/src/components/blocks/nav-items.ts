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
  /** 该分组仅 admin 可见 */
  admin?: boolean;
  items: NavItem[];
};

export const NAV_GROUPS: NavGroup[] = [
  {
    label: "平台",
    items: [
      { title: "总览", url: "/", icon: LayoutDashboardIcon, end: true },
      { title: "域名", url: "/domains", icon: GlobeIcon },
      { title: "通道", url: "/tunnels", icon: CableIcon },
      { title: "WebRTC", url: "/webrtc", icon: RadioTowerIcon },
    ],
  },
  {
    label: "账户",
    items: [
      { title: "子账号", url: "/subaccounts", icon: UsersIcon, hideForSub: true },
      { title: "API 令牌", url: "/tokens", icon: KeyRoundIcon },
      { title: "审计日志", url: "/audit", icon: ScrollTextIcon },
      { title: "我的账户", url: "/account", icon: CircleUserRoundIcon },
    ],
  },
  {
    label: "管理",
    admin: true,
    items: [
      { title: "账户管理", url: "/users", icon: UsersIcon },
      { title: "邀请码", url: "/invites", icon: TicketIcon },
      { title: "能力分配", url: "/capabilities", icon: SparklesIcon },
      { title: "注册策略", url: "/settings", icon: Settings2Icon },
    ],
  },
];

/** 路由元信息（面包屑标题 + 分组标签）；键＝canonical 路径。 */
export const ROUTE_META: Record<string, { title: string; group: string }> = {
  "/": { title: "总览", group: "平台" },
  "/domains": { title: "域名", group: "平台" },
  "/tunnels": { title: "通道", group: "平台" },
  "/webrtc": { title: "WebRTC", group: "平台" },
  "/subaccounts": { title: "子账号", group: "账户" },
  "/tokens": { title: "API 令牌", group: "账户" },
  "/audit": { title: "审计日志", group: "账户" },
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
