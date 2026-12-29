// FDE2E Hive web —— 管理组 · 注册策略页单测（三态渲染/dirty 保存/范围校验就地提示/错误可重试）
//
// 页面用 `useBlocker` 做脏态离开确认 → 必须以 data router（createMemoryRouter）挂载。
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { RouterProvider, createMemoryRouter } from "react-router";

import { AdminSettingsPage } from "@/routes/admin/settings-page";
import type { AuthSettings } from "@/lib/api";

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const SETTINGS: AuthSettings = { registrationMode: "open", initialPasswordTtlHours: 72 };

const fetchMock = vi.fn<typeof fetch>();

function renderPage() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  const router = createMemoryRouter([{ path: "/", element: <AdminSettingsPage /> }]);
  return render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
}

function calledUrls(): string[] {
  return fetchMock.mock.calls.map((call) => String(call[0]));
}

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
});

describe("AdminSettingsPage", () => {
  it("渲染当前生效模式与 TTL；无改动时保存键禁用", async () => {
    fetchMock.mockResolvedValue(json(SETTINGS));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    expect(await screen.findByText("当前生效")).toBeInTheDocument();
    expect(screen.getAllByText("开放注册").length).toBeGreaterThan(0);
    expect(screen.getByText("注册模式")).toBeInTheDocument();
    expect(screen.getByDisplayValue("72")).toBeInTheDocument();
    expect((screen.getByRole("button", { name: "保存修改" }) as HTMLButtonElement).disabled).toBe(
      true,
    );
  });

  it("切换注册模式后保存 → PUT /api/admin/settings/auth", async () => {
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      if (url === "/api/admin/settings/auth" && (init as RequestInit | undefined)?.method === "PUT") {
        return Promise.resolve(json({ registrationMode: "closed", initialPasswordTtlHours: 72 }));
      }
      return Promise.resolve(json(SETTINGS));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    await screen.findByText("当前生效");
    fireEvent.click(screen.getByRole("radio", { name: /关闭注册/ }));

    const save = screen.getByRole("button", { name: "保存修改" }) as HTMLButtonElement;
    await waitFor(() => expect(save.disabled).toBe(false));
    fireEvent.click(save);

    await waitFor(() => {
      const put = fetchMock.mock.calls.find(
        (call) => (call[1] as RequestInit | undefined)?.method === "PUT",
      );
      if (!put) throw new Error("未发出 PUT 请求");
      expect(JSON.parse(String((put[1] as RequestInit).body))).toMatchObject({
        registrationMode: "closed",
      });
    });
    expect(calledUrls().some((url) => url === "/api/admin/settings/auth")).toBe(true);
  });

  it("TTL 越界：就地提示错误并禁用保存", async () => {
    fetchMock.mockResolvedValue(json(SETTINGS));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    await screen.findByText("当前生效");
    fireEvent.change(screen.getByLabelText("有效期（小时）"), { target: { value: "0" } });

    expect(await screen.findByText("请输入 1-720 之间的整数（小时）")).toBeInTheDocument();
    expect((screen.getByRole("button", { name: "保存修改" }) as HTMLButtonElement).disabled).toBe(
      true,
    );
  });

  it("错误态：可重试", async () => {
    fetchMock.mockResolvedValue(json({ code: "E_INTERNAL", message: "服务异常" }, 500));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    expect(await screen.findByText("注册策略暂时无法加载")).toBeInTheDocument();
    const before = fetchMock.mock.calls.length;
    fireEvent.click(screen.getByRole("button", { name: "重试" }));
    await waitFor(() => expect(fetchMock.mock.calls.length).toBeGreaterThan(before));
  });
});
