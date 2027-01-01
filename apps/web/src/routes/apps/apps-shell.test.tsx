// FDE2E Hive web —— 应用组路由壳单测（hive-app-integrations）
//
// 锁定：① router 里两条 `apps/*` 通配路由在位（路径契约，后续页面代理不得改写）；
// ② 有能力 → 占位容器的「正在接入」态；③ 无能力 → 官方 CapabilityDenied（直接 URL
// 访问同样有权限态，不只靠导航隐藏）。
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router";

import type { Capability } from "@/lib/api";
import { ScopeProvider } from "@/lib/scope";
import { BugsinkApp } from "@/routes/apps/bugsink-app";
import { SkillsApp } from "@/routes/apps/skills-app";
import { buildRoutes } from "@/router";
import { PageChromeProvider } from "@/components/blocks/page-chrome";
import { ChromeTitleProbe, json, makeMe, mountApi } from "@/test/list-harness";

function capability(name: string): Capability {
  return { capability: name, source: "manual", expiresAt: null };
}

function stubMe(capabilities: Capability[]): void {
  mountApi((url) => {
    if (url.startsWith("/api/auth/me")) return json({ ...makeMe(), capabilities });
    throw new Error(`unexpected request: ${url}`);
  });
}

function renderApp(element: React.ReactNode, route = "/", path = "/*") {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[route]}>
        <ScopeProvider isAdmin={false}>
          <PageChromeProvider>
            <ChromeTitleProbe />
            <Routes>
              <Route path={path} element={element} />
            </Routes>
          </PageChromeProvider>
        </ScopeProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

afterEach(() => {
  vi.unstubAllGlobals();
  window.localStorage.clear();
});

describe("应用路由路径契约", () => {
  it("AppShell 子路由含 apps/bugsink/* 与 apps/skills/*（通配交容器内部分工）", () => {
    const root = buildRoutes("hive")[0];
    const shell = root.children?.find((route) => route.path === "/");
    const paths = (shell && "children" in shell ? shell.children : []).map(
      (child: { path?: string }) => child.path,
    );

    expect(paths).toContain("apps/bugsink/*");
    expect(paths).toContain("apps/skills/*");
    expect(paths).toContain("apps/magpie/*");
    expect(paths).toContain("apps/points/*");
  });
});

describe("错误监控容器 /apps/bugsink", () => {
  it("具备 bugtracker:read：index 渲染项目列表（非占位）", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) {
        return json({ ...makeMe(), capabilities: [capability("bugtracker:read")] });
      }
      if (url.startsWith("/api/apps/bugsink/projects")) {
        return json({
          items: [
            {
              id: 7,
              slug: "omni-web",
              name: "Omni Web",
              visibility: "private",
              digestedEventCount: 3,
              storedEventCount: 2,
            },
          ],
        });
      }
      throw new Error(`unexpected request: ${url}`);
    });
    renderApp(<BugsinkApp />, "/apps/bugsink", "/apps/bugsink/*");

    expect(await screen.findByRole("heading", { name: "错误监控" })).toBeInTheDocument();
    expect(await screen.findByText("Omni Web")).toBeInTheDocument();
    expect(screen.queryByText("权限不足")).not.toBeInTheDocument();
  });

  it("无能力（直接 URL 访问）：就地权限态且不请求项目接口", async () => {
    const api = mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json({ ...makeMe(), capabilities: [] });
      throw new Error(`unexpected request: ${url}`);
    });
    renderApp(<BugsinkApp />, "/apps/bugsink", "/apps/bugsink/*");

    expect(await screen.findByText("当前账号没有错误监控权限")).toBeInTheDocument();
    expect(screen.getByText(/读取错误监控/)).toBeInTheDocument();
    expect(api.calls.some((call) => call.includes("/api/apps/bugsink"))).toBe(false);
  });
});

describe("技能库容器 /apps/skills", () => {
  it("具备 skills:read：渲染技能库目录（空目录给引导式空态）", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) {
        return json({ ...makeMe(), capabilities: [capability("skills:read")] });
      }
      if (url.startsWith("/api/apps/skills/catalog")) {
        return json({ items: [], total: 0, page: 1, pageSize: 20 });
      }
      throw new Error(`unexpected request: ${url}`);
    });
    renderApp(<SkillsApp />);

    expect(await screen.findByRole("heading", { name: "技能库" })).toBeInTheDocument();
    expect(await screen.findByText("技能库还没有已发布的技能")).toBeInTheDocument();
    expect(screen.queryByText("权限不足")).not.toBeInTheDocument();
  });

  it("无能力（直接 URL 访问）：就地「权限不足」，不渲染目录内容", async () => {
    stubMe([capability("bugtracker:read")]);
    renderApp(<SkillsApp />);

    expect(await screen.findByText("权限不足")).toBeInTheDocument();
    expect(screen.getByText(/浏览技能库/)).toBeInTheDocument();
    expect(screen.queryByText("技能库还没有已发布的技能")).not.toBeInTheDocument();
  });
});
