// FDE2E Hive web —— 管理组 · 注册策略页单测（三态渲染/dirty 保存/范围校验就地提示/错误可重试）
//
// 页面用 `useBlocker` 做脏态离开确认 → 必须以 data router（createMemoryRouter）挂载。
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { RouterProvider, createMemoryRouter } from "react-router";

import { toast } from "sonner";

import { PageChromeProvider } from "@/components/blocks/page-chrome";
import { AdminSettingsPage } from "@/routes/admin/settings-page";
import { ChromeFooterProbe } from "@/test/list-harness";
import type { AuthSettings } from "@/lib/api";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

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
  const router = createMemoryRouter([
    {
      path: "/",
      element: (
        <PageChromeProvider>
          <AdminSettingsPage />
          <ChromeFooterProbe />
        </PageChromeProvider>
      ),
    },
  ]);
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
  it("渲染当前生效模式与 TTL；无改动时 SaveBar 不渲染（无保存键、无 app-footer）", async () => {
    fetchMock.mockResolvedValue(json(SETTINGS));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    expect(await screen.findByText("当前生效")).toBeInTheDocument();
    expect(screen.getAllByText("开放注册").length).toBeGreaterThan(0);
    expect(screen.getByText("注册模式")).toBeInTheDocument();
    expect(screen.getByDisplayValue("72")).toBeInTheDocument();
    /* 无改动：SaveBar 按需隐藏，无「保存修改」按钮、无 app-footer。 */
    expect(screen.queryByRole("button", { name: "保存修改" })).toBeNull();
    expect(document.querySelector('[data-slot="app-footer"]')).toBeNull();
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

  it("TTL 越界：SaveBar 仍出现（提示修正）且保存禁用", async () => {
    fetchMock.mockResolvedValue(json(SETTINGS));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    await screen.findByText("当前生效");
    fireEvent.change(screen.getByLabelText("有效期（小时）"), { target: { value: "0" } });

    expect(await screen.findByText("请输入 1-720 之间的整数（小时）")).toBeInTheDocument();
    expect((screen.getByRole("button", { name: "保存修改" }) as HTMLButtonElement).disabled).toBe(
      true,
    );
    expect(screen.getByText("有未保存的修改，请先修正错误")).toBeInTheDocument();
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


describe("AdminSettingsPage · 壳层页脚接入（feat-hive-mobile-header-autohide）", () => {
  it("SaveBar 按需出现：无改动无 footer；改动后 footer 内出现 还原/保存修改 与 slide-in 进场类；无自写 sticky/pb-32", async () => {
    fetchMock.mockResolvedValue(json(SETTINGS));
    vi.stubGlobal("fetch", fetchMock);
    const { container } = renderPage();
    await screen.findByText("当前生效");

    /* 无改动：不渲染 footer、不预留底部安全区（无「所有修改已保存」）。 */
    expect(document.querySelector('[data-slot="app-footer"]')).toBeNull();
    expect(screen.queryByText("所有修改已保存")).toBeNull();

    fireEvent.click(screen.getByRole("radio", { name: /关闭注册/ }));
    const footer = await waitFor(() => {
      const node = document.querySelector('[data-slot="app-footer"]');
      expect(node).not.toBeNull();
      return node as HTMLElement;
    });
    const bar = footer.querySelector('[data-slot="page-footer"]');
    expect(bar).not.toBeNull();
    expect(bar?.className).toContain("animate-in");
    expect(bar?.className).toContain("slide-in-from-bottom-2");
    expect(footer.contains(screen.getByRole("button", { name: "保存修改" }))).toBe(true);
    expect(footer.contains(screen.getByRole("button", { name: "还原" }))).toBe(true);
    expect(footer.textContent).toContain("有未保存的修改");
    /* 自写吸底栏与底部留白已移除（安全区由壳层 `.app-content-safe` 统一预留）。 */
    expect(container.querySelector(".sticky")).toBeNull();
    expect(container.innerHTML).not.toContain("pb-32");
    expect(container.innerHTML).not.toContain("pb-20");
    /* 触控：移动端按钮 ≥44px 类存在。 */
    for (const name of ["保存修改", "还原"]) {
      expect(screen.getByRole("button", { name }).className).toContain("max-md:h-11");
    }
  });

  it("还原后 SaveBar 消失（dirty 归 false）", async () => {
    fetchMock.mockResolvedValue(json(SETTINGS));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    await screen.findByText("当前生效");
    fireEvent.click(screen.getByRole("radio", { name: /关闭注册/ }));
    expect(await screen.findByRole("button", { name: "保存修改" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "还原" }));
    await waitFor(() => expect(screen.queryByRole("button", { name: "保存修改" })).toBeNull());
    expect(document.querySelector('[data-slot="app-footer"]')).toBeNull();
  });

  it("保存成功后 SaveBar 消失（dirty 归 false）并弹 toast", async () => {
    let current: AuthSettings = { ...SETTINGS };
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      if (url === "/api/admin/settings/auth" && (init as RequestInit | undefined)?.method === "PUT") {
        const body = JSON.parse(String((init as RequestInit).body)) as Partial<AuthSettings>;
        current = {
          registrationMode: body.registrationMode ?? current.registrationMode,
          initialPasswordTtlHours: body.initialPasswordTtlHours ?? current.initialPasswordTtlHours,
        };
        return Promise.resolve(json(current));
      }
      return Promise.resolve(json(current));
    });
    vi.stubGlobal("fetch", fetchMock);
    vi.mocked(toast.success).mockClear();
    renderPage();

    await screen.findByText("当前生效");
    fireEvent.click(screen.getByRole("radio", { name: /关闭注册/ }));
    const save = await screen.findByRole("button", { name: "保存修改" });
    await waitFor(() => expect((save as HTMLButtonElement).disabled).toBe(false));
    fireEvent.click(save);

    await waitFor(() => expect(screen.queryByRole("button", { name: "保存修改" })).toBeNull());
    expect(document.querySelector('[data-slot="app-footer"]')).toBeNull();
    expect(toast.success).toHaveBeenCalledWith("注册策略已保存");
  });

  it("加载/错误分支不启用页脚（无 page-footer）", async () => {
    fetchMock.mockResolvedValue(json({ code: "E_INTERNAL", message: "服务异常" }, 500));
    vi.stubGlobal("fetch", fetchMock);
    const { container } = renderPage();
    expect(await screen.findByText("注册策略暂时无法加载")).toBeInTheDocument();
    expect(container.querySelector('[data-slot="page-footer"]')).toBeNull();
    expect(document.querySelector('[data-slot="app-footer"]')).toBeNull();
  });
});
