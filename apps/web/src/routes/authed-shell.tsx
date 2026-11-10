// FDE2E Hive web —— 登录态外壳（官方底座件组合：Button/DropdownMenu/Separator/Avatar）
// 顶栏＝品牌 + 主题切换 + 用户菜单（账户中心 / 审计日志 / 管理台[admin] / 登出）。
import { Link, Outlet, useLocation, useNavigate } from "react-router";
import {
  CableIcon,
  CircleUserRoundIcon,
  LayoutDashboardIcon,
  LogOutIcon,
  RadioTowerIcon,
  ScrollTextIcon,
} from "lucide-react";

import { BrandMark } from "@/components/blocks/brand-mark";
import { ThemeToggle } from "@/components/theme-toggle";
import { Avatar, AvatarFallback } from "@/components/ui/avatar";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { useLogout, useMe } from "@/lib/hooks";

export function AuthedShell() {
  const me = useMe();
  const logout = useLogout();
  const navigate = useNavigate();
  const { pathname } = useLocation();
  const wide =
    pathname === "/domains" ||
    pathname === "/subaccounts" ||
    pathname === "/tunnels" ||
    pathname === "/webrtc" ||
    pathname === "/audit";
  const account = me.data?.account;
  const isAdmin = String(account?.role ?? "")
    .split(",")
    .map((role) => role.trim())
    .includes("admin");
  const initial = (account?.displayName ?? account?.username ?? "?").slice(0, 1).toUpperCase();

  return (
    <div className="flex min-h-svh flex-col">
      <header className="sticky top-0 z-10 flex h-16 shrink-0 items-center gap-2 border-b bg-background px-4 lg:px-6">
        <Link to="/" className="flex items-center gap-2 font-medium">
          <BrandMark />
          <span>FDE2E Hive</span>
        </Link>
        <div className="ml-auto flex items-center gap-2">
          <ThemeToggle />
          <DropdownMenu>
            <DropdownMenuTrigger
              render={
                <Button variant="ghost" aria-label="账户菜单">
                  <Avatar className="size-6">
                    <AvatarFallback>{initial}</AvatarFallback>
                  </Avatar>
                  <span className="hidden sm:inline">{account?.username ?? "账户"}</span>
                </Button>
              }
            />
            <DropdownMenuContent align="end" className="w-48">
              <DropdownMenuGroup>
                <DropdownMenuLabel className="font-normal">
                  <div className="flex flex-col gap-0.5">
                    <span className="truncate font-medium">{account?.displayName}</span>
                    <span className="truncate text-xs text-muted-foreground">
                      {account?.username}
                    </span>
                  </div>
                </DropdownMenuLabel>
              </DropdownMenuGroup>
              <DropdownMenuSeparator />
              <DropdownMenuGroup>
                <DropdownMenuItem render={<Link to="/" />}>
                  <CircleUserRoundIcon />
                  账户中心
                </DropdownMenuItem>
                <DropdownMenuItem render={<Link to="/tunnels" />}>
                  <CableIcon />
                  通道管理
                </DropdownMenuItem>
                <DropdownMenuItem render={<Link to="/webrtc" />}>
                  <RadioTowerIcon />
                  我的 WebRTC
                </DropdownMenuItem>
                <DropdownMenuItem render={<Link to="/audit" />}>
                  <ScrollTextIcon />
                  审计日志
                </DropdownMenuItem>
                {isAdmin && (
                  <DropdownMenuItem render={<Link to="/admin" />}>
                    <LayoutDashboardIcon />
                    管理台
                  </DropdownMenuItem>
                )}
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
                  <LogOutIcon />
                  退出登录
                </DropdownMenuItem>
              </DropdownMenuGroup>
            </DropdownMenuContent>
          </DropdownMenu>
        </div>
      </header>
      <main
        className={
          wide
            ? "mx-auto flex w-full max-w-6xl flex-1 flex-col p-4 lg:p-6"
            : "mx-auto flex w-full max-w-3xl flex-1 flex-col p-4 lg:p-6"
        }
      >
        <Outlet />
      </main>
    </div>
  );
}
