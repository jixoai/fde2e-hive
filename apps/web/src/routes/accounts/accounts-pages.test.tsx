// FDE2E Hive web —— accounts 用户端页面（首页/我的应用/我的组织/关联的应用）空态与错误态单测
import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router";

import { AccountsHomePage } from "@/routes/accounts/accounts-home-page";
import { MyAppsPage } from "@/routes/accounts/my-apps-page";
import { MyOrgsPage } from "@/routes/orgs/orgs-pages";
import { makeMe } from "@/test/list-harness";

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

describe("accounts 用户端页面", () => {
  it("我的应用：只渲染服务端返回的可用应用；空列表给引导空态", async () => {
    fetchMock.mockImplementation(async (input) => {
      if (String(input).startsWith("/api/auth/me")) return json(makeMe({ realm: "external" }));
      if (String(input) === "/api/me/apps") return json({ items: [] });
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<MyAppsPage />);
    expect(await screen.findByText("还没有可用应用")).toBeInTheDocument();
    expect(screen.queryByText(/联系管理员开通/)).toBeNull();
  });

  it("我的应用：可用应用带打开入口；停止服务应用给状态入口", async () => {
    fetchMock.mockImplementation(async (input) => {
      if (String(input).startsWith("/api/auth/me")) return json(makeMe({ realm: "external" }));
      if (String(input) === "/api/me/apps") {
        return json({
          items: [
            { key: "chat", name: "Chat", state: "public_on", entryUrl: "https://chat.fde2e.com" },
            { key: "tunnels", name: "隧道与域名自助", state: "public_off" },
          ],
        });
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<MyAppsPage />);
    expect(await screen.findByText("Chat")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "打开" })).toBeInTheDocument();
    expect(screen.getByText("隧道与域名自助")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "查看状态" })).toBeInTheDocument();
  });

  it("我的应用：按 accounts 入口解析（domains→/domains、tokenapi→/apps/token-api、非 admin 隐藏内部应用、未知 key 不出链接）", async () => {
    fetchMock.mockImplementation(async (input) => {
      if (String(input).startsWith("/api/auth/me")) return json(makeMe({ realm: "external" }));
      if (String(input) === "/api/me/apps") {
        return json({
          items: [
            { key: "chat", name: "Chat", state: "public_on", entryUrl: "/apps/chat" },
            { key: "domains", name: "域名", state: "public_on", entryUrl: "/domains" },
            { key: "tokenapi", name: "TokenAPI", state: "public_on", entryUrl: "/apps/token-api" },
            { key: "bugsink", name: "Bugsink", state: "internal_only", entryUrl: "/apps/bugsink" },
            { key: "mystery", name: "未知应用", state: "public_on", entryUrl: "/apps/mystery" },
          ],
        });
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<MyAppsPage />);

    expect(await screen.findByText("Chat")).toBeInTheDocument();
    const hrefs = Array.from(document.querySelectorAll("a")).map((a) => a.getAttribute("href"));
    expect(hrefs).toContain("https://chat.fde2e.com/");
    expect(hrefs).toContain("/domains");
    expect(hrefs).toContain("/apps/token-api");
    expect(hrefs).not.toContain("/apps/chat");
    expect(hrefs).not.toContain("/apps/bugsink");
    expect(hrefs).not.toContain("/apps/mystery");
    /* 未知应用卡片仍在，但无打开按钮死链 */
    expect(screen.getByText("未知应用")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "打开" })).toHaveLength(3);
  });

  it("我的应用：internal admin 的内部应用指向 hive origin", async () => {
    fetchMock.mockImplementation(async (input) => {
      if (String(input).startsWith("/api/auth/me")) return json(makeMe({ role: "admin", realm: "internal" }));
      if (String(input) === "/api/me/apps") {
        return json({
          items: [{ key: "bugsink", name: "Bugsink", state: "internal_only", entryUrl: "/apps/bugsink" }],
        });
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<MyAppsPage />);

    expect(await screen.findByText("Bugsink")).toBeInTheDocument();
    const hrefs = Array.from(document.querySelectorAll("a")).map((a) => a.getAttribute("href"));
    expect(hrefs).toContain("https://hive.fde2e.com/apps/bugsink");
  });

  it("我的应用：接口失败 -> 可重试错误态", async () => {
    fetchMock.mockImplementation(async (input) => {
      if (String(input).startsWith("/api/auth/me")) return json(makeMe({ realm: "external" }));
      if (String(input) === "/api/me/apps") {
        return json({ code: "E_INTERNAL", message: "服务异常" }, 500);
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<MyAppsPage />);
    expect(await screen.findByText("应用暂时无法加载")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重试" })).toBeInTheDocument();
  });

  it("我的组织：无组织且无申请时给「申请创建组织」空态", async () => {
    fetchMock.mockImplementation(async (input) => {
      const url = String(input);
      if (url === "/api/me/orgs") return json({ items: [] });
      if (url === "/api/me/org-creation-requests") return json({ items: [] });
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<MyOrgsPage />);
    expect(await screen.findByText("还没有加入组织")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "申请创建组织" }).length).toBeGreaterThan(0);
    expect(screen.queryByRole("button", { name: "创建组织" })).toBeNull();
  });

  it("我的组织：提交申请后显示待审核与撤销按钮，且页头不再有主按钮", async () => {
    const requests: Array<Record<string, unknown>> = [];
    let posted = false;
    fetchMock.mockImplementation(async (input, init) => {
      const url = String(input);
      if (url === "/api/me/orgs") return json({ items: [] });
      if (url === "/api/me/org-creation-requests" && (init as RequestInit | undefined)?.method === "POST") {
        posted = true;
        const body = JSON.parse(String((init as RequestInit | undefined)?.body));
        expect(body).toEqual({ name: "远山设计", note: "团队协作使用 Chat" });
        requests.push({
          id: "oreq-1",
          name: "远山设计",
          note: "团队协作使用 Chat",
          status: "pending",
          createdAt: "2026-12-29T10:00:00.000Z",
        });
        return json({ ok: true });
      }
      if (url === "/api/me/org-creation-requests") return json({ items: requests });
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<MyOrgsPage />);
    expect(await screen.findByText("还没有加入组织")).toBeInTheDocument();

    fireEvent.click(screen.getAllByRole("button", { name: "申请创建组织" })[0]);
    const dialog = await screen.findByRole("dialog", { name: "申请创建组织" });
    fireEvent.change(within(dialog).getByLabelText("组织名称"), { target: { value: "远山设计" } });
    fireEvent.change(within(dialog).getByLabelText(/用途说明/), { target: { value: "团队协作使用 Chat" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "提交申请" }));

    expect(await screen.findByText("待审核")).toBeInTheDocument();
    expect(posted).toBe(true);
    expect(screen.getByRole("button", { name: "撤销申请" })).toBeInTheDocument();
    /* 有 pending 时页头不显示主按钮（只剩空态之外无「申请创建组织」） */
    expect(screen.queryByRole("button", { name: "申请创建组织" })).toBeNull();
  });

  it("我的组织：被拒申请显示原因并可重新申请；撤销按钮不在", async () => {
    fetchMock.mockImplementation(async (input) => {
      const url = String(input);
      if (url === "/api/me/orgs") return json({ items: [] });
      if (url === "/api/me/org-creation-requests") {
        return json({
          items: [
            {
              id: "oreq-2",
              name: "远山设计室",
              status: "rejected",
              rejectReason: "名称与已有组织过于接近，请更换名称后重新申请。",
              createdAt: "2026-12-25T10:00:00.000Z",
            },
            {
              id: "oreq-3",
              name: "已撤销申请",
              status: "withdrawn",
              createdAt: "2026-12-24T10:00:00.000Z",
            },
          ],
        });
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<MyOrgsPage />);

    expect(await screen.findByText("远山设计室")).toBeInTheDocument();
    expect(screen.getByText("未通过")).toBeInTheDocument();
    expect(screen.getByText(/未通过原因：名称与已有组织过于接近/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重新申请" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "申请创建组织" })).toBeInTheDocument();
    expect(screen.queryByText("已撤销申请")).toBeNull();
  });

  it("我的组织：组织卡不显示「正常」，显示成员进度与「进入组织」", async () => {
    fetchMock.mockImplementation(async (input) => {
      const url = String(input);
      if (url === "/api/me/orgs") {
        return json({
          items: [
            {
              id: "org-1",
              name: "远山设计",
              role: "owner",
              status: "active",
              seatLimit: 5,
              seatsUsed: 2,
              memberCount: 2,
            },
          ],
        });
      }
      if (url === "/api/me/org-creation-requests") return json({ items: [] });
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<MyOrgsPage />);

    expect(await screen.findByText("远山设计")).toBeInTheDocument();
    expect(screen.queryByText("正常")).toBeNull();
    expect(screen.queryByText("生效中")).toBeNull();
    expect(screen.getByText("所有者")).toBeInTheDocument();
    expect(screen.getByText("成员 2 / 5")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "进入组织" })).toBeInTheDocument();
    expect(screen.getByRole("progressbar")).toBeInTheDocument();
  });

  it("首页：展示账号与应用空态（不造假数据），空态带刷新与查看我的应用操作", async () => {
    fetchMock.mockImplementation(async (input) => {
      if (String(input).startsWith("/api/auth/me")) return json(makeMe({ displayName: "Alice" }));
      if (String(input).startsWith("/api/me/apps")) return json({ items: [] });
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<AccountsHomePage />);
    expect(await screen.findByText("你好，Alice")).toBeInTheDocument();
    expect(await screen.findByText("还没有可用应用")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "查看我的应用" }).getAttribute("href")).toBe("/apps");
  });

  it("首页：应用入口按 accounts 解析（chat → 产品 origin，tunnels → accounts 路由），不直接使用管理端 entryUrl", async () => {
    fetchMock.mockImplementation(async (input) => {
      if (String(input).startsWith("/api/auth/me")) return json(makeMe({ realm: "external" }));
      if (String(input).startsWith("/api/me/apps")) {
        return json({
          items: [
            { key: "chat", name: "Chat", state: "public_on", entryUrl: "/apps/chat" },
            { key: "tunnels", name: "隧道", state: "public_on", entryUrl: "/tunnels" },
            { key: "bugsink", name: "Bugsink", state: "internal_only", entryUrl: "/apps/bugsink" },
            { key: "mystery", name: "未知", state: "public_on", entryUrl: "/apps/mystery" },
          ],
        });
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<AccountsHomePage />);

    expect(await screen.findByText("Chat")).toBeInTheDocument();
    const links = Array.from(document.querySelectorAll("a")).map((a) => a.getAttribute("href"));
    expect(links).toContain("https://chat.fde2e.com/");
    expect(links).toContain("/tunnels");
    /* 非 internal admin 的内部应用不渲染死链；未知 key 也不渲染 */
    expect(links).not.toContain("/apps/bugsink");
    expect(links).not.toContain("/apps/mystery");
    expect(links.filter((href) => href === "/apps/chat")).toHaveLength(0);
  });
});
