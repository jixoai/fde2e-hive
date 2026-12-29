// FDE2E Hive web —— 管理组 · 创建申请审核页单测（待审核列表/批准/拒绝/已通过查看组织/空态/错误）
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";

import { AdminOrgCreationRequestsPage } from "@/routes/admin/org-creation-requests-page";
import type { OrgCreationRequest } from "@/lib/api";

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

function renderPage() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={["/org-requests"]}>
        <AdminOrgCreationRequestsPage />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
});

describe("AdminOrgCreationRequestsPage", () => {
  it("待审核列表 → 批准提交默认 seatLimit 5 到 approve 接口", async () => {
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      if (url.includes("/approve") && (init as RequestInit | undefined)?.method === "POST") {
        return Promise.resolve(json({ status: "approved", orgId: "org-1" }));
      }
      if (url.startsWith("/api/admin/org-creation-requests")) {
        return Promise.resolve(json({ total: 1, page: 1, pageSize: 100, items: [request({})] }));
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

  it("拒绝：空原因不提交；填原因后调用 reject 接口", async () => {
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      if (url.includes("/reject") && (init as RequestInit | undefined)?.method === "POST") {
        return Promise.resolve(json({ status: "rejected" }));
      }
      if (url.startsWith("/api/admin/org-creation-requests")) {
        return Promise.resolve(json({ total: 1, page: 1, pageSize: 100, items: [request({})] }));
      }
      return Promise.resolve(json({ code: "E_NOT_FOUND", message: "not found" }, 404));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    await screen.findByText("远山设计");
    fireEvent.click(screen.getByRole("button", { name: /拒绝/ }));
    const dialog = await screen.findByRole("dialog", { name: "拒绝创建组织申请" });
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

  it("已通过（有 orgId）显示「查看组织」", async () => {
    fetchMock.mockImplementation((input) => {
      const url = String(input);
      if (url.startsWith("/api/admin/org-creation-requests")) {
        return Promise.resolve(
          json({
            total: 2,
            page: 1,
            pageSize: 100,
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
    renderPage();

    const approvedTab = await screen.findByRole("tab", { name: /已通过（2）/ });
    fireEvent.click(approvedTab);
    const links = await screen.findAllByRole("button", { name: "查看组织" });
    expect(links.length).toBe(2);
  });

  it("加载失败 → 可重试错误态", async () => {
    fetchMock.mockImplementation((input) => {
      const url = String(input);
      if (url.startsWith("/api/admin/org-creation-requests")) {
        return Promise.resolve(json({ code: "E_INTERNAL", message: "服务异常" }, 500));
      }
      return Promise.resolve(json({ code: "E_NOT_FOUND", message: "not found" }, 404));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    expect(await screen.findByText("创建申请加载失败")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重试" })).toBeInTheDocument();
  });
});
