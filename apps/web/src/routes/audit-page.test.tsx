// FDE2E Hive web —— 审计日志页单测（列表/筛选/四态/详情/管理员全站）
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";

import { AuditPage } from "@/routes/audit-page";

const fetchMock = vi.fn<typeof fetch>();

type FetchHandler = (url: string, init?: RequestInit) => Response | Promise<Response>;

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function meBody(role: string | null = "user") {
  return {
    account: {
      id: "user-1",
      username: "alice",
      displayName: "Alice",
      email: "alice@example.test",
      role,
      banned: false,
      kind: "personal",
      parentAccountId: null,
      createdVia: "open",
      mustChangePassword: false,
      initialPasswordExpiresAt: null,
      createdAt: "2026-10-01T00:00:00.000Z",
    },
    mustChangePassword: false,
    capabilities: [],
  };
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

/** 按 URL 路由响应；返回调用记录便于断言 query 参数 */
function stubFetch(handler: FetchHandler) {
  fetchMock.mockImplementation((input, init) => {
    const url = String(input);
    return Promise.resolve(handler(url, init));
  });
  vi.stubGlobal("fetch", fetchMock);
}

function renderPage() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <AuditPage />
    </QueryClientProvider>,
  );
}

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
});

describe("AuditPage", () => {
  it("成功态：渲染事件类型/操作者/IP/摘要与总数", async () => {
    stubFetch((url) => {
      if (url.startsWith("/api/auth/me")) return jsonResponse(meBody());
      return jsonResponse({
        total: 2,
        items: [
          event(),
          event({
            id: "102",
            type: "login.fail",
            actor: null,
            ip: null,
            meta: { reason: "malformed" },
            createdAt: "2026-11-09T08:00:00.000Z",
          }),
        ],
      });
    });
    renderPage();

    await waitFor(() => expect(screen.getByText("共 2 条")).toBeInTheDocument());
    // 表格与 390 卡片列表同源渲染（jsdom 不应用响应式断点，故用 getAll）
    expect(screen.getAllByText("申请域名").length).toBeGreaterThan(0);
    expect(screen.getAllByText("登录失败").length).toBeGreaterThan(0);
    expect(screen.getAllByText("alice").length).toBeGreaterThan(0);
    expect(screen.getAllByText("203.0.113.7").length).toBeGreaterThan(0);
    expect(screen.getAllByText("app-alice.site.fde2e.com").length).toBeGreaterThan(0);
    expect(screen.getAllByText("系统").length).toBeGreaterThan(0);
    // 非 admin：无全站开关，明确只有本人
    expect(screen.queryByText("全站事件（管理员）")).not.toBeInTheDocument();
    expect(screen.getByText("仅显示你本人发起的操作。")).toBeInTheDocument();
  });

  it("空态：暂无审计记录 + 关键操作会记录提示", async () => {
    stubFetch((url) => {
      if (url.startsWith("/api/auth/me")) return jsonResponse(meBody());
      return jsonResponse({ total: 0, items: [] });
    });
    renderPage();

    await waitFor(() => expect(screen.getByText("暂无审计记录")).toBeInTheDocument());
    expect(screen.getByText("账户、域名、通道等关键操作会记录在这里。")).toBeInTheDocument();
  });

  it("筛选：时间范围与类型进入查询串（page 重置为 1）", async () => {
    stubFetch((url) => {
      if (url.startsWith("/api/auth/me")) return jsonResponse(meBody());
      return jsonResponse({ total: 1, items: [event()] });
    });
    renderPage();
    await waitFor(() => expect(screen.getByText("共 1 条")).toBeInTheDocument());

    fireEvent.change(screen.getByLabelText("起始时间"), {
      target: { value: "2026-11-01T00:00" },
    });

    await waitFor(() => {
      const auditCalls = fetchMock.mock.calls
        .map((call) => String(call[0]))
        .filter((url) => url.startsWith("/api/audit"));
      expect(auditCalls.some((url) => url.includes("since="))).toBe(true);
    });
    const lastAuditCall = fetchMock.mock.calls
      .map((call) => String(call[0]))
      .filter((url) => url.startsWith("/api/audit"))
      .at(-1);
    expect(lastAuditCall).toContain("page=1");
    expect(lastAuditCall).toContain("pageSize=20");
  });

  it("错误态：500 显示失败与重试", async () => {
    stubFetch((url) => {
      if (url.startsWith("/api/auth/me")) return jsonResponse(meBody());
      return jsonResponse({ code: "E_INTERNAL", message: "服务异常" }, 500);
    });
    renderPage();

    await waitFor(() => expect(screen.getByText("审计日志加载失败")).toBeInTheDocument());
    expect(screen.getByRole("button", { name: /重试/ })).toBeInTheDocument();
  });

  it("权限态：403 显示需要管理员权限，不渲染事件表", async () => {
    stubFetch((url) => {
      if (url.startsWith("/api/auth/me")) return jsonResponse(meBody());
      return jsonResponse({ code: "E_FORBIDDEN", message: "需要管理员权限" }, 403);
    });
    renderPage();

    await waitFor(() => expect(screen.getByText("需要管理员权限")).toBeInTheDocument());
    expect(screen.getByText("当前账号没有访问全站审计的权限。")).toBeInTheDocument();
    expect(screen.queryByText("事件流")).not.toBeInTheDocument();
  });

  it("详情 Sheet：展示事件 id 与脱敏后的 meta JSON", async () => {
    stubFetch((url) => {
      if (url.startsWith("/api/auth/me")) return jsonResponse(meBody());
      return jsonResponse({
        total: 1,
        items: [
          event({
            id: "777",
            meta: { fqdn: "app-alice.site.fde2e.com", tokenId: "tok-1" },
          }),
        ],
      });
    });
    renderPage();
    await waitFor(() => expect(screen.getByText("共 1 条")).toBeInTheDocument());

    fireEvent.click(screen.getAllByRole("button", { name: "查看事件 777" })[0]!);

    await waitFor(() => expect(screen.getByText("审计事件详情")).toBeInTheDocument());
    expect(screen.getByText("777")).toBeInTheDocument();
    expect(screen.getAllByText(/tok-1/).length).toBeGreaterThan(0);
  });

  it("admin：可见全站开关，勾选后带 all=1 查询", async () => {
    stubFetch((url) => {
      if (url.startsWith("/api/auth/me")) return jsonResponse(meBody("admin"));
      return jsonResponse({ total: 0, items: [] });
    });
    renderPage();

    await waitFor(() => expect(screen.getByText("全站事件（管理员）")).toBeInTheDocument());
    fireEvent.click(screen.getByRole("checkbox", { name: /全站事件/ }));

    await waitFor(() => {
      const auditCalls = fetchMock.mock.calls
        .map((call) => String(call[0]))
        .filter((url) => url.startsWith("/api/audit"));
      expect(auditCalls.some((url) => url.includes("all=1"))).toBe(true);
    });
  });
});
