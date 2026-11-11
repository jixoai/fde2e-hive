// FDE2E Hive web —— 管理组 · 能力分配页单测（未选空态/清单渲染/回收确认/加载失败禁保存）
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";

import { AdminCapabilitiesPage } from "@/routes/admin/capabilities-page";
import type { AccountsPage, CapabilityAdminResponse } from "@/lib/api";

const ACCOUNTS: AccountsPage = {
  total: 1,
  page: 1,
  pageSize: 20,
  items: [
    {
      id: "u1",
      username: "alice",
      displayName: "Alice",
      email: "alice@users.hive.internal",
      role: null,
      banned: false,
      kind: "personal",
      parentAccountId: null,
      createdVia: "internal",
      mustChangePassword: false,
      initialPasswordExpiresAt: null,
      createdAt: "2026-11-01T08:00:00.000Z",
      banReason: null,
      banExpires: null,
      capabilities: [],
    },
  ],
};

const CAPS: CapabilityAdminResponse = {
  items: [
    { capability: "chat.basic", source: "manual", expiresAt: null },
    { capability: "files.read", source: "invite", expiresAt: "2026-01-01T00:00:00.000Z" },
  ],
  effective: [
    { capability: "chat.basic", source: "manual", expiresAt: null },
    { capability: "files.read", source: "invite", expiresAt: "2026-01-01T00:00:00.000Z" },
  ],
  parentAccountId: null,
  inheritedFromParent: false,
};

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const fetchMock = vi.fn<typeof fetch>();

function renderPage(entry = "/capabilities") {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[entry]}>
        <AdminCapabilitiesPage />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

function calledUrls(): string[] {
  return fetchMock.mock.calls.map((call) => String(call[0]));
}

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
});

describe("AdminCapabilitiesPage", () => {
  it("未选账户：能力清单显示「先选择一个账户」空态", async () => {
    fetchMock.mockImplementation((input) => {
      const url = String(input);
      if (url.startsWith("/api/admin/accounts?")) return Promise.resolve(json(ACCOUNTS));
      return Promise.resolve(json(CAPS));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    expect(await screen.findByText("先选择一个账户")).toBeInTheDocument();
    // 未选账户时不请求能力端点
    expect(calledUrls().some((url) => url.includes("/capabilities"))).toBe(false);
  });

  it("已选账户：渲染能力清单与生效能力", async () => {
    fetchMock.mockImplementation((input) => {
      const url = String(input);
      if (url.includes("/capabilities")) return Promise.resolve(json(CAPS));
      return Promise.resolve(json(ACCOUNTS));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage("/capabilities?accountId=u1");

    expect((await screen.findAllByText("chat.basic")).length).toBeGreaterThan(0);
    expect(screen.getByText("当前生效能力")).toBeInTheDocument();
    expect(screen.getByText("正在管理：")).toBeInTheDocument();
    /* 能力清单：list 下逐项 listitem（2 项直接能力） */
    const list = screen.getByRole("list");
    expect(within(list).getAllByRole("listitem")).toHaveLength(2);
    /* 状态语义：已授予 success / 已过期 warning（capability 映射，不自写颜色）。 */
    expect(within(list).getByText("已授予")).toHaveAttribute("data-tone", "success");
    expect(within(list).getByText("已过期")).toHaveAttribute("data-tone", "warning");
    /* 有效期走共享时间格式（分钟精度，本地时区，不直出 ISO/Invalid Date）。 */
    expect(
      within(list).getByText(/来源：邀请码 · 有效至 \d{4}-\d{2}-\d{2} \d{2}:\d{2}$/),
    ).toBeInTheDocument();
  });

  it("回收能力：可逆确认（无需键入）→ DELETE", async () => {
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      if (url.includes("/capabilities/") && (init as RequestInit | undefined)?.method === "DELETE") {
        return Promise.resolve(json({ ok: true }));
      }
      if (url.includes("/capabilities")) return Promise.resolve(json(CAPS));
      return Promise.resolve(json(ACCOUNTS));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage("/capabilities?accountId=u1");

    fireEvent.click(await screen.findByRole("button", { name: "回收 chat.basic" }));
    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText("回收能力？")).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "回收能力" }));

    await waitFor(() => {
      expect(
        calledUrls().some((url) => url.includes("/api/admin/accounts/u1/capabilities/chat.basic")),
      ).toBe(true);
    });
  });

  it("能力清单加载失败：禁用整套保存（防误清空）", async () => {
    fetchMock.mockImplementation((input) => {
      const url = String(input);
      if (url.includes("/capabilities")) {
        return Promise.resolve(json({ code: "E_INTERNAL", message: "服务异常" }, 500));
      }
      return Promise.resolve(json(ACCOUNTS));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage("/capabilities?accountId=u1");

    expect((await screen.findAllByText("能力清单暂时无法加载")).length).toBeGreaterThan(0);
    const saveButton = screen.getByRole("button", { name: /保存（\d+ 项）/ });
    expect((saveButton as HTMLButtonElement).disabled).toBe(true);
  });
});
