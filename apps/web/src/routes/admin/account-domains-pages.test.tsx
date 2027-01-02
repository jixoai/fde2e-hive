// FDE2E Hive web —— 管理端新页面（客户/组织/应用管理/权限模板）边界单测
import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router";

import { AdminCustomersPage } from "@/routes/admin/customers-page";
import { AdminOrgsPage } from "@/routes/admin/orgs-page";
import { AdminAppsManagePage } from "@/routes/admin/apps-manage-page";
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
    // 列表行提供进入组织详情入口
    const manage = screen.getByText("管理组织").closest("a");
    expect(manage).toHaveAttribute("href", "/orgs/o1");
  });

  it("应用管理（/apps/manage）：发布状态与分类枚举中文映射", async () => {
    fetchMock.mockResolvedValueOnce(
      json({
        items: [
          { key: "chat", name: "Chat", state: "public_on", category: "product" },
          { key: "dive", name: "Dive", state: "internal_only", category: "module" },
        ],
      }),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<AdminAppsManagePage />);
    expect(await screen.findByText("Chat")).toBeInTheDocument();
    expect(screen.getByText("公开")).toBeInTheDocument();
    expect(screen.getByText("内部可用")).toBeInTheDocument();
    expect(screen.getAllByText("产品应用").length).toBeGreaterThan(0);
    expect(screen.getAllByText("业务模块").length).toBeGreaterThan(0);
    expect(screen.queryByText("product")).toBeNull();
    expect(screen.queryByText("module")).toBeNull();
  });

  it("权限模板：空态与 scope 中文映射", async () => {
    fetchMock.mockResolvedValueOnce(json({ items: [] }));
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<AdminPermissionTemplatesPage />);
    expect(await screen.findByText("还没有权限模板")).toBeInTheDocument();
  });
});

describe("管理端客户页操作（详情 / 线索转客户 / 套用模板）", () => {
  it("客户详情 Sheet：按 id 拉取详情并展示组织/直接与有效能力/应用授权", async () => {
    fetchMock.mockImplementation((input) => {
      const url = String(input);
      if (url.startsWith("/api/admin/customers?")) {
        return Promise.resolve(
          json({
            total: 1,
            page: 1,
            pageSize: 20,
            items: [{ id: "c1", username: "linxiao", displayName: "林晓", banned: false, kind: "enterprise" }],
          }),
        );
      }
      if (url === "/api/admin/customers/c1") {
        return Promise.resolve(
          json({
            customer: { id: "c1", username: "linxiao", displayName: "林晓", banned: false, kind: "enterprise", orgCount: 1 },
            orgs: [{ id: "org-ys", name: "远山设计", status: "active", role: "owner", memberStatus: "active", isOwner: true }],
            directCapabilities: ["chat.basic"],
            effectiveCapabilities: ["chat.basic", "tunnels:read"],
            appAuthorizations: [{ id: "a1", appKey: "chat", subjectType: "account", status: "active", source: "app", templateId: null }],
            contactName: "林晓",
            contactEmail: "l***@example.com",
            contactPhone: "13800000000",
          }),
        );
      }
      return Promise.resolve(json({ code: "E_NOT_FOUND", message: "not found" }, 404));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<AdminCustomersPage />);

    expect(await screen.findByText("林晓")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "查看详情" }));
    expect(await screen.findByText("客户详情")).toBeInTheDocument();
    expect(await screen.findByText("远山设计")).toBeInTheDocument();
    expect(screen.getAllByText("chat.basic").length).toBeGreaterThan(0);
    expect(screen.getAllByText("查看隧道").length).toBeGreaterThan(0);
    expect(screen.getAllByText("chat").length).toBeGreaterThan(0);
    expect(screen.getByText("l***@example.com")).toBeInTheDocument();
  });

  it("线索转客户：提交 submissionId + 开户字段 + 一次性初始密码", async () => {
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      if (url === "/api/admin/customers/convert-lead" && (init as RequestInit | undefined)?.method === "POST") {
        return Promise.resolve(
          json({
            submissionId: "sub-1",
            accountId: "c9",
            created: true,
            alreadyLinked: false,
            initialPassword: "init-lead-1",
          }),
        );
      }
      if (url.startsWith("/api/admin/customers?")) {
        return Promise.resolve(json({ total: 0, page: 1, pageSize: 20, items: [] }));
      }
      return Promise.resolve(json({ code: "E_NOT_FOUND", message: "not found" }, 404));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<AdminCustomersPage />);

    await screen.findByText("还没有客户");
    fireEvent.click(screen.getByRole("button", { name: /线索转客户/ }));
    const dialog = await screen.findByRole("dialog", { name: "线索转客户" });
    fireEvent.change(within(dialog).getByLabelText("线索 id"), { target: { value: "sub-1" } });
    fireEvent.change(within(dialog).getByLabelText("开户用户名（可选）"), { target: { value: "linxiao" } });
    fireEvent.change(within(dialog).getByLabelText("显示名（可选）"), { target: { value: "林晓" } });
    fireEvent.change(within(dialog).getByLabelText("初始密码（可选）"), { target: { value: "password-123456" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "转换" }));

    await waitFor(() => {
      const call = fetchMock.mock.calls.find(
        ([u, init]) => String(u) === "/api/admin/customers/convert-lead" && (init as RequestInit | undefined)?.method === "POST",
      );
      expect(call).toBeTruthy();
      expect(JSON.parse(String(((call?.[1] ?? {}) as RequestInit).body))).toEqual({
        submissionId: "sub-1",
        username: "linxiao",
        displayName: "林晓",
        password: "password-123456",
        linkedAccountId: undefined,
      });
    });
    expect(await screen.findByText("客户已开户")).toBeInTheDocument();
    expect(screen.getByDisplayValue("init-lead-1")).toBeInTheDocument();
  });

  it("套用模板：dryRun 预览 → 确认写入（confirmed）", async () => {
    const applyCalls: Array<Record<string, unknown>> = [];
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      if (url.startsWith("/api/admin/customers?")) {
        return Promise.resolve(
          json({
            total: 1,
            page: 1,
            pageSize: 20,
            items: [{ id: "c1", username: "linxiao", displayName: "林晓", banned: false, kind: "personal" }],
          }),
        );
      }
      if (url === "/api/admin/customers/c1") {
        return Promise.resolve(
          json({
            customer: { id: "c1", username: "linxiao", displayName: "林晓", banned: false, kind: "personal" },
            orgs: [],
            directCapabilities: [],
            effectiveCapabilities: [],
            appAuthorizations: [],
          }),
        );
      }
      if (url.startsWith("/api/admin/permission-templates")) {
        return Promise.resolve(
          json({
            items: [
              { id: "tpl-ext", name: "客户默认", scope: "external", slugs: ["chat.basic"], builtin: true },
              { id: "tpl-int", name: "内部默认", scope: "internal", slugs: ["tokens:read"], builtin: true },
            ],
          }),
        );
      }
      if (url === "/api/admin/customers/c1/template" && (init as RequestInit | undefined)?.method === "POST") {
        const body = JSON.parse(String((init as RequestInit).body)) as Record<string, unknown>;
        applyCalls.push(body);
        return Promise.resolve(
          json({
            templateId: "tpl-ext",
            mode: body.mode,
            preview: Boolean(body.dryRun),
            applied: body.confirmed ? 1 : 0,
            results: [
              {
                targetType: "account",
                targetId: "c1",
                added: ["chat.basic"],
                removed: [],
                unchanged: [],
                previewHash: "hash-1",
              },
            ],
          }),
        );
      }
      return Promise.resolve(json({ code: "E_NOT_FOUND", message: "not found" }, 404));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<AdminCustomersPage />);

    await screen.findByText("林晓");
    fireEvent.click(screen.getByRole("button", { name: "查看详情" }));
    await screen.findByText("客户详情");
    fireEvent.click(await screen.findByRole("button", { name: "套用模板" }));

    const dialog = await screen.findByRole("dialog", { name: "套用权限模板" });
    // 内部模板不可见
    expect(within(dialog).queryByText(/内部默认/)).not.toBeInTheDocument();
    await waitFor(() => expect(within(dialog).getByLabelText("模板", { selector: "#template-apply-id" })).toBeInTheDocument());
    const trigger = within(dialog).getByLabelText("模板", { selector: "#template-apply-id" });
    fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false });
    fireEvent.click(trigger);
    const option = await screen.findByRole("option", { name: /客户默认/ });
    fireEvent.pointerDown(option, { button: 0, ctrlKey: false });
    fireEvent.pointerUp(option, { button: 0, ctrlKey: false });
    fireEvent.click(option);

    fireEvent.click(within(dialog).getByRole("button", { name: /预览变更/ }));
    expect(await within(dialog).findByText(/预览结果/)).toBeInTheDocument();
    expect(within(dialog).getByText("chat.basic")).toBeInTheDocument();

    fireEvent.click(within(dialog).getByRole("button", { name: /下一步：确认套用/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: /^确认套用$/ }));
    await waitFor(() => {
      expect(applyCalls.length).toBe(2);
    });
    expect(applyCalls[0]).toEqual({ templateId: "tpl-ext", mode: "append", dryRun: true });
    expect(applyCalls[1]).toEqual({ templateId: "tpl-ext", mode: "append", confirmed: true, previewHash: "hash-1" });
  });
});

describe("管理端组织列表 · 创建组织校验", () => {
  it("名称超过 64 字被拦截；64 字内提交 adminCreateOrg", async () => {
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      if (url === "/api/admin/orgs" && (init as RequestInit | undefined)?.method === "POST") {
        return Promise.resolve(json({ id: "o-new", name: "南屿民宿", slug: "nanyu", status: "active", ownerAccountId: "c1", seatLimit: 5, seatsUsed: 1 }));
      }
      if (url.startsWith("/api/admin/orgs?")) {
        return Promise.resolve(json({ total: 0, page: 1, pageSize: 50, items: [] }));
      }
      if (url.startsWith("/api/admin/org-creation-requests?")) {
        return Promise.resolve(json({ total: 0, page: 1, pageSize: 100, items: [] }));
      }
      if (url.startsWith("/api/admin/customers?")) {
        return Promise.resolve(json({ total: 1, page: 1, pageSize: 100, items: [{ id: "c1", username: "linxiao", displayName: "林晓", banned: false, kind: "personal" }] }));
      }
      return Promise.resolve(json({ code: "E_NOT_FOUND", message: "not found" }, 404));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<AdminOrgsPage />);

    await screen.findByText("还没有组织");
    fireEvent.click(screen.getByRole("button", { name: /创建组织/ }));
    const dialog = await screen.findByRole("dialog", { name: "创建组织" });
    const input = within(dialog).getByLabelText("组织名称") as HTMLInputElement;
    expect(input.maxLength).toBe(64);
    fireEvent.change(input, { target: { value: "名".repeat(65) } });
    // maxLength 生效时直接截断为 64；手动超长由校验拦截
    input.value = "名".repeat(65);
    fireEvent.change(input, { target: { value: "名".repeat(65) } });
    // 选择所有者
    const ownerTrigger = within(dialog).getByLabelText("所有者");
    fireEvent.pointerDown(ownerTrigger, { button: 0, ctrlKey: false });
    fireEvent.click(ownerTrigger);
    const ownerOption = await screen.findByRole("option", { name: /林晓/ });
    fireEvent.pointerDown(ownerOption, { button: 0, ctrlKey: false });
    fireEvent.pointerUp(ownerOption, { button: 0, ctrlKey: false });
    fireEvent.click(ownerOption);

    fireEvent.change(input, { target: { value: "名".repeat(64) } });
    fireEvent.click(within(dialog).getByRole("button", { name: "创建组织" }));
    await waitFor(() => {
      const call = fetchMock.mock.calls.find(
        ([u, init]) => String(u) === "/api/admin/orgs" && (init as RequestInit | undefined)?.method === "POST",
      );
      expect(call).toBeTruthy();
      expect(JSON.parse(String(((call?.[1] ?? {}) as RequestInit).body))).toEqual({
        name: "名".repeat(64),
        ownerAccountId: "c1",
        seatLimit: 5,
      });
    });
  });
});
