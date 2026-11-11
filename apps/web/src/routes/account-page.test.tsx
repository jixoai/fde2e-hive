// FDE2E Hive web —— 我的账户页单测（登出确认门：先确认、取消不发请求、确认后调用 logout）
import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";

const mocks = vi.hoisted(() => ({
  useMe: vi.fn(),
  useLogout: vi.fn(),
}));

vi.mock("@/lib/hooks", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/hooks")>();
  return { ...actual, useMe: mocks.useMe, useLogout: mocks.useLogout };
});

/* 最近活动自带审计查询，与本页登出用例无关——以空件替代，保持用例聚焦。 */
vi.mock("@/components/blocks/recent-activity", () => ({
  RecentActivity: () => null,
}));

import { AccountPage } from "@/routes/account-page";
import { formatDateTime } from "@/lib/format";
import { makeMe, renderPage } from "@/test/list-harness";

const logout = { isPending: false, mutateAsync: vi.fn<() => Promise<void>>() };

beforeEach(() => {
  logout.mutateAsync.mockReset();
  logout.mutateAsync.mockResolvedValue(undefined);
  mocks.useMe.mockReturnValue({
    isPending: false,
    isError: false,
    data: makeMe(),
    refetch: vi.fn(),
  });
  mocks.useLogout.mockReturnValue(logout);
});

describe("AccountPage 登出确认", () => {
  it("点击登出先弹确认，取消后不调用 logout", async () => {
    renderPage(<AccountPage />, { route: "/account" });

    fireEvent.click(await screen.findByRole("button", { name: "退出登录" }));
    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText("退出登录？")).toBeInTheDocument();

    fireEvent.click(within(dialog).getByRole("button", { name: "取消" }));

    await waitFor(() => {
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    });
    expect(logout.mutateAsync).not.toHaveBeenCalled();
  });

  it("确认后才调用 logout", async () => {
    renderPage(<AccountPage />, { route: "/account" });

    fireEvent.click(await screen.findByRole("button", { name: "退出登录" }));
    const dialog = await screen.findByRole("alertdialog");
    /* 触发钮与确认钮同名：「退出登录」——只在确认框内取动作钮。 */
    fireEvent.click(within(dialog).getByRole("button", { name: "退出登录" }));

    await waitFor(() => {
      expect(logout.mutateAsync).toHaveBeenCalledTimes(1);
    });
  });

  it("初始密码待修改：到期时间走共享时间格式（分钟精度）", async () => {
    const expiresAt = "2026-12-01T03:04:00.000Z";
    mocks.useMe.mockReturnValue({
      isPending: false,
      isError: false,
      data: makeMe({ mustChangePassword: true, initialPasswordExpiresAt: expiresAt }),
      refetch: vi.fn(),
    });
    renderPage(<AccountPage />, { route: "/account" });

    expect(await screen.findByText("初始密码待修改")).toBeInTheDocument();
    expect(
      screen.getByText(`初始密码将于 ${formatDateTime(expiresAt)} 过期，请尽快修改。`),
    ).toBeInTheDocument();
  });
});
