// FDE2E Hive web —— 命令面板复制动作单测（共享复制件收编）
//
// 「复制当前身份」不再各写一份剪贴板 try/catch，统一走 `copy-button::copyToClipboard`；
// 本用例锁定：动作写入完整用户名，且执行后关闭面板（记 run() 的既有语义）。
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";

import { CommandPalette } from "@/components/blocks/command-palette";
import { ScopeProvider } from "@/lib/scope";
import { makeMe } from "@/test/list-harness";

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
  window.localStorage.clear();
});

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
    renderPalette();

    fireEvent.click(screen.getByRole("button", { name: "打开命令面板" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByText("复制当前身份"));

    await waitFor(() => expect(writeText).toHaveBeenCalledWith("alice"));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });
});
