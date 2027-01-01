// FDE2E Hive web —— 账户菜单单测（退出登录确认门 + 按入口菜单项）
import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";

const hooks = vi.hoisted(() => ({
  logout: vi.fn(),
}));
const externalNav = vi.hoisted(() => ({ replace: vi.fn(), assign: vi.fn() }));
const capability = vi.hoisted(() => ({
  can: vi.fn<(need: string) => boolean>(() => false),
}));
vi.mock("@/lib/hooks", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/hooks")>();
  return {
    ...actual,
    useLogout: () => ({ isPending: false, mutateAsync: hooks.logout }),
  };
});
vi.mock("@/lib/external-nav", () => ({
  replaceExternal: externalNav.replace,
  assignExternal: externalNav.assign,
}));
vi.mock("@/lib/capability-gate", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/capability-gate")>();
  return {
    ...actual,
    useCapabilities: () => ({ capabilities: [], can: capability.can, isLoading: false }),
  };
});

import { MemoryRouter, Route, Routes } from "react-router";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render } from "@testing-library/react";

import { AccountMenu } from "@/components/blocks/account-menu";
import { accountsLoginUrl, currentAbsoluteUrl } from "@/lib/entry";
import { getActiveUrlToken, setActiveUrlToken } from "@/lib/url-token";
import { EntryProvider } from "@/lib/entry-context";
import { makeMe, renderPage } from "@/test/list-harness";

const account = makeMe({ realm: "internal" }).account;

afterEach(() => {
  hooks.logout.mockReset();
  externalNav.replace.mockReset();
  externalNav.assign.mockReset();
  capability.can.mockReset();
  capability.can.mockReturnValue(false);
});

function renderMenu(
  entry: "hive" | "accounts",
  isAdmin = false,
  menuAccount = account,
) {
  return renderPage(
    <EntryProvider entry={entry}>
      <AccountMenu account={menuAccount} isAdmin={isAdmin} />
    </EntryProvider>,
    { route: entry === "accounts" ? "/account" : "/users" },
  );
}

function openMenu() {
  fireEvent.pointerDown(screen.getByRole("button", { name: "账户菜单" }), {
    button: 0,
    ctrlKey: false,
  });
  fireEvent.click(screen.getByRole("button", { name: "账户菜单" }));
}

describe("AccountMenu", () => {
  it("accounts 入口 external 账号：菜单含账号信息与关联的应用，不含管理入口与「Hive 管理端」", async () => {
    renderMenu("accounts", false, makeMe({ realm: "external" }).account);
    openMenu();
    const menu = await screen.findByRole("menu");
    expect(within(menu).getByText("账号信息")).toBeInTheDocument();
    expect(within(menu).getByText("关联的应用")).toBeInTheDocument();
    expect(within(menu).queryByText(/员工|账户管理|审计日志|Hive 管理端/)).toBeNull();
  });

  it("accounts 入口：菜单含「切换账号」→ /switch-account 与「添加账号」→ /login", async () => {
    renderMenu("accounts", false);
    openMenu();
    const menu = await screen.findByRole("menu");
    expect(within(menu).getByRole("menuitem", { name: /切换账号/ })).toHaveAttribute(
      "href",
      "/switch-account",
    );
    // 添加账号走 navigate（带 state.addAccount 以便已登录用户也能看到登录表单并挂载新账户）
    expect(within(menu).getByRole("menuitem", { name: /添加账号/ })).toBeInTheDocument();
  });

  it("hive 入口：菜单含「切换账号」→ accounts 登录页带当前 hive URL 的 redirectTo", async () => {
    renderMenu("hive", true);
    openMenu();
    const menu = await screen.findByRole("menu");
    fireEvent.click(within(menu).getByRole("menuitem", { name: /切换账号/ }));
    expect(externalNav.assign).toHaveBeenCalledTimes(1);
    expect(externalNav.assign).toHaveBeenCalledWith(
      accountsLoginUrl(currentAbsoluteUrl({ pathname: "/users", search: "", hash: "" })),
    );
  });

  it("accounts 入口 internal 非 admin：出现「Hive 管理端」入口（同源一跳 /?redirectTo=<hive>）", async () => {
    renderMenu("accounts", false, makeMe({ realm: "internal", role: "user" }).account);
    openMenu();
    const menu = await screen.findByRole("menu");
    const link = within(menu).getByRole("menuitem", { name: /Hive 管理端/ });
    expect(link.getAttribute("href")).toBe(
      `/?redirectTo=${encodeURIComponent("https://hive.fde2e.com/")}`,
    );
    expect(within(menu).queryByText(/员工|审计日志/)).toBeNull();
  });

  it("accounts 入口 realm 缺省（未知/旧数据）：保守不显示「Hive 管理端」", async () => {
    renderMenu("accounts", false, makeMe().account);
    openMenu();
    const menu = await screen.findByRole("menu");
    expect(within(menu).queryByText(/Hive 管理端/)).toBeNull();
  });

  it("accounts 入口 internal admin：菜单含「Hive 管理端」同源一跳链接（/?redirectTo=<hive>）", async () => {
    renderMenu("accounts", true);
    openMenu();
    const menu = await screen.findByRole("menu");
    const link = within(menu).getByRole("menuitem", { name: /Hive 管理端/ });
    expect(link.getAttribute("href")).toBe(
      `/?redirectTo=${encodeURIComponent("https://hive.fde2e.com/")}`,
    );
    // 管理端动作项仍不在 accounts 菜单里。
    expect(within(menu).queryByText(/员工|审计日志/)).toBeNull();
  });

  it("hive 入口 admin：菜单含员工列表与审计日志、我的 WebRTC，不含「Hive 管理端」", async () => {
    renderMenu("hive", true);
    openMenu();
    const menu = await screen.findByRole("menu");
    expect(within(menu).getByText("员工列表")).toBeInTheDocument();
    expect(within(menu).getByText("审计日志")).toBeInTheDocument();
    expect(within(menu).getByText("我的 WebRTC")).toBeInTheDocument();
    expect(within(menu).queryByText("Hive 管理端")).toBeNull();
  });

  it("hive 入口非 admin 无 webrtc:read：不显示「我的 WebRTC」「审计日志」「员工列表」，只留身份区、切换账号与退出登录", async () => {
    renderMenu("hive", false);
    openMenu();
    const menu = await screen.findByRole("menu");
    expect(within(menu).queryByText("我的 WebRTC")).toBeNull();
    expect(within(menu).queryByText("审计日志")).toBeNull();
    expect(within(menu).queryByText("员工列表")).toBeNull();
    expect(within(menu).getByText("退出登录")).toBeInTheDocument();
    expect(within(menu).getByRole("menuitem", { name: /切换账号/ })).toBeInTheDocument();
  });

  it("hive 入口非 admin 持 webrtc:read：显示「我的 WebRTC」，仍不显示审计日志/员工列表", async () => {
    capability.can.mockImplementation((need) => need === "webrtc:read");
    renderMenu("hive", false);
    openMenu();
    const menu = await screen.findByRole("menu");
    expect(within(menu).getByText("我的 WebRTC")).toBeInTheDocument();
    expect(within(menu).queryByText("审计日志")).toBeNull();
    expect(within(menu).queryByText("员工列表")).toBeNull();
  });

  it("hive 入口 admin 即使无能力也保留「我的 WebRTC」（admin 直通）", async () => {
    renderMenu("hive", true);
    openMenu();
    const menu = await screen.findByRole("menu");
    expect(within(menu).getByText("我的 WebRTC")).toBeInTheDocument();
    expect(capability.can).not.toHaveBeenCalled();
  });

  it("退出登录先确认：取消不调用 logout；hive 确认后整页回本地 /login（保留新 Hive 登录页入口）", async () => {
    hooks.logout.mockResolvedValue(undefined);
    renderMenu("hive", true);
    openMenu();
    const menu = await screen.findByRole("menu");
    fireEvent.click(within(menu).getByText("退出登录"));
    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText("退出登录？")).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "取消" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    expect(hooks.logout).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole("button", { name: "账户菜单" }));
    fireEvent.click(within(await screen.findByRole("menu")).getByText("退出登录"));
    const confirm = await screen.findByRole("alertdialog");
    fireEvent.click(within(confirm).getByRole("button", { name: "退出登录" }));
    await waitFor(() => expect(hooks.logout).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(externalNav.replace).toHaveBeenCalledWith("/login"));
    expect(externalNav.replace).not.toHaveBeenCalledWith(
      expect.stringContaining("account.fde2e.com"),
    );
  });

  it("有头像时顶栏与菜单身份区渲染 64 档头像图，无头像不渲染 img", async () => {
    const withAvatar = makeMe({ avatarUrl: "/api/avatars/u-self" }).account;
    const { unmount } = renderPage(
      <EntryProvider entry="accounts">
        <AccountMenu account={withAvatar} isAdmin={false} />
      </EntryProvider>,
      { route: "/account" },
    );
    const triggerImg = document.querySelector('[data-slot="avatar"] img[data-slot="avatar-image"]');
    expect(triggerImg?.getAttribute("src")).toBe("/api/avatars/u-self/64");
    openMenu();
    await screen.findByRole("menu");
    const images = Array.from(
      document.querySelectorAll('img[data-slot="avatar-image"]'),
    ).map((img) => img.getAttribute("src"));
    expect(images.filter((src) => src === "/api/avatars/u-self/64").length).toBeGreaterThanOrEqual(2);
    unmount();

    renderPage(
      <EntryProvider entry="accounts">
        <AccountMenu account={account} isAdmin={false} />
      </EntryProvider>,
      { route: "/account" },
    );
    expect(document.querySelector('img[data-slot="avatar-image"]')).toBeNull();
  });

  it("有 avatarUpdatedAt 时头像 URL 带 ?v= 版本参数（替换后即时穿透缓存）", async () => {
    const versioned = makeMe({
      avatarUrl: "/api/avatars/u-self",
      avatarUpdatedAt: "2026-12-31T10:00:00.000Z",
    }).account;
    renderPage(
      <EntryProvider entry="accounts">
        <AccountMenu account={versioned} isAdmin={false} />
      </EntryProvider>,
      { route: "/account" },
    );
    const triggerImg = document.querySelector('[data-slot="avatar"] img[data-slot="avatar-image"]');
    expect(triggerImg?.getAttribute("src")).toBe(
      "/api/avatars/u-self/64?v=2026-12-31T10%3A00%3A00.000Z",
    );
  });

  it("accounts 入口退出登录：回本地 /login，不跨域", async () => {
    hooks.logout.mockResolvedValue(undefined);
    const qc = new QueryClient({
      defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
    });
    render(
      <QueryClientProvider client={qc}>
        <EntryProvider entry="accounts">
          <MemoryRouter initialEntries={["/account"]}>
            <Routes>
              <Route path="/account" element={<AccountMenu account={account} isAdmin />} />
              <Route path="/login" element={<div>login-stub</div>} />
            </Routes>
          </MemoryRouter>
        </EntryProvider>
      </QueryClientProvider>,
    );
    openMenu();
    fireEvent.click(within(await screen.findByRole("menu")).getByText("退出登录"));
    const confirm = await screen.findByRole("alertdialog");
    fireEvent.click(within(confirm).getByRole("button", { name: "退出登录" }));
    await waitFor(() => expect(hooks.logout).toHaveBeenCalledTimes(1));
    expect(await screen.findByText("login-stub")).toBeInTheDocument();
    expect(externalNav.replace).not.toHaveBeenCalled();
  });

  it("令牌登录模式退出：只清本标签内存令牌并整页回 /login，不调用服务端 logout；确认文案说明不影响其它标签页", async () => {
    setActiveUrlToken("tok-tab");
    renderPage(
      <QueryClientProvider client={new QueryClient()}>
        <EntryProvider entry="hive">
          <AccountMenu account={account} isAdmin={false} tokenLogin />
        </EntryProvider>
      </QueryClientProvider>,
      { route: "/users" },
    );
    openMenu();
    const menu = await screen.findByRole("menu");
    expect(within(menu).queryByRole("menuitem", { name: /切换账号/ })).toBeNull();
    fireEvent.click(within(menu).getByText("退出登录"));
    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText(/不影响其它标签页/)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "退出登录" }));
    await waitFor(() => expect(externalNav.assign).toHaveBeenCalledWith("/login"));
    expect(getActiveUrlToken()).toBeNull();
    expect(hooks.logout).not.toHaveBeenCalled();
  });
});
