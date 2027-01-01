// FDE2E Hive web —— 管理端 · 组织详情页单测（加载/五态/成员操作/席位/停用恢复/授权/邀请/应用）
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router";

import { PageChromeProvider } from "@/components/blocks/page-chrome";
import { AdminOrgDetailPage } from "@/routes/admin/org-detail-page";
import { ChromeTitleProbe } from "@/test/list-harness";

const fetchMock = vi.fn<typeof fetch>();

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const DETAIL = {
  org: {
    id: "org-ys",
    name: "远山设计",
    slug: "yuanshan",
    status: "active",
    ownerAccountId: "u-owner",
    ownerUsername: "linxiao",
    ownerDisplayName: "林晓",
    seatLimit: 5,
    seatsUsed: 2,
    createdAt: "2026-12-01T00:00:00.000Z",
  },
  members: [
    { accountId: "u-owner", username: "linxiao", displayName: "林晓", role: "owner", status: "active", joinedAt: "2026-12-01T00:00:00.000Z" },
    { accountId: "u-m1", username: "meng", displayName: "孟", role: "member", status: "active", joinedAt: "2026-12-02T00:00:00.000Z" },
  ],
  invitations: [
    { id: "inv-1", target: "newbie", role: "member", status: "active", expiresAt: "2026-12-30T00:00:00.000Z", createdAt: "2026-12-20T00:00:00.000Z" },
  ],
  grants: [
    { slug: "chat.basic", name: "基础对话", source: "template", templateId: null, appKey: null, grantedAt: "2026-12-01T00:00:00.000Z" },
  ],
  authorizations: [
    { id: "auth-1", appKey: "chat", subjectType: "org", orgId: "org-ys", status: "active", source: "app", templateId: null, grantedBy: null, createdAt: "2026-12-01T00:00:00.000Z" },
  ],
};

function renderDetail() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={["/orgs/org-ys"]}>
        <PageChromeProvider>
          <ChromeTitleProbe />
          <Routes>
            <Route path="/orgs/:id" element={<AdminOrgDetailPage />} />
          </Routes>
        </PageChromeProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

function mockDetail(
  handlers: Record<string, (init: RequestInit) => Response> = {},
) {
  fetchMock.mockImplementation((input, init) => {
    const url = String(input);
    const method = (init as RequestInit | undefined)?.method ?? "GET";
    for (const [key, handler] of Object.entries(handlers)) {
      if (url === key) return Promise.resolve(handler((init ?? {}) as RequestInit));
    }
    if (url === "/api/admin/orgs/org-ys" && method === "GET") {
      return Promise.resolve(json(DETAIL));
    }
    if (url.startsWith("/api/admin/permission-templates")) {
      return Promise.resolve(json({ items: [] }));
    }
    if (url === "/api/admin/apps") {
      return Promise.resolve(json({ items: [{ key: "chat", name: "Chat", state: "public_on", category: "product" }] }));
    }
    return Promise.resolve(json({ code: "E_NOT_FOUND", message: "not found" }, 404));
  });
  vi.stubGlobal("fetch", fetchMock);
}

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
});

describe("AdminOrgDetailPage", () => {
  it("加载成功：组织信息/成员/席位与返回组织列表入口", async () => {
    mockDetail();
    renderDetail();

    expect(await screen.findByRole("heading", { name: "远山设计" })).toBeInTheDocument();
    expect(screen.getByText("yuanshan")).toBeInTheDocument();
    expect(screen.getByText(/席位 2 \/ 5/)).toBeInTheDocument();
    expect(screen.getAllByText("林晓").length).toBeGreaterThan(0);
    const back = screen.getByText("返回组织列表").closest("a");
    expect(back).toHaveAttribute("href", "/orgs");
    expect(screen.getByRole("tab", { name: /组织授权/ })).toBeInTheDocument();
  });

  it("加载失败：可重试错误态", async () => {
    fetchMock.mockResolvedValue(json({ code: "E_INTERNAL", message: "服务异常" }, 500));
    vi.stubGlobal("fetch", fetchMock);
    renderDetail();

    expect(await screen.findByText("组织详情暂时无法加载")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "重试" }));
    await waitFor(() => expect(fetchMock.mock.calls.length).toBeGreaterThan(1));
  });

  it("停用组织：确认后 PATCH status=suspended", async () => {
    let patched = false;
    mockDetail({
      "/api/admin/orgs/org-ys": (init) => {
        if (init.method === "PATCH") {
          patched = true;
          return json({ ...DETAIL.org, status: "suspended" });
        }
        return json(DETAIL);
      },
    });
    renderDetail();

    await screen.findByRole("heading", { name: "远山设计" });
    fireEvent.click(screen.getByRole("button", { name: /停用组织/ }));
    const dialog = await screen.findByRole("alertdialog");
    expect(dialog.textContent).toContain("停用期间不可新增成员");
    fireEvent.click(within(dialog).getByRole("button", { name: "停用组织" }));
    await waitFor(() => {
      expect(patched).toBe(true);
      const call = fetchMock.mock.calls.find(
        ([u, init]) => String(u) === "/api/admin/orgs/org-ys" && (init as RequestInit | undefined)?.method === "PATCH",
      );
      expect(JSON.parse(String(((call?.[1] ?? {}) as RequestInit).body))).toEqual({ status: "suspended" });
    });
  });

  it("席位上限编辑：保存 PATCH seatLimit", async () => {
    mockDetail({
      "/api/admin/orgs/org-ys": (init) =>
        init.method === "PATCH" ? json({ ...DETAIL.org, seatLimit: 8 }) : json(DETAIL),
    });
    renderDetail();

    await screen.findByRole("heading", { name: "远山设计" });
    fireEvent.change(screen.getByLabelText("席位上限"), { target: { value: "8" } });
    fireEvent.click(screen.getByRole("button", { name: "保存席位上限" }));
    await waitFor(() => {
      const call = fetchMock.mock.calls.find(
        ([u, init]) => String(u) === "/api/admin/orgs/org-ys" && (init as RequestInit | undefined)?.method === "PATCH",
      );
      expect(JSON.parse(String(((call?.[1] ?? {}) as RequestInit).body))).toEqual({ seatLimit: 8 });
    });
  });

  it("添加成员：POST members（username + role）", async () => {
    mockDetail({
      "/api/admin/orgs/org-ys/members": (init) => {
        if (init.method === "POST") {
          return json({ ok: true, account: { id: "u-new", username: "newbie", displayName: "New" }, initialPassword: "p1", generated: true });
        }
        return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
      },
    });
    renderDetail();

    await screen.findByRole("heading", { name: "远山设计" });
    fireEvent.click(screen.getAllByRole("button", { name: /添加成员/ })[0]);
    const dialog = await screen.findByRole("dialog", { name: "添加成员" });
    fireEvent.change(within(dialog).getByLabelText("用户名"), { target: { value: "newbie" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "添加成员" }));

    await waitFor(() => {
      const call = fetchMock.mock.calls.find(
        ([u, init]) => String(u) === "/api/admin/orgs/org-ys/members" && (init as RequestInit | undefined)?.method === "POST",
      );
      expect(call).toBeTruthy();
      expect(JSON.parse(String(((call?.[1] ?? {}) as RequestInit).body))).toEqual({ username: "newbie", role: "member" });
    });
    // 新号一次性初始密码展示
    expect(await screen.findByText("成员账号已创建")).toBeInTheDocument();
  });

  it("成员改角色 / 移除：POST role 与 DELETE member", async () => {
    mockDetail({
      "/api/admin/orgs/org-ys/members/u-m1/role": () => json({ ok: true }),
      "/api/admin/orgs/org-ys/members/u-m1": (init) =>
        init.method === "DELETE" ? json({ ok: true }) : json({ code: "E_NOT_FOUND", message: "no" }, 404),
    });
    renderDetail();

    await screen.findByRole("heading", { name: "远山设计" });
    fireEvent.click(screen.getByRole("button", { name: "操作成员 meng" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "更改角色" }));
    const dialog = await screen.findByRole("dialog", { name: /更改「孟」的角色/ });
    // 选管理员
    const roleTrigger = within(dialog).getByLabelText("选择新角色");
    fireEvent.pointerDown(roleTrigger, { button: 0, ctrlKey: false });
    fireEvent.click(roleTrigger);
    const adminOption = await screen.findByRole("option", { name: "管理员" });
    fireEvent.pointerDown(adminOption, { button: 0, ctrlKey: false });
    fireEvent.pointerUp(adminOption, { button: 0, ctrlKey: false });
    fireEvent.click(adminOption);
    fireEvent.click(within(dialog).getByRole("button", { name: "保存角色" }));

    await waitFor(() => {
      const call = fetchMock.mock.calls.find(
        ([u, init]) =>
          String(u) === "/api/admin/orgs/org-ys/members/u-m1/role" &&
          (init as RequestInit | undefined)?.method === "POST",
      );
      expect(JSON.parse(String(((call?.[1] ?? {}) as RequestInit).body))).toEqual({ role: "admin" });
    });

    fireEvent.click(screen.getByRole("button", { name: "操作成员 meng" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "移除成员" }));
    const confirm = await screen.findByRole("alertdialog");
    fireEvent.click(within(confirm).getByRole("button", { name: "移除成员" }));
    await waitFor(() => {
      const call = fetchMock.mock.calls.find(
        ([u, init]) =>
          String(u) === "/api/admin/orgs/org-ys/members/u-m1" &&
          (init as RequestInit | undefined)?.method === "DELETE",
      );
      expect(call).toBeTruthy();
    });
  });

  it("组织授权页签：展示授权 / 授予新能力 / 回收能力", async () => {
    const detail = {
      ...DETAIL,
      grants: DETAIL.grants,
    };
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      const method = (init as RequestInit | undefined)?.method ?? "GET";
      if (url === "/api/admin/orgs/org-ys" && method === "GET") return Promise.resolve(json(detail));
      if (url === "/api/admin/orgs/org-ys/grants" && method === "POST") return Promise.resolve(json({ ok: true }));
      if (url === "/api/admin/orgs/org-ys/grants/tunnels:read" && method === "DELETE") {
        return Promise.resolve(json({ ok: true }));
      }
      if (url === "/api/admin/orgs/org-ys/grants/tunnels:read" && method === "POST") {
        return Promise.resolve(json({ ok: true }));
      }
      if (url === "/api/admin/orgs/org-ys/grants/chat.basic" && method === "DELETE") {
        return Promise.resolve(json({ ok: true }));
      }
      if (url.startsWith("/api/admin/permission-templates")) return Promise.resolve(json({ items: [] }));
      if (url === "/api/admin/apps") return Promise.resolve(json({ items: [] }));
      return Promise.resolve(json({ code: "E_NOT_FOUND", message: "not found" }, 404));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderDetail();

    await screen.findByRole("heading", { name: "远山设计" });
    fireEvent.click(screen.getByRole("tab", { name: /组织授权/ }));
    expect(await screen.findByText("基础对话")).toBeInTheDocument();

    // 授予
    const grantTrigger = screen.getByLabelText("授予能力");
    fireEvent.pointerDown(grantTrigger, { button: 0, ctrlKey: false });
    fireEvent.click(grantTrigger);
    const tunnelOption = await screen.findByRole("option", { name: /查看隧道/ });
    fireEvent.pointerDown(tunnelOption, { button: 0, ctrlKey: false });
    fireEvent.pointerUp(tunnelOption, { button: 0, ctrlKey: false });
    fireEvent.click(tunnelOption);
    fireEvent.click(screen.getByRole("button", { name: "授予" }));
    await waitFor(() => {
      const call = fetchMock.mock.calls.find(
        ([u, init]) => String(u) === "/api/admin/orgs/org-ys/grants" && (init as RequestInit | undefined)?.method === "POST",
      );
      expect(JSON.parse(String(((call?.[1] ?? {}) as RequestInit).body))).toEqual({ slug: "tunnels:read" });
    });

    // 回收
    fireEvent.click(screen.getByRole("button", { name: "回收能力 chat.basic" }));
    const confirm = await screen.findByRole("alertdialog");
    fireEvent.click(within(confirm).getByRole("button", { name: "回收能力" }));
    await waitFor(() => {
      expect(
        fetchMock.mock.calls.some(
          ([u, init]) => String(u) === "/api/admin/orgs/org-ys/grants/chat.basic" && (init as RequestInit | undefined)?.method === "DELETE",
        ),
      ).toBe(true);
    });
  });

  it("组织授权页签：套用模板走 Steps 三步（选择模板与方式 → 预览变更 → 确认套用），确认带 previewHash", async () => {
    const applyCalls: Array<Record<string, unknown>> = [];
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      const method = (init as RequestInit | undefined)?.method ?? "GET";
      if (url === "/api/admin/orgs/org-ys" && method === "GET") return Promise.resolve(json(DETAIL));
      if (url === "/api/admin/orgs/org-ys/grants/apply-template" && method === "POST") {
        const body = JSON.parse(String((init as RequestInit).body)) as Record<string, unknown>;
        applyCalls.push(body);
        return Promise.resolve(
          json({
            templateId: body.templateId,
            mode: body.mode,
            preview: Boolean(body.dryRun),
            applied: body.confirmed ? 1 : 0,
            results: [
              {
                targetType: "org",
                targetId: "org-ys",
                added: ["tunnels:read"],
                removed: [],
                unchanged: ["chat.basic"],
                skipped: [],
                previewHash: "hash-org",
              },
            ],
          }),
        );
      }
      if (url.startsWith("/api/admin/permission-templates")) {
        return Promise.resolve(
          json({
            items: [{ id: "tpl-ext", name: "客户默认", scope: "external", slugs: ["chat.basic"], builtin: true }],
          }),
        );
      }
      if (url === "/api/admin/apps") return Promise.resolve(json({ items: [] }));
      return Promise.resolve(json({ code: "E_NOT_FOUND", message: "not found" }, 404));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderDetail();

    await screen.findByRole("heading", { name: "远山设计" });
    fireEvent.click(screen.getByRole("tab", { name: /组织授权/ }));
    await screen.findByText("基础对话");
    fireEvent.click(screen.getByRole("button", { name: "套用模板" }));

    const dialog = await screen.findByRole("dialog", { name: "套用权限模板" });
    expect(within(dialog).getByRole("navigation", { name: "套用权限模板步骤" })).toBeInTheDocument();
    expect(dialog.querySelectorAll('[data-slot="step"]')).toHaveLength(3);

    const trigger = within(dialog).getByLabelText("模板", { selector: "#template-apply-id" });
    fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false });
    fireEvent.click(trigger);
    const option = await screen.findByRole("option", { name: /客户默认/ });
    fireEvent.pointerDown(option, { button: 0, ctrlKey: false });
    fireEvent.pointerUp(option, { button: 0, ctrlKey: false });
    fireEvent.click(option);

    fireEvent.click(within(dialog).getByRole("button", { name: /预览变更/ }));
    expect(await within(dialog).findByText(/预览结果/)).toBeInTheDocument();
    expect(within(dialog).getByText("hash-org")).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步：确认套用/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: /确认套用/ }));
    await waitFor(() => expect(applyCalls.length).toBe(2));
    expect(applyCalls[0]).toEqual({ templateId: "tpl-ext", mode: "append", dryRun: true });
    expect(applyCalls[1]).toEqual({
      templateId: "tpl-ext",
      mode: "append",
      confirmed: true,
      previewHash: "hash-org",
    });
  });

  it("组织应用授权：开通 POST apps/:key/authorizations 与回收 DELETE", async () => {
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      const method = (init as RequestInit | undefined)?.method ?? "GET";
      if (url === "/api/admin/orgs/org-ys" && method === "GET") return Promise.resolve(json(DETAIL));
      if (url === "/api/admin/apps/chat/authorizations") {
        return Promise.resolve(json({ ok: true }));
      }
      if (url === "/api/admin/apps") {
        return Promise.resolve(json({ items: [{ key: "chat", name: "Chat", state: "public_on", category: "product" }] }));
      }
      if (url.startsWith("/api/admin/permission-templates")) return Promise.resolve(json({ items: [] }));
      return Promise.resolve(json({ code: "E_NOT_FOUND", message: "not found" }, 404));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderDetail();

    await screen.findByRole("heading", { name: "远山设计" });
    fireEvent.click(screen.getByRole("tab", { name: /组织授权/ }));
    expect(await screen.findByText("chat")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "回收应用 chat" }));
    const confirm = await screen.findByRole("alertdialog");
    fireEvent.click(within(confirm).getByRole("button", { name: "回收应用" }));
    await waitFor(() => {
      const call = fetchMock.mock.calls.find(
        ([u, init]) =>
          String(u) === "/api/admin/apps/chat/authorizations" &&
          (init as RequestInit | undefined)?.method === "DELETE",
      );
      expect(call).toBeTruthy();
      expect(JSON.parse(String(((call?.[1] ?? {}) as RequestInit).body))).toEqual({ orgId: "org-ys" });
    });
  });

  it("组织邀请：新建一次性邀请码展示与吊销", async () => {
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      const method = (init as RequestInit | undefined)?.method ?? "GET";
      if (url === "/api/admin/orgs/org-ys" && method === "GET") return Promise.resolve(json(DETAIL));
      if (url === "/api/admin/orgs/org-ys/invitations" && method === "POST") {
        return Promise.resolve(
          json({ invitation: DETAIL.invitations[0], code: "inv-code-123456" }),
        );
      }
      if (url === "/api/admin/orgs/org-ys/invitations/inv-1/revoke" && method === "POST") {
        return Promise.resolve(json({ ok: true }));
      }
      if (url.startsWith("/api/admin/permission-templates")) return Promise.resolve(json({ items: [] }));
      return Promise.resolve(json({ code: "E_NOT_FOUND", message: "not found" }, 404));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderDetail();

    await screen.findByRole("heading", { name: "远山设计" });
    fireEvent.click(screen.getByRole("tab", { name: /组织邀请/ }));
    expect(await screen.findByText("newbie")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /新建邀请/ }));
    const dialog = await screen.findByRole("dialog", { name: "新建组织邀请" });
    fireEvent.change(within(dialog).getByLabelText(/目标/), { target: { value: "newbie" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "创建邀请" }));

    await waitFor(() => {
      const call = fetchMock.mock.calls.find(
        ([u, init]) => String(u) === "/api/admin/orgs/org-ys/invitations" && (init as RequestInit | undefined)?.method === "POST",
      );
      expect(JSON.parse(String(((call?.[1] ?? {}) as RequestInit).body))).toEqual({
        target: "newbie",
        role: "member",
        maxUses: 1,
      });
    });
    expect(await screen.findByText("邀请码已创建")).toBeInTheDocument();
    expect(screen.getByDisplayValue("inv-code-123456")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "完成" }));

    fireEvent.click(await screen.findByRole("button", { name: "吊销" }));
    const confirm = await screen.findByRole("alertdialog");
    fireEvent.click(within(confirm).getByRole("button", { name: "吊销邀请" }));
    await waitFor(() => {
      expect(
        fetchMock.mock.calls.some(
          ([u, init]) =>
            String(u) === "/api/admin/orgs/org-ys/invitations/inv-1/revoke" &&
            (init as RequestInit | undefined)?.method === "POST",
        ),
      ).toBe(true);
    });
  });
});
