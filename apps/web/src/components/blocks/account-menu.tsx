// FDE2E Hive web —— 账户菜单（顶栏与侧栏页脚共用的**同一份**菜单内容）
//
// 组合官方件：DropdownMenu + Avatar + Button。身份区显示用户名/显示名，动作区给
// 按入口给菜单：hive＝我的 WebRTC（admin 或 webrtc:read）/ 员工列表（仅 admin）/ 审计日志（仅 admin）/
// 切换账号（跳 accounts 登录页并带当前 hive URL 的 redirectTo → 授权流程）；accounts＝切换账号 /
// 添加账号 / 账号信息 / 关联的应用 / Hive 管理端（internal 账号即可见，跳 `/?redirectTo=<hive>` 经授权确认页；
// external 不出现）。
// 非 admin 在 hive 无对应能力时只保留身份区、切换账号与「退出登录」，不给出不可达入口。
// 「退出登录」destructive（确认后结束会话；hive 域退出后整页回本地 /login 新 Hive 品牌登录页，
// 不绕过登录页直接跳 accounts，也避免丢 hive 回跳目标）。
// 单一实现两处呈现（顶栏头像菜单 / 侧栏页脚 NavUser），避免两份菜单各自漂移。
// 「我的 WebRTC」入口仅在 hive 管理端账户菜单给出（change fix-hive-login-entry 后 accounts
// 用户端导航与账户菜单不再出现 WebRTC 入口；accounts 经我的应用卡片可达）。
import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useLocation, useNavigate } from "react-router";
import {
  ArrowLeftRightIcon,
  ChevronsUpDownIcon,
  CircleUserRoundIcon,
  ExternalLinkIcon,
  FingerprintIcon,
  LogOutIcon,
  ScrollTextIcon,
  UserRoundPlusIcon,
  UsersIcon,
} from "lucide-react";

import { accountsLoginUrl, currentAbsoluteUrl, hiveOrigin } from "@/lib/entry";
import { useCapabilities } from "@/lib/capability-gate";
import { useEntry } from "@/lib/entry-context";
import { assignExternal, replaceExternal } from "@/lib/external-nav";
import { canAccessHive } from "@/lib/scope";

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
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
import { SidebarMenuButton } from "@/components/ui/sidebar";
import { Spinner } from "@/components/ui/spinner";
import { useLogout } from "@/lib/hooks";
import { clearActiveUrlToken } from "@/lib/url-token";
import { avatarImageUrl, initialsOf } from "@/lib/avatar";
import type { Account } from "@/lib/api";

function initialOf(account: Account): string {
  return initialsOf(account.displayName || account.username || "?");
}

/** 头像图（有 avatarUrl 才渲染；菜单/顶栏/侧栏统一用 64 档）。 */
function AccountAvatar({ account, className }: { account: Account; className?: string }) {
  const src = avatarImageUrl(account.avatarUrl, 64, account.avatarUpdatedAt);
  return (
    <Avatar className={className}>
      {src ? (
        <AvatarImage
          src={src}
          alt=""
          keepMounted
          className="absolute inset-0 data-error:hidden"
        />
      ) : null}
      <AvatarFallback>{initialOf(account)}</AvatarFallback>
    </Avatar>
  );
}

function AccountMenuContent({
  account,
  isAdmin,
  tokenLogin = false,
}: {
  account: Account;
  isAdmin: boolean;
  tokenLogin?: boolean;
}) {
  const logout = useLogout();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const location = useLocation();
  const entry = useEntry();
  const { can } = useCapabilities();
  const [logoutOpen, setLogoutOpen] = useState(false);
  const signOut = () => {
    if (tokenLogin) {
      /* URL 令牌模式：只清本标签页内存令牌并整页回登录页，不调用服务端登出、
         不触碰浏览器属主 Cookie 会话、不影响其它令牌标签页（令牌在地址栏，清空后
         跳到 /login 不再带 token）。 */
      clearActiveUrlToken();
      queryClient.clear();
      assignExternal("/login");
      return;
    }
    const afterLogout = () => {
      if (entry === "accounts") {
        navigate("/login", { replace: true });
      } else {
        /* 留在 hive 域，落到 Hive 独立登录页（点「使用 FDE2E 账户登录」再带 redirectTo 去 accounts）。 */
        replaceExternal("/login");
      }
    };
    void logout.mutateAsync().then(afterLogout).catch(afterLogout);
  };
  return (
    <>
      <DropdownMenuContent className="w-56" align="end" sideOffset={4}>
        <DropdownMenuGroup>
          <DropdownMenuLabel className="font-normal">
            <span className="flex items-center gap-2">
              <AccountAvatar account={account} className="size-7" />
              <span className="flex min-w-0 flex-col">
                <span className="truncate font-medium">{account.displayName}</span>
                <span className="truncate text-xs text-muted-foreground">{account.username}</span>
              </span>
            </span>
          </DropdownMenuLabel>
        </DropdownMenuGroup>
        <DropdownMenuSeparator />
        <DropdownMenuGroup>
          {entry === "accounts" ? (
            <>
              {tokenLogin ? null : (
                <>
                  <DropdownMenuItem render={<Link to="/switch-account" />}>
                    <ArrowLeftRightIcon />
                    切换账号
                  </DropdownMenuItem>
                  <DropdownMenuItem
                    onClick={() => {
                      navigate("/login", { state: { addAccount: true } });
                    }}
                  >
                    <UserRoundPlusIcon />
                    添加账号
                  </DropdownMenuItem>
                </>
              )}
              <DropdownMenuItem render={<Link to="/account" />}>
                <CircleUserRoundIcon />
                账号信息
              </DropdownMenuItem>
              <DropdownMenuItem render={<Link to="/account/authorized-apps" />}>
                <FingerprintIcon />
                关联的应用
              </DropdownMenuItem>
              {canAccessHive(account) && !tokenLogin && (
                <DropdownMenuItem
                  render={
                    <Link to={`/?redirectTo=${encodeURIComponent(`${hiveOrigin()}/`)}`} />
                  }
                >
                  <ExternalLinkIcon />
                  Hive 管理端
                </DropdownMenuItem>
              )}
            </>
          ) : (
            <>
              {tokenLogin ? null : (
                <DropdownMenuItem
                  onClick={() => {
                    assignExternal(accountsLoginUrl(currentAbsoluteUrl(location)));
                  }}
                >
                  <ArrowLeftRightIcon />
                  切换账号
                </DropdownMenuItem>
              )}
              {(isAdmin || can("webrtc:read")) && (
                <DropdownMenuItem render={<Link to="/webrtc" />}>
                  <CircleUserRoundIcon />
                  我的 WebRTC
                </DropdownMenuItem>
              )}
              {isAdmin && (
                <DropdownMenuItem render={<Link to="/audit" />}>
                  <ScrollTextIcon />
                  审计日志
                </DropdownMenuItem>
              )}
              {isAdmin && (
                <DropdownMenuItem render={<Link to="/users" />}>
                  <UsersIcon />
                  员工列表
                </DropdownMenuItem>
              )}
            </>
          )}
        </DropdownMenuGroup>
        <DropdownMenuSeparator />
        <DropdownMenuGroup>
          <DropdownMenuItem variant="destructive" onClick={() => setLogoutOpen(true)}>
            <LogOutIcon />
            退出登录
          </DropdownMenuItem>
        </DropdownMenuGroup>
      </DropdownMenuContent>
      {/* 登出确认与 /account 页同一形态与文案：菜单只负责发起，确认后才结束会话。 */}
      <AlertDialog
        open={logoutOpen}
        onOpenChange={(open) => {
          if (!open && logout.isPending) return;
          setLogoutOpen(open);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>退出登录？</AlertDialogTitle>
            <AlertDialogDescription>
              {tokenLogin
                ? "将清除本标签页的登录令牌并返回登录页，不影响其它标签页或浏览器已登录的账号。"
                : "将结束当前设备上的登录会话，下次访问需要重新输入用户名与密码。"}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>取消</AlertDialogCancel>
            <AlertDialogAction variant="destructive" disabled={logout.isPending} onClick={signOut}>
              {logout.isPending && <Spinner data-icon="inline-start" />}
              退出登录
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
}

/** 顶栏形态：头像 + 用户名（窄屏只留头像）。 */
export function AccountMenu({
  account,
  isAdmin,
  tokenLogin = false,
}: {
  account: Account;
  isAdmin: boolean;
  tokenLogin?: boolean;
}) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          <Button variant="ghost" aria-label="账户菜单" className="max-md:h-11 max-md:min-w-11 pointer-coarse:h-11 pointer-coarse:min-w-11">
            <AccountAvatar account={account} className="size-6" />
            <span className="hidden sm:inline">{account.displayName || account.username}</span>
          </Button>
        }
      />
      <AccountMenuContent account={account} isAdmin={isAdmin} tokenLogin={tokenLogin} />
    </DropdownMenu>
  );
}

/** 侧栏页脚形态（官方 sidebar-07 NavUser）。 */
export function NavUser({
  account,
  isAdmin,
  tokenLogin = false,
}: {
  account: Account;
  isAdmin: boolean;
  tokenLogin?: boolean;
}) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={<SidebarMenuButton size="lg" className="aria-expanded:bg-muted" />}
      >
        <AccountAvatar account={account} />
        <span className="grid flex-1 text-left text-sm leading-tight">
          <span className="truncate font-medium">{account.displayName}</span>
          <span className="truncate text-xs text-muted-foreground">{account.username}</span>
        </span>
        <ChevronsUpDownIcon className="ml-auto" />
      </DropdownMenuTrigger>
      <AccountMenuContent account={account} isAdmin={isAdmin} tokenLogin={tokenLogin} />
    </DropdownMenu>
  );
}
