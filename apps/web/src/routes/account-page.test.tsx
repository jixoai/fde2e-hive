// FDE2E Hive web —— accounts 用户端「账号信息」页单测
import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";

const mocks = vi.hoisted(() => ({
  useMe: vi.fn(),
}));

vi.mock("@/lib/hooks", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/hooks")>();
  return { ...actual, useMe: mocks.useMe };
});

import { AccountPage } from "@/routes/account-page";
import { makeMe, renderPage } from "@/test/list-harness";

beforeEach(() => {
  mocks.useMe.mockReturnValue({
    isPending: false,
    isError: false,
    data: makeMe({ realm: "external", actorKind: "human" }),
    refetch: vi.fn(),
  });
});

describe("AccountPage", () => {
  it("展示名字、用户名与加入时间，以及登录与安全入口", async () => {
    renderPage(<AccountPage />, { route: "/account" });
    expect(await screen.findByText("账号信息")).toBeInTheDocument();
    expect(screen.getByText("Alice")).toBeInTheDocument();
    expect(screen.getByText("alice")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /登录与安全/ })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /修改密码/ })).toBeInTheDocument();
  });

  it("不展示 realm / actor_kind / role 等内部枚举", async () => {
    mocks.useMe.mockReturnValue({
      isPending: false,
      isError: false,
      data: makeMe({ role: "admin", realm: "internal", actorKind: "agent", email: "admin@fde2e.com" }),
      refetch: vi.fn(),
    });
    renderPage(<AccountPage />, { route: "/account" });
    expect(await screen.findByText("账号信息")).toBeInTheDocument();
    expect(screen.queryByText(/管理员|普通用户/)).toBeNull();
    expect(screen.queryByText(/管理员|普通用户|人类员工|AI 员工|外部|内部/)).toBeNull();
    expect(screen.queryByText(/internal|external|human|agent/)).toBeNull();
  });

  it("加载失败可重试", async () => {
    const refetch = vi.fn();
    mocks.useMe.mockReturnValue({ isPending: false, isError: true, data: undefined, refetch });
    renderPage(<AccountPage />, { route: "/account" });
    expect(await screen.findByText("加载失败")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重试" })).toBeInTheDocument();
  });
});
