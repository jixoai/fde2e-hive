// FDE2E Hive web —— accounts 用户端「登录与安全」单测：两栏结构 / 密码状态卡 / 工作邮箱与令牌显隐
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor } from "@testing-library/react";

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
import { json, makeMe, mountApi, renderPage } from "@/test/list-harness";
import { resetUrlTokenForTests, setActiveUrlToken } from "@/lib/url-token";

afterEach(() => {
  resetUrlTokenForTests();
});

function meWith(overrides: Record<string, unknown>) {
  return {
    isPending: false,
    isError: false,
    data: makeMe(overrides),
    refetch: vi.fn(),
  };
}

/** 访问令牌 + 工作邮箱都关闭的基线能力门（多数用例只关心布局与密码卡）。 */
function capabilitiesNone() {
  return {
    capabilities: [],
    can: () => false,
    isLoading: false,
  };
}

beforeEach(() => {
  mocks.useCapabilities.mockReturnValue({
    capabilities: [],
    can: (need: string) => need === "mail.basic",
    isLoading: false,
  });
  resetUrlTokenForTests();
});

describe("AccountSecurityPage", () => {
  it("workMailbox 为 null 时不渲染工作邮箱卡片（无空态/占位文案）", async () => {
    mocks.useMe.mockReturnValue(meWith({ workMailbox: null }));
    renderPage(<AccountSecurityPage />, { route: "/account/security" });
    expect(await screen.findByText("登录与安全")).toBeInTheDocument();
    expect(screen.queryByText("工作邮箱")).toBeNull();
    expect(screen.queryByText(/没有工作邮箱/)).toBeNull();
  });

  it("URL 令牌模式：hive 外链（/mail、/tokens）带 token 查询；无令牌时不变", async () => {
    setActiveUrlToken("tok-tab");
    mocks.useMe.mockReturnValue(meWith({ workMailbox: "alice@fde2e.com", realm: "internal" }));
    mocks.useCapabilities.mockReturnValue({
      capabilities: [{ capability: "tokens:read", source: "manual", expiresAt: null }],
      can: (need: string) => need === "mail.basic" || need === "tokens:read",
      isLoading: false,
    });
    renderPage(<AccountSecurityPage />, { route: "/account/security" });
    expect(await screen.findByText("工作邮箱")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /查看工作邮箱设置/ }).getAttribute("href")).toBe(
      "https://hive.fde2e.com/mail?token=tok-tab",
    );
    expect(screen.getByRole("button", { name: /管理访问令牌/ }).getAttribute("href")).toBe(
      "https://hive.fde2e.com/tokens?token=tok-tab",
    );
  });

  it("workMailbox 有值且具备 mail.basic 时渲染工作邮箱卡片与地址，入口外链到 hive /mail", async () => {
    mocks.useMe.mockReturnValue(meWith({ workMailbox: "alice@fde2e.com" }));
    renderPage(<AccountSecurityPage />, { route: "/account/security" });
    expect(await screen.findByText("工作邮箱")).toBeInTheDocument();
    expect(screen.getByText("alice@fde2e.com")).toBeInTheDocument();
    const link = screen.getByRole("button", { name: /查看工作邮箱设置/ });
    expect(link.getAttribute("href")).toBe("https://hive.fde2e.com/mail");
  });

  it("无 tokens:read 能力时访问令牌整块隐藏，不渲染「权限不足」", async () => {
    mocks.useMe.mockReturnValue(meWith({ workMailbox: null, realm: "external" }));
    mocks.useCapabilities.mockReturnValue(capabilitiesNone());
    renderPage(<AccountSecurityPage />, { route: "/account/security" });
    expect(await screen.findByText("登录与安全")).toBeInTheDocument();
    expect(screen.queryByText("访问令牌")).toBeNull();
    expect(screen.queryByText("权限不足")).toBeNull();
    expect(screen.queryByText(/读取 API 令牌/)).toBeNull();
  });

  it("internal 有 tokens:read 能力时显示访问令牌卡片，入口外链到 hive /tokens（accounts 域无 /tokens 路由）", async () => {
    mocks.useMe.mockReturnValue(meWith({ workMailbox: null, realm: "internal" }));
    mocks.useCapabilities.mockReturnValue({
      capabilities: [{ capability: "tokens:read", source: "manual", expiresAt: null }],
      can: (need: string) => need === "tokens:read",
      isLoading: false,
    });
    renderPage(<AccountSecurityPage />, { route: "/account/security" });
    expect(await screen.findByText("访问令牌")).toBeInTheDocument();
    const link = screen.getByRole("button", { name: /管理访问令牌/ });
    expect(link.className).toContain("max-md:h-11");
    expect(link.getAttribute("href")).toBe("https://hive.fde2e.com/tokens");
  });

  it("external 即使有遗留 tokens:read 也不显示访问令牌卡片（hive /tokens 不可达，不外链权限不足态）", async () => {
    mocks.useMe.mockReturnValue(meWith({ workMailbox: null, realm: "external" }));
    mocks.useCapabilities.mockReturnValue({
      capabilities: [{ capability: "tokens:read", source: "manual", expiresAt: null }],
      can: (need: string) => need === "tokens:read",
      isLoading: false,
    });
    renderPage(<AccountSecurityPage />, { route: "/account/security" });
    expect(await screen.findByText("登录与安全")).toBeInTheDocument();
    expect(screen.queryByText("访问令牌")).toBeNull();
    expect(screen.queryByRole("button", { name: /管理访问令牌/ })).toBeNull();
  });

  it("有 workMailbox 但缺少 mail.basic 能力时整块不渲染", async () => {
    mocks.useMe.mockReturnValue(meWith({ workMailbox: "alice@fde2e.com" }));
    mocks.useCapabilities.mockReturnValue(capabilitiesNone());
    renderPage(<AccountSecurityPage />, { route: "/account/security" });
    expect(await screen.findByText("登录与安全")).toBeInTheDocument();
    expect(screen.queryByText("工作邮箱")).toBeNull();
  });

  it("两栏结构：lg 两列且通行密钥列在 DOM 中位于密码列之前（窄屏单列时通行密钥在前）", async () => {
    mocks.useMe.mockReturnValue(meWith({ workMailbox: null, passwordUpdatedAt: "2026-12-20T08:30:00.000Z" }));
    mocks.useCapabilities.mockReturnValue(capabilitiesNone());
    renderPage(<AccountSecurityPage />, { route: "/account/security" });
    await screen.findByText("登录与安全");

    const grid = document.querySelector(".lg\\:grid-cols-2");
    expect(grid).not.toBeNull();
    const passkeyColumn = document.getElementById("passkey");
    const passwordColumn = document.getElementById("password");
    expect(passkeyColumn).not.toBeNull();
    expect(passwordColumn).not.toBeNull();
    const relation = passkeyColumn!.compareDocumentPosition(passwordColumn!);
    expect(relation & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();

    const passkeyTitle = screen.getByText("通行密钥");
    const passwordTitle = screen.getByText("密码");
    expect(
      passkeyTitle.compareDocumentPosition(passwordTitle) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
  });

  it("密码状态卡：显示「上次更新于」格式化日期与「修改密码」按钮", async () => {
    mocks.useMe.mockReturnValue(meWith({ workMailbox: null, passwordUpdatedAt: "2026-12-20T08:30:00.000Z" }));
    mocks.useCapabilities.mockReturnValue(capabilitiesNone());
    renderPage(<AccountSecurityPage />, { route: "/account/security" });
    await screen.findByText("登录与安全");

    expect(screen.getByText(/上次更新于 2026-12-20/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /修改密码/ })).toBeInTheDocument();
    expect(screen.queryByLabelText("当前密码")).toBeNull();
  });

  it("密码状态卡：无 passwordUpdatedAt 时显示「上次更新于 —」", async () => {
    mocks.useMe.mockReturnValue(meWith({ workMailbox: null, passwordUpdatedAt: null }));
    mocks.useCapabilities.mockReturnValue(capabilitiesNone());
    renderPage(<AccountSecurityPage />, { route: "/account/security" });
    await screen.findByText("登录与安全");
    expect(screen.getByText("上次更新于 —")).toBeInTheDocument();
  });

  it("点击「修改密码」就地展开表单；「取消」收起且不发请求", async () => {
    mocks.useMe.mockReturnValue(meWith({ workMailbox: null, passwordUpdatedAt: "2026-12-20T08:30:00.000Z" }));
    mocks.useCapabilities.mockReturnValue(capabilitiesNone());
    const apiStub = mountApi((url) => {
      if (url === "/api/auth/me") return json(makeMe());
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    renderPage(<AccountSecurityPage />, { route: "/account/security" });
    await screen.findByText("登录与安全");

    fireEvent.click(screen.getByRole("button", { name: /修改密码/ }));
    expect(screen.getByLabelText("当前密码")).toBeInTheDocument();
    expect(screen.getByLabelText("新密码")).toBeInTheDocument();
    expect(screen.getByLabelText("确认新密码")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "更新密码" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "取消" })).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText("当前密码"), { target: { value: "current-pass-123" } });
    fireEvent.change(screen.getByLabelText("新密码"), { target: { value: "rotated-pass-456" } });
    fireEvent.click(screen.getByRole("button", { name: "取消" }));

    expect(screen.queryByLabelText("当前密码")).toBeNull();
    expect(screen.getByRole("button", { name: /修改密码/ })).toBeInTheDocument();
    expect(apiStub.calls.includes("/api/auth/password")).toBe(false);
  });

  it("密码状态卡：提交合法表单调用 POST /api/auth/password 并就地显示「密码已更新」", async () => {
    mocks.useMe.mockReturnValue(meWith({ workMailbox: null, passwordUpdatedAt: "2026-12-20T08:30:00.000Z" }));
    mocks.useCapabilities.mockReturnValue(capabilitiesNone());
    const apiStub = mountApi((url) => {
      if (url === "/api/auth/password") return json({ ok: true, mustChangePassword: false });
      if (url === "/api/auth/me") return json(makeMe());
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    renderPage(<AccountSecurityPage />, { route: "/account/security" });
    await screen.findByText("登录与安全");

    fireEvent.click(screen.getByRole("button", { name: /修改密码/ }));
    fireEvent.change(screen.getByLabelText("当前密码"), { target: { value: "current-pass-123" } });
    fireEvent.change(screen.getByLabelText("新密码"), { target: { value: "rotated-pass-456" } });
    fireEvent.change(screen.getByLabelText("确认新密码"), { target: { value: "rotated-pass-456" } });
    fireEvent.click(screen.getByRole("button", { name: "更新密码" }));

    expect(await screen.findByText("密码已更新")).toBeInTheDocument();
    expect(apiStub.calls).toContain("/api/auth/password");
    expect(JSON.parse(String(apiStub.initOf("/api/auth/password").body))).toEqual({
      oldPassword: "current-pass-123",
      newPassword: "rotated-pass-456",
    });
    await waitFor(() => expect(screen.queryByLabelText("当前密码")).toBeNull());
  });

  it("密码状态卡：新密码过短给出字段错误且不调用接口", async () => {
    mocks.useMe.mockReturnValue(meWith({ workMailbox: null, passwordUpdatedAt: "2026-12-20T08:30:00.000Z" }));
    mocks.useCapabilities.mockReturnValue(capabilitiesNone());
    const apiStub = mountApi((url) => {
      if (url === "/api/auth/me") return json(makeMe());
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    renderPage(<AccountSecurityPage />, { route: "/account/security" });
    await screen.findByText("登录与安全");

    fireEvent.click(screen.getByRole("button", { name: /修改密码/ }));
    fireEvent.change(screen.getByLabelText("当前密码"), { target: { value: "current-pass-123" } });
    fireEvent.change(screen.getByLabelText("新密码"), { target: { value: "short" } });
    fireEvent.change(screen.getByLabelText("确认新密码"), { target: { value: "short" } });
    fireEvent.click(screen.getByRole("button", { name: "更新密码" }));

    expect(await screen.findByText(/新密码至少 10 位/)).toBeInTheDocument();
    expect(apiStub.calls.includes("/api/auth/password")).toBe(false);
  });
});
