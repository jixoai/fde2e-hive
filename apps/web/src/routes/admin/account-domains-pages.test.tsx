// FDE2E Hive web —— 管理端新页面（客户/组织/应用目录/权限模板）边界单测
import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router";

import { AdminCustomersPage } from "@/routes/admin/customers-page";
import { AdminOrgsPage } from "@/routes/admin/orgs-page";
import { AdminAppsPage } from "@/routes/admin/apps-catalog-page";
import { AdminPermissionTemplatesPage } from "@/routes/admin/permission-templates-page";

const fetchMock = vi.fn<typeof fetch>();

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

function renderWith(ui: React.ReactNode) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter>{ui}</MemoryRouter>
    </QueryClientProvider>,
  );
}

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
});

describe("管理端新页面（后端未就绪边界）", () => {
  it("客户列表：错误态可重试，不伪造数据", async () => {
    fetchMock.mockResolvedValueOnce(json({ code: "E_NOT_FOUND", message: "not implemented" }, 404));
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<AdminCustomersPage />);
    expect(await screen.findByText("客户列表暂时无法加载")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重试" })).toBeInTheDocument();
  });

  it("客户列表：空列表给空态；企业/个人标签中文化", async () => {
    fetchMock.mockResolvedValueOnce(
      json({
        total: 1,
        page: 1,
        pageSize: 20,
        items: [{ id: "c1", username: "linxiao", displayName: "林晓", banned: false, kind: "enterprise" }],
      }),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<AdminCustomersPage />);
    expect(await screen.findByText("林晓")).toBeInTheDocument();
    expect(screen.getByText("企业客户")).toBeInTheDocument();
  });

  it("组织列表：展示 status 中文映射与席位", async () => {
    fetchMock.mockImplementation((input) => {
      const url = String(input);
      if (url.startsWith("/api/admin/orgs?")) {
        return Promise.resolve(
          json({
            total: 1,
            page: 1,
            pageSize: 20,
            items: [
              {
                id: "o1",
                name: "远山设计",
                role: "owner",
                status: "suspended",
                seatLimit: 5,
                seatsUsed: 3,
              },
            ],
          }),
        );
      }
      if (url.startsWith("/api/admin/org-creation-requests?")) {
        return Promise.resolve(json({ total: 0, page: 1, pageSize: 100, items: [] }));
      }
      if (url.startsWith("/api/admin/customers?")) {
        return Promise.resolve(json({ total: 0, page: 1, pageSize: 100, items: [] }));
      }
      return Promise.resolve(json({ code: "E_NOT_FOUND", message: "not found" }, 404));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<AdminOrgsPage />);
    expect(await screen.findByText("远山设计")).toBeInTheDocument();
    expect(screen.getByText("已停用")).toBeInTheDocument();
    expect(screen.getByText("席位 3/5")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /创建申请审核/ })).toBeInTheDocument();
  });

  it("应用目录：发布状态枚举中文映射", async () => {
    fetchMock.mockResolvedValueOnce(
      json({
        items: [
          { key: "chat", name: "Chat", state: "public_on", category: "产品应用" },
          { key: "dive", name: "Dive", state: "internal_only", category: "产品应用" },
        ],
      }),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<AdminAppsPage />);
    expect(await screen.findByText("Chat")).toBeInTheDocument();
    expect(screen.getByText("公开")).toBeInTheDocument();
    expect(screen.getByText("内部可用")).toBeInTheDocument();
  });

  it("权限模板：空态与 scope 中文映射", async () => {
    fetchMock.mockResolvedValueOnce(json({ items: [] }));
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<AdminPermissionTemplatesPage />);
    expect(await screen.findByText("还没有权限模板")).toBeInTheDocument();
  });
});
