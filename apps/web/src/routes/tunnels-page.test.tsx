// FDE2E Hive web —— 通道页单测（渲染 / 吊销 type-to-confirm 流 / 空态）
import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";

import { TunnelsPage } from "@/routes/tunnels-page";
import { json, makeMe, mountApi, renderPage, type ApiHandler } from "@/test/list-harness";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const TUNNEL_OPTIONS = {
  siteDomain: "site.fde2e.com",
  serviceSlugs: ["web", "api"],
  maxActiveChannels: 5,
  dailyCreateLimit: 10,
  expiresDays: 30,
  frps: { serverAddr: "tunnel.fde2e.com", serverPort: 13600, tls: true },
  defaultTarget: { host: "127.0.0.1", port: 8788 },
  username: "alice",
  example: "web-alice.site.fde2e.com",
};

const ACTIVE_TUNNEL = {
  id: "t1",
  userId: "u-self",
  username: "alice",
  serviceSlug: "web",
  subdomain: "web-alice",
  proxyName: "web-alice",
  fqdn: "web-alice.site.fde2e.com",
  url: "https://web-alice.site.fde2e.com",
  targetHost: "127.0.0.1",
  targetPort: 8788,
  status: "active" as const,
  expiresAt: "2026-12-01T00:00:00.000Z",
  createdAt: "2026-11-01T10:00:00.000Z",
  revokedAt: null,
  frpc: {
    serverAddr: "tunnel.fde2e.com",
    serverPort: 13600,
    tls: true,
    customDomain: "web-alice.site.fde2e.com",
    subdomain: "web-alice",
    subdomainHost: "site.fde2e.com",
    proxyName: "web-alice",
    targetHost: "127.0.0.1",
    targetPort: 8788,
  },
};

function handler(overrides: { list?: () => Response } = {}): ApiHandler {
  const list =
    overrides.list ??
    (() => json({ total: 1, page: 1, pageSize: 20, items: [ACTIVE_TUNNEL] }));
  return (url, init) => {
    if (url.startsWith("/api/auth/me")) return json(makeMe());
    if (url.startsWith("/api/tunnels/options")) return json(TUNNEL_OPTIONS);
    if (url.startsWith("/api/tunnels/") && init.method === "DELETE") {
      return json({ ok: true, revoked: true, channel: { ...ACTIVE_TUNNEL, status: "revoked" } });
    }
    if (url.startsWith("/api/tunnels")) return list();
    throw new Error(`unexpected request: ${url}`);
  };
}

afterEach(() => {
  vi.unstubAllGlobals();
  window.localStorage.clear();
});

describe("TunnelsPage", () => {
  it("渲染：列出通道与本地目标", async () => {
    mountApi(handler());
    renderPage(<TunnelsPage />, { route: "/tunnels" });

    expect(await screen.findByText("web-alice.site.fde2e.com")).toBeInTheDocument();
    expect(screen.getByText("127.0.0.1:8788")).toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: "筛选通道状态" })).toBeInTheDocument();
  });

  it("吊销通道：type-to-confirm 键入子域标签方可确认，确认后 DELETE", async () => {
    const api = mountApi(handler());
    renderPage(<TunnelsPage />, { route: "/tunnels" });

    await screen.findByText("web-alice.site.fde2e.com");
    fireEvent.click(screen.getByRole("button", { name: /更多操作/ }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "吊销通道" }));

    const dialog = await screen.findByRole("alertdialog");
    const confirm = within(dialog).getByRole("button", { name: "吊销通道" });
    expect(confirm).toBeDisabled();

    const input = within(dialog).getByRole("textbox");
    fireEvent.change(input, { target: { value: "web-alice.site.fde2e.com" } });
    /* 需键入的是**子域标签**（web-alice），不是完整域名 */
    expect(confirm).toBeDisabled();

    fireEvent.change(input, { target: { value: "web-alice" } });
    expect(confirm).toBeEnabled();

    fireEvent.click(confirm);
    await waitFor(() => {
      expect(api.calls).toContain("/api/tunnels/t1");
    });
    expect(api.initOf("/api/tunnels/t1").method).toBe("DELETE");
  }, 20000);

  it("空态：给出创建通道引导", async () => {
    mountApi(handler({ list: () => json({ total: 0, page: 1, pageSize: 20, items: [] }) }));
    renderPage(<TunnelsPage />, { route: "/tunnels" });

    const title = await screen.findByText("还没有通道");
    const region = title.closest('[data-slot="empty-state"]') as HTMLElement;
    expect(within(region).getByRole("button", { name: "创建通道" })).toBeInTheDocument();
  });
});
