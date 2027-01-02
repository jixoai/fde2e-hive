// FDE2E Hive web —— 命令面板（⌘K / Ctrl+K，官方 Command 件，design §2.1 / §3.4）
//
// 首版动作（G1）＝路由跳转 + 全局动作 + （admin）账户快速搜索。搜索账户走既有
// `GET /api/admin/accounts`（`all=true` 语义的既有列表端点，**不新增端点**），
// 结果落在账户管理的 canonical 页（`/users?search=<用户名>`，现有 URL 契约）。
//
// 键盘：⌘K/Ctrl+K 开合；Esc 关闭（官方 Dialog 自带 focus trap 与焦点归还）。
//
// 可见性同源：路由跳转组与侧栏共用 `visibleNavGroups`（含应用能力门 `useCapabilities().can`），
// 面板不得列出导航里看不到的页面。
import { useEffect, useState } from "react";
import { useNavigate } from "react-router";
import {
  CircleUserRoundIcon,
  CopyIcon,
  GlobeIcon,
  KeyboardIcon,
  RadioTowerIcon,
  SearchIcon,
  UsersIcon,
} from "lucide-react";

import { AppIcon } from "@/components/blocks/app-icon";
import { copyToClipboard } from "@/components/blocks/copy-button";
import { visibleNavGroups } from "@/components/blocks/nav-items";
import { Button } from "@/components/ui/button";
import {
  Command,
  CommandDialog,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
  CommandSeparator,
  CommandShortcut,
} from "@/components/ui/command";
import { Kbd, KbdGroup } from "@/components/ui/kbd";
import { useCapabilities } from "@/lib/capability-gate";
import { useEntry } from "@/lib/entry-context";
import { useAdminAccounts, useAgentQuickAccessNav, useDebouncedValue } from "@/lib/hooks";
import { useScope } from "@/lib/scope";
import type { Account } from "@/lib/api";

function CommandTrigger({ onOpen }: { onOpen: () => void }) {
  return (
    <Button
      variant="outline"
      size="sm"
      aria-label="打开命令面板"
      aria-keyshortcuts="Meta+K Control+K"
      className="text-muted-foreground max-md:h-11 max-md:min-w-11 pointer-coarse:h-11 pointer-coarse:min-w-11"
      onClick={onOpen}
    >
      <SearchIcon className="sm:hidden" />
      <span className="max-sm:hidden">搜索</span>
      <KbdGroup className="max-sm:hidden">
        <Kbd>⌘K</Kbd>
      </KbdGroup>
    </Button>
  );
}

function useAccountSearch(options: { isAdmin: boolean; open: boolean }) {
  const [term, setTerm] = useState("");
  const debounced = useDebouncedValue(term.trim(), 400);
  const query = useAdminAccounts(
    { page: 1, pageSize: 8, search: debounced },
    options.isAdmin && options.open && debounced.length > 0,
  );
  return {
    term,
    setTerm,
    results: debounced.length > 0 ? (query.data?.items ?? []) : [],
    searching: query.isFetching,
  };
}

export function CommandPalette({
  account,
  onShowShortcuts,
}: {
  account: Account;
  /** 打开「键盘快捷键」说明（面板由壳层持有，`?` 与命令面板共用入口）。 */
  onShowShortcuts?: () => void;
}) {
  const [open, setOpen] = useState(false);
  const navigate = useNavigate();
  const { isAdmin } = useScope();
  const { can } = useCapabilities();
  const entry = useEntry();
  /* 组织成员或有待审核/被拒创建申请时都显示「我的组织」。 */
  const hasOrgMembership = (account.orgCount ?? 0) > 0 || (account.orgRequestCount ?? 0) > 0;
  const effectiveAdmin = entry === "hive" && isAdmin;
  const quickAccess = useAgentQuickAccessNav({
    enabled: entry === "hive" && account.realm === "internal",
  });
  const groups = visibleNavGroups({
    isAdmin: effectiveAdmin,
    entry,
    internal: entry === "hive" && account.realm === "internal",
    hasOrgMembership,
    hasAgentAttachments: (quickAccess.data?.items.length ?? 0) > 0,
    can,
  });
  const search = useAccountSearch({ isAdmin: effectiveAdmin, open });

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
        event.preventDefault();
        setOpen((previous) => !previous);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);

  const run = (action: () => void) => {
    setOpen(false);
    action();
  };

  return (
    <>
      <CommandTrigger onOpen={() => setOpen(true)} />
      <CommandDialog
        open={open}
        onOpenChange={setOpen}
        title="命令面板"
        description={entry === "accounts" ? "跳转页面或执行动作" : "跳转页面、执行动作或搜索账户"}
        className="sm:max-w-lg"
      >
        <Command>
          <CommandInput
            placeholder={entry === "accounts" ? "搜索页面或动作…" : "搜索页面、动作或账户…"}
            aria-label={entry === "accounts" ? "搜索页面或动作" : "搜索页面、动作或账户"}
            value={search.term}
            onValueChange={search.setTerm}
          />
          <CommandList>
            <CommandEmpty>没有匹配的结果</CommandEmpty>
            {groups.map((group) => (
              <CommandGroup key={group.label} heading={group.label}>
                {group.items.map((item) => (
                  <CommandItem
                    key={item.url}
                    value={`${group.label} ${item.title} ${item.keywords ?? ""}`}
                    onSelect={() => run(() => navigate(item.url))}
                  >
                    {item.appKey ? (
                      <AppIcon appKey={item.appKey} inline className="size-4" />
                    ) : item.icon ? (
                      <item.icon />
                    ) : null}
                    {item.title}
                  </CommandItem>
                ))}
              </CommandGroup>
            ))}
            <CommandSeparator aria-hidden="true" />
            <CommandGroup heading="动作">
              {entry === "accounts" ? (
                <CommandItem value="账号信息 我的账号" onSelect={() => run(() => navigate("/account"))}>
                  <CircleUserRoundIcon />
                  账号信息
                </CommandItem>
              ) : (
                <>
                  {/* hive 动作与导航同源：仅 admin 直通或持有对应能力时给出（非 admin 不出现不可达动作）。 */}
                  {(effectiveAdmin || can("tunnels:read")) && (
                    <CommandItem
                      value="创建隧道 隧道 域名 通道"
                      onSelect={() => run(() => navigate("/tunnels"))}
                    >
                      <GlobeIcon />
                      创建隧道
                    </CommandItem>
                  )}
                  {(effectiveAdmin || can("webrtc:read")) && (
                    <CommandItem
                      value="领取 TURN 凭证 WebRTC"
                      onSelect={() => run(() => navigate("/webrtc"))}
                    >
                      <RadioTowerIcon />
                      领取 TURN 凭证
                    </CommandItem>
                  )}
                </>
              )}
              <CommandItem
                value="键盘快捷键 帮助"
                onSelect={() => run(() => onShowShortcuts?.())}
              >
                <KeyboardIcon />
                键盘快捷键
                <CommandShortcut>?</CommandShortcut>
              </CommandItem>
              <CommandItem
                value="复制当前身份 用户名"
                onSelect={() =>
                  run(() => {
                    void copyToClipboard(account.username ?? "");
                  })
                }
              >
                <CopyIcon />
                复制当前身份
                <CommandShortcut>{account.username}</CommandShortcut>
              </CommandItem>
            </CommandGroup>
            {effectiveAdmin ? (
              <>
                <CommandSeparator aria-hidden="true" />
                <CommandGroup
                  heading={search.searching ? "员工（搜索中…）" : "员工（全站）"}
                >
                  {search.term.trim().length === 0 ? (
                    <CommandItem value="__hint" disabled>
                      <UsersIcon />
                      输入用户名以搜索员工
                    </CommandItem>
                  ) : (
                    search.results.map((item) => (
                      <CommandItem
                        key={item.id}
                        value={`${item.username ?? ""} ${item.displayName}`}
                        onSelect={() =>
                          run(() => navigate(`/users?search=${encodeURIComponent(item.username ?? "")}`))
                        }
                      >
                        <UsersIcon />
                        <span className="truncate">{item.displayName}</span>
                        <CommandShortcut>{item.username}</CommandShortcut>
                      </CommandItem>
                    ))
                  )}
                </CommandGroup>
              </>
            ) : null}
          </CommandList>
        </Command>
      </CommandDialog>
    </>
  );
}
