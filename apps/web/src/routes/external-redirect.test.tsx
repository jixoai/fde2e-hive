// FDE2E Hive web —— hive 域旧认证/授权路径折叠单测 + /login 本地路由级验证
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { MemoryRouter, RouterProvider, createMemoryRouter } from "react-router";

const externalNav = vi.hoisted(() => ({ replace: vi.fn(), assign: vi.fn() }));
vi.mock("@/lib/external-nav", () => ({
  replaceExternal: externalNav.replace,
  assignExternal: externalNav.assign,
}));

import { HiveLegacyRedirect } from "@/routes/external-redirect";
import { buildRoutes } from "@/router";

function renderAt(path: string) {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <HiveLegacyRedirect />
    </MemoryRouter>,
  );
}

afterEach(() => {
  externalNav.replace.mockReset();
  vi.unstubAllGlobals();
});

describe("HiveLegacyRedirect", () => {
  it("/register、/forgot-password、/oauth/authorize/consent、/cli/authorize 折叠并保留 query", () => {
    renderAt("/cli/authorize?port=51234&state=st");
    expect(externalNav.replace).toHaveBeenCalledWith(
      "https://account.fde2e.com/cli/authorize?port=51234&state=st",
    );
    externalNav.replace.mockReset();
    renderAt("/register?invite=abc");
    expect(externalNav.replace).toHaveBeenCalledWith("https://account.fde2e.com/register?invite=abc");
    externalNav.replace.mockReset();
    renderAt("/oauth/authorize/consent?request=r1");
    expect(externalNav.replace).toHaveBeenCalledWith(
      "https://account.fde2e.com/oauth/authorize/consent?request=r1",
    );
  });

  it("渲染过渡态而不渲染旧页面", () => {
    renderAt("/register");
    expect(screen.getByRole("status", { name: "加载中" })).toBeInTheDocument();
  });
});

describe("hive /change-password 路由级契约", () => {
  it("保留合法 redirectTo 整页跳到 accounts 改密页（编码后的绝对 hive target）", async () => {
    const fetchMock = vi.fn<typeof fetch>(async () => new Response("{}", { status: 200 }));
    vi.stubGlobal("fetch", fetchMock);
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
    });
    const target = "https://hive.fde2e.com/users?x=1";
    const router = createMemoryRouter(buildRoutes("hive"), {
      initialEntries: [`/change-password?redirectTo=${encodeURIComponent(target)}`],
    });
    render(
      <QueryClientProvider client={queryClient}>
        <RouterProvider router={router} />
      </QueryClientProvider>,
    );

    await vi.waitFor(() =>
      expect(externalNav.replace).toHaveBeenCalledWith(
        `https://account.fde2e.com/change-password?redirectTo=${encodeURIComponent(target)}`,
      ),
    );
  });

  it("无 redirectTo 时折叠到 accounts 改密页（不带 query）", async () => {
    const fetchMock = vi.fn<typeof fetch>(async () => new Response("{}", { status: 200 }));
    vi.stubGlobal("fetch", fetchMock);
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
    });
    const router = createMemoryRouter(buildRoutes("hive"), { initialEntries: ["/change-password"] });
    render(
      <QueryClientProvider client={queryClient}>
        <RouterProvider router={router} />
      </QueryClientProvider>,
    );

    await vi.waitFor(() =>
      expect(externalNav.replace).toHaveBeenCalledWith(
        "https://account.fde2e.com/change-password",
      ),
    );
  });
});

describe("hive /login 路由级契约", () => {
  it("buildRoutes(hive) 的 /login 渲染 HiveLoginPage（品牌 + 「使用 FDE2E 账户登录」按钮）", async () => {
    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.startsWith("/api/auth/me")) {
        return new Response(JSON.stringify({ code: "E_UNAUTHENTICATED", message: "请先登录" }), {
          status: 401,
          headers: { "Content-Type": "application/json" },
        });
      }
      return new Response(JSON.stringify({ code: "E_NOT_FOUND", message: "not found" }), {
        status: 404,
        headers: { "Content-Type": "application/json" },
      });
    });
    vi.stubGlobal("fetch", fetchMock);

    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
    });
    const router = createMemoryRouter(buildRoutes("hive"), { initialEntries: ["/login"] });
    render(
      <QueryClientProvider client={queryClient}>
        <RouterProvider router={router} />
      </QueryClientProvider>,
    );

    expect(await screen.findByRole("button", { name: "使用 FDE2E 账户登录" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "登录 Hive 管理端" })).toBeInTheDocument();
    expect(externalNav.replace).not.toHaveBeenCalled();
    expect(externalNav.assign).not.toHaveBeenCalled();
  });
});
