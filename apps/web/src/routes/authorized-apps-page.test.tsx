// FDE2E Hive web —— 账户 · 已授权应用页单测（列表/撤销/空态/错误态）
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";

import { AuthorizedAppsPage } from "@/routes/authorized-apps-page";
import type { OIDCConsent } from "@/lib/api";

function consent(over: Partial<OIDCConsent> = {}): OIDCConsent {
  return {
    clientId: "echo-web",
    clientName: "Echo Web",
    scopes: ["openid", "profile", "email"],
    grantedAt: "2026-12-03T03:38:52.000Z",
    updatedAt: "2026-12-03T03:38:52.000Z",
    ...over,
  };
}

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
      <MemoryRouter initialEntries={["/account/authorized-apps"]}>
        <AuthorizedAppsPage />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
});

describe("AuthorizedAppsPage", () => {
  it("列表渲染：应用名、client_id 与授权范围", async () => {
    fetchMock.mockResolvedValue(json({ items: [consent()] }));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    expect((await screen.findAllByText("Echo Web")).length).toBeGreaterThan(0);
    expect(screen.getAllByText("echo-web").length).toBeGreaterThan(0);
    expect(screen.getAllByText("身份").length).toBeGreaterThan(0);
  });

  it("撤销授权：二次确认 → DELETE /api/oauth/consents/:clientId", async () => {
    fetchMock.mockImplementation((_input, init) => {
      if (init?.method === "DELETE") return Promise.resolve(json({ ok: true }));
      return Promise.resolve(json({ items: [consent()] }));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    const revokeButtons = await screen.findAllByRole("button", { name: "撤销授权" });
    fireEvent.click(revokeButtons[0]);

    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText(/Echo Web/)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "撤销授权" }));

    await waitFor(() => {
      const call = fetchMock.mock.calls.find(([input]) =>
        String(input).includes("/api/oauth/consents/echo-web"),
      );
      expect(call).toBeTruthy();
      expect(call?.[1]?.method).toBe("DELETE");
    });
  });

  it("空态：没有授权记录时解释授权来源", async () => {
    fetchMock.mockResolvedValue(json({ items: [] }));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    expect(await screen.findByText("还没有授权过应用")).toBeInTheDocument();
    expect(screen.getByText(/使用 Hive 登录/)).toBeInTheDocument();
  });

  it("错误态：加载失败可重试", async () => {
    fetchMock.mockResolvedValue(json({ error: "boom" }, 500));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    expect(await screen.findByText("授权列表暂时不可用")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重试" })).toBeInTheDocument();
  });
});
