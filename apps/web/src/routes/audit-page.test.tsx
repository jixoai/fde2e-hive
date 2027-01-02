// FDE2E Hive web —— 审计日志页单测（列表/筛选/四态/详情/作用域真源）
//
// 作用域只来自 `useScope()`（顶栏切换器）；页面内不再有第二套「全站」开关。
// 403 重试按当前作用域分流：全站 → 切回我的资产再拉；我的资产 → 只重试并说明无权限。
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter, useLocation } from "react-router";

import { AuditPage } from "@/routes/audit-page";
import { getActiveUrlToken, resetUrlTokenForTests, setActiveUrlToken } from "@/lib/url-token";
import { ScopeProvider, useScope, type Scope } from "@/lib/scope";
import { PageChromeProvider } from "@/components/blocks/page-chrome";
import { ChromeFooterProbe, ChromeTitleProbe } from "@/test/list-harness";

const fetchMock = vi.fn<typeof fetch>();

type FetchHandler = (url: string, init?: RequestInit) => Response | Promise<Response>;

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function event(overrides: Record<string, unknown> = {}) {
  return {
    id: "101",
    type: "domain.apply",
    actor: { id: "user-1", username: "alice" },
    ip: "203.0.113.7",
    meta: { fqdn: "app-alice.site.fde2e.com" },
    createdAt: "2026-11-09T08:30:00.000Z",
    ...overrides,
  };
}

/** 按 URL 路由响应；返回调用记录便于断言 query 参数。 */
function stubFetch(handler: FetchHandler) {
  fetchMock.mockImplementation((input, init) => {
    const url = String(input);
    return Promise.resolve(handler(url, init));
  });
  vi.stubGlobal("fetch", fetchMock);
}

/** 只取审计请求（排除其它可能的 /api 调用）。 */
function auditCalls(): string[] {
  return fetchMock.mock.calls
    .map((call) => String(call[0]))
    .filter((url) => url.startsWith("/api/audit"));
}

/** 作用域探针：模拟顶栏切换器改 `useScope()`（页面不应再有第二个开关）。 */
function ScopeProbe() {
  const { scope, setScope } = useScope();
  return (
    <div>
      <span data-testid="scope-probe">{scope}</span>
      <button type="button" onClick={() => setScope("mine")}>
        切到我的资产
      </button>
      <button type="button" onClick={() => setScope("all")}>
        切到全站
      </button>
    </div>
  );
}

/** 路由探针：E_TOKEN_SCOPE 分支的「退出并重新登录」应真的跳到 /login。 */
function LocationProbe() {
  const location = useLocation();
  return <span data-testid="location-probe">{location.pathname}</span>;
}

/**
 * `scope` 仅在显式传入时预置 localStorage（＝模拟用户此前的手动选择）；
 * 不传就是**真实首次访问**（无任何偏好），默认值必须由账号角色推导。
 */
function renderPage({ isAdmin = false, scope, route = "/audit" }: { isAdmin?: boolean; scope?: Scope; route?: string } = {}) {
  if (scope) window.localStorage.setItem("hive.console.scope", scope);
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[route]}>
        <ScopeProvider isAdmin={isAdmin}>
          <PageChromeProvider>
            <ChromeTitleProbe />
            <ChromeFooterProbe />
            <ScopeProbe />
            <LocationProbe />
            <AuditPage />
          </PageChromeProvider>
        </ScopeProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  window.localStorage.clear();
  resetUrlTokenForTests();
});

describe("AuditPage", () => {
  it("成功态：一级视图只给操作者人话与「外部网络」，原始 IP / 事件 id 不铺到列表", async () => {
    stubFetch(() => jsonResponse({ total: 3, items: [
      event(),
      event({
        id: "102",
        type: "login.fail",
        actor: null,
        ip: null,
        meta: { reason: "malformed" },
        createdAt: "2026-11-09T08:00:00.000Z",
      }),
      event({
        id: "103",
        type: "login.rate_limited",
        actor: null,
        ip: null,
        meta: { reason: "rate_limited" },
        createdAt: "2026-11-09T07:59:00.000Z",
      }),
    ] }));

    renderPage();

    await waitFor(() => expect(screen.getByText("共 3 条")).toBeInTheDocument());
    expect(document.querySelectorAll("h1")).toHaveLength(0);
    expect(screen.getByRole("heading", { level: 1, name: "审计日志" })).toBeInTheDocument();
    expect(screen.getByTitle(/当前作用域/)).toBeInTheDocument();
    expect(screen.getAllByText("申请域名").length).toBeGreaterThan(0);
    expect(screen.getAllByText("登录失败").length).toBeGreaterThan(0);
    // 语义色调：常规 neutral / 失败 danger / 限流 warning（不再一片绿）。
    expect(screen.getAllByText("申请域名")[0]).toHaveAttribute("data-tone", "neutral");
    expect(screen.getAllByText("登录失败")[0]).toHaveAttribute("data-tone", "danger");
    expect(screen.getAllByText("登录限流")[0]).toHaveAttribute("data-tone", "warning");
    expect(screen.getAllByText("alice").length).toBeGreaterThan(0);
    // B3.1：一级视图只显示人话来源，原始 IP 仅在详情「技术信息」出现。
    expect(screen.getAllByText("外部网络").length).toBeGreaterThan(0);
    expect(screen.queryByText("203.0.113.7")).not.toBeInTheDocument();
    expect(screen.getAllByText("app-alice.site.fde2e.com").length).toBeGreaterThan(0);
    expect(screen.getAllByText("系统").length).toBeGreaterThan(0);
    // 非 admin：页面内没有第二个「全站」开关，说明文案给出当前作用域。
    expect(screen.queryByText("全站事件（管理员）")).not.toBeInTheDocument();
    expect(screen.getByText(/当前作用域：我的资产/)).toBeInTheDocument();
    // 数据真源＝作用域：我的资产请求不带 all=1。
    expect(auditCalls().length).toBeGreaterThan(0);
    expect(auditCalls().every((url) => !url.includes("all=1"))).toBe(true);
  });

  it("空态：暂无审计记录 + 关键操作会记录提示", async () => {
    stubFetch(() => jsonResponse({ total: 0, items: [] }));
    renderPage();

    await waitFor(() => expect(screen.getByText("暂无审计记录")).toBeInTheDocument());
    expect(screen.getByText("账户、域名、通道等关键操作会记录在这里。")).toBeInTheDocument();
  });

  it("筛选：时间范围与类型进入查询串（page 重置为 1）", async () => {
    stubFetch(() => jsonResponse({ total: 1, items: [event()] }));
    renderPage();
    await waitFor(() => expect(screen.getByText("共 1 条")).toBeInTheDocument());

    fireEvent.change(screen.getByLabelText("起始时间"), {
      target: { value: "2026-11-01T00:00" },
    });

    await waitFor(() => {
      expect(auditCalls().some((url) => url.includes("since="))).toBe(true);
    });
    const lastAuditCall = auditCalls().at(-1);
    expect(lastAuditCall).toContain("page=1");
    expect(lastAuditCall).toContain("pageSize=20");
  });

  it("错误态：500 显示失败与重试", async () => {
    stubFetch(() => jsonResponse({ code: "E_INTERNAL", message: "服务异常" }, 500));
    renderPage();

    await waitFor(() => expect(screen.getByText("审计日志加载失败")).toBeInTheDocument());
    expect(screen.getByRole("button", { name: /重试/ })).toBeInTheDocument();
  });

  it("403（我的资产）：说明无权限且只重试，不冒充管理员权限问题", async () => {
    stubFetch(() => jsonResponse({ code: "E_FORBIDDEN", message: "无权读取审计日志" }, 403));
    renderPage();

    await waitFor(() => expect(screen.getByText("没有权限查看审计日志")).toBeInTheDocument());
    expect(screen.getByText(/请联系管理员/)).toBeInTheDocument();
    // 已在本人作用域：不提供「切到全站/管理员」误导按钮。
    expect(screen.queryByRole("button", { name: "查看我的资产" })).not.toBeInTheDocument();
    expect(screen.queryByText("需要管理员权限")).not.toBeInTheDocument();

    const before = auditCalls().length;
    fireEvent.click(screen.getByRole("button", { name: /重试/ }));
    await waitFor(() => expect(auditCalls().length).toBeGreaterThan(before));
    expect(auditCalls().at(-1)).not.toContain("all=1");
  });

  it("403（E_TOKEN_SCOPE）：动作＝退出并重新登录（真的 logout 并回 /login），不再给无效重试", async () => {
    stubFetch((url) => {
      if (url === "/api/auth/logout") return jsonResponse({ ok: true });
      return jsonResponse({ code: "E_TOKEN_SCOPE", message: "该操作仅限网页会话" }, 403);
    });
    renderPage({ isAdmin: true });

    await waitFor(() => expect(screen.getByText("请使用网页会话登录")).toBeInTheDocument());
    expect(screen.queryByText("需要管理员权限")).not.toBeInTheDocument();
    // 凭据形态问题：既不给作用域切换，也不给「重试」（重试仍是同一凭据，必然再 403）。
    expect(screen.queryByRole("button", { name: "查看我的资产" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /重试/ })).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "退出并重新登录" }));

    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some((call) => String(call[0]) === "/api/auth/logout"),
      ).toBe(true),
    );
    await waitFor(() => expect(screen.getByTestId("location-probe")).toHaveTextContent("/login"));
  });

  it("403（E_TOKEN_SCOPE）URL 令牌模式：清本标签活动令牌，后续请求不再带 X-Hive-Token", async () => {
    setActiveUrlToken("tok-audit-tab");
    stubFetch((url) => {
      if (url === "/api/auth/logout") return jsonResponse({ ok: true });
      return jsonResponse({ code: "E_TOKEN_SCOPE", message: "该操作仅限网页会话" }, 403);
    });
    renderPage({ isAdmin: true });

    await waitFor(() => expect(screen.getByText("请使用网页会话登录")).toBeInTheDocument());
    // 页面首拉请求带上了 X-Hive-Token（URL 令牌标签页）。
    expect(new Headers(fetchMock.mock.calls[0]?.[1]?.headers).get("X-Hive-Token")).toBe("tok-audit-tab");

    fireEvent.click(screen.getByRole("button", { name: "退出并重新登录" }));
    await waitFor(() => expect(screen.getByTestId("location-probe")).toHaveTextContent("/login"));
    expect(getActiveUrlToken()).toBeNull();
  });

  it("403（全站）：点「查看我的资产」确实切到 mine 并发出不带 all=1 的请求", async () => {
    stubFetch((url) => {
      if (url.includes("all=1")) {
        return jsonResponse({ code: "E_FORBIDDEN", message: "需要管理员权限" }, 403);
      }
      return jsonResponse({ total: 0, items: [] });
    });
    renderPage({ isAdmin: true, scope: "all" });

    await waitFor(() => expect(screen.getByText("需要管理员权限")).toBeInTheDocument());
    expect(auditCalls().at(-1)).toContain("all=1");

    fireEvent.click(screen.getByRole("button", { name: "查看我的资产" }));

    await waitFor(() => expect(screen.getByTestId("scope-probe")).toHaveTextContent("mine"));
    await waitFor(() => {
      const last = auditCalls().at(-1);
      expect(last).toBeDefined();
      expect(last).not.toContain("all=1");
    });
    // 页面文案同步到新作用域，不再是「需要管理员权限」阻塞态。
    await waitFor(() => expect(screen.getByText(/当前作用域：我的资产/)).toBeInTheDocument());
  });

  it("详情 Sheet：一级视图不含原始 IP，技术信息给出事件 id 与来源地址", async () => {
    stubFetch(() =>
      jsonResponse({
        total: 1,
        items: [event({ id: "777", meta: { fqdn: "app-alice.site.fde2e.com", tokenId: "tok-1" } })],
      }),
    );
    renderPage();
    await waitFor(() => expect(screen.getByText("共 1 条")).toBeInTheDocument());

    // aria-label 不暴露原始 event id（只给行号）；一级视图不铺原始 IP。
    expect(screen.queryByRole("button", { name: /777/ })).not.toBeInTheDocument();
    expect(screen.queryAllByText(/203\.0\.113\.7/).length).toBe(0);
    fireEvent.click(screen.getAllByRole("button", { name: "查看第 1 行事件详情" })[0]!);

    await waitFor(() => expect(screen.getByText("审计事件详情")).toBeInTheDocument());
    expect(screen.getByText("777")).toBeInTheDocument();
    // 原始地址只出现在「技术信息」区；人话区仍是「外部网络」。
    expect(screen.getByText("203.0.113.7")).toBeInTheDocument();
    expect(screen.getAllByText("外部网络").length).toBeGreaterThan(0);
    expect(screen.getByText("技术信息")).toBeInTheDocument();
    expect(screen.getAllByText(/tok-1/).length).toBeGreaterThan(0);
  });

  it("admin：无任何存储偏好时默认真实全站（首次 /api/audit 请求即含 all=1）", async () => {
    stubFetch(() => jsonResponse({ total: 0, items: [] }));
    // 关键：不预置 localStorage、不传 scope——这就是首次访问的真实默认。
    renderPage({ isAdmin: true });

    expect(window.localStorage.getItem("hive.console.scope")).toBeNull();
    await waitFor(() => expect(auditCalls().length).toBeGreaterThan(0));
    expect(auditCalls()[0]).toContain("all=1");
    expect(screen.getByText(/当前作用域：全站事件/)).toBeInTheDocument();
    // 默认值不是「用户选择」：渲染后仍不落盘（后续显式切换才写偏好）。
    expect(window.localStorage.getItem("hive.console.scope")).toBeNull();
  });

  it("非 admin：无任何存储偏好时默认我的资产（首次 /api/audit 请求不含 all=1）", async () => {
    stubFetch(() => jsonResponse({ total: 0, items: [] }));
    renderPage();

    await waitFor(() => expect(auditCalls().length).toBeGreaterThan(0));
    expect(auditCalls()[0]).not.toContain("all=1");
    expect(screen.getByText(/当前作用域：我的资产/)).toBeInTheDocument();
  });

  it("admin（已显式选择全站）：预置偏好后首次请求带 all=1，切到我的资产后最后一次请求不带 all=1", async () => {
    stubFetch(() => jsonResponse({ total: 0, items: [] }));
    renderPage({ isAdmin: true, scope: "all" });

    await waitFor(() => expect(auditCalls().length).toBeGreaterThan(0));
    expect(auditCalls()[0]).toContain("all=1");
    expect(screen.getByText(/当前作用域：全站事件/)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "切到我的资产" }));

    await waitFor(() => {
      const last = auditCalls().at(-1);
      expect(last).toBeDefined();
      expect(last).not.toContain("all=1");
    });
    expect(auditCalls().filter((url) => url.includes("all=1")).length).toBeGreaterThanOrEqual(1);
    expect(screen.getByText(/当前作用域：我的资产/)).toBeInTheDocument();
  });

  it("相对时间每 60s 刷新且卸载时清理定时器", async () => {
    const base = new Date("2026-11-11T12:00:00.000Z").getTime();
    const nowSpy = vi.spyOn(Date, "now").mockReturnValue(base);
    const setIntervalSpy = vi.spyOn(window, "setInterval");
    const clearIntervalSpy = vi.spyOn(window, "clearInterval");

    stubFetch(() =>
      jsonResponse({
        total: 1,
        items: [event({ createdAt: new Date(base - 60_000).toISOString(), ip: null })],
      }),
    );
    const { unmount } = renderPage();

    await waitFor(() =>
      expect(screen.getAllByText(/1 分钟前/).length).toBeGreaterThan(0),
    );

    const tick = setIntervalSpy.mock.calls.find((call) => call[1] === 60_000)?.[0];
    expect(tick).toBeTypeOf("function");

    nowSpy.mockReturnValue(base + 60_000);
    act(() => {
      tick?.();
    });
    await waitFor(() =>
      expect(screen.getAllByText(/2 分钟前/).length).toBeGreaterThan(0),
    );

    unmount();
    expect(clearIntervalSpy).toHaveBeenCalled();
  });
});


describe("AuditPage 标准分页页脚", () => {
  it("有数据：分页控件进壳层 app-footer 的 pagination-footer（共 45 条、真实页码链接、翻页请求 page=2），内容区无内联分页条", async () => {
    const calls: string[] = [];
    stubFetch((url) => {
      calls.push(url);
      const page = Number(new URL(url, "http://localhost").searchParams.get("page") ?? "1");
      return jsonResponse({
        total: 45,
        page,
        pageSize: 20,
        items: [event(), event({ id: "102" }), event({ id: "103" })],
      });
    });
    renderPage();
    await waitFor(() => expect(screen.getByText("共 45 条")).toBeInTheDocument());
    /* 失败条件：若仍内联手写分页（页面 Card 内 上一页/下一页 按钮组 + 「第 1 / x 页」），下方断言失败。 */
    const footer = document.querySelector<HTMLElement>('[data-slot="app-footer"]');
    expect(footer).not.toBeNull();
    const pagination = footer?.querySelector<HTMLElement>('[data-slot="pagination-footer"]');
    expect(pagination).not.toBeNull();
    expect(document.querySelector('[data-slot="list-page-footer"]')).toBeNull();
    expect(within(pagination!).getByText("第 1–20 条，共 45 条")).toBeInTheDocument();
    expect(within(pagination!).getByRole("button", { name: "下一页" })).toBeEnabled();
    expect(within(pagination!).getByLabelText("每页条数")).toBeInTheDocument();
    expect(within(pagination!).getByLabelText("第 2 页")).toHaveAttribute("href", "/audit?page=2");
    fireEvent.click(within(pagination!).getByRole("button", { name: "下一页" }));
    await waitFor(() =>
      expect(calls.some((url) => url.startsWith("/api/audit?") && url.includes("page=2"))).toBe(true),
    );
    /* 内容区不再有内联「上一页/下一页」分页条（仅壳层页脚一份）。 */
    expect(screen.getAllByRole("button", { name: "上一页" })).toHaveLength(1);
  });

  it("URL 直达：?page=2&pageSize=10 首屏请求同页参数；作用域切换清 page 回第 1 页", async () => {
    const calls: string[] = [];
    stubFetch((url) => {
      calls.push(url);
      const params = new URL(url, "http://localhost").searchParams;
      return jsonResponse({
        total: 45,
        page: Number(params.get("page") ?? "1"),
        pageSize: Number(params.get("pageSize") ?? "20"),
        items: [event()],
      });
    });
    renderPage({ isAdmin: true, scope: "mine", route: "/audit?page=2&pageSize=10" });
    await screen.findByText("共 45 条");
    expect(calls.some((url) => url.startsWith("/api/audit?") && url.includes("page=2") && url.includes("pageSize=10"))).toBe(true);
    /* 直开不重置：页脚仍为第 2 页（page=2 时范围 21–40）。 */
    const pagination = document.querySelector<HTMLElement>(
      '[data-slot="app-footer"] [data-slot="pagination-footer"]',
    );
    expect(pagination).not.toBeNull();
    expect(within(pagination!).getByText("第 11–20 条，共 45 条")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "切到全站" }));
    await waitFor(() =>
      expect(calls.some((url) => url.startsWith("/api/audit?") && url.includes("all=1") && url.includes("page=1"))).toBe(true),
    );
  });

  it("空态：total=0 不渲染页脚（无 app-footer、无 pagination-footer）", async () => {
    stubFetch(() => jsonResponse({ total: 0, items: [] }));
    renderPage();
    await screen.findByText("暂无审计记录");
    expect(document.querySelector('[data-slot="app-footer"]')).toBeNull();
    expect(document.querySelector('[data-slot="pagination-footer"]')).toBeNull();
  });

  it("错误态：列表失败时卸载页脚（无 app-footer / pagination-footer）", async () => {
    stubFetch(() => jsonResponse({ code: "E_INTERNAL", message: "服务异常" }, 500));
    renderPage();
    expect(await screen.findByText("审计日志加载失败")).toBeInTheDocument();
    expect(document.querySelector('[data-slot="app-footer"]')).toBeNull();
    expect(document.querySelector('[data-slot="pagination-footer"]')).toBeNull();
  });
});
