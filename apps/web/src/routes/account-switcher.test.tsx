// FDE2E Hive web —— 账户选择器纯组件单测（当前徽标 / 点击回调 / 使用其他账号登录 / busy 态）
import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";

import { AccountSwitcher } from "@/routes/account-switcher";
import type { AuthAccountSummary } from "@/lib/api";

const ACCOUNTS: AuthAccountSummary[] = [
  { accountId: "acc-a", username: "alice", displayName: "Alice", active: true },
  { accountId: "acc-b", username: "bob", displayName: "Bob", active: false },
];

describe("AccountSwitcher", () => {
  it("渲染所有账户：首字母头像、显示名、用户名，当前项带「当前」徽标", () => {
    render(<AccountSwitcher accounts={ACCOUNTS} onSelect={vi.fn()} onAddAccount={vi.fn()} />);
    expect(screen.getByText("Alice")).toBeInTheDocument();
    expect(screen.getByText("alice")).toBeInTheDocument();
    expect(screen.getByText("Bob")).toBeInTheDocument();
    expect(screen.getByText("bob")).toBeInTheDocument();
    const current = screen.getByRole("button", { name: /Alice/ });
    expect(current).toHaveAttribute("aria-current", "true");
    expect(current).toHaveTextContent("当前");
    expect(screen.getByRole("button", { name: /Bob/ })).not.toHaveAttribute("aria-current");
  });

  it("点击账户行回调 onSelect(account)；点击「使用其他账号登录」回调 onAddAccount", () => {
    const onSelect = vi.fn();
    const onAddAccount = vi.fn();
    render(
      <AccountSwitcher accounts={ACCOUNTS} onSelect={onSelect} onAddAccount={onAddAccount} />,
    );
    fireEvent.click(screen.getByRole("button", { name: /Bob/ }));
    expect(onSelect).toHaveBeenCalledWith(ACCOUNTS[1]);
    fireEvent.click(screen.getByRole("button", { name: /使用其他账号登录/ }));
    expect(onAddAccount).toHaveBeenCalledTimes(1);
  });

  it("activeAccountId 覆盖 account.active；busy 项显示 Spinner 并禁用", () => {
    render(
      <AccountSwitcher
        accounts={ACCOUNTS}
        activeAccountId="acc-b"
        busyAccountId="acc-b"
        onSelect={vi.fn()}
        onAddAccount={vi.fn()}
      />,
    );
    const bob = screen.getByRole("button", { name: /Bob/ });
    expect(bob).toBeDisabled();
    expect(bob).not.toHaveTextContent("当前");
    expect(screen.getByRole("button", { name: /Alice/ })).not.toHaveAttribute("aria-current");
  });

  it("disabled 时所有按钮禁用", () => {
    render(
      <AccountSwitcher accounts={ACCOUNTS} disabled onSelect={vi.fn()} onAddAccount={vi.fn()} />,
    );
    expect(screen.getByRole("button", { name: /Alice/ })).toBeDisabled();
    expect(screen.getByRole("button", { name: /Bob/ })).toBeDisabled();
    expect(screen.getByRole("button", { name: /使用其他账号登录/ })).toBeDisabled();
  });
});
