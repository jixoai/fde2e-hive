// FDE2E Hive web —— 管理组 · 邀请码页单测（列表渲染/吊销确认/创建一次性呈现/空态/错误）
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";

import { AdminInvitesPage } from "@/routes/admin/invites-page";
import type { Invite, InvitesPage } from "@/lib/api";

function invite(over: Partial<Invite>): Invite {
  return {
    id: over.id ?? "i1",
    code: over.code ?? "HIVE-ABCD-1234",
    createdBy: "u-admin",
    note: over.note ?? null,
    maxUses: over.maxUses ?? 1,
    usedCount: over.usedCount ?? 0,
    grants: over.grants ?? [],
    expiresAt: over.expiresAt ?? null,
    revokedAt: over.revokedAt ?? null,
    createdAt: over.createdAt ?? "2026-11-01T08:00:00.000Z",
    status: over.status ?? "active",
    ...over,
  };
}

const PAGE: InvitesPage = {
  total: 2,
  page: 1,
  pageSize: 20,
  items: [
    invite({ id: "i1", code: "HIVE-AAAA-0001" }),
    invite({ id: "i2", code: "HIVE-BBBB-0002", status: "revoked", revokedAt: "2026-11-02T00:00:00.000Z" }),
  ],
};

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const fetchMock = vi.fn<typeof fetch>();

function renderPage() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={["/invites"]}>
        <AdminInvitesPage />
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

describe("AdminInvitesPage", () => {
  it("列表渲染：邀请码与四态状态徽章", async () => {
    fetchMock.mockResolvedValue(json(PAGE));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    /* 邀请码默认打码（首尾段可见）；复制按钮读屏名不带完整码（不能从 aria-label 漏出打码值） */
    expect(await screen.findByText("HIVE-••••-0001")).toBeInTheDocument();
    expect(screen.getByText("HIVE-••••-0002")).toBeInTheDocument();
    const copyButtons = screen.getAllByRole("button", { name: "复制邀请码" });
    expect(copyButtons).toHaveLength(2);
    expect(
      copyButtons.every((button) => button.getAttribute("aria-label") === "复制邀请码"),
    ).toBe(true);
    expect(screen.getByText("有效")).toBeInTheDocument();
    expect(screen.getByText("已吊销")).toBeInTheDocument();
  });

  it("吊销邀请码：可逆确认（无需键入）→ POST /revoke", async () => {
    fetchMock.mockImplementation((input) => {
      const url = String(input);
      if (url.includes("/revoke")) return Promise.resolve(json({ ok: true, invite: invite({}) }));
      return Promise.resolve(json(PAGE));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    const triggers = await screen.findAllByRole("button", { name: /更多操作/ });
    fireEvent.pointerDown(triggers[0], { button: 0, ctrlKey: false });
    fireEvent.click(triggers[0]);
    fireEvent.click(await screen.findByRole("menuitem", { name: "吊销邀请码" }));

    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText("吊销邀请码？")).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "吊销邀请码" }));

    await waitFor(() => {
      expect(calledUrls().some((url) => url.includes("/api/admin/invites/i1/revoke"))).toBe(true);
    });
  });

  it("创建邀请码：成功后一次性呈现邀请码 + 安全送达提示", async () => {
    const code = "HIVE-NEWW-9999";
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      if (url === "/api/admin/invites" && (init as RequestInit | undefined)?.method === "POST") {
        return Promise.resolve(json({ invite: invite({ id: "i3", code }) }));
      }
      return Promise.resolve(json(PAGE));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    await screen.findByText("HIVE-••••-0001");
    fireEvent.click(screen.getByRole("button", { name: /创建邀请码/ }));

    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "创建邀请码" }));

    expect(await screen.findByText("邀请码已创建")).toBeInTheDocument();
    expect(screen.getByDisplayValue(code)).toBeInTheDocument();
    expect(screen.getByText("请安全送达")).toBeInTheDocument();
  });

  it("空态：含直达主操作「创建邀请码」", async () => {
    fetchMock.mockResolvedValue(json({ total: 0, page: 1, pageSize: 20, items: [] }));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    expect(await screen.findByText("还没有邀请码")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: /创建邀请码/ }).length).toBeGreaterThan(0);
    /* 空表不渲染分页控件 */
    expect(screen.queryByRole("button", { name: "下一页" })).not.toBeInTheDocument();
    expect(screen.queryByText(/第 \d+ \/ \d+ 页/)).not.toBeInTheDocument();
  });

  it("错误态：可重试", async () => {
    fetchMock.mockResolvedValue(json({ code: "E_INTERNAL", message: "服务异常" }, 500));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    expect(await screen.findByText("邀请码列表暂时无法加载")).toBeInTheDocument();
    const before = fetchMock.mock.calls.length;
    fireEvent.click(screen.getByRole("button", { name: "重试" }));
    await waitFor(() => expect(fetchMock.mock.calls.length).toBeGreaterThan(before));
  });
});
