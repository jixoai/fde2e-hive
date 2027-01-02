// FDE2E Hive web —— 命令面板单测（共享复制件收编 + 导航同源 + 入口分流）
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";

import { CommandPalette } from "@/components/blocks/command-palette";
import type { Capability } from "@/lib/api";
import { EntryProvider } from "@/lib/entry-context";
import { ScopeProvider } from "@/lib/scope";
import { json, makeMe, mountApi } from "@/test/list-harness";

const writeText = vi.fn<(text: string) => Promise<void>>();

beforeEach(() => {
  writeText.mockReset();
  writeText.mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", {
    configurable: true,
    value: { writeText },
  });
});

afterEach(() => {
  writeText.mockReset();
  vi.unstubAllGlobals();
  window.localStorage.clear();
});

function stubMe(capabilities: Capability[] = []): void {
  mountApi((url) => {
    if (url.startsWith("/api/auth/me")) return json({ ...makeMe(), capabilities });
    throw new Error(`unexpected request: ${url}`);
  });
}

function renderPalette(entry: "hive" | "accounts" = "hive", isAdmin = false) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <EntryProvider entry={entry}>
        <MemoryRouter initialEntries={["/"]}>
          <ScopeProvider isAdmin={entry === "hive" && isAdmin}>
            <CommandPalette account={makeMe().account} />
          </ScopeProvider>
        </MemoryRouter>
      </EntryProvider>
    </QueryClientProvider>,
  );
}

describe("CommandPalette", () => {
  it("复制当前身份：用户名写入剪贴板并关闭面板", async () => {
    stubMe();
    renderPalette();

    fireEvent.click(screen.getByRole("button", { name: "打开命令面板" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByText("复制当前身份"));

    await waitFor(() => expect(writeText).toHaveBeenCalledWith("alice"));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("hive 入口非 admin：无任何管理导航项与不可达动作", async () => {
    stubMe([{ capability: "bugtracker:read", source: "manual", expiresAt: null }]);
    renderPalette("hive", false);

    fireEvent.click(screen.getByRole("button", { name: "打开命令面板" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).queryByText("员工列表")).toBeNull();
    expect(within(dialog).queryByText("错误监控")).toBeNull();
    expect(within(dialog).queryByText("权限模板")).toBeNull();
    expect(within(dialog).queryByText("创建隧道")).toBeNull();
    expect(within(dialog).queryByText("领取 TURN 凭证")).toBeNull();
  });

  it("hive 入口非 admin 持 tunnels:read：命令面板同源出现「应用」组隧道项与创建隧道动作", async () => {
    stubMe([{ capability: "tunnels:read", source: "manual", expiresAt: null }]);
    renderPalette("hive", false);

    fireEvent.click(screen.getByRole("button", { name: "打开命令面板" }));
    const dialog = await screen.findByRole("dialog");
    expect(await within(dialog).findByText("应用")).toBeInTheDocument();
    expect(within(dialog).getAllByText("隧道").length).toBeGreaterThan(0);
    expect(within(dialog).queryByText("域名管理")).toBeNull();
    expect(within(dialog).queryByText("员工列表")).toBeNull();
    expect(within(dialog).getByText("创建隧道")).toBeInTheDocument();
    expect(within(dialog).queryByText("领取 TURN 凭证")).toBeNull();
  });

  it("hive 入口 admin：出现员工管理分组与员工列表/应用目录", async () => {
    stubMe();
    renderPalette("hive", true);

    fireEvent.click(screen.getByRole("button", { name: "打开命令面板" }));
    const dialog = await screen.findByRole("dialog");
    expect(await within(dialog).findByText("员工管理")).toBeInTheDocument();
    expect(within(dialog).getByText("员工列表")).toBeInTheDocument();
    expect(within(dialog).getAllByText("权限模板").length).toBeGreaterThan(0);
  });

  it("accounts 入口：扁平导航项与账号信息动作，不出现管理分组", async () => {
    stubMe();
    renderPalette("accounts");

    fireEvent.click(screen.getByRole("button", { name: "打开命令面板" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getAllByText("我的应用").length).toBeGreaterThan(0);
    expect(within(dialog).getAllByText("账号信息").length).toBeGreaterThan(0);
    expect(within(dialog).queryByText("员工管理")).toBeNull();
    expect(within(dialog).queryByText("权限模板")).toBeNull();
  });

  it("hive admin：应用组命令项渲染标准应用图标（AppIcon）而非 lucide", async () => {
    stubMe();
    renderPalette("hive", true);

    fireEvent.click(screen.getByRole("button", { name: "打开命令面板" }));
    const dialog = await screen.findByRole("dialog");
    /* 应用组带 appKey 的条目：Chat 应用 / 错误监控 / 交易 / Token API → [data-slot=app-icon]。 */
    const chatItem = within(dialog).getByText("Chat 应用").closest('[data-slot="command-item"]') ?? within(dialog).getByText("Chat 应用").closest("div");
    expect(chatItem).not.toBeNull();
    const appIcons = dialog.querySelectorAll('[data-slot="app-icon"]');
    expect(appIcons.length).toBeGreaterThan(0);
    for (const icon of Array.from(appIcons)) {
      expect(icon.className).toContain("size-4");
      expect(icon.className).not.toMatch(/\brounded(-[a-z0-9]+)?\b/);
      expect(icon.className).not.toContain("glass-control");
    }
    /* 非应用组条目（员工列表）仍 lucide 图标、不含 app-icon。 */
    const usersRow = within(dialog).getByText("员工列表").parentElement;
    expect(usersRow?.querySelector('[data-slot="app-icon"]')).toBeNull();
    expect(usersRow?.querySelector("svg")).not.toBeNull();
  });

  it("命令面板搜索输入在移动端/触屏具备 44px 触控高度", async () => {
    stubMe();
    renderPalette();

    fireEvent.click(screen.getByRole("button", { name: "打开命令面板" }));
    const dialog = await screen.findByRole("dialog");
    const input = dialog.querySelector('[data-slot="command-input"]');
    expect(input).toBeTruthy();
    expect(input?.className).toContain("max-md:min-h-11");
    expect(input?.className).toContain("pointer-coarse:min-h-11");
    expect(input?.className).toContain("max-md:h-full");
    expect(input?.className).toContain("pointer-coarse:h-full");
  });
});
