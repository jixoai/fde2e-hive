// FDE2E Hive web —— 域名页单测（渲染 / 空态 / 错误可重试 / 释放 type-to-confirm 流）
import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";

import { DomainsPage } from "@/routes/admin/domains-page";
import { json, makeMe, mountApi, renderPage, type ApiHandler } from "@/test/list-harness";
import type { MeResponse } from "@/lib/api";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const DOMAIN_OPTIONS = {
  siteDomain: "site.fde2e.com",
  serviceSlugs: ["web", "api"],
  targetKinds: ["channel", "upstream"],
  cooldownDays: 30,
  maxTargetLength: 256,
  username: "alice",
  example: "web-alice.site.fde2e.com",
};

const ACTIVE_DOMAIN = {
  id: "d1",
  userId: "u-self",
  username: "alice",
  serviceSlug: "web",
  fqdn: "web-alice.site.fde2e.com",
  url: "https://web-alice.site.fde2e.com",
  targetKind: "upstream" as const,
  target: "http://127.0.0.1:8080",
  status: "active" as const,
  createdAt: "2026-11-01T10:00:00.000Z",
  releasedAt: null,
  cooldownUntil: null,
};

function handler(overrides: { me?: MeResponse; list?: () => Response } = {}): ApiHandler {
  const list =
    overrides.list ??
    (() => json({ total: 1, page: 1, pageSize: 20, items: [ACTIVE_DOMAIN] }));
  return (url, init) => {
    if (url.startsWith("/api/auth/me")) return json(overrides.me ?? makeMe());
    if (url.startsWith("/api/domains/options")) return json(DOMAIN_OPTIONS);
    if (url.startsWith("/api/domains/") && init.method === "POST") {
      return json({ ok: true, domain: { ...ACTIVE_DOMAIN, status: "released" } });
    }
    if (url.startsWith("/api/domains")) return list();
    throw new Error(`unexpected request: ${url}`);
  };
}

afterEach(() => {
  vi.unstubAllGlobals();
  window.localStorage.clear();
});

describe("DomainsPage", () => {
  it("渲染：列出域名、呈现状态筛选与刷新；后端无搜索能力 → 不渲染搜索框", async () => {
    mountApi(handler());
    renderPage(<DomainsPage />, { route: "/domains" });

    expect(await screen.findByText("web-alice.site.fde2e.com")).toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: "筛选域名状态" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /刷新/ })).toBeInTheDocument();
    /* 不造假：域名端点无 search 参数，故不呈现搜索框 */
    expect(screen.queryByRole("textbox")).toBeNull();
  });

  it("空态：给出可行动引导（申请域名）", async () => {
    mountApi(handler({ list: () => json({ total: 0, page: 1, pageSize: 20, items: [] }) }));
    renderPage(<DomainsPage />, { route: "/domains" });

    const title = await screen.findByText("还没有域名");
    const region = title.closest('[data-slot="empty-state"]') as HTMLElement;
    expect(within(region).getByRole("button", { name: "申请域名" })).toBeInTheDocument();
  });

  it("错误态：可重试（重试触发再次请求）", async () => {
    const api = mountApi(
      handler({ list: () => json({ code: "E_INTERNAL", message: "服务暂时不可用" }, 500) }),
    );
    renderPage(<DomainsPage />, { route: "/domains" });

    expect(await screen.findByText("域名暂时无法加载")).toBeInTheDocument();
    const before = api.calls.length;
    fireEvent.click(screen.getByRole("button", { name: /重试/ }));
    await waitFor(() => {
      expect(api.calls.length).toBeGreaterThan(before);
    });
  });

  it("释放域名：type-to-confirm 键入完整域名方可确认，确认后 POST release", async () => {
    const api = mountApi(handler());
    renderPage(<DomainsPage />, { route: "/domains" });

    await screen.findByText("web-alice.site.fde2e.com");
    fireEvent.click(screen.getByRole("button", { name: /更多操作/ }));

    fireEvent.click(await screen.findByRole("menuitem", { name: "释放域名" }));

    const dialog = await screen.findByRole("alertdialog");
    const confirm = within(dialog).getByRole("button", { name: "释放域名" });
    expect(confirm).toBeDisabled();

    const input = within(dialog).getByRole("textbox");
    fireEvent.change(input, { target: { value: "wrong" } });
    expect(confirm).toBeDisabled();

    fireEvent.change(input, { target: { value: "web-alice.site.fde2e.com" } });
    expect(confirm).toBeEnabled();

    fireEvent.click(confirm);
    await waitFor(() => {
      expect(api.calls).toContain("/api/domains/d1/release");
    });
    expect(api.initOf("/api/domains/d1/release").method).toBe("POST");
  }, 20000);

  it("作用域=全站：追加「所有者」列（admin）", async () => {
    mountApi(handler({ me: makeMe({ role: "admin", username: "admin1" }) }));
    renderPage(<DomainsPage />, { route: "/domains", isAdmin: true, scope: "all" });

    expect(await screen.findByRole("columnheader", { name: "所有者" })).toBeInTheDocument();
  });
});
