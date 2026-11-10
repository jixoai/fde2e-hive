// FDE2E Hive web —— 总览「最近活动」单测（读 /api/audit?pageSize=5；有数据/空态）
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";

import { RecentActivity } from "@/components/blocks/recent-activity";

const fetchMock = vi.fn<typeof fetch>();

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function renderRecent() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter>
        <RecentActivity />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
});

describe("RecentActivity", () => {
  it("有数据：渲染最近 5 条事件与审计日志入口", async () => {
    fetchMock.mockImplementation(() =>
      Promise.resolve(
        jsonResponse({
          total: 2,
          items: [
            {
              id: "201",
              type: "domain.apply",
              actor: { id: "user-1", username: "alice" },
              ip: "203.0.113.7",
              meta: { fqdn: "app-alice.site.fde2e.com" },
              createdAt: "2026-11-09T08:30:00.000Z",
            },
            {
              id: "202",
              type: "login.ok",
              actor: { id: "user-1", username: "alice" },
              ip: "203.0.113.7",
              meta: {},
              createdAt: "2026-11-09T08:00:00.000Z",
            },
          ],
        }),
      ),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderRecent();

    await waitFor(() => expect(screen.getByText("申请域名")).toBeInTheDocument());
    expect(screen.getByText("登录成功")).toBeInTheDocument();
    expect(screen.getByText("app-alice.site.fde2e.com")).toBeInTheDocument();
    /* 活动列表：list 下两条 listitem */
    const list = screen.getByRole("list");
    expect(within(list).getAllByRole("listitem")).toHaveLength(2);
    expect(screen.getByText("查看审计日志").closest("a")).toHaveAttribute("href", "/audit");
    const url = String(fetchMock.mock.calls[0]?.[0]);
    expect(url).toContain("/api/audit?");
    expect(url).toContain("pageSize=5");
  });

  it("空态：暂无审计记录，保留引导文案", async () => {
    fetchMock.mockResolvedValue(jsonResponse({ total: 0, items: [] }));
    vi.stubGlobal("fetch", fetchMock);
    renderRecent();

    await waitFor(() => expect(screen.getByText("暂无审计记录")).toBeInTheDocument());
    expect(screen.getByText("关键操作会记录在这里。")).toBeInTheDocument();
  });
});
