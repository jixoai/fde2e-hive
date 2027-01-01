// FDE2E Hive web —— 列表页测试装配（G2 列表组共用）
//
// 给三张列表页提供一致的挂载环境：QueryClient + MemoryRouter（useSearchParams/Link）+
// ScopeProvider（useScope），并提供按 URL 分派的 fetch 桩与请求记录。
import type { ReactElement } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { vi } from "vitest";

import {
  PageChromeProvider,
  useHasPageFooter,
  usePageChrome,
  usePageIdentity,
} from "@/components/blocks/page-chrome";
import type { Account, MeResponse } from "@/lib/api";
import { ScopeProvider, type Scope } from "@/lib/scope";

/**
 * 单测用顶栏身份探针（change feat-hive-topbar-page-header）：
 * - 以 `role="heading" aria-level=1`（**不是真实 `<h1>` 元素**）镜像 AppShell 顶栏注册的
 *   标题与 meta，让独立挂载的页面单测可用 `getByRole("heading", { level: 1 })` 断言标题；
 * - 不渲染真实 `<h1>`：页面若仍残留自己的 `<h1>`，`document.querySelectorAll("h1")` 会暴露出来
 *   （见 test/single-h1-contract.test.tsx 的单 h1 契约断言），不会被探针掩蔽。
 */
export function ChromeTitleProbe() {
  const identity = usePageIdentity();
  if (!identity) return null;
  return (
    <div data-testid="chrome-title-probe">
      <div role="heading" aria-level={1} id="page-title" data-testid="chrome-title">
        {identity.title}
      </div>
      {identity.meta ? (
        <span data-slot="page-meta" title={identity.metaText}>
          {identity.meta}
        </span>
      ) : null}
    </div>
  );
}

/**
 * 单测用壳层页脚探针（change feat-hive-mobile-header-autohide）：镜像 AppShell 的
 * `[data-slot="app-footer"]` + portal 宿主，仅在页面注册 PageFooter 时渲染（无页脚不渲染、不占位）。
 * 页面单测里 SaveBar 的「dirty 出现 / !dirty 无 footer」可直接断言 `[data-slot="app-footer"]`。
 */
export function ChromeFooterProbe() {
  const chrome = usePageChrome();
  const hasFooter = useHasPageFooter();
  return (
    <div data-testid="chrome-footer-probe">
      {hasFooter ? (
        <footer data-slot="app-footer">
          <div
            data-slot="page-footer-slot"
            ref={(el) => {
              chrome?.setFooterHost(el);
            }}
          />
        </footer>
      ) : null}
    </div>
  );
}

export function makeMe(overrides: Partial<Account> = {}): MeResponse {
  const account: Account = {
    id: "u-self",
    username: "alice",
    displayName: "Alice",
    email: "alice@users.hive.internal",
    role: "user",
    banned: false,
    kind: "personal",
    parentAccountId: null,
    createdVia: "open",
    mustChangePassword: false,
    initialPasswordExpiresAt: null,
    createdAt: "2026-11-01T00:00:00.000Z",
    ...overrides,
  };
  return { account, mustChangePassword: false, capabilities: [], primaryEmail: account.email || null, emails: [] };
}

export function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

export type ApiHandler = (url: string, init: RequestInit) => Response;

/** 安装 fetch 桩；返回请求 URL 记录（断言用）。 */
export function mountApi(handler: ApiHandler): { calls: string[]; initOf: (url: string) => RequestInit } {
  const calls: string[] = [];
  const inits = new Map<string, RequestInit>();
  const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
    const url =
      typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
    const requestInit = (init ?? {}) as RequestInit;
    calls.push(url);
    inits.set(url, requestInit);
    return handler(url, requestInit);
  });
  vi.stubGlobal("fetch", fetchMock);
  return {
    calls,
    initOf: (url: string) => inits.get(url) ?? {},
  };
}

export function renderPage(
  element: ReactElement,
  options: { route?: string; isAdmin?: boolean; scope?: Scope } = {},
): ReturnType<typeof render> {
  try {
    window.localStorage.setItem("hive.console.scope", options.scope ?? "mine");
  } catch {
    /* 存储不可用：忽略 */
  }
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[options.route ?? "/"]}>
        <ScopeProvider isAdmin={options.isAdmin ?? false}>
          <PageChromeProvider>
            <ChromeTitleProbe />
            <ChromeFooterProbe />
            {element}
          </PageChromeProvider>
        </ScopeProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

/** 模拟 390 窄屏视口（驱动 `useIsMobile()` 走卡片列表分支）。 */
export function mountMobileViewport(): void {
  Object.defineProperty(window, "innerWidth", { configurable: true, writable: true, value: 390 });
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: /max-width/.test(query),
    media: query,
    onchange: null,
    addListener: () => undefined,
    removeListener: () => undefined,
    addEventListener: () => undefined,
    removeEventListener: () => undefined,
    dispatchEvent: () => false,
  }));
}

export function resetViewport(): void {
  Object.defineProperty(window, "innerWidth", { configurable: true, writable: true, value: 1024 });
}
