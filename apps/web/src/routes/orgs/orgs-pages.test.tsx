// FDE2E Hive web —— accounts 用户端「我的组织」子页单测
// 覆盖：owner 管理动作（邀请/权限/移除/吊销/开通/移除应用）、member 只读权限态（不发 403 API、不出现 ErrorState）、
// 390 移动端卡片化（不渲染桌面 Table）、接受邀请（POST /api/me/org-invitations/accept）、
// 解散键入组织名确认（DELETE body confirmName）、空态主按钮唯一、被拒无原因兜底。
import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter, Route, Routes } from "react-router";

import {
  MyOrgsPage,
  OrgAppsPage,
  OrgInvitationsPage,
  OrgMembersPage,
  OrgSettingsPage,
} from "@/routes/orgs/orgs-pages";
import type { Account, MeResponse } from "@/lib/api";

const fetchMock = vi.fn<typeof fetch>();
const routeCalls: Array<{ url: string; method: string; body: unknown }> = [];

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function makeMe(): MeResponse {
  const account: Account = {
    id: "u-self",
    username: "alice",
    displayName: "Alice",
    email: "alice@example.com",
    role: "user",
    banned: false,
    createdVia: "open",
    mustChangePassword: false,
    initialPasswordExpiresAt: null,
    createdAt: "2026-11-01T00:00:00.000Z",
    realm: "external",
    actorKind: "human",
    orgCount: 1,
  };
  return { account, mustChangePassword: false, capabilities: [], primaryEmail: null, emails: [] };
}

function org(over: Partial<Record<string, unknown>> = {}) {
  return {
    id: "org-1",
    name: "远山设计",
    role: "owner",
    status: "active",
    seatLimit: 5,
    seatsUsed: 2,
    memberCount: 2,
    ...over,
  };
}

function renderWithRouter(ui: React.ReactNode, route = "/orgs") {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[route]}>
        <Routes>
          <Route path="/orgs" element={ui} />
          <Route path="/orgs/:id" element={ui} />
          <Route path="/orgs/:id/invitations" element={ui} />
          <Route path="/orgs/:id/apps" element={ui} />
          <Route path="/orgs/:id/settings" element={ui} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

afterEach(() => {
  fetchMock.mockReset();
  routeCalls.length = 0;
  vi.unstubAllGlobals();
  window.localStorage.clear();
});

const OWNER = org({ role: "owner" });
const MEMBER = org({ role: "member" });

function baseHandler(
  over: {
    orgs?: unknown[];
    members?: unknown[];
    invitations?: unknown[];
    apps?: unknown[];
    meApps?: unknown[];
    extra?: (url: string, init: RequestInit) => Response | null;
  } = {},
) {
  return async (input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
    const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
    const method = init?.method ?? "GET";
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    routeCalls.push({ url, method, body });
    const extra = over.extra?.(url, (init ?? {}) as RequestInit);
    if (extra) return extra;
    if (url.startsWith("/api/auth/me")) return json(makeMe());
    if (url === "/api/me/orgs") return json({ items: over.orgs ?? [OWNER] });
    if (url === "/api/me/org-creation-requests") return json({ items: [] });
    if (url === "/api/me/apps") {
      return json({
        items: over.meApps ?? [
          { key: "chat", name: "Chat", state: "public_on", entryUrl: "/apps/chat" },
          { key: "tokenapi", name: "TokenAPI", state: "public_on", entryUrl: "/apps/token-api" },
        ],
      });
    }
    if (method === "GET" && url === "/api/me/orgs/org-1/members") return json({ items: over.members ?? [] });
    if (method === "GET" && url === "/api/me/orgs/org-1/invitations") return json({ items: over.invitations ?? [] });
    if (method === "GET" && url === "/api/me/orgs/org-1/apps") return json({ items: over.apps ?? [] });
    if (method === "POST" && url === "/api/me/orgs/org-1/invitations") {
      return json({
        invitation: { id: "inv-1", role: "member", status: "active" },
        code: "SECRET-INVITE-CODE",
      });
    }
    if (method === "POST" && url.includes("/invitations/inv-1/revoke")) return json({ ok: true });
    if (method === "POST" && url.includes("/members/") && url.endsWith("/role")) return json({ ok: true });
    if (method === "DELETE" && url.includes("/members/")) return json({ ok: true });
    if (method === "POST" && url.startsWith("/api/me/orgs/org-1/apps/")) return json({ ok: true });
    if (method === "DELETE" && url.startsWith("/api/me/orgs/org-1/apps/")) return json({ ok: true });
    if (method === "POST" && url === "/api/me/org-invitations/accept") {
      return json({ ok: true, orgId: "org-1", role: "member", memberStatus: "active" });
    }
    if (method === "DELETE" && url === "/api/me/orgs/org-1") return json({ ok: true });
    if (method === "PATCH" && url === "/api/me/orgs/org-1") return json({ ok: true });
    return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
  };
}

describe("OrgMembersPage（owner）", () => {
  it("页头「邀请成员」打开表单 → POST 邀请 body 含 role/expiresAt/maxUses → 一次性明文弹层只显示一次", async () => {
    const members = [
      {
        accountId: "u-2",
        username: "bob",
        displayName: "Bob",
        role: "admin",
        status: "active",
        joinedAt: "2026-12-01T00:00:00.000Z",
      },
    ];
    fetchMock.mockImplementation(baseHandler({ members }));
    vi.stubGlobal("fetch", fetchMock);
    renderWithRouter(<OrgMembersPage />, "/orgs/org-1");

    expect(await screen.findByText("Bob")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "邀请成员" }));
    const dialog = await screen.findByRole("dialog", { name: "邀请成员" });
    fireEvent.change(within(dialog).getByLabelText("邮箱或用户名"), {
      target: { value: "new@example.com" },
    });
    fireEvent.change(within(dialog).getByLabelText("使用次数"), { target: { value: "2" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "创建邀请" }));

    await waitFor(() => {
      const call = routeCalls.find(
        (c) => c.method === "POST" && c.url === "/api/me/orgs/org-1/invitations",
      );
      expect(call).toBeTruthy();
      const body = call?.body as Record<string, unknown>;
      expect(body.target).toBe("new@example.com");
      expect(body.role).toBe("member");
      expect(body.maxUses).toBe(2);
      expect(typeof body.expiresAt).toBe("string");
      expect(new Date(String(body.expiresAt)).getTime()).toBeGreaterThan(Date.now());
    });


    /* 一次性明文：仅显示一次（OneTimeSecretDialog） */
    const secretDialog = await screen.findByRole("dialog", { name: "邀请已创建" });
    expect(within(secretDialog).getByDisplayValue("SECRET-INVITE-CODE")).toBeInTheDocument();
    expect(within(secretDialog).getByText("仅显示一次")).toBeInTheDocument();
  });

  it("行操作：更改权限 POST body role；移除成员 DELETE 成员路径", async () => {
    const members = [
      {
        accountId: "u-2",
        username: "bob",
        displayName: "Bob",
        role: "admin",
        status: "active",
        joinedAt: "2026-12-01T00:00:00.000Z",
      },
    ];
    fetchMock.mockImplementation(baseHandler({ members }));
    vi.stubGlobal("fetch", fetchMock);
    renderWithRouter(<OrgMembersPage />, "/orgs/org-1");

    await screen.findByText("Bob");
    fireEvent.click(screen.getByRole("button", { name: "更改权限" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "保存权限" }));
    await waitFor(() => {
      const call = routeCalls.find(
        (c) => c.method === "POST" && c.url === "/api/me/orgs/org-1/members/u-2/role",
      );
      expect(call?.body).toEqual({ role: "admin" });
    });

    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await new Promise((resolve) => setTimeout(resolve, 20));
    fireEvent.click(screen.getByRole("button", { name: "移除成员" }));
    const confirm = await screen.findByRole("alertdialog");
    fireEvent.click(within(confirm).getByRole("button", { name: "移除成员" }));
    await waitFor(() => {
      const call = routeCalls.find(
        (c) => c.method === "DELETE" && c.url === "/api/me/orgs/org-1/members/u-2",
      );
      expect(call).toBeTruthy();
    });
  });

  it("成员空态：主操作「邀请成员」+ 次操作「查看邀请」，页头不再重复主按钮", async () => {
    fetchMock.mockImplementation(baseHandler({ members: [] }));
    vi.stubGlobal("fetch", fetchMock);
    renderWithRouter(<OrgMembersPage />, "/orgs/org-1");

    expect(await screen.findByText("还没有成员")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "邀请成员" })).toHaveLength(1);
    expect(screen.getByRole("button", { name: "查看邀请" })).toBeInTheDocument();
  });

  it("390 移动端：渲染卡片列表且不渲染桌面 Table", async () => {
    const members = [
      {
        accountId: "u-2",
        username: "bob",
        displayName: "Bob",
        role: "admin",
        status: "active",
        joinedAt: "2026-12-01T00:00:00.000Z",
      },
      {
        accountId: "u-3",
        username: "carol",
        displayName: "Carol",
        role: "member",
        status: "active",
        joinedAt: "2026-12-02T00:00:00.000Z",
      },
    ];
    fetchMock.mockImplementation(baseHandler({ members }));
    vi.stubGlobal("fetch", fetchMock);
    Object.defineProperty(window, "innerWidth", { configurable: true, writable: true, value: 390 });
    vi.stubGlobal("matchMedia", (query: string) => ({
      matches: /max-width/.test(query),
      media: query,
      onchange: null,
      addListener: () => undefined,
      removeListener: () => undefined,
      addEventListener: () => undefined,
      removeEventListener: () => undefined,
      dispatchEvent: () => false,
    }));
    renderWithRouter(<OrgMembersPage />, "/orgs/org-1");

    expect(await screen.findByText("Bob")).toBeInTheDocument();
    expect(screen.getByRole("list")).toBeInTheDocument();
    expect(screen.queryByRole("table")).toBeNull();
    expect(screen.getAllByRole("button", { name: "更改权限" }).length).toBeGreaterThan(0);
    Object.defineProperty(window, "innerWidth", { configurable: true, writable: true, value: 1024 });
  });
});

describe("OrgInvitationsPage（owner）", () => {
  it("列表显示状态与吊销；吊销 POST 路径", async () => {
    const invitations = [
      {
        id: "inv-1",
        target: "bob@example.com",
        role: "member",
        status: "active",
        expiresAt: "2026-12-31T00:00:00.000Z",
      },
    ];
    fetchMock.mockImplementation(baseHandler({ invitations }));
    vi.stubGlobal("fetch", fetchMock);
    renderWithRouter(<OrgInvitationsPage />, "/orgs/org-1/invitations");

    expect(await screen.findByText("bob@example.com")).toBeInTheDocument();
    expect(screen.getByText("待接受")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "吊销邀请" }));
    const confirm = await screen.findByRole("alertdialog");
    fireEvent.click(within(confirm).getByRole("button", { name: "吊销邀请" }));
    await waitFor(() => {
      const call = routeCalls.find(
        (c) => c.method === "POST" && c.url === "/api/me/orgs/org-1/invitations/inv-1/revoke",
      );
      expect(call).toBeTruthy();
    });
  });

  it("空态：主操作「新建邀请」唯一", async () => {
    fetchMock.mockImplementation(baseHandler({ invitations: [] }));
    vi.stubGlobal("fetch", fetchMock);
    renderWithRouter(<OrgInvitationsPage />, "/orgs/org-1/invitations");

    expect(await screen.findByText("还没有组织邀请")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "新建邀请" })).toHaveLength(1);
  });
});

describe("OrgAppsPage（owner）", () => {
  it("开通应用：候选来自 /api/me/apps 且排除已开通；POST 路径；移除 DELETE 路径", async () => {
    const apps = [
      { key: "chat", name: "Chat", state: "public_on", grantedAt: "2026-12-01T00:00:00.000Z" },
    ];
    fetchMock.mockImplementation(baseHandler({ apps }));
    vi.stubGlobal("fetch", fetchMock);
    renderWithRouter(<OrgAppsPage />, "/orgs/org-1/apps");

    expect(await screen.findByText("Chat")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "开通应用" }));
    const dialog = await screen.findByRole("dialog", { name: "开通应用" });
    /* 候选只有 tokenapi（chat 已开通被排除） */
    const trigger = await within(dialog).findByRole("combobox");
    fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false });
    fireEvent.click(trigger);
    expect(screen.queryByRole("option", { name: "Chat" })).toBeNull();
    const option = await screen.findByRole("option", { name: "TokenAPI" });
    fireEvent.pointerDown(option, { button: 0, ctrlKey: false });
    fireEvent.pointerUp(option, { button: 0, ctrlKey: false });
    fireEvent.click(option);
    fireEvent.click(within(dialog).getByRole("button", { name: "开通应用" }));
    await waitFor(() => {
      const call = routeCalls.find(
        (c) => c.method === "POST" && c.url === "/api/me/orgs/org-1/apps/tokenapi",
      );
      expect(call).toBeTruthy();
    });

    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await new Promise((resolve) => setTimeout(resolve, 20));
    fireEvent.click(screen.getByRole("button", { name: "移除应用" }));
    const confirm = await screen.findByRole("alertdialog");
    fireEvent.click(within(confirm).getByRole("button", { name: "移除应用" }));
    await waitFor(() => {
      const call = routeCalls.find(
        (c) => c.method === "DELETE" && c.url === "/api/me/orgs/org-1/apps/chat",
      );
      expect(call).toBeTruthy();
    });
  });

  it("空态：主操作「开通应用」唯一", async () => {
    fetchMock.mockImplementation(baseHandler({ apps: [] }));
    vi.stubGlobal("fetch", fetchMock);
    renderWithRouter(<OrgAppsPage />, "/orgs/org-1/apps");

    expect(await screen.findByText("还没有组织应用")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "开通应用" })).toHaveLength(1);
  });
});

describe("member 视角（只读权限态）", () => {
  for (const [name, element, path] of [
    ["成员", <OrgMembersPage key="m" />, "/orgs/org-1"],
    ["邀请", <OrgInvitationsPage key="i" />, "/orgs/org-1/invitations"],
    ["应用", <OrgAppsPage key="a" />, "/orgs/org-1/apps"],
  ] as const) {
    it(`${name}页：不发成员/邀请/应用 API，不出现 ErrorState，给权限说明与返回入口`, async () => {
      fetchMock.mockImplementation(baseHandler({ orgs: [MEMBER] }));
      vi.stubGlobal("fetch", fetchMock);
      renderWithRouter(element, path);

      expect(await screen.findByText(/只有所有者或管理员可以/)).toBeInTheDocument();
      expect(screen.queryByText(/暂时无法加载/)).toBeNull();
      expect(screen.queryByRole("alert")).toBeNull();
      expect(screen.queryByRole("table")).toBeNull();
      const blocked = routeCalls.filter(
        (c) =>
          c.url.endsWith("/members") ||
          c.url.endsWith("/invitations") ||
          c.url.endsWith("/apps"),
      );
      expect(blocked).toHaveLength(0);
      expect(screen.getAllByRole("button", { name: /返回/ }).length).toBeGreaterThan(0);
    });
  }
});

describe("MyOrgsPage 接受邀请与空态", () => {
  it("空态：页头不渲染主按钮，主按钮只有空态内 1 个（primary 按钮数量 ≤ 1）", async () => {
    fetchMock.mockImplementation(baseHandler({ orgs: [] }));
    vi.stubGlobal("fetch", fetchMock);
    renderWithRouter(<MyOrgsPage />, "/orgs");

    expect(await screen.findByText("还没有加入组织")).toBeInTheDocument();
    const primary = screen
      .getAllByRole("button")
      .filter((b) => b.getAttribute("data-variant") === "default" || !b.getAttribute("data-variant"));
    expect(primary.filter((b) => b.textContent?.includes("申请创建组织"))).toHaveLength(1);
    expect(screen.getByRole("button", { name: "接受邀请" })).toBeInTheDocument();
  });

  it("接受邀请：提交邀请码 POST /api/me/org-invitations/accept body {code} 并刷新我的组织", async () => {
    let accepted = false;
    fetchMock.mockImplementation(
      baseHandler({
        orgs: [],
        extra: (url, init) => {
          if (url === "/api/me/org-invitations/accept" && init.method === "POST") {
            accepted = true;
            return json({ ok: true, orgId: "org-1", role: "member", memberStatus: "active" });
          }
          if (url === "/api/me/orgs" && accepted) return json({ items: [MEMBER] });
          return null;
        },
      }),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderWithRouter(<MyOrgsPage />, "/orgs");

    await screen.findByText("还没有加入组织");
    fireEvent.click(screen.getByRole("button", { name: "接受邀请" }));
    const dialog = await screen.findByRole("dialog", { name: "接受邀请" });
    fireEvent.change(within(dialog).getByLabelText("邀请码"), {
      target: { value: "  ABCD-1234  " },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "接受邀请" }));

    await waitFor(() => {
      const call = routeCalls.find((c) => c.url === "/api/me/org-invitations/accept");
      expect(call?.method).toBe("POST");
      expect(call?.body).toEqual({ code: "ABCD-1234" });
    });
    expect(await screen.findByText("远山设计")).toBeInTheDocument();
  });

  it("接受邀请失败：展示服务端错误，弹层保留", async () => {
    fetchMock.mockImplementation(
      baseHandler({
        orgs: [],
        extra: (url, init) => {
          if (url === "/api/me/org-invitations/accept" && init.method === "POST") {
            return json({ code: "E_CONFLICT", message: "邀请码已过期" }, 409);
          }
          return null;
        },
      }),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderWithRouter(<MyOrgsPage />, "/orgs");

    await screen.findByText("还没有加入组织");
    fireEvent.click(screen.getByRole("button", { name: "接受邀请" }));
    const dialog = await screen.findByRole("dialog", { name: "接受邀请" });
    fireEvent.change(within(dialog).getByLabelText("邀请码"), { target: { value: "OLD-CODE" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "接受邀请" }));

    expect(await within(dialog).findByText("邀请码已过期")).toBeInTheDocument();
    expect(screen.getByRole("dialog", { name: "接受邀请" })).toBeInTheDocument();
  });

  it("被拒申请无原因：兜底显示「未通过原因：—」", async () => {
    fetchMock.mockImplementation(
      baseHandler({
        orgs: [],
        extra: (url) => {
          if (url === "/api/me/org-creation-requests") {
            return json({
              items: [
                {
                  id: "req-1",
                  name: "无原因申请",
                  status: "rejected",
                  rejectReason: null,
                  createdAt: "2026-12-20T00:00:00.000Z",
                },
              ],
            });
          }
          return null;
        },
      }),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderWithRouter(<MyOrgsPage />, "/orgs");

    expect(await screen.findByText("未通过原因：—")).toBeInTheDocument();
  });
});

describe("OrgSettingsPage 解散键入确认", () => {
  it("输入组织名不匹配时按钮禁用且不发送请求；匹配后 DELETE body confirmName", async () => {
    fetchMock.mockImplementation(baseHandler({ orgs: [OWNER] }));
    vi.stubGlobal("fetch", fetchMock);
    renderWithRouter(<OrgSettingsPage />, "/orgs/org-1/settings");

    fireEvent.click(await screen.findByRole("button", { name: "解散组织" }));
    const dialog = await screen.findByRole("alertdialog");
    const confirm = within(dialog).getByRole("button", { name: "解散组织" });
    expect(confirm).toBeDisabled();
    fireEvent.change(within(dialog).getByRole("textbox"), { target: { value: "错误名称" } });
    expect(confirm).toBeDisabled();
    fireEvent.click(confirm);
    expect(routeCalls.filter((c) => c.method === "DELETE")).toHaveLength(0);

    fireEvent.change(within(dialog).getByRole("textbox"), { target: { value: "远山设计" } });
    expect(confirm).toBeEnabled();
    fireEvent.click(confirm);
    await waitFor(() => {
      const call = routeCalls.find(
        (c) => c.method === "DELETE" && c.url === "/api/me/orgs/org-1",
      );
      expect(call?.body).toEqual({ confirmName: "远山设计" });
    });
  });
});

describe("触控热区 class", () => {
  it("390 触控目标包含 max-md:h-11 pointer-coarse:h-11", async () => {
    fetchMock.mockImplementation(baseHandler({ orgs: [OWNER] }));
    vi.stubGlobal("fetch", fetchMock);
    renderWithRouter(<MyOrgsPage />, "/orgs");

    const button = await screen.findByRole("button", { name: "进入组织" });
    expect(button.className).toContain("max-md:h-11");
    expect(button.className).toContain("pointer-coarse:h-11");
  });

  it("组织子页页签与操作按钮含 390 触控热区 class", async () => {
    fetchMock.mockImplementation(
      baseHandler({
        invitations: [
          { id: "inv-1", target: "bob", role: "member", status: "active" },
        ],
      }),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderWithRouter(<OrgInvitationsPage />, "/orgs/org-1/invitations");

    expect(await screen.findByText("bob")).toBeInTheDocument();
    /* 组织子页页签走 PageTabs：列表 h-8 + max-md:h-12，触发 h-full（47px ≥44）。 */
    const orgTabs = screen.getByRole("tablist", { name: "组织页面" });
    expect(orgTabs.className).toContain("h-8");
    expect(orgTabs.className).toContain("max-md:h-12");
    expect(orgTabs.closest('[data-slot="page-tabs-scroll"]')?.className).toContain("overflow-x-auto");
    const tab = screen.getAllByRole("tab", { hidden: true })[0];
    expect(tab?.className ?? "").toContain("h-full");
    expect(tab?.className ?? "").toContain("shrink-0");
    expect(screen.getByRole("button", { name: "吊销邀请" }).className).toContain("max-md:h-11");
  });
});
