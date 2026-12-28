// FDE2E Hive web —— 命令面板单测（共享复制件收编 + 导航同源）
//
// 「复制当前身份」不再各写一份剪贴板 try/catch，统一走 `copy-button::copyToClipboard`；
// 本用例锁定：动作写入完整用户名，且执行后关闭面板（记 run() 的既有语义）。
//
// 导航同源（hive-app-integrations）：面板的路由组与侧栏共用 `visibleNavGroups`，应用组
// 同样按 `useCapabilities().can` 过滤——导航里看不到的页面不得出现在面板里。
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";

import { CommandPalette } from "@/components/blocks/command-palette";
import type { Capability } from "@/lib/api";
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

/** /me 桩：能力集决定应用组可见性（`can` 的唯一数据源）。 */
function stubMe(capabilities: Capability[] = []): void {
  mountApi((url) => {
    if (url.startsWith("/api/auth/me")) return json({ ...makeMe(), capabilities });
    throw new Error(`unexpected request: ${url}`);
  });
}

function renderPalette() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={["/"]}>
        <ScopeProvider isAdmin={false}>
          <CommandPalette account={makeMe().account} />
        </ScopeProvider>
      </MemoryRouter>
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

  it("导航同源：有 bugtracker:read 时列出「应用 / 错误监控」，未授权项与整组都不出现", async () => {
    stubMe([{ capability: "bugtracker:read", source: "manual", expiresAt: null }]);
    renderPalette();

    fireEvent.click(screen.getByRole("button", { name: "打开命令面板" }));
    const dialog = await screen.findByRole("dialog");

    expect(await within(dialog).findByText("应用")).toBeInTheDocument();
    expect(within(dialog).getByText("错误监控")).toBeInTheDocument();
    expect(within(dialog).queryByText("技能库")).not.toBeInTheDocument();
  });

  it("导航同源：无能力时接入/应用/业务整组隐藏，只保留总览与账户", async () => {
    stubMe();
    renderPalette();

    fireEvent.click(screen.getByRole("button", { name: "打开命令面板" }));
    const dialog = await screen.findByRole("dialog");

    expect(within(dialog).getAllByText("总览").length).toBeGreaterThan(0);
    expect(within(dialog).getAllByText("账户").length).toBeGreaterThan(0);
    expect(within(dialog).queryByText("接入")).not.toBeInTheDocument();
    expect(within(dialog).queryByText("应用")).not.toBeInTheDocument();
    expect(within(dialog).queryByText("错误监控")).not.toBeInTheDocument();
    expect(within(dialog).queryByText("Dive 远程配置")).not.toBeInTheDocument();
  });

  it("导航同源：授予 tunnels:read 后出现接入组与隧道条目", async () => {
    stubMe([{ capability: "tunnels:read", source: "manual", expiresAt: null }]);
    renderPalette();

    fireEvent.click(screen.getByRole("button", { name: "打开命令面板" }));
    const dialog = await screen.findByRole("dialog");

    expect(await within(dialog).findByText("接入")).toBeInTheDocument();
    expect(within(dialog).getByText("隧道")).toBeInTheDocument();
    expect(within(dialog).queryByText("应用")).not.toBeInTheDocument();
  });
});
