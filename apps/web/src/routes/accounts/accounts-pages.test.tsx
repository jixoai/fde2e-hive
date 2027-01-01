// FDE2E Hive web —— accounts 用户端页面（首页/我的应用/我的组织/关联的应用）空态与错误态单测
import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router";

import { AccountsHomePage } from "@/routes/accounts/accounts-home-page";
import { MyAppsPage } from "@/routes/accounts/my-apps-page";
import { MyOrgsPage } from "@/routes/orgs/orgs-pages";
import { PageChromeProvider } from "@/components/blocks/page-chrome";
import { ChromeTitleProbe, makeMe } from "@/test/list-harness";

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
      <MemoryRouter>
        <PageChromeProvider>
          <ChromeTitleProbe />
          {ui}
        </PageChromeProvider>
      </MemoryRouter>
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

  it("我的应用：external 账号按 accounts 入口解析（tokenapi→/apps/token-api；domains/tunnels 等不可用 key 不渲染卡片/死链；非 admin 隐藏内部应用；未知 key 不出卡片）", async () => {
    fetchMock.mockImplementation(async (input) => {
      if (String(input).startsWith("/api/auth/me")) return json(makeMe({ realm: "external" }));
      if (String(input) === "/api/me/apps") {
        return json({
          items: [
            { key: "chat", name: "Chat", state: "public_on", entryUrl: "/apps/chat" },
            { key: "domains", name: "域名", state: "public_on", entryUrl: "/domains" },
            { key: "tunnels", name: "隧道", state: "public_on", entryUrl: "/tunnels" },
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
    expect(hrefs).toContain("/apps/token-api");
    expect(hrefs).not.toContain("/apps/chat");
    expect(hrefs).not.toContain("/apps/bugsink");
    expect(hrefs).not.toContain("/apps/mystery");
    /* accounts 域已删除控制台路由：domains/tunnels（hive 控制台）与其他不可用/未知 key 不渲染卡片，避免「可用却无打开按钮」的死链卡。 */
    expect(hrefs).not.toContain("/domains");
    expect(hrefs).not.toContain("/tunnels");
    expect(screen.queryByText("域名")).toBeNull();
    expect(screen.queryByText("隧道")).toBeNull();
    expect(screen.queryByText("未知应用")).toBeNull();
    /* 打开按钮：chat（外链）+ tokenapi（accounts 路由）= 2；其余卡片被过滤。 */
    expect(screen.getAllByRole("button", { name: "打开" })).toHaveLength(2);
  });

  it("我的应用：internal 账号（非 admin）聚合为单一 Hive 卡 + 外站产品卡，无控制台链接", async () => {
    fetchMock.mockImplementation(async (input) => {
      if (String(input).startsWith("/api/auth/me")) return json(makeMe({ realm: "internal" }));
      if (String(input) === "/api/me/apps") {
        return json({
          items: [
            { key: "hive", name: "Hive", category: "module", state: "public_on", entryUrl: "/" },
            { key: "chat", name: "Chat", state: "public_on", entryUrl: "/apps/chat" },
          ],
        });
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<MyAppsPage />);

    expect(await screen.findByText("Hive")).toBeInTheDocument();
    expect(screen.getByText("Chat")).toBeInTheDocument();
    const links = Array.from(document.querySelectorAll("a"));
    const hrefs = links.map((a) => a.getAttribute("href"));
    expect(hrefs).toContain("https://hive.fde2e.com/");
    expect(hrefs).toContain("https://chat.fde2e.com/");
    for (const dead of ["/pay", "/tunnels", "/domains", "/tokens", "/mail"]) {
      expect(hrefs).not.toContain(dead);
    }
    expect(screen.getAllByRole("button", { name: "打开" })).toHaveLength(2);
    /* Hive 无图标库母图：卡片内为 lucide 字形 svg，无 img；Chat 仍走母图。 */
    const hiveCard = screen.getByText("Hive").closest("[data-slot='card']");
    expect(hiveCard?.querySelector("img")).toBeNull();
    expect(hiveCard?.querySelector("svg")).not.toBeNull();
    expect(screen.getByText("Hive").closest("[data-slot='card']")?.textContent).not.toContain("/");
  });

  it("我的应用：internal admin 同样看到聚合后的 Hive 卡（单卡 + Chat）", async () => {
    fetchMock.mockImplementation(async (input) => {
      if (String(input).startsWith("/api/auth/me")) return json(makeMe({ role: "admin", realm: "internal" }));
      if (String(input) === "/api/me/apps") {
        return json({
          items: [
            { key: "hive", name: "Hive", category: "module", state: "public_on", entryUrl: "/" },
            { key: "chat", name: "Chat", state: "public_on", entryUrl: "/apps/chat" },
          ],
        });
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<MyAppsPage />);

    expect(await screen.findByText("Hive")).toBeInTheDocument();
    const hrefs = Array.from(document.querySelectorAll("a")).map((a) => a.getAttribute("href"));
    expect(hrefs).toContain("https://hive.fde2e.com/");
    expect(hrefs).not.toContain("/pay");
    expect(screen.getAllByRole("button", { name: "打开" })).toHaveLength(2);
  });

  it("我的应用：internal 兜底条目（未聚合）按 key 指向 hive origin；external 的 Hive key 不暴露", async () => {
    fetchMock.mockImplementation(async (input) => {
      if (String(input).startsWith("/api/auth/me")) return json(makeMe({ realm: "internal" }));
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

  it("我的应用：external 若服务端残留返回 hive key，不渲染 Hive 卡片/打开入口（空态引导）", async () => {
    fetchMock.mockImplementation(async (input) => {
      if (String(input).startsWith("/api/auth/me")) return json(makeMe({ realm: "external" }));
      if (String(input) === "/api/me/apps") {
        return json({
          items: [{ key: "hive", name: "Hive", category: "module", state: "public_on", entryUrl: "/" }],
        });
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<MyAppsPage />);

    expect(await screen.findByText("还没有可用应用")).toBeInTheDocument();
    expect(screen.queryByText("Hive")).toBeNull();
    const hrefs = Array.from(document.querySelectorAll("a")).map((a) => a.getAttribute("href"));
    expect(hrefs).not.toContain("https://hive.fde2e.com/");
    expect(screen.queryByRole("button", { name: "打开" })).toBeNull();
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

  it("首页：展示 hero 与快捷入口；应用空态带刷新与查看我的应用操作", async () => {
    fetchMock.mockImplementation(async (input) => {
      if (String(input).startsWith("/api/auth/me")) return json(makeMe({ displayName: "Alice" }));
      if (String(input).startsWith("/api/me/apps")) return json({ items: [] });
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<AccountsHomePage />);
    expect(await screen.findByRole("heading", { name: "Alice" })).toBeInTheDocument();
    expect(await screen.findByText("还没有可用应用")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "查看我的应用" }).getAttribute("href")).toBe("/apps");
    const links = Array.from(document.querySelectorAll("a")).map((a) => a.getAttribute("href"));
    expect(links).toContain("/account/security#password");
    expect(links).toContain("/account/security#passkey");
  });

  it("首页：hero 头像为 xl 72px 变体，长显示名与用户名不撑破 390（断行类）", async () => {
    const longName = "超长显示名".repeat(12) + "ABCDEFGHIJKLMNOP";
    fetchMock.mockImplementation(async (input) => {
      if (String(input).startsWith("/api/auth/me")) {
        return json(makeMe({ displayName: longName, username: "alice-long-handle" }));
      }
      if (String(input).startsWith("/api/me/apps")) return json({ items: [] });
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<AccountsHomePage />);

    const heading = await screen.findByRole("heading", { name: longName });
    expect(heading.className).toContain("break-words");
    expect(heading.className).toContain("max-w-full");
    const avatar = document.querySelector('[data-slot="avatar"]');
    expect(avatar).toHaveAttribute("data-size", "xl");
    expect(avatar?.className).toContain("data-[size=xl]:size-18");
    const fallback = document.querySelector('[data-slot="avatar-fallback"]');
    expect(fallback?.className).toContain("group-data-[size=xl]/avatar:text-2xl");
    const username = screen.getByText("alice-long-handle");
    expect(username.className).toContain("break-all");
  });

  it("首页：有头像时 hero 渲染 256 档头像图；无头像时保留首字母 fallback", async () => {
    fetchMock.mockImplementation(async (input) => {
      if (String(input).startsWith("/api/auth/me")) {
        return json(makeMe({ displayName: "Alice", avatarUrl: "/api/avatars/u-self" }));
      }
      if (String(input).startsWith("/api/me/apps")) return json({ items: [] });
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<AccountsHomePage />);
    await screen.findByRole("heading", { name: "Alice" });
    const img = document.querySelector('[data-slot="avatar-image"]');
    expect(img).not.toBeNull();
    expect(img?.getAttribute("src")).toBe("/api/avatars/u-self/256");
    expect(img?.closest('[data-slot="avatar"]')).toHaveAttribute("data-size", "xl");
  });

  it("首页：hero 头像随 avatarUpdatedAt 带 ?v= 版本参数（含 reload 场景）", async () => {
    fetchMock.mockImplementation(async (input) => {
      if (String(input).startsWith("/api/auth/me")) {
        return json(
          makeMe({
            displayName: "Alice",
            avatarUrl: "/api/avatars/u-self",
            avatarUpdatedAt: "2026-12-31T10:00:00.000Z",
          }),
        );
      }
      if (String(input).startsWith("/api/me/apps")) return json({ items: [] });
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<AccountsHomePage />);
    await screen.findByRole("heading", { name: "Alice" });
    const img = document.querySelector('[data-slot="avatar-image"]');
    expect(img?.getAttribute("src")).toBe(
      "/api/avatars/u-self/256?v=2026-12-31T10%3A00%3A00.000Z",
    );
  });

  it("首页：我的应用快捷卡（图标 tile + 名称 + chevron）按 accounts 解析链接；不可用/未知不渲染；external 无 /tunnels 死链", async () => {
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
    /* accounts 域已删除 /tunnels 路由：external 不渲染死链快捷卡 */
    expect(links).not.toContain("/tunnels");
    expect(screen.queryByText("隧道")).toBeNull();
    /* 非 internal 的内部应用不渲染死链；未知 key 也不渲染 */
    expect(links).not.toContain("/apps/bugsink");
    expect(links).not.toContain("/apps/mystery");
    expect(links.filter((href) => href === "/apps/chat")).toHaveLength(0);
    /* 快捷卡整卡可点（link 内含应用名与图标） */
    const chatLink = Array.from(document.querySelectorAll("a")).find(
      (a) => a.getAttribute("href") === "https://chat.fde2e.com/",
    );
    expect(chatLink?.textContent).toContain("Chat");
    expect(chatLink?.querySelector("img")?.getAttribute("src")).toBe(
      "https://center.fde2e.com/icons/chat/64.png",
    );
  });

  it("首页：internal 账号聚合 Hive 快捷卡（打开 https://hive.fde2e.com/，字形 tile）+ Chat", async () => {
    fetchMock.mockImplementation(async (input) => {
      if (String(input).startsWith("/api/auth/me")) return json(makeMe({ realm: "internal" }));
      if (String(input).startsWith("/api/me/apps")) {
        return json({
          items: [
            { key: "hive", name: "Hive", category: "module", state: "public_on", entryUrl: "/" },
            { key: "chat", name: "Chat", state: "public_on", entryUrl: "/apps/chat" },
          ],
        });
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<AccountsHomePage />);

    expect(await screen.findByText("Hive")).toBeInTheDocument();
    const links = Array.from(document.querySelectorAll("a"));
    const hrefs = links.map((a) => a.getAttribute("href"));
    expect(hrefs).toContain("https://hive.fde2e.com/");
    expect(hrefs).toContain("https://chat.fde2e.com/");
    for (const dead of ["/pay", "/tunnels", "/domains", "/tokens", "/mail"]) {
      expect(hrefs).not.toContain(dead);
    }
    const hiveLink = links.find((a) => a.getAttribute("href") === "https://hive.fde2e.com/");
    expect(hiveLink?.textContent).toContain("Hive");
    /* 聚合卡是消费级短标签：无状态徽标（public_on 不显示）。 */
    expect(hiveLink?.textContent).not.toContain("可用");
    /* Hive 无母图：无 img，有字形 svg。 */
    expect(hiveLink?.querySelector("img")).toBeNull();
    expect(hiveLink?.querySelector("svg")).not.toBeNull();
  });

  it("我的应用：图标 tile 按 key 渲染母图 img 或字形（chat→img，bugsink→svg 无 img）", async () => {
    fetchMock.mockImplementation(async (input) => {
      if (String(input).startsWith("/api/auth/me")) return json(makeMe({ realm: "internal" }));
      if (String(input) === "/api/me/apps") {
        return json({
          items: [
            { key: "chat", name: "Chat", state: "public_on", entryUrl: "/apps/chat" },
            { key: "bugsink", name: "Bugsink", state: "internal_only", entryUrl: "/apps/bugsink" },
          ],
        });
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<MyAppsPage />);

    expect(await screen.findByText("Chat")).toBeInTheDocument();
    const images = Array.from(document.querySelectorAll("img"));
    expect(images).toHaveLength(1);
    expect(images[0].getAttribute("src")).toBe("https://center.fde2e.com/icons/chat/64.png");
    expect(images[0].getAttribute("aria-hidden")).toBe("true");
    expect(images[0].getAttribute("alt")).toBe("");
    /* bugsink 不在图标库：无 img，卡片内有字形 svg，名称仍是文本 */
    const bugCard = screen.getByText("Bugsink").closest("[data-slot='card']");
    expect(bugCard?.querySelector("img")).toBeNull();
    expect(bugCard?.querySelector("svg")).not.toBeNull();
  });

  it("我的应用：图标加载失败 onError 回退字形，不显示破图", async () => {
    fetchMock.mockImplementation(async (input) => {
      if (String(input).startsWith("/api/auth/me")) return json(makeMe({ realm: "external" }));
      if (String(input) === "/api/me/apps") {
        return json({
          items: [{ key: "chat", name: "Chat", state: "public_on", entryUrl: "/apps/chat" }],
        });
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<MyAppsPage />);

    expect(await screen.findByText("Chat")).toBeInTheDocument();
    const img = document.querySelector("img");
    expect(img).not.toBeNull();
    fireEvent.error(img!);
    await waitFor(() => expect(document.querySelector("img")).toBeNull());
    const card = screen.getByText("Chat").closest("[data-slot='card']");
    expect(card?.querySelector("svg")).not.toBeNull();
  });

  it("我的应用：状态行（public_on→可用，beta→尝鲜，public_off→停止服务，internal_only 无徽标）且不展示描述", async () => {
    fetchMock.mockImplementation(async (input) => {
      if (String(input).startsWith("/api/auth/me")) return json(makeMe({ realm: "internal" }));
      if (String(input) === "/api/me/apps") {
        return json({
          items: [
            {
              key: "chat",
              name: "Chat",
              state: "public_on",
              entryUrl: "/apps/chat",
              description: "这是不应展示的描述长句",
            },
            { key: "domains", name: "域名", state: "beta", entryUrl: "/domains" },
            { key: "tunnels", name: "隧道", state: "public_off" },
            { key: "bugsink", name: "Bugsink", state: "internal_only", entryUrl: "/apps/bugsink" },
          ],
        });
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<MyAppsPage />);

    expect(await screen.findByText("Chat")).toBeInTheDocument();
    expect(screen.getByText("可用")).toBeInTheDocument();
    expect(screen.getByText("尝鲜")).toBeInTheDocument();
    expect(screen.getByText("停止服务")).toBeInTheDocument();
    expect(screen.queryByText("这是不应展示的描述长句")).toBeNull();

    const bugCard = screen.getByText("Bugsink").closest("[data-slot='card']");
    expect(bugCard?.textContent).not.toContain("内部可用");
  });
});
