// FDE2E Hive web —— 账户选择器（Google 式多账户列表；登录页 / 切换账号页共用）
//
// 每行：首字母头像 + 显示名 + 用户名 + 当前徽标；整行是可点按钮；底部「使用其他账号登录」。
// 纯呈现组件：不取数、不导航（由页面决定切换/添加账号的落点）。
import { CheckIcon, UserRoundPlusIcon } from "lucide-react";

import { Avatar, AvatarFallback } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Item,
  ItemContent,
  ItemDescription,
  ItemGroup,
  ItemMedia,
  ItemTitle,
} from "@/components/ui/item";
import { Spinner } from "@/components/ui/spinner";
import type { AuthAccountSummary } from "@/lib/api";

function initialOf(account: AuthAccountSummary): string {
  return (account.displayName || account.username || "?").slice(0, 1).toUpperCase();
}

export function AccountSwitcher({
  accounts,
  activeAccountId,
  busyAccountId,
  onSelect,
  onAddAccount,
  disabled = false,
}: {
  accounts: AuthAccountSummary[];
  /** 当前活跃账户；缺省时以 account.active 为准。 */
  activeAccountId?: string | null;
  /** 正在切换的账户（该项显示 Spinner 并禁用）。 */
  busyAccountId?: string | null;
  onSelect: (account: AuthAccountSummary) => void;
  onAddAccount: () => void;
  disabled?: boolean;
}) {
  const currentId =
    activeAccountId !== undefined && activeAccountId !== null
      ? activeAccountId
      : (accounts.find((account) => account.active)?.accountId ?? null);

  return (
    <div className="flex flex-col gap-3">
      <ItemGroup aria-label="已挂载账户">
        {accounts.map((account) => {
          const busy = busyAccountId === account.accountId;
          const current = currentId === account.accountId;
          return (
            <Item
              key={account.accountId}
              variant="outline"
              render={
                <button
                  type="button"
                  disabled={disabled || busy}
                  aria-current={current ? "true" : undefined}
                  onClick={() => onSelect(account)}
                />
              }
              className="max-md:min-h-11 pointer-coarse:min-h-11"
            >
              <ItemMedia>
                <Avatar size="lg">
                  <AvatarFallback className="font-medium">
                    {busy ? <Spinner /> : initialOf(account)}
                  </AvatarFallback>
                </Avatar>
              </ItemMedia>
              <ItemContent>
                <ItemTitle>{account.displayName || account.username}</ItemTitle>
                <ItemDescription>{account.username}</ItemDescription>
              </ItemContent>
              {current && !busy ? (
                <Badge variant="secondary">
                  <CheckIcon data-icon="inline-start" />
                  当前
                </Badge>
              ) : null}
            </Item>
          );
        })}
      </ItemGroup>
      <Button
        type="button"
        variant="outline"
        className="w-full max-md:h-11 pointer-coarse:h-11"
        disabled={disabled}
        onClick={onAddAccount}
      >
        <UserRoundPlusIcon data-icon="inline-start" />
        使用其他账号登录
      </Button>
    </div>
  );
}
