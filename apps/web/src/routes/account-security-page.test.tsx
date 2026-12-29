// FDE2E Hive web —— accounts 用户端「登录与安全」单测：工作邮箱仅确有才显示
import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";

const mocks = vi.hoisted(() => ({
  useMe: vi.fn(),
  useCapabilities: vi.fn(),
}));

vi.mock("@/lib/hooks", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/hooks")>();
  return { ...actual, useMe: mocks.useMe };
});

vi.mock("@/lib/capability-gate", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/capability-gate")>();
  return { ...actual, useCapabilities: mocks.useCapabilities };
});

import { AccountSecurityPage } from "@/routes/account-security-page";
import { makeMe, renderPage } from "@/test/list-harness";

function meWith(overrides: Record<string, unknown>) {
  return {
    isPending: false,
    isError: false,
    data: makeMe(overrides),
    refetch: vi.fn(),
  };
}

beforeEach(() => {
  mocks.useCapabilities.mockReturnValue({
    capabilities: [],
    can: (need: string) => need === "mail.basic",
    isLoading: false,
  });
});

describe("AccountSecurityPage", () => {
  it("workMailbox 为 null 时不渲染工作邮箱卡片（无空态/占位文案）", async () => {
    mocks.useMe.mockReturnValue(meWith({ workMailbox: null }));
    renderPage(<AccountSecurityPage />, { route: "/account/security" });
    expect(await screen.findByText("登录与安全")).toBeInTheDocument();
    expect(screen.queryByText("工作邮箱")).toBeNull();
    expect(screen.queryByText(/没有工作邮箱/)).toBeNull();
  });

  it("workMailbox 有值且具备 mail.basic 时渲染工作邮箱卡片与地址", async () => {
    mocks.useMe.mockReturnValue(meWith({ workMailbox: "alice@fde2e.com" }));
    renderPage(<AccountSecurityPage />, { route: "/account/security" });
    expect(await screen.findByText("工作邮箱")).toBeInTheDocument();
    expect(screen.getByText("alice@fde2e.com")).toBeInTheDocument();
  });

  it("无 tokens:read 能力时访问令牌整块隐藏，不渲染「权限不足」", async () => {
    mocks.useMe.mockReturnValue(meWith({ workMailbox: null, realm: "external" }));
    mocks.useCapabilities.mockReturnValue({
      capabilities: [],
      can: () => false,
      isLoading: false,
    });
    renderPage(<AccountSecurityPage />, { route: "/account/security" });
    expect(await screen.findByText("登录与安全")).toBeInTheDocument();
    expect(screen.queryByText("访问令牌")).toBeNull();
    expect(screen.queryByText("权限不足")).toBeNull();
    expect(screen.queryByText(/读取 API 令牌/)).toBeNull();
  });

  it("有 tokens:read 能力时显示访问令牌卡片", async () => {
    mocks.useMe.mockReturnValue(meWith({ workMailbox: null }));
    mocks.useCapabilities.mockReturnValue({
      capabilities: [{ capability: "tokens:read", source: "manual", expiresAt: null }],
      can: (need: string) => need === "tokens:read",
      isLoading: false,
    });
    renderPage(<AccountSecurityPage />, { route: "/account/security" });
    expect(await screen.findByText("访问令牌")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /管理访问令牌/ }).className).toContain("max-md:h-11");
  });

  it("有 workMailbox 但缺少 mail.basic 能力时整块不渲染", async () => {
    mocks.useMe.mockReturnValue(meWith({ workMailbox: "alice@fde2e.com" }));
    mocks.useCapabilities.mockReturnValue({
      capabilities: [],
      can: () => false,
      isLoading: false,
    });
    renderPage(<AccountSecurityPage />, { route: "/account/security" });
    expect(await screen.findByText("登录与安全")).toBeInTheDocument();
    expect(screen.queryByText("工作邮箱")).toBeNull();
  });
});
