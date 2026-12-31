// FDE2E Hive web —— Chat 积分充值卡片单测（feat-pay-products-recharge-queue）
//
// 覆盖：默认读取配置渲染（禁用、无应用）、选择收款应用后保存 PUT 形状（enabled/payAppId）、
// 启用但缺应用的客户端校验、商品维护入口指向 /pay/products?category=chat-points、
// 后端 400 错误展示。
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { RouterProvider, createMemoryRouter } from "react-router";

import { ChatRechargeCard } from "@/routes/apps/chat/chat-recharge-card";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const APPS = [
  {
    id: "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa",
    appid: "app_ChatPay",
    name: "FDE2E-Chat",
    ownerAccountId: "u-self",
    status: "active",
    apiSecretPrefix: "pp_api_",
    apiSecretFingerprint: "fp",
    webhookKeyFingerprint: "fp",
    brand: {},
    revision: 1,
    createdAt: "2026-12-30T00:00:00.000Z",
    updatedAt: "2026-12-30T00:00:00.000Z",
    myRole: "manage",
  },
];

const fetchMock = vi.fn<typeof fetch>();

function mount(initial: { enabled: boolean; payAppId: string; updatedBy?: string }) {
  let current = { ...initial };
  fetchMock.mockImplementation((input, init) => {
    const url = String(input);
    const method = (init as RequestInit | undefined)?.method ?? "GET";
    if (url === "/api/apps/chat/recharge-config" && method === "GET") {
      return Promise.resolve(json(current));
    }
    if (url === "/api/apps/chat/recharge-config" && method === "PUT") {
      const body = JSON.parse(String((init as RequestInit | undefined)?.body ?? "{}"));
      current = { enabled: body.enabled, payAppId: body.payAppId ?? "", updatedBy: "admin" };
      return Promise.resolve(json(current));
    }
    if (url === "/api/pay/apps" && method === "GET") {
      return Promise.resolve(json({ items: APPS, total: APPS.length }));
    }
    return Promise.resolve(json({ code: "E_NOT_FOUND", message: "not found" }, 404));
  });
  vi.stubGlobal("fetch", fetchMock);
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  const router = createMemoryRouter([{ path: "/", element: <ChatRechargeCard /> }]);
  return render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
}

function calledRequests() {
  return fetchMock.mock.calls.map((call) => ({
    url: String(call[0]),
    method: (call[1] as RequestInit | undefined)?.method ?? "GET",
    body: (() => {
      const raw = (call[1] as RequestInit | undefined)?.body;
      if (typeof raw !== "string" || raw.length === 0) return undefined;
      try {
        return JSON.parse(raw) as Record<string, unknown>;
      } catch {
        return raw;
      }
    })(),
  }));
}

async function chooseOption(trigger: HTMLElement, optionName: string) {
  fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false });
  fireEvent.click(trigger);
  const option = await screen.findByRole("option", { name: optionName });
  fireEvent.pointerDown(option, { button: 0, ctrlKey: false });
  fireEvent.pointerUp(option, { button: 0, ctrlKey: false });
  fireEvent.click(option);
}

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
});

describe("ChatRechargeCard", () => {
  it("读取默认配置：禁用、请求选中应用；无改动时保存按钮禁用", async () => {
    mount({ enabled: false, payAppId: "" });
    expect(await screen.findByRole("switch", { name: "启用积分充值" })).toHaveAttribute("aria-checked", "false");
    expect(screen.getByRole("button", { name: "保存积分充值" })).toBeDisabled();
  });

  it("启用 → 选择收款应用 → 保存 PUT 只含 enabled/payAppId", async () => {
    mount({ enabled: false, payAppId: "" });
    await screen.findByRole("switch", { name: "启用积分充值" });
    fireEvent.click(screen.getByRole("switch", { name: "启用积分充值" }));
    await waitFor(() => expect(screen.getByText("启用积分充值需要选择收款交易应用")).toBeInTheDocument());

    await chooseOption(screen.getByLabelText("收款交易应用"), "FDE2E-Chat（app_ChatPay）");
    const save = screen.getByRole("button", { name: "保存积分充值" });
    await waitFor(() => expect(save).toBeEnabled());
    fireEvent.click(save);
    await waitFor(() => {
      const put = calledRequests().find((item) => item.method === "PUT");
      expect(put?.url).toBe("/api/apps/chat/recharge-config");
      expect(put?.body).toEqual({
        enabled: true,
        payAppId: APPS[0].id,
      });
    });
  });

  it("商品维护入口指向 /pay/products?category=chat-points，且不再有积分包编辑表格", async () => {
    mount({ enabled: false, payAppId: "" });
    await screen.findByRole("switch", { name: "启用积分充值" });
    const link = screen.getByRole("button", { name: "管理商品" });
    expect(link).toHaveAttribute("href", "/pay/products?category=chat-points");
    expect(screen.queryByLabelText("积分包 1 id")).not.toBeInTheDocument();
    expect(screen.queryByText("积分包")).not.toBeInTheDocument();
  });

  it("后端校验失败（如应用缺回调域）：展示错误信息", async () => {
    const stored = { enabled: false, payAppId: "", updatedBy: "" };
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      const method = (init as RequestInit | undefined)?.method ?? "GET";
      if (url === "/api/apps/chat/recharge-config" && method === "GET") return Promise.resolve(json(stored));
      if (url === "/api/apps/chat/recharge-config" && method === "PUT") {
        return Promise.resolve(
          json({ code: "E_VALIDATION", message: "参数校验失败：收款交易应用未配置「回跳域」（如 https://chat.fde2e.com）" }, 400),
        );
      }
      if (url === "/api/pay/apps" && method === "GET") return Promise.resolve(json({ items: APPS, total: 1 }));
      return Promise.resolve(json({ code: "E_NOT_FOUND", message: "not found" }, 404));
    });
    vi.stubGlobal("fetch", fetchMock);
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
    const router = createMemoryRouter([{ path: "/", element: <ChatRechargeCard /> }]);
    render(
      <QueryClientProvider client={queryClient}>
        <RouterProvider router={router} />
      </QueryClientProvider>,
    );
    await screen.findByRole("switch", { name: "启用积分充值" });
    fireEvent.click(screen.getByRole("switch", { name: "启用积分充值" }));
    await chooseOption(screen.getByLabelText("收款交易应用"), "FDE2E-Chat（app_ChatPay）");
    const save = screen.getByRole("button", { name: "保存积分充值" });
    await waitFor(() => expect(save).toBeEnabled());
    fireEvent.click(save);
    expect(await screen.findByText(/未配置「回跳域」/)).toBeInTheDocument();
    // 保存失败保持未保存态：开关仍为启用、页脚仍显示未保存、未写入新配置
    expect(screen.getByRole("switch", { name: "启用积分充值" })).toHaveAttribute("aria-checked", "true");
    expect(screen.getByTestId("chat-recharge-status")).toHaveTextContent("积分充值有未保存的修改");
    expect(calledRequests().filter((item) => item.method === "PUT")).toHaveLength(1);
  });
});
