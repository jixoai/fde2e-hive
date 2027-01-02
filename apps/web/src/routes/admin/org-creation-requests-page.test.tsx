// FDE2E Hive web —— 管理组 · 创建申请审核页单测（URL 状态/服务端分页/status 过滤/深链/拒绝必填/文案）
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter, useLocation } from "react-router";

import { AdminOrgCreationRequestsPage } from "@/routes/admin/org-creation-requests-page";
import type { OrgCreationRequest } from "@/lib/api";
import { PageChromeProvider } from "@/components/blocks/page-chrome";
import { ChromeFooterProbe, ChromeTitleProbe } from "@/test/list-harness";

function request(over: Partial<OrgCreationRequest>): OrgCreationRequest {
  return {
    id: over.id ?? "oreq-1",
    name: over.name ?? "远山设计",
    note: over.note ?? "团队协作使用 Chat",
    status: over.status ?? "pending",
    rejectReason: over.rejectReason ?? null,
    orgId: over.orgId ?? null,
    createdAt: over.createdAt ?? "2026-12-29T09:00:00.000Z",
    reviewedAt: over.reviewedAt ?? null,
    requesterName: over.requesterName ?? "林晓",
    requesterUsername: over.requesterUsername ?? "linxiao",
    requesterEmail: over.requesterEmail ?? null,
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

function renderPage(route = "/org-requests") {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[route]}>
        <PageChromeProvider>
          <ChromeTitleProbe />
          <ChromeFooterProbe />
          <AdminOrgCreationRequestsPage />
          <LocationProbe />
        </PageChromeProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

function LocationProbe() {
  const location = useLocation();
  return <div data-testid="location">{location.pathname + location.search}</div>;
}

function listUrl(url: string): URLSearchParams {
  return new URL(url, "http://localhost").searchParams;
}

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
});

describe("AdminOrgCreationRequestsPage", () => {
  it("待审核列表 → 批准提交默认 seatLimit 5；弹层文案不含架构词", async () => {
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      if (url.includes("/approve") && (init as RequestInit | undefined)?.method === "POST") {
        return Promise.resolve(json({ status: "approved", orgId: "org-1" }));
      }
      if (url.startsWith("/api/admin/org-creation-requests?")) {
        return Promise.resolve(json({ total: 1, page: 1, pageSize: 20, items: [request({})] }));
      }
      return Promise.resolve(json({ code: "E_NOT_FOUND", message: "not found" }, 404));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    expect(await screen.findByText("远山设计")).toBeInTheDocument();
    expect(screen.getByText("待审核")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /批准/ }));
    const dialog = await screen.findByRole("dialog", { name: "批准创建组织申请" });
    const seatInput = within(dialog).getByLabelText("成员席位上限") as HTMLInputElement;
    expect(seatInput.value).toBe("5");
    const dialogText = dialog.textContent ?? "";
    expect(dialogText).toContain("默认席位上限 5");
    expect(dialogText).toContain("申请人成为所有者");
    expect(dialogText).not.toMatch(/同一事务|写入审计|active/);
    fireEvent.click(within(dialog).getByRole("button", { name: "批准并创建组织" }));

    await waitFor(() => {
      const call = fetchMock.mock.calls.find(
        ([url]) => String(url) === "/api/admin/org-creation-requests/oreq-1/approve",
      );
      expect(call).toBeTruthy();
      expect(call?.[1]).toMatchObject({ method: "POST" });
      expect(JSON.parse(String(call?.[1]?.body))).toEqual({ seatLimit: 5 });
    });
  });

  it("拒绝：空原因不提交；填原因后调用 reject 接口；弹层文案无架构词", async () => {
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      if (url.includes("/reject") && (init as RequestInit | undefined)?.method === "POST") {
        return Promise.resolve(json({ status: "rejected" }));
      }
      if (url.startsWith("/api/admin/org-creation-requests?")) {
        return Promise.resolve(json({ total: 1, page: 1, pageSize: 20, items: [request({})] }));
      }
      return Promise.resolve(json({ code: "E_NOT_FOUND", message: "not found" }, 404));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    await screen.findByText("远山设计");
    fireEvent.click(screen.getByRole("button", { name: /拒绝/ }));
    const dialog = await screen.findByRole("dialog", { name: "拒绝创建组织申请" });
    expect(dialog.textContent ?? "").not.toMatch(/同一事务|写入审计|active/);
    const reasonInput = within(dialog).getByLabelText(/拒绝原因/) as HTMLTextAreaElement;
    fireEvent.click(within(dialog).getByRole("button", { name: "拒绝申请" }));
    expect(await within(dialog).findByText("请填写拒绝原因")).toBeInTheDocument();
    expect(
      fetchMock.mock.calls.some(([url]) => String(url).includes("/reject")),
    ).toBe(false);

    fireEvent.change(reasonInput, {
      target: { value: "名称与已有组织过于接近，请更换名称后重新申请。" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "拒绝申请" }));

    await waitFor(() => {
      const call = fetchMock.mock.calls.find(
        ([url]) => String(url) === "/api/admin/org-creation-requests/oreq-1/reject",
      );
      expect(call).toBeTruthy();
      expect(JSON.parse(String(call?.[1]?.body))).toEqual({
        reason: "名称与已有组织过于接近，请更换名称后重新申请。",
      });
    });
  });

  it("已通过（有 orgId）「查看组织」链接指向 /orgs/:id", async () => {
    fetchMock.mockImplementation((input) => {
      const url = String(input);
      if (url.startsWith("/api/admin/org-creation-requests?")) {
        const params = listUrl(url);
        if (params.get("pageSize") === "1") {
          return Promise.resolve(json({ total: 2, page: 1, pageSize: 1, items: [] }));
        }
        return Promise.resolve(
          json({
            total: 2,
            page: 1,
            pageSize: 20,
            items: [
              request({ id: "oreq-a", status: "approved", orgId: "org-ys" }),
              request({ id: "oreq-b", status: "approved", orgId: "org-qh" }),
            ],
          }),
        );
      }
      return Promise.resolve(json({ code: "E_NOT_FOUND", message: "not found" }, 404));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage("/org-requests?tab=approved");

    const labels = await screen.findAllByText("查看组织");
    expect(labels.length).toBe(2);
    expect(labels[0].closest("a")).toHaveAttribute("href", "/orgs/org-ys");
    expect(labels[1].closest("a")).toHaveAttribute("href", "/orgs/org-qh");
  });

  it("URL 状态：tab/search/page/pageSize 写入请求并随操作回写 URL", async () => {
    fetchMock.mockImplementation((input) => {
      const url = String(input);
      if (url.startsWith("/api/admin/org-creation-requests?")) {
        const params = listUrl(url);
        if (params.get("pageSize") === "1") {
          return Promise.resolve(json({ total: 42, page: 1, pageSize: 1, items: [] }));
        }
        return Promise.resolve(json({ total: 42, page: 2, pageSize: 10, items: [request({})] }));
      }
      return Promise.resolve(json({ code: "E_NOT_FOUND", message: "not found" }, 404));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage("/org-requests?tab=rejected&q=%E8%BF%9C%E5%B1%B1&page=2&pageSize=10");

    expect(await screen.findByText("远山设计")).toBeInTheDocument();
    const firstRequest = fetchMock.mock.calls
      .map(([url]) => String(url))
      .find((url) => url.startsWith("/api/admin/org-creation-requests?"));
    expect(firstRequest).toBeTruthy();
    if (firstRequest) {
      const params = listUrl(firstRequest);
      expect(params.get("status")).toBe("rejected");
      expect(params.get("search")).toBe("远山");
      expect(params.get("page")).toBe("2");
      expect(params.get("pageSize")).toBe("10");
    }

    // 切换 tab：URL 更新并重置页码
    fireEvent.click(screen.getByRole("tab", { name: /待审核/ }));
    await waitFor(() => {
      expect(screen.getByTestId("location")).toHaveTextContent("tab=pending");
    });
    await waitFor(() => {
      expect(screen.getByTestId("location")).not.toHaveTextContent("page=2");
    });
    await waitFor(() => {
      const pendingCall = fetchMock.mock.calls
        .map(([url]) => String(url))
        .filter((url) => url.startsWith("/api/admin/org-creation-requests?"))
        .map((url) => listUrl(url))
        .find((params) => params.get("status") === "pending" && params.get("pageSize") !== "1");
      expect(pendingCall).toBeTruthy();
    });

    // 搜索写入 URL（防抖 400ms）
    fireEvent.change(screen.getByLabelText("搜索创建申请"), { target: { value: "新词" } });
    await waitFor(
      () => {
        const params = listUrl(screen.getByTestId("location").textContent ?? "");
        expect(params.get("q")).toBe("新词");
      },
      { timeout: 2500 },
    );
  });

  it("服务端分页：分页控件改页码时请求新 page 并回写 URL", async () => {
    fetchMock.mockImplementation((input) => {
      const url = String(input);
      if (url.startsWith("/api/admin/org-creation-requests?")) {
        const params = listUrl(url);
        if (params.get("pageSize") === "1") {
          return Promise.resolve(json({ total: 42, page: 1, pageSize: 1, items: [] }));
        }
        return Promise.resolve(
          json({ total: 42, page: Number(params.get("page") ?? 1), pageSize: 20, items: [request({})] }),
        );
      }
      return Promise.resolve(json({ code: "E_NOT_FOUND", message: "not found" }, 404));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage("/org-requests?page=1");

    await screen.findByText("远山设计");
    /* 失败条件：若仍把分页放 ListPageLayout footer（list-page-footer）或手写分页 → 断言失败。 */
    const footer = document.querySelector<HTMLElement>('[data-slot="app-footer"]');
    expect(footer).not.toBeNull();
    const pagination = footer?.querySelector<HTMLElement>('[data-slot="pagination-footer"]');
    expect(pagination).not.toBeNull();
    expect(document.querySelector('[data-slot="list-page-footer"]')).toBeNull();
    expect(within(pagination!).getByText("第 1–20 条，共 42 条")).toBeInTheDocument();
    expect(within(pagination!).getByLabelText("每页条数")).toBeInTheDocument();
    expect(within(pagination!).getByLabelText("第 2 页")).toHaveAttribute(
      "href",
      expect.stringContaining("page=2"),
    );
    fireEvent.click(screen.getByRole("button", { name: "下一页" }));

    await waitFor(() => {
      expect(screen.getByTestId("location")).toHaveTextContent("page=2");
    });
    await waitFor(() => {
      const page2 = fetchMock.mock.calls
        .map(([url]) => String(url))
        .find(
          (url) =>
            url.startsWith("/api/admin/org-creation-requests?") &&
            listUrl(url).get("page") === "2" &&
            listUrl(url).get("pageSize") !== "1",
        );
      expect(page2).toBeTruthy();
    });
  });

  it("加载失败 → 可重试错误态；错误态不渲染分页页脚", async () => {
    fetchMock.mockImplementation((input) => {
      const url = String(input);
      if (url.startsWith("/api/admin/org-creation-requests?")) {
        return Promise.resolve(json({ code: "E_INTERNAL", message: "服务异常" }, 500));
      }
      return Promise.resolve(json({ code: "E_NOT_FOUND", message: "not found" }, 404));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    expect(await screen.findByText("创建申请加载失败")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重试" })).toBeInTheDocument();
    expect(document.querySelector('[data-slot="app-footer"]')).toBeNull();
    expect(document.querySelector('[data-slot="pagination-footer"]')).toBeNull();
  });

  it("空态：无申请时给出前往组织列表入口", async () => {
    fetchMock.mockImplementation((input) => {
      const url = String(input);
      if (url.startsWith("/api/admin/org-creation-requests?")) {
        return Promise.resolve(json({ total: 0, page: 1, pageSize: 20, items: [] }));
      }
      return Promise.resolve(json({ code: "E_NOT_FOUND", message: "not found" }, 404));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    expect(await screen.findByText("还没有组织创建申请")).toBeInTheDocument();
    const action = screen.getByText("前往组织列表");
    expect(action.closest("a")).toHaveAttribute("href", "/orgs");
  });
});
