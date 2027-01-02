// FDE2E Hive web —— /oauth/authorize/consent 第三方授权同意页单测
//
// 覆盖：应用图标（chat-web → center 图标库 img；未知 client → lucide 字形 tile 无 img）、
// 应用名/回跳域名、当前账号行（头像/名字/邮箱）、权限项、允许/拒绝 POST 与整页回跳、
// 已允许过提示（alreadyApproved）、可重试错误态、无效请求态、成功回执（已允许/已拒绝）。
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router";

const externalNav = vi.hoisted(() => ({ replace: vi.fn(), assign: vi.fn() }));
vi.mock("@/lib/external-nav", () => ({
  replaceExternal: externalNav.replace,
  assignExternal: externalNav.assign,
}));

import { OAuthConsentPage } from "@/routes/oauth-consent-page";
import { EntryProvider } from "@/lib/entry-context";
import { makeMe } from "@/test/list-harness";

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const VIEW = {
  requestId: "req-1",
  clientId: "chat-web",
  clientName: "FDE2E Chat",
  redirectUri: "https://chat.fde2e.com/?code=abc",
  scopes: [
    { scope: "openid", title: "确认你的身份", description: "返回账号的唯一标识" },
    { scope: "profile", title: "基础资料", description: "显示名与用户名" },
  ],
  expiresAt: "2026-12-31T23:59:59.000Z",
  alreadyApproved: false,
};

function renderPage(options: {
  path?: string;
  view?: unknown;
  viewStatus?: number;
  decide?: (init: RequestInit) => Response;
  me?: ReturnType<typeof makeMe>;
} = {}) {
  const me = options.me ?? makeMe({ displayName: "Alice", username: "alice", email: "alice@example.com" });
  const calls: Array<{ url: string; init: RequestInit }> = [];
  const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
    const url =
      typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
    const requestInit = (init ?? {}) as RequestInit;
    calls.push({ url, init: requestInit });
    if (url.startsWith("/api/auth/me")) return json(me);
    if (url === "/api/oauth/consent/req-1") {
      if (requestInit.method === "POST") {
        if (options.decide) return options.decide(requestInit);
        const decision = JSON.parse(String(requestInit.body)).decision;
        return json({
          decision,
          redirectUrl:
            decision === "approve"
              ? "https://chat.fde2e.com/?code=one-time&state=s1"
              : "https://chat.fde2e.com/?error=access_denied&state=s1",
        });
      }
      if (options.viewStatus && options.viewStatus !== 200) {
        return json(options.view ?? { code: "E_UNAVAILABLE", message: "服务暂时不可用" }, options.viewStatus);
      }
      return json(options.view ?? VIEW);
    }
    return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
  });
  vi.stubGlobal("fetch", fetchMock);
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  render(
    <QueryClientProvider client={queryClient}>
      <EntryProvider entry="accounts">
        <MemoryRouter initialEntries={[options.path ?? "/oauth/authorize/consent?request=req-1"]}>
          <Routes>
            <Route path="/oauth/authorize/consent" element={<OAuthConsentPage />} />
            <Route path="/" element={<div>home-page</div>} />
          </Routes>
        </MemoryRouter>
      </EntryProvider>
    </QueryClientProvider>,
  );
  return { calls };
}

afterEach(() => {
  vi.unstubAllGlobals();
  externalNav.assign.mockReset();
  externalNav.replace.mockReset();
});

describe("OAuthConsentPage 第三方授权", () => {
  it("chat-web：展示应用图标（center 图标库 img）、应用名、回跳域名、账号行与权限项", async () => {
    renderPage();
    expect(await screen.findByText(/FDE2E Chat/)).toBeInTheDocument();
    expect(screen.getByText("chat.fde2e.com")).toBeInTheDocument();
    /* 账号行：当前登录账号（名字/邮箱/头像首字母）。 */
    expect(screen.getByText("Alice")).toBeInTheDocument();
    expect(screen.getByText("alice@example.com")).toBeInTheDocument();
    expect(screen.getByText("当前账号")).toBeInTheDocument();
    /* 权限项（带图标）。 */
    expect(screen.getByText("该应用将获得")).toBeInTheDocument();
    expect(screen.getByText("确认你的身份")).toBeInTheDocument();
    expect(screen.getByText("基础资料")).toBeInTheDocument();
    /* 应用图标：chat-web → appKey chat → 官方图标库名称路由。 */
    const appIcon = document.querySelector('[data-slot="app-icon"] img');
    expect(appIcon?.getAttribute("src")).toBe("https://center.fde2e.com/icons/chat/128.png");
    /* 允许/拒绝动作区 + 安全脚注。 */
    expect(screen.getByRole("button", { name: "允许" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "拒绝" })).toBeInTheDocument();
    expect(screen.getByText(/你的密码不会提供给该应用/)).toBeInTheDocument();
    /* 不再出现内部术语 clientId。 */
    expect(screen.queryByText(/chat-web/)).toBeNull();
    expect(screen.queryByText(/客户端/)).toBeNull();
  });

  it("有图路径不叠圆角裁剪：应用图标外层无 overflow-hidden/rounded-*、img 无 rounded-*，账号品牌位同理", async () => {
    renderPage();
    expect(await screen.findByText(/FDE2E Chat/)).toBeInTheDocument();
    const tile = document.querySelector('[data-slot="app-icon"]');
    const appIconImg = tile?.querySelector("img");
    expect(tile).not.toBeNull();
    expect(appIconImg).not.toBeNull();
    /* 图标库母图是预成型瓦片：外层不裁剪、img 不圆角（旧代码 tile 有 overflow-hidden rounded-xl、img rounded-xl）。 */
    expect(tile?.className).not.toContain("overflow-hidden");
    expect(tile?.className).not.toMatch(/\brounded(-[a-z0-9]+)?\b/);
    expect(tile?.getAttribute("data-image")).toBe("true");
    expect(appIconImg?.className).not.toMatch(/\brounded(-[a-z0-9]+)?\b/);
    expect(appIconImg?.className).toContain("object-contain");
    /* 语义：img 到直接图标壳层 [data-slot=app-icon] 之间无 overflow-hidden（Card 等页面布局容器不计）。 */
    for (let node = appIconImg?.parentElement ?? null; node && node !== tile; node = node.parentElement) {
      expect(node.className).not.toContain("overflow-hidden");
    }
    /* 账号品牌位（header 内 AccountBrandMark）同样无圆角裁剪：到 header 之间无 overflow-hidden。 */
    const brandImg = document.querySelector('img[data-slot="account-brand-mark"]');
    expect(brandImg).not.toBeNull();
    expect(brandImg?.className).not.toMatch(/\brounded(-[a-z0-9]+)?\b/);
    for (let node = brandImg?.parentElement ?? null; node; node = node.parentElement) {
      expect(node.className).not.toContain("overflow-hidden");
      if (node.tagName === "HEADER") break;
    }
  });

  it("未知 client（echo-web）：图标回退 lucide 字形 tile（无 img），应用名仍显示", async () => {
    renderPage({
      view: { ...VIEW, clientId: "echo-web", clientName: "Echo", redirectUri: "https://echo.example/cb" },
    });
    expect(await screen.findByText(/Echo/)).toBeInTheDocument();
    const fallbackTile = document.querySelector('[data-slot="app-icon"]');
    expect(fallbackTile?.querySelector("img")).toBeNull();
    expect(fallbackTile?.querySelector("svg")).not.toBeNull();
    /* 超椭圆规范：字形回退也不画圆角底片（无圆角类、无玻璃底、无裁剪）。 */
    expect(fallbackTile?.getAttribute("data-image")).toBe("false");
    expect(fallbackTile?.className).not.toMatch(/\brounded(-[a-z0-9]+)?\b/);
    expect(fallbackTile?.className).not.toContain("glass-control");
    expect(fallbackTile?.className).not.toContain("overflow-hidden");
    expect(screen.getByText("echo.example")).toBeInTheDocument();
  });

  it("点击「允许」→ POST /api/oauth/consent/req-1 {decision:approve} → 整页回跳服务端给定地址", async () => {
    const { calls } = renderPage();
    fireEvent.click(await screen.findByRole("button", { name: "允许" }));
    await waitFor(() => expect(externalNav.assign).toHaveBeenCalledTimes(1));
    expect(externalNav.assign).toHaveBeenCalledWith("https://chat.fde2e.com/?code=one-time&state=s1");
    const call = calls.find(({ url, init }) => url === "/api/oauth/consent/req-1" && init.method === "POST");
    expect(JSON.parse(String(call?.init.body))).toEqual({ decision: "approve" });
    /* 成功回执（已允许，正在返回）：状态区先空后填，经 waitFor 等待填入。 */
    await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent("已允许"));
  });

  it("点击「拒绝」→ POST {decision:deny} → 回跳带 access_denied 的地址 + 回执", async () => {
    const { calls } = renderPage();
    fireEvent.click(await screen.findByRole("button", { name: "拒绝" }));
    await waitFor(() => expect(externalNav.assign).toHaveBeenCalledTimes(1));
    expect(externalNav.assign).toHaveBeenCalledWith(
      "https://chat.fde2e.com/?error=access_denied&state=s1",
    );
    const call = calls.find(({ url, init }) => url === "/api/oauth/consent/req-1" && init.method === "POST");
    expect(JSON.parse(String(call?.init.body))).toEqual({ decision: "deny" });
    await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent("已拒绝"));
  });

  it("决定失败终态（409 请求已处理/已过期）：转入「授权请求无效」态，不再允许重复点击", async () => {
    renderPage({
      decide: () => json({ code: "E_CONFLICT", message: "授权请求已处理或已过期" }, 409),
    });
    fireEvent.click(await screen.findByRole("button", { name: "允许" }));
    expect(await screen.findByText("授权请求无效")).toBeInTheDocument();
    expect(screen.getByText("授权请求已处理或已过期")).toBeInTheDocument();
    expect(externalNav.assign).not.toHaveBeenCalled();
    expect(screen.queryByRole("button", { name: "允许" })).toBeNull();
    expect(screen.getByText("返回我的账号").closest("a")).toHaveAttribute("href", "/");
  });

  it("决定失败终态（404 请求不存在）：同样转入「授权请求无效」态", async () => {
    renderPage({
      decide: () => json({ code: "E_NOT_FOUND", message: "授权请求不存在或已过期" }, 404),
    });
    fireEvent.click(await screen.findByRole("button", { name: "拒绝" }));
    expect(await screen.findByText("授权请求无效")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "允许" })).toBeNull();
    expect(externalNav.assign).not.toHaveBeenCalled();
  });

  it("决定失败可重试（5xx）：就地可读错误，不跳转，按钮恢复可用", async () => {
    renderPage({
      decide: () => json({ code: "E_UNAVAILABLE", message: "服务暂时不可用" }, 503),
    });
    fireEvent.click(await screen.findByRole("button", { name: "允许" }));
    expect(await screen.findByText("授权失败")).toBeInTheDocument();
    expect(externalNav.assign).not.toHaveBeenCalled();
    expect(screen.getByRole("button", { name: "允许" })).toBeEnabled();
    expect(screen.queryByText("授权请求无效")).toBeNull();
  });

  it("已允许过（alreadyApproved）：提示先前已允许（非 alert，role=status 信息提示），本次仍需确认", async () => {
    renderPage({ view: { ...VIEW, alreadyApproved: true } });
    expect(await screen.findByText("你之前已允许过该应用")).toBeInTheDocument();
    expect(screen.getByText(/本次仍需你确认/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "允许" })).toBeEnabled();
    const notice = screen.getByText("你之前已允许过该应用").closest("[role='status']");
    expect(notice).not.toBeNull();
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("动作区视觉与 DOM/tab 顺序一致（拒绝在前、允许在后；无 flex-col-reverse）", async () => {
    renderPage();
    const deny = await screen.findByRole("button", { name: "拒绝" });
    const allow = screen.getByRole("button", { name: "允许" });
    /* DOM 顺序：拒绝在允许之前（与 tab 顺序一致）。 */
    expect(deny.compareDocumentPosition(allow) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    /* 容器不再反转视觉顺序，移动端与桌面端视觉顺序一致。 */
    const row = deny.parentElement;
    expect(row?.className).not.toContain("flex-col-reverse");
    expect(row?.className).toContain("flex-col");
  });

  it("加载中：渲染同形骨架（含 aria-busy），动作区禁用等待", () => {
    const pending = vi.fn<typeof fetch>(() => new Promise<Response>(() => undefined));
    vi.stubGlobal("fetch", pending);
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
    });
    render(
      <QueryClientProvider client={queryClient}>
        <EntryProvider entry="accounts">
          <MemoryRouter initialEntries={["/oauth/authorize/consent?request=req-1"]}>
            <Routes>
              <Route path="/oauth/authorize/consent" element={<OAuthConsentPage />} />
            </Routes>
          </MemoryRouter>
        </EntryProvider>
      </QueryClientProvider>,
    );
    expect(screen.getByLabelText("正在读取授权请求")).toBeInTheDocument();
    expect(screen.getByRole("status", { name: "正在读取授权请求" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "允许" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "拒绝" })).toBeDisabled();
    expect(document.querySelector('[data-slot="app-icon"] img')).toBeNull();
  });

  it("加载失败可重试（5xx）：显示错误态 + 重试；重试后恢复内容", async () => {
    let fail = true;
    const me = makeMe({ displayName: "Alice", username: "alice" });
    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.startsWith("/api/auth/me")) return json(me);
      if (url === "/api/oauth/consent/req-1") {
        if (fail) return json({ code: "E_UNAVAILABLE", message: "服务暂时不可用" }, 503);
        return json(VIEW);
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
    });
    const { container } = render(
      <QueryClientProvider client={queryClient}>
        <EntryProvider entry="accounts">
          <MemoryRouter initialEntries={["/oauth/authorize/consent?request=req-1"]}>
            <Routes>
              <Route path="/oauth/authorize/consent" element={<OAuthConsentPage />} />
            </Routes>
          </MemoryRouter>
        </EntryProvider>
      </QueryClientProvider>,
    );
    expect(await screen.findByText("暂时无法读取授权请求")).toBeInTheDocument();
    fail = false;
    fireEvent.click(screen.getByRole("button", { name: "重试" }));
    expect(await screen.findByText(/FDE2E Chat/)).toBeInTheDocument();
    expect(container.querySelector('[data-slot="app-icon"] img')).not.toBeNull();
  });

  it("动作区经沉浸式 PageFooter 渲染（无自写 sticky bottom-4 卡片；在 app-footer 内）", async () => {
    renderPage();
    const allow = await screen.findByRole("button", { name: "允许" });
    const footer = document.querySelector('[data-slot="app-footer"]');
    expect(footer).not.toBeNull();
    expect(footer?.textContent).toContain("你的密码不会提供给该应用");
    expect(footer?.querySelector('[data-slot="page-footer"]')).not.toBeNull();
    expect(footer?.contains(allow)).toBe(true);
    expect(footer?.contains(screen.getByRole("button", { name: "拒绝" }))).toBe(true);
    /* 自写悬浮卡已移除。 */
    expect(document.querySelector(".sticky.bottom-4")).toBeNull();
  });

  it("390 移动端页脚高度自适应：flex 列 min-h-svh + main flex-1 + 页脚 shrink-0 按内容撑高（不写死占位/底部 padding、不套负 margin）", async () => {
    renderPage();
    const allow = await screen.findByRole("button", { name: "允许" });
    const main = document.querySelector("main") as HTMLElement;
    const footer = document.querySelector('[data-slot="app-footer"]') as HTMLElement;
    const header = document.querySelector("header") as HTMLElement;
    expect(main).not.toBeNull();
    expect(footer).not.toBeNull();
    expect(header).not.toBeNull();
    /* 三者在同一 flex 列壳内（header → main → footer 兄弟顺序），页脚是列内最后一个子项，
       不再靠 main 的固定 pb-[calc(--footer-panel-height+…)] 避让（390 下页脚因两按钮 +
       安全脚注换行可高于 68px，固定占位会遮挡首屏/多出滚动）。 */
    const shell = main.parentElement as HTMLElement;
    expect(shell).not.toBeNull();
    expect(shell.contains(footer)).toBe(true);
    expect(shell.className).toContain("flex");
    expect(shell.className).toContain("min-h-svh");
    expect(shell.className).toContain("flex-col");
    expect(shell.contains(header)).toBe(true);
    expect(Array.from(shell.children).indexOf(footer)).toBeGreaterThan(
      Array.from(shell.children).indexOf(main),
    );
    expect(main.className).toContain("flex-1");
    expect(main.className).not.toContain("pb-[calc");
    expect(footer.className).toContain("shrink-0");
    expect(footer.className).toContain("sticky");
    expect(footer.className).toContain("bottom-0");
    /* 不套壳层负 margin 与固定最小高：页脚高度＝实际内容高度（含安全脚注换行）。 */
    expect(footer.className).not.toContain("-mt-(--footer-panel-height)");
    expect(footer.className).not.toContain("min-h-(--footer-panel-height)");
    expect(footer.className).not.toContain("h-(--footer-panel-height)");
    /* 动作按钮 44px 触控与 390 满宽。 */
    for (const button of [allow, screen.getByRole("button", { name: "拒绝" })]) {
      expect(button.className).toContain("max-md:h-11");
      expect(button.className).toContain("pointer-coarse:h-11");
      expect(button.className).toContain("w-full");
    }
  });

  it("无效请求（缺 request 参数）：渲染「授权请求无效」错误态 + 返回我的账号", async () => {
    renderPage({ path: "/oauth/authorize/consent" });
    expect(await screen.findByText("授权请求无效")).toBeInTheDocument();
    expect(screen.getByText("返回我的账号").closest("a")).toHaveAttribute("href", "/");
  });

  it("请求失效（404，服务端「授权请求不存在或已过期」）：不可重试的无效态", async () => {
    renderPage({
      view: { code: "E_NOT_FOUND", message: "授权请求不存在或已过期" },
      viewStatus: 404,
    });
    expect(await screen.findByText("授权请求无效")).toBeInTheDocument();
    expect(screen.getByText("授权请求不存在或已过期")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "允许" })).toBeNull();
    expect(document.querySelector("[data-slot='app-icon']")).toBeNull();
  });
});
