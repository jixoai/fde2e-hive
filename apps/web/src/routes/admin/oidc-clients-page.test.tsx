// FDE2E Hive web —— 管理组 · OIDC 应用页单测（列表/创建一次性 secret/停用/空态/错误态）
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";

import { OIDCClientsPage } from "@/routes/admin/oidc-clients-page";
import type { OIDCClient } from "@/lib/api";

function client(over: Partial<OIDCClient> = {}): OIDCClient {
  return {
    clientId: "echo-web",
    name: "Echo Web",
    kind: "public",
    redirectUris: ["https://echo.example.com/v1/auth/oidc/hive/callback"],
    postLogoutRedirectUris: [],
    scopes: ["openid", "profile", "email"],
    requirePkce: true,
    hasSecret: false,
    disabled: false,
    createdAt: "2026-12-01T08:00:00.000Z",
    updatedAt: "2026-12-01T08:00:00.000Z",
    ...over,
  };
}

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const fetchMock = vi.fn<typeof fetch>();

function renderPage() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={["/oauth-clients"]}>
        <OIDCClientsPage />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
});

describe("OIDCClientsPage", () => {
  it("列表渲染：名称、client_id、类型与状态", async () => {
    fetchMock.mockResolvedValue(
      json({
        total: 2,
        items: [
          client(),
          client({
            clientId: "internal-admin",
            name: "Internal Admin",
            kind: "confidential",
            disabled: true,
            hasSecret: true,
          }),
        ],
      }),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    expect((await screen.findAllByText("Echo Web")).length).toBeGreaterThan(0);
    expect(screen.getAllByText("echo-web").length).toBeGreaterThan(0);
    expect(screen.getAllByText("Internal Admin").length).toBeGreaterThan(0);
    expect(screen.getAllByText("启用").length).toBeGreaterThan(0);
    expect(screen.getAllByText("已停用").length).toBeGreaterThan(0);
  });

  it("注册 public 应用：POST 载荷正确，secret 一次性呈现", async () => {
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      if (url.endsWith("/api/admin/oauth/clients") && init?.method === "POST") {
        const body = JSON.parse(String(init.body)) as Record<string, unknown>;
        expect(body).toMatchObject({
          clientId: "new-app",
          name: "New App",
          kind: "public",
          redirectUris: ["https://new.example.com/callback"],
          requirePkce: true,
        });
        return Promise.resolve(json({ client: client({ clientId: "new-app", name: "New App" }), secret: "s3cr3t-value" }));
      }
      return Promise.resolve(json({ total: 0, items: [] }));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    expect(await screen.findByText("还没有 OIDC 应用")).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole("button", { name: "注册应用" })[0]);

    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("client_id"), { target: { value: "new-app" } });
    fireEvent.change(within(dialog).getByLabelText("展示名"), { target: { value: "New App" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "下一步" }));
    fireEvent.change(within(dialog).getByLabelText("回调地址"), {
      target: { value: "https://new.example.com/callback" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "注册应用" }));

    expect(await screen.findByDisplayValue("s3cr3t-value")).toBeInTheDocument();
    expect(screen.getByText(/关闭后无法再次查看/)).toBeInTheDocument();
  });

  it("停用应用：详情 → 二次确认 → POST /disable", async () => {
    fetchMock.mockImplementation((input) => {
      const url = String(input);
      if (url.includes("/disable")) return Promise.resolve(json({ ok: true }));
      return Promise.resolve(json({ total: 1, items: [client()] }));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    const trigger = await screen.findByRole("button", { name: "Echo Web 的更多操作" });
    fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false });
    fireEvent.click(trigger);
    fireEvent.click(await screen.findByRole("menuitem", { name: "查看详情" }));
    const detail = await screen.findByRole("dialog");
    fireEvent.click(within(detail).getByRole("button", { name: "停用应用" }));

    const confirm = await screen.findByRole("alertdialog");
    fireEvent.click(within(confirm).getByRole("button", { name: "停用应用" }));

    await waitFor(() => {
      const call = fetchMock.mock.calls.find(([input]) =>
        String(input).includes("/api/admin/oauth/clients/echo-web/disable"),
      );
      expect(call).toBeTruthy();
      expect(call?.[1]?.method).toBe("POST");
    });
  });

  it("启用已停用应用：详情 → PATCH disabled=false", async () => {
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      if (url.includes("/api/admin/oauth/clients/echo-web") && init?.method === "PATCH") {
        return Promise.resolve(json({ client: client({ disabled: false }) }));
      }
      return Promise.resolve(json({ total: 1, items: [client({ disabled: true })] }));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    const trigger = await screen.findByRole("button", { name: "Echo Web 的更多操作" });
    fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false });
    fireEvent.click(trigger);
    fireEvent.click(await screen.findByRole("menuitem", { name: "启用应用" }));

    await waitFor(() => {
      const call = fetchMock.mock.calls.find(([input]) =>
        String(input).includes("/api/admin/oauth/clients/echo-web"),
      );
      expect(call).toBeTruthy();
      expect(call?.[1]?.method).toBe("PATCH");
      expect(JSON.parse(String(call?.[1]?.body))).toEqual({ disabled: false });
    });
  });

  it("空态：没有应用时给出注册入口", async () => {
    fetchMock.mockResolvedValue(json({ total: 0, items: [] }));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    expect(await screen.findByText("还没有 OIDC 应用")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "注册应用" }).length).toBeGreaterThan(0);
  });

  it("错误态：加载失败可重试", async () => {
    fetchMock.mockResolvedValue(json({ error: "boom" }, 500));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    expect(await screen.findByText("加载失败")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重试" })).toBeInTheDocument();
  });
});
