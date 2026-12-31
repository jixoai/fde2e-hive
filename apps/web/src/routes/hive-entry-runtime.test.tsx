// FDE2E Hive web —— hive 入口非 admin 运行时走向单测（P2-4 回首页 / P2-5 空态面包屑）
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes, RouterProvider, createMemoryRouter } from "react-router";

import { buildRoutes } from "@/router";
import { NotFoundPage, RequireAuth } from "@/routes/guards";
import { json, makeMe, mountApi } from "@/test/list-harness";

function makeQueryClient() {
  return new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("NotFoundPage 回首页目标（P2-4）", () => {
  function renderNotFound(role: "admin" | "user") {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe({ role, realm: "internal" }));
      throw new Error(`unexpected request: ${url}`);
    });
    return render(
      <QueryClientProvider client={makeQueryClient()}>
        <MemoryRouter initialEntries={["/nope"]}>
          <Routes>
            <Route
              path="/nope"
              element={
                <RequireAuth>
                  <NotFoundPage />
                </RequireAuth>
              }
            />
            <Route path="/" element={<div>home-root-stub</div>} />
            <Route path="/users" element={<div>users-admin-stub</div>} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );
  }

  it("hive 非 admin：回首页落 `/`（由 HiveIndexRedirect 按能力落地），不落 /users 撞 AdminOnly", async () => {
    renderNotFound("user");
    expect(await screen.findByText("页面不存在")).toBeInTheDocument();
    screen.getByRole("button", { name: "回到首页" }).click();
    expect(await screen.findByText("home-root-stub")).toBeInTheDocument();
    expect(screen.queryByText("users-admin-stub")).toBeNull();
  });

  it("hive admin：回首页仍落 /users", async () => {
    renderNotFound("admin");
    expect(await screen.findByText("页面不存在")).toBeInTheDocument();
    screen.getByRole("button", { name: "回到首页" }).click();
    expect(await screen.findByText("users-admin-stub")).toBeInTheDocument();
  });
});

describe("hive 旧管理台路径与非 admin 空态（P2-4 / P2-5）", () => {
  function renderHiveAt(path: string, role: "admin" | "user", capabilities: unknown[] = []) {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) {
        return json({ ...makeMe({ role, realm: "internal" }), capabilities });
      }
      throw new Error(`unexpected request: ${url}`);
    });
    const router = createMemoryRouter(buildRoutes("hive"), { initialEntries: [path] });
    return render(
      <QueryClientProvider client={makeQueryClient()}>
        <RouterProvider router={router} />
      </QueryClientProvider>,
    );
  }

  it("非 admin 访问旧管理台路径 /admin/settings：回 `/` 落空态，不落 AdminOnly /settings 权限不足", async () => {
    renderHiveAt("/admin/settings", "user");
    expect(await screen.findByText("当前账号没有可用的 Hive 应用")).toBeInTheDocument();
    expect(screen.queryByText("需要管理员权限")).toBeNull();
  });

  it("非 admin 空态面包屑不出现「员工管理」/「总览」（不再误露管理组），标题为 Hive", async () => {
    renderHiveAt("/", "user");
    expect(await screen.findByText("当前账号没有可用的 Hive 应用")).toBeInTheDocument();
    const breadcrumb = document.querySelector('[data-slot="breadcrumb"]');
    expect(breadcrumb).not.toBeNull();
    expect(breadcrumb?.textContent).not.toContain("员工管理");
    expect(breadcrumb?.textContent).not.toContain("总览");
    expect(breadcrumb?.textContent).toContain("Hive");
  });
});
