// FDE2E Hive web —— 云资源 `/cloud` 路由级非 admin 拦截测试
//
// 走 buildRoutes("hive") + createMemoryRouter 挂真实路由：非 admin 账号直接访问 /cloud
// 必须落 AdminOnly 的「需要管理员权限」态，且不请求 /api/cloud/*；admin 才进入 CloudPage。
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { RouterProvider, createMemoryRouter } from "react-router";

import { buildRoutes } from "@/router";
import { json, makeMe, mountApi } from "@/test/list-harness";

function makeQueryClient() {
  return new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("hive /cloud 路由级权限门", () => {
  it("非 admin（即使带 cloud:read 能力）访问 /cloud：落「需要管理员权限」，不请求 /api/cloud/*", async () => {
    const calls = mountApi((url) => {
      if (url.startsWith("/api/auth/me")) {
        const me = makeMe({ role: "user", realm: "internal" });
        me.capabilities = [
          { capability: "cloud:read", source: "manual", expiresAt: null },
          { capability: "cloud:operate", source: "manual", expiresAt: null },
        ];
        return json(me);
      }
      if (url.startsWith("/api/agent-quick-access")) return json({ items: [] });
      throw new Error(`unexpected request: ${url}`);
    });
    const router = createMemoryRouter(buildRoutes("hive"), { initialEntries: ["/cloud"] });
    render(
      <QueryClientProvider client={makeQueryClient()}>
        <RouterProvider router={router} />
      </QueryClientProvider>,
    );
    expect(await screen.findByText("需要管理员权限")).toBeInTheDocument();
    expect(calls.calls.some((url) => url.startsWith("/api/cloud/"))).toBe(false);
  });

  it("admin 访问 /cloud：进入云资源页面并请求 /api/cloud/providers", async () => {
    const calls = mountApi((url) => {
      if (url.startsWith("/api/auth/me")) {
        const me = makeMe({ role: "admin", realm: "internal" });
        me.capabilities = [
          { capability: "cloud:read", source: "manual", expiresAt: null },
          { capability: "cloud:operate", source: "manual", expiresAt: null },
        ];
        return json(me);
      }
      if (url.startsWith("/api/agent-quick-access")) return json({ items: [] });
      if (url === "/api/cloud/providers") {
        return json({
          providers: [{ id: "ucloud", name: "UCloud", configured: true, regions: ["hk"] }],
        });
      }
      if (url.startsWith("/api/cloud/instances?")) {
        return json({ items: [], scannedRegions: 1, errors: [] });
      }
      throw new Error(`unexpected request: ${url}`);
    });
    const router = createMemoryRouter(buildRoutes("hive"), { initialEntries: ["/cloud"] });
    render(
      <QueryClientProvider client={makeQueryClient()}>
        <RouterProvider router={router} />
      </QueryClientProvider>,
    );
    expect(await screen.findByText("账号已连通，暂无云主机")).toBeInTheDocument();
    expect(calls.calls.some((url) => url === "/api/cloud/providers")).toBe(true);
  });
});
