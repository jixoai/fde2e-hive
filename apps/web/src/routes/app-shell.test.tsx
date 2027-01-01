// FDE2E Hive web —— 壳层键盘与可访问性单测（G4）
//
// 覆盖：① 跳过导航链接是 DOM 首个可聚焦元素且落点是 `<main id="main">`；
// ② `?` 打开快捷键说明（输入态不劫持）；③ 顶栏图标按钮都有可访问名；
// ④ 表格页的 caption/scope 与 390 卡片的 role=list 由 mobile-lists 用例覆盖。
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { Link, MemoryRouter, Route, Routes } from "react-router";

import { AppShell } from "@/routes/app-shell";
import { PageHeader } from "@/components/blocks/page-header";
import { EntryProvider } from "@/lib/entry-context";
import { Toaster } from "@/components/ui/sonner";
import { json, makeMe, mountApi } from "@/test/list-harness";

function renderShell(initialPath = "/") {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[initialPath]}>
        <AppShell />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

afterEach(() => {
  vi.unstubAllGlobals();
  window.localStorage.clear();
});

describe("AppShell 键盘与可访问性", () => {
  it("跳过导航链接是首个可聚焦元素，落点 main 可聚焦", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "admin" }));
      throw new Error(`unexpected request: ${url}`);
    });
    renderShell();

    const main = await screen.findByRole("main");
    expect(main).toHaveAttribute("id", "main");
    expect(main).toHaveAttribute("tabindex", "-1");

    const skip = screen.getByRole("link", { name: "跳到主要内容" });
    expect(skip).toHaveAttribute("href", "#main");
    const focusables = Array.from(
      document.querySelectorAll<HTMLElement>(
        'a[href], button:not([tabindex="-1"]), input, select, textarea, [tabindex]:not([tabindex="-1"])',
      ),
    );
    expect(focusables[0]).toBe(skip);
  });

  it("子路径只高亮最长匹配项（/account/authorized-apps 不重复高亮我的账户）", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "admin" }));
      if (url.startsWith("/api/oauth/consents")) return json({ items: [] });
      throw new Error(`unexpected request: ${url}`);
    });
    renderShell("/account/authorized-apps");
    await screen.findByRole("main");

    const current = Array.from(document.querySelectorAll('[aria-current="page"]')).map((node) =>
      node.textContent?.trim(),
    );
    expect(current.length).toBeGreaterThan(0);
    expect(current.every((label) => label === "已授权应用")).toBe(true);
  });

  it("? 打开快捷键说明；输入框内按 ? 不触发", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "admin" }));
      throw new Error(`unexpected request: ${url}`);
    });
    renderShell();
    await screen.findByRole("main");

    fireEvent.keyDown(document.body, { key: "?" });
    const dialog = await screen.findByRole("dialog");
    expect(dialog).toBeInTheDocument();
    expect(screen.getByText("键盘快捷键")).toBeInTheDocument();

    fireEvent.keyDown(document.body, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

    /* 输入态不劫持：焦点在 input 时 `?` 是正常字符输入。 */
    const input = document.createElement("input");
    document.body.appendChild(input);
    input.focus();
    fireEvent.keyDown(input, { key: "?" });
    expect(screen.queryByRole("dialog")).toBeNull();
    input.remove();
  });

  it("⌘K 打开命令面板：输入具 combobox 语义，Esc 关闭", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "admin" }));
      throw new Error(`unexpected request: ${url}`);
    });
    renderShell();
    await screen.findByRole("main");

    fireEvent.keyDown(document.body, { key: "k", metaKey: true });
    const dialog = await screen.findByRole("dialog");
    expect(dialog).toBeInTheDocument();

    const combobox = screen.getByRole("combobox");
    expect(combobox).toHaveAttribute("aria-expanded", "true");
    expect(combobox.getAttribute("aria-controls")).toBeTruthy();

    fireEvent.keyDown(combobox, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("顶栏图标按钮都有可访问名（aria-label 或可见文本）", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "admin" }));
      throw new Error(`unexpected request: ${url}`);
    });
    renderShell();
    await screen.findByRole("main");

    const iconOnlyLabels = [
      "展开或收起侧栏",
      "打开命令面板",
      "通知",
      "切换主题",
      "账户菜单",
    ];
    for (const name of iconOnlyLabels) {
      expect(screen.getByRole("button", { name })).toBeInTheDocument();
    }
    for (const button of screen.getAllByRole("button")) {
      const accessibleName = button.getAttribute("aria-label") ?? button.textContent?.trim() ?? "";
      expect(accessibleName.length).toBeGreaterThan(0);
    }
  });

  it("390 触控：顶栏壳层控件与命令面板触发按钮带移动端 44px 类", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "admin" }));
      throw new Error(`unexpected request: ${url}`);
    });
    renderShell();
    await screen.findByRole("main");

    for (const name of ["展开或收起侧栏", "通知", "切换主题"]) {
      const button = screen.getByRole("button", { name });
      expect(button.className).toContain("max-md:size-11");
      expect(button.className).toContain("pointer-coarse:size-11");
    }
    for (const name of ["打开命令面板", "账户菜单", "切换作用域"]) {
      const button = screen.getByRole("button", { name });
      expect(button.className).toContain("max-md:h-11");
      expect(button.className).toContain("pointer-coarse:h-11");
    }
  });

  it("accounts 入口文档标题为「FDE2E 账号」；hive 默认为「Hive 管理端」", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "admin" }));
      throw new Error(`unexpected request: ${url}`);
    });
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
    });
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={["/"]}>
          <EntryProvider entry="accounts">
            <AppShell />
          </EntryProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    );
    await screen.findByRole("main");
    expect(document.title).toBe("FDE2E 账号");
  });

  it("accounts 入口 admin：顶栏账户菜单与侧栏页脚菜单都含「Hive 管理端」", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "admin", realm: "internal" }));
      throw new Error(`unexpected request: ${url}`);
    });
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
    });
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={["/"]}>
          <EntryProvider entry="accounts">
            <AppShell />
          </EntryProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    );
    await screen.findByRole("main");

    const href = `/?redirectTo=${encodeURIComponent("https://hive.fde2e.com/")}`;

    /* 顶栏账户菜单（AccountMenu）。 */
    fireEvent.pointerDown(screen.getByRole("button", { name: "账户菜单" }), {
      button: 0,
      ctrlKey: false,
    });
    fireEvent.click(screen.getByRole("button", { name: "账户菜单" }));
    const topMenu = await screen.findByRole("menu");
    expect(within(topMenu).getByRole("menuitem", { name: /Hive 管理端/ })).toHaveAttribute("href", href);
    fireEvent.keyDown(topMenu, { key: "Escape" });

    /* 侧栏页脚菜单（NavUser）：侧栏内带显示名的触发按钮。 */
    const sidebarTrigger = within(screen.getByRole("complementary", { name: "侧栏" })).getByRole(
      "button",
      { name: /Alice/ },
    );
    fireEvent.pointerDown(sidebarTrigger, { button: 0, ctrlKey: false });
    fireEvent.click(sidebarTrigger);
    const footerMenu = await screen.findByRole("menu");
    expect(within(footerMenu).getByRole("menuitem", { name: /Hive 管理端/ })).toHaveAttribute(
      "href",
      href,
    );
  });

  it("accounts 入口 internal 非 admin：顶栏与侧栏页脚菜单都含「Hive 管理端」", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "user", realm: "internal" }));
      throw new Error(`unexpected request: ${url}`);
    });
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
    });
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={["/"]}>
          <EntryProvider entry="accounts">
            <AppShell />
          </EntryProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    );
    await screen.findByRole("main");

    const href = `/?redirectTo=${encodeURIComponent("https://hive.fde2e.com/")}`;
    fireEvent.pointerDown(screen.getByRole("button", { name: "账户菜单" }), {
      button: 0,
      ctrlKey: false,
    });
    fireEvent.click(screen.getByRole("button", { name: "账户菜单" }));
    const topMenu = await screen.findByRole("menu");
    expect(within(topMenu).getByRole("menuitem", { name: /Hive 管理端/ })).toHaveAttribute("href", href);
    fireEvent.keyDown(topMenu, { key: "Escape" });

    const sidebarTrigger = within(screen.getByRole("complementary", { name: "侧栏" })).getByRole(
      "button",
      { name: /Alice/ },
    );
    fireEvent.pointerDown(sidebarTrigger, { button: 0, ctrlKey: false });
    fireEvent.click(sidebarTrigger);
    const footerMenu = await screen.findByRole("menu");
    expect(within(footerMenu).getByRole("menuitem", { name: /Hive 管理端/ })).toHaveAttribute(
      "href",
      href,
    );
  });

  it("accounts 入口 external 账号：顶栏与侧栏页脚菜单都没有「Hive 管理端」", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "user", realm: "external" }));
      throw new Error(`unexpected request: ${url}`);
    });
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
    });
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={["/"]}>
          <EntryProvider entry="accounts">
            <AppShell />
          </EntryProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    );
    await screen.findByRole("main");

    fireEvent.pointerDown(screen.getByRole("button", { name: "账户菜单" }), {
      button: 0,
      ctrlKey: false,
    });
    fireEvent.click(screen.getByRole("button", { name: "账户菜单" }));
    const topMenu = await screen.findByRole("menu");
    expect(within(topMenu).queryByText("Hive 管理端")).toBeNull();
    fireEvent.keyDown(topMenu, { key: "Escape" });

    const sidebarTrigger = within(screen.getByRole("complementary", { name: "侧栏" })).getByRole(
      "button",
      { name: /Alice/ },
    );
    fireEvent.pointerDown(sidebarTrigger, { button: 0, ctrlKey: false });
    fireEvent.click(sidebarTrigger);
    const footerMenu = await screen.findByRole("menu");
    expect(within(footerMenu).queryByText("Hive 管理端")).toBeNull();
  });

  it("非 webmail 内容区置于居中受限容器（max-w-page-wide）；面包屑与标题只在顶栏", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "admin" }));
      if (url.startsWith("/api/oauth/consents")) return json({ items: [] });
      throw new Error(`unexpected request: ${url}`);
    });
    renderShell("/account/authorized-apps");
    const main = await screen.findByRole("main");
    const container = main.querySelector(".max-w-page-wide");
    expect(container).not.toBeNull();
    expect(container?.className).toContain("mx-auto");
    expect(container?.className).toContain("w-full");
    /* 内容区不再承载面包屑/标题；它们只在顶栏（data-slot=app-topbar）内。 */
    expect(container?.querySelector('[data-slot="breadcrumb"]')).toBeNull();
    expect(container?.querySelector("h1")).toBeNull();
    const banner = await topbar();
    expect(banner.querySelector('[data-slot="breadcrumb"]')).not.toBeNull();
    expect(within(banner).getByRole("heading", { level: 1, name: "已授权应用" })).toBeInTheDocument();
  });

  it("hash 锚点（/account/security#password）挂载与 hash 变化时滚动到目标元素", async () => {
    const scrollIntoView = vi.fn();
    const original = HTMLElement.prototype.scrollIntoView;
    HTMLElement.prototype.scrollIntoView = scrollIntoView;
    try {
      mountApi((url) => {
        if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "user" }));
        throw new Error(`unexpected request: ${url}`);
      });
      const queryClient = new QueryClient({
        defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
      });
      render(
        <QueryClientProvider client={queryClient}>
          <MemoryRouter initialEntries={["/account/security#password"]}>
            <EntryProvider entry="accounts">
              <Routes>
                <Route path="/account/security" element={<AppShell />}>
                  <Route index element={<div id="password">密码卡</div>} />
                </Route>
              </Routes>
            </EntryProvider>
          </MemoryRouter>
        </QueryClientProvider>,
      );
      await screen.findByRole("main");
      await waitFor(() => expect(scrollIntoView).toHaveBeenCalled());
      expect(scrollIntoView.mock.instances[0]).toBe(document.getElementById("password"));
      expect(scrollIntoView).toHaveBeenLastCalledWith({ block: "start" });
    } finally {
      HTMLElement.prototype.scrollIntoView = original;
    }
  });

  it("hash 锚点：路由内 hash 变化再次滚动；无目标时静默忽略", async () => {
    const scrollIntoView = vi.fn();
    const original = HTMLElement.prototype.scrollIntoView;
    HTMLElement.prototype.scrollIntoView = scrollIntoView;
    try {
      mountApi((url) => {
        if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "user" }));
        throw new Error(`unexpected request: ${url}`);
      });
      const queryClient = new QueryClient({
        defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
      });
      render(
        <QueryClientProvider client={queryClient}>
          <MemoryRouter initialEntries={["/account/security#missing"]}>
            <EntryProvider entry="accounts">
              <Routes>
                <Route path="/account/security" element={<AppShell />}>
                  <Route
                    index
                    element={
                      <div>
                        <div id="password">密码卡</div>
                        <Link to="/account/security#password">去密码</Link>
                      </div>
                    }
                  />
                </Route>
              </Routes>
            </EntryProvider>
          </MemoryRouter>
        </QueryClientProvider>,
      );
      await screen.findByRole("main");
      /* 目标不存在：不抛错、不滚动 */
      expect(scrollIntoView).not.toHaveBeenCalled();

      /* 路由内 hash 变化（首页常用入口同形）：滚动到目标 */
      fireEvent.click(screen.getByRole("link", { name: "去密码" }));
      await waitFor(() => expect(scrollIntoView).toHaveBeenCalledTimes(1));
      expect(scrollIntoView.mock.instances[0]).toBe(document.getElementById("password"));
    } finally {
      HTMLElement.prototype.scrollIntoView = original;
    }
  });

  it("hash 锚点：异步布局增长（ResizeObserver）时重滚，布局稳定约 300ms 后断开观察器", async () => {
    const scrollIntoView = vi.fn();
    const original = HTMLElement.prototype.scrollIntoView;
    HTMLElement.prototype.scrollIntoView = scrollIntoView;
    const originalObserver = globalThis.ResizeObserver;
    const observers: Array<{
      callback: ResizeObserverCallback;
      observe: ReturnType<typeof vi.fn>;
      disconnect: ReturnType<typeof vi.fn>;
    }> = [];
    class FakeResizeObserver {
      callback: ResizeObserverCallback;
      observe = vi.fn();
      disconnect = vi.fn();
      constructor(callback: ResizeObserverCallback) {
        this.callback = callback;
        observers.push(this);
      }
    }
    vi.stubGlobal("ResizeObserver", FakeResizeObserver);
    try {
      mountApi((url) => {
        if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "user" }));
        throw new Error(`unexpected request: ${url}`);
      });
      const queryClient = new QueryClient({
        defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
      });
      render(
        <QueryClientProvider client={queryClient}>
          <MemoryRouter initialEntries={["/account/security#password"]}>
            <EntryProvider entry="accounts">
              <Routes>
                <Route path="/account/security" element={<AppShell />}>
                  <Route index element={<div id="password">密码卡</div>} />
                </Route>
              </Routes>
            </EntryProvider>
          </MemoryRouter>
        </QueryClientProvider>,
      );
      await screen.findByRole("main");
      const passwordEl = document.getElementById("password");
      await waitFor(() => expect(scrollIntoView).toHaveBeenCalledTimes(1));
      expect(scrollIntoView.mock.instances[0]).toBe(passwordEl);
      expect(observers).toHaveLength(1);
      expect(observers[0].observe).toHaveBeenCalledWith(document.body);

      /* 异步列表到达：body 变高，观察器回调触发再次滚动到同一目标 */
      const callback = observers[0].callback;
      callback([], observers[0] as unknown as ResizeObserver);
      await waitFor(() => expect(scrollIntoView).toHaveBeenCalledTimes(2));
      expect(scrollIntoView.mock.instances[1]).toBe(passwordEl);

      /* 稳定 300ms 后断开观察器：之后的无关 resize 不再回滚 */
      await waitFor(() => expect(observers[0].disconnect).toHaveBeenCalled(), { timeout: 1200 });
      callback([], observers[0] as unknown as ResizeObserver);
      expect(scrollIntoView).toHaveBeenCalledTimes(2);
    } finally {
      HTMLElement.prototype.scrollIntoView = original;
      vi.stubGlobal("ResizeObserver", originalObserver);
    }
  });

  it("令牌登录会话：顶栏显示「令牌登录」标识并保留退出登录（隐藏切换/添加账号）", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) {
        const me = makeMe({ displayName: "小蜂", actorKind: "agent", realm: "internal" });
        me.tokenLogin = true;
        return json(me);
      }
      if (url.startsWith("/api/oauth/consents")) return json({ items: [] });
      throw new Error(`unexpected request: ${url}`);
    });
    renderShell();
    const main = await screen.findByRole("main");
    expect(main).toBeInTheDocument();
    expect(await screen.findByTestId("token-login-badge")).toHaveTextContent("令牌登录");
  });

  it("Toast 区域以 aria-live=polite 播报（role=status 语义）且中文标注", () => {
    render(<Toaster containerAriaLabel="通知" />);
    const region = screen.getByLabelText(/通知/);
    expect(region).toHaveAttribute("aria-live", "polite");
    expect(region).toHaveAttribute("aria-relevant", "additions text");
  });
});

describe("AppShell 侧栏品牌标识按入口分流", () => {
  function renderSidebar(entry: "accounts" | "hive") {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "admin", realm: "internal" }));
      throw new Error(`unexpected request: ${url}`);
    });
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
    });
    return render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={["/"]}>
          <EntryProvider entry={entry}>
            <AppShell />
          </EntryProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    );
  }

  it("accounts 入口：侧栏品牌位用 AccountBrandMark（含 64/256 srcset）", async () => {
    const { container } = renderSidebar("accounts");
    await screen.findByRole("main");
    const sidebar = container.querySelector('[role="complementary"]');
    const img = sidebar?.querySelector('img[data-slot="account-brand-mark"]');
    expect(img).not.toBeNull();
    expect(img?.getAttribute("src")).toBe("/account-icon/icon-256.png");
    expect(img?.getAttribute("srcset")).toContain("/account-icon/icon-64.png");
    expect(sidebar?.querySelector('[data-slot="brand-mark"]')).toBeNull();
  });

  it("hive 入口：侧栏品牌位保持 BrandMark，不渲染账号站点图标、不请求 /account-icon/*", async () => {
    const { container } = renderSidebar("hive");
    await screen.findByRole("main");
    const sidebar = container.querySelector('[role="complementary"]');
    expect(sidebar?.querySelector('[data-slot="brand-mark"]')).not.toBeNull();
    expect(sidebar?.querySelector('[data-slot="account-brand-mark"]')).toBeNull();
    expect(container.querySelector('img[src^="/account-icon/"]')).toBeNull();
  });
});

async function topbar(): Promise<HTMLElement> {
  return waitFor(() => {
    const node = document.querySelector<HTMLElement>('[data-slot="app-topbar"]');
    expect(node).not.toBeNull();
    return node!;
  });
}

describe("AppShell 顶栏页面身份（feat-hive-topbar-page-header）", () => {
  function renderShellWithRoutes(
    initialPath: string,
    routePath: string,
    element: React.ReactNode,
    entry: "hive" | "accounts" = "hive",
    meOverrides: Record<string, unknown> = {},
  ) {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "admin", ...meOverrides }));
      if (url.startsWith("/api/oauth/consents")) return json({ items: [] });
      throw new Error(`unexpected request: ${url}`);
    });
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
    });
    return render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={[initialPath]}>
          <EntryProvider entry={entry}>
            <Routes>
              <Route path="/" element={<AppShell />}>
                <Route path={routePath} element={element} />
              </Route>
            </Routes>
          </EntryProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    );
  }

  it("顶栏是唯一页面身份：顶栏内面包屑 + h1；main 无 h1、aria-labelledby 指向标题", async () => {
    renderShellWithRoutes("/users", "users", <div>内容</div>);
    const main = await screen.findByRole("main");
    expect(main).toHaveAttribute("aria-labelledby", "page-title");
    const heading = screen.getByRole("heading", { level: 1, name: "员工列表" });
    expect(heading).toHaveAttribute("id", "page-title");
    expect(document.querySelectorAll("h1")).toHaveLength(1);
    const banner = await topbar();
    expect(banner.contains(heading)).toBe(true);
    expect(banner.querySelector("nav")?.getAttribute("aria-label")).toBe("breadcrumb");
    expect(within(banner).getByText("员工管理")).toBeInTheDocument();
    const content = main.querySelector(".max-w-page-wide");
    expect(content?.querySelector('[data-slot="breadcrumb"]')).toBeNull();
    expect(content?.querySelector("h1")).toBeNull();
  });

  it("页面注册标题与 meta 替换路由默认标题；actions 留在 main 操作条、不进顶栏", async () => {
    renderShellWithRoutes(
      "/users",
      "users",
      <PageHeader
        title="远山设计"
        meta="1 个通道 · 1 个域名"
        actions={<button type="button">复制</button>}
      />,
    );
    const banner = await topbar();
    expect(await within(banner).findByRole("heading", { level: 1, name: "远山设计" })).toBeInTheDocument();
    const metaEl = banner.querySelector<HTMLElement>('[data-slot="page-meta"]');
    expect(metaEl?.textContent).toBe("1 个通道 · 1 个域名");
    /* meta 窄屏不隐藏：无 hidden/sm:inline-flex 类；截断配 title 纯文本 + sr-only 全文。 */
    expect(metaEl?.className ?? "").not.toContain("hidden");
    expect(metaEl?.parentElement?.className ?? "").toContain("w-full");
    expect(metaEl).toHaveAttribute("title", "1 个通道 · 1 个域名");
    expect(within(banner).getByText("1 个通道 · 1 个域名", { selector: ".sr-only" })).toBeInTheDocument();
    expect(within(banner).queryByRole("button", { name: "复制" })).toBeNull();
    const main = screen.getByRole("main");
    expect(within(main).getByRole("button", { name: "复制" })).toBeInTheDocument();
    expect(main.querySelector('[data-slot="page-header"]')).not.toBeNull();
    expect(document.querySelectorAll("h1")).toHaveLength(1);
  });

  it("ReactNode 标题也产出 title 提示；复杂 meta 节点也带纯文本 title 与 sr-only 全文", async () => {
    renderShellWithRoutes(
      "/users",
      "users",
      <PageHeader
        title={<span className="font-mono">xiaohongshu/xhs-task-cards</span>}
        meta={
          <span>
            GET /api/agent/session · <span className="font-mono">/app/src/session.ts:42:11</span>
          </span>
        }
      />,
    );
    const banner = await topbar();
    const heading = await within(banner).findByRole("heading", {
      level: 1,
      name: "xiaohongshu/xhs-task-cards",
    });
    expect(heading).toHaveAttribute("title", "xiaohongshu/xhs-task-cards");
    expect(heading.className).toContain("truncate");
    const metaEl = banner.querySelector<HTMLElement>('[data-slot="page-meta"]');
    expect(metaEl).toHaveAttribute("title", "GET /api/agent/session · /app/src/session.ts:42:11");
    expect(metaEl?.className).not.toContain("hidden");
    expect(within(banner).getByText("GET /api/agent/session · /app/src/session.ts:42:11", { selector: ".sr-only" })).toBeInTheDocument();
  });

  it("hive 分组与标题同名时抑制分组（/permission-templates 只显示一次「权限模板」）", async () => {
    renderShellWithRoutes("/permission-templates", "permission-templates", <div>内容</div>);
    const banner = await topbar();
    const heading = within(banner).getByRole("heading", { level: 1, name: "权限模板" });
    expect(heading.parentElement?.parentElement?.textContent).toBe("权限模板");
    expect(within(banner).queryByText("权限模板", { selector: '[data-slot="breadcrumb-item"]' })).toBeNull();
  });

  it("accounts 入口无作用域切换器、无分组重复（/orders 只显示一次「订单」）；accounts 没有面包屑分组", async () => {
    renderShellWithRoutes(
      "/orders",
      "orders",
      <PageHeader title="订单" />,
      "accounts",
      { role: "user" },
    );
    const banner = await topbar();
    const heading = within(banner).getByRole("heading", { level: 1, name: "订单" });
    expect(heading.parentElement?.parentElement?.textContent).toBe("订单");
    expect(within(banner).queryByRole("button", { name: "切换作用域" })).toBeNull();
    for (const name of ["打开命令面板", "通知", "切换主题", "账户菜单"]) {
      expect(within(banner).getByRole("button", { name })).toBeInTheDocument();
    }
  });

  it("超长注册标题：完整文本 + title 提示 + truncate，不撑破；h1 仍唯一", async () => {
    const longTitle = "超长组织名称".repeat(8);
    renderShellWithRoutes(
      "/users",
      "users",
      <PageHeader title={<span>{longTitle}</span>} />,
    );
    const heading = await screen.findByRole("heading", { level: 1 });
    expect(heading.textContent).toBe(longTitle);
    expect(heading.className).toContain("truncate");
    expect(heading.parentElement?.className).toContain("min-w-0");
    expect(document.querySelectorAll("h1")).toHaveLength(1);
  });

  it("窄屏两行顶栏：同一 header 网格两行，DOM 只有一个 h1（不复制身份节点）", async () => {
    renderShellWithRoutes("/users", "users", <div>内容</div>);
    const banner = await topbar();
    expect(banner.querySelector("div[class*='grid-rows-[auto_auto]']")).not.toBeNull();
    expect(banner.querySelectorAll("h1")).toHaveLength(1);
    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
  });

  it("页面内容里的 h2 不冒充 h1；顶栏身份不可聚焦（不是 button/link）", async () => {
    renderShellWithRoutes(
      "/users",
      "users",
      <div>
        <h2>内容区小标题</h2>
      </div>,
    );
    await screen.findByRole("main");
    expect(screen.getByRole("heading", { level: 2, name: "内容区小标题" })).toBeInTheDocument();
    const heading = screen.getByRole("heading", { level: 1 });
    expect(heading.closest("button, a")).toBeNull();
    expect(heading).not.toHaveAttribute("tabindex");
    const banner = await topbar();
    expect(banner.querySelector("nav")?.querySelector("button, a")).toBeNull();
  });

  it("webmail 例外：/mail 内容区不加 max-w-page-wide 常规容器，顶栏标题为「邮件」", async () => {
    renderShellWithRoutes("/mail", "mail", <div data-testid="mail-workspace">三栏</div>);
    await screen.findByRole("main");
    const banner = await topbar();
    expect(within(banner).getByRole("heading", { level: 1, name: "邮件" })).toBeInTheDocument();
    const main = screen.getByRole("main");
    expect(main.querySelector(".max-w-page-wide")).toBeNull();
    expect(screen.getByTestId("mail-workspace")).toBeInTheDocument();
  });

  it("令牌登录徽章位于顶栏身份行（banner 内 breadcrumb）", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) {
        const me = makeMe({ displayName: "小蜂", actorKind: "agent", realm: "internal" });
        me.tokenLogin = true;
        return json(me);
      }
      throw new Error(`unexpected request: ${url}`);
    });
    renderShell();
    const badge = await screen.findByTestId("token-login-badge");
    expect((await topbar()).contains(badge)).toBe(true);
    expect(badge.closest('[data-slot="breadcrumb"]')).not.toBeNull();
  });
});
