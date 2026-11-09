// FDE2E Hive web —— 管理台侧边栏（收编 shadcn 官方 block sidebar-07）
//
// 官方出处：https://ui.shadcn.com/r/styles/base-nova/sidebar-07.json
//   （components/app-sidebar.tsx / nav-main.tsx / nav-user.tsx）
// 机械适配：import 路径改本仓别名；IconPlaceholder 换本仓 lucide 单色（经 @/components/icon-placeholder）。
// 业务接线（允许的组合层）：导航项改为 Hive 管理台四页（账户管理/邀请码/功能分配/注册策略）；
//   NavLink 接线 react-router；用户菜单改为「账户中心 / 登出」。
//   官方 class/结构/状态语义逐字保留（SidebarGroup/SidebarMenu/SidebarMenuButton 等）。
import { Link, NavLink, useLocation, useNavigate } from "react-router";

import { BrandMark } from "@/components/blocks/brand-mark";
import { IconPlaceholder } from "@/components/icon-placeholder";
import { Avatar, AvatarFallback } from "@/components/ui/avatar";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarRail,
  useSidebar,
} from "@/components/ui/sidebar";
import { useLogout } from "@/lib/hooks";
import type { Account } from "@/lib/api";

const NAV_MAIN = [
  {
    title: "账户管理",
    url: "/admin/accounts",
    icon: (
      <IconPlaceholder
        lucide="UsersIcon"
        tabler="IconUsers"
        hugeicons="UserMultipleIcon"
        phosphor="UsersIcon"
        remixicon="RiGroupLine"
      />
    ),
  },
  {
    title: "子账号",
    url: "/admin/subaccounts",
    icon: (
      <IconPlaceholder
        lucide="UsersIcon"
        tabler="IconUsers"
        hugeicons="UserMultipleIcon"
        phosphor="UsersIcon"
        remixicon="RiGroupLine"
      />
    ),
  },
  {
    title: "域名管理",
    url: "/admin/domains",
    icon: (
      <IconPlaceholder
        lucide="GlobeIcon"
        tabler="IconWorld"
        hugeicons="GlobeIcon"
        phosphor="GlobeIcon"
        remixicon="RiGlobalLine"
      />
    ),
  },
  {
    title: "通道管理",
    url: "/tunnels",
    icon: (
      <IconPlaceholder
        lucide="CableIcon"
        tabler="IconPlugConnected"
        hugeicons="Plug01Icon"
        phosphor="PlugIcon"
        remixicon="RiPlugLine"
      />
    ),
  },
  {
    title: "邀请码",
    url: "/admin/invites",
    icon: (
      <IconPlaceholder
        lucide="TicketIcon"
        tabler="IconTicket"
        hugeicons="Ticket01Icon"
        phosphor="TicketIcon"
        remixicon="RiCouponLine"
      />
    ),
  },
  {
    title: "功能分配",
    url: "/admin/capabilities",
    icon: (
      <IconPlaceholder
        lucide="SparklesIcon"
        tabler="IconSparkles"
        hugeicons="SparklesIcon"
        phosphor="SparkleIcon"
        remixicon="RiSparklingLine"
      />
    ),
  },
  {
    title: "注册策略",
    url: "/admin/settings",
    icon: (
      <IconPlaceholder
        lucide="Settings2Icon"
        tabler="IconSettings"
        hugeicons="Settings05Icon"
        phosphor="GearSixIcon"
        remixicon="RiSettings3Line"
      />
    ),
  },
];

export function NavMain({
  items,
}: {
  items: {
    title: string;
    url: string;
    icon?: React.ReactNode;
  }[];
}) {
  const { pathname } = useLocation();
  return (
    <SidebarGroup>
      <SidebarGroupLabel>管理台</SidebarGroupLabel>
      <SidebarMenu>
        {items.map((item) => (
          <SidebarMenuItem key={item.title}>
            <SidebarMenuButton
              tooltip={item.title}
              isActive={pathname === item.url || pathname.startsWith(`${item.url}/`)}
              render={<NavLink to={item.url} />}
            >
              {item.icon}
              <span>{item.title}</span>
            </SidebarMenuButton>
          </SidebarMenuItem>
        ))}
      </SidebarMenu>
    </SidebarGroup>
  );
}

function NavUser({ account }: { account: Account }) {
  const logout = useLogout();
  const navigate = useNavigate();
  const { isMobile } = useSidebar();
  const initial = (account.displayName || account.username || "A").slice(0, 1).toUpperCase();
  return (
    <SidebarMenu>
      <SidebarMenuItem>
        <DropdownMenu>
          <DropdownMenuTrigger
            render={<SidebarMenuButton size="lg" className="aria-expanded:bg-muted" />}
          >
            <Avatar>
              <AvatarFallback>{initial}</AvatarFallback>
            </Avatar>
            <div className="grid flex-1 text-left text-sm leading-tight">
              <span className="truncate font-medium">{account.displayName}</span>
              <span className="truncate text-xs">{account.username}</span>
            </div>
            <IconPlaceholder
              lucide="ChevronsUpDownIcon"
              tabler="IconSelector"
              hugeicons="UnfoldMoreIcon"
              phosphor="CaretUpDownIcon"
              remixicon="RiArrowUpDownLine"
              className="ml-auto"
            />
          </DropdownMenuTrigger>
          <DropdownMenuContent
            className="w-fit"
            side={isMobile ? "bottom" : "right"}
            align="end"
            sideOffset={4}
          >
            <DropdownMenuGroup>
              <DropdownMenuLabel className="p-0 font-normal">
                <div className="flex items-center gap-2 px-1 py-1.5 text-left text-sm">
                  <Avatar>
                    <AvatarFallback>{initial}</AvatarFallback>
                  </Avatar>
                  <div className="grid flex-1 text-left text-sm leading-tight">
                    <span className="truncate font-medium">{account.displayName}</span>
                    <span className="truncate text-xs">{account.username}</span>
                  </div>
                </div>
              </DropdownMenuLabel>
            </DropdownMenuGroup>
            <DropdownMenuSeparator />
            <DropdownMenuGroup>
              <DropdownMenuItem render={<Link to="/" />}>
                <IconPlaceholder
                  lucide="CircleUserRoundIcon"
                  tabler="IconUserCircle"
                  hugeicons="UserCircleIcon"
                  phosphor="UserCircleIcon"
                  remixicon="RiAccountCircleLine"
                />
                账户中心
              </DropdownMenuItem>
            </DropdownMenuGroup>
            <DropdownMenuSeparator />
            <DropdownMenuGroup>
              <DropdownMenuItem
                variant="destructive"
                disabled={logout.isPending}
                onClick={() => {
                  void logout
                    .mutateAsync()
                    .then(() => navigate("/login", { replace: true }))
                    .catch(() => navigate("/login", { replace: true }));
                }}
              >
                <IconPlaceholder
                  lucide="LogOutIcon"
                  tabler="IconLogout"
                  hugeicons="Logout01Icon"
                  phosphor="SignOutIcon"
                  remixicon="RiLogoutBoxLine"
                />
                退出登录
              </DropdownMenuItem>
            </DropdownMenuGroup>
          </DropdownMenuContent>
        </DropdownMenu>
      </SidebarMenuItem>
    </SidebarMenu>
  );
}

export function AdminSidebar({ account }: { account: Account }) {
  return (
    <Sidebar collapsible="icon" variant="inset">
      <SidebarHeader>
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton size="lg" render={<Link to="/" />}>
              <BrandMark />
              <div className="grid flex-1 text-left text-sm leading-tight">
                <span className="truncate font-medium">FDE2E Hive</span>
                <span className="truncate text-xs">管理台</span>
              </div>
            </SidebarMenuButton>
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarHeader>
      <SidebarContent>
        <NavMain items={NAV_MAIN} />
      </SidebarContent>
      <SidebarFooter>
        <NavUser account={account} />
      </SidebarFooter>
      <SidebarRail />
    </Sidebar>
  );
}
