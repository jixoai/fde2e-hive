// FDE2E Hive web —— Chat 应用管理页单测（五态 / 无共享 Key / Magpie 服务绑定 / 模型选择器开关 / 保存载荷 / 临时 Key 测试连接）
//
// 页面用 `useBlocker` 做脏态离开确认 → 必须以 data router（createMemoryRouter）挂载。
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { RouterProvider, createMemoryRouter } from "react-router";

import type { ChatAppConfig, MagpieService } from "@/lib/api";
import { ChatApp } from "@/routes/apps/chat-app";

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const SERVICES: MagpieService[] = [
  {
    id: "11111111-2222-3333-4444-555555555555",
    slug: "fde2e",
    name: "FDE2E 默认",
    baseUrl: "https://fde2e.aiweb.xin",
    enabled: true,
    isDefault: true,
    webKeyConfigured: true,
    webKeyMask: "••••••••",
    userKeyCount: 2,
    createdAt: "2026-12-28T00:00:00.000Z",
    updatedAt: "2026-12-28T00:00:00.000Z",
  },
  {
    id: "22222222-3333-4444-5555-666666666666",
    slug: "backup",
    name: "备用实例",
    baseUrl: "https://backup.aiweb.xin",
    enabled: true,
    isDefault: false,
    webKeyConfigured: true,
    webKeyMask: "••••••••",
    userKeyCount: 0,
    createdAt: "2026-12-28T00:00:00.000Z",
    updatedAt: "2026-12-28T00:00:00.000Z",
  },
  {
    id: "33333333-4444-5555-6666-777777777777",
    slug: "disabled",
    name: "已停用实例",
    baseUrl: "https://disabled.aiweb.xin",
    enabled: false,
    isDefault: false,
    webKeyConfigured: true,
    webKeyMask: "••••••••",
    userKeyCount: 0,
    createdAt: "2026-12-28T00:00:00.000Z",
    updatedAt: "2026-12-28T00:00:00.000Z",
  },
];

const BASE_CONFIG: ChatAppConfig = {
  enabled: false,
  magpieServiceId: SERVICES[0].id,
  magpieServiceName: SERVICES[0].name,
  baseUrl: SERVICES[0].baseUrl,
  showModelSelector: true,
  model: "auto/deepseek-v4.1-flash",
  models: ["auto/deepseek-v4.1-flash"],
  systemPrompt: "",
  updatedAt: "2026-12-27T10:00:00.000Z",
  updatedBy: "admin",
};

const fetchMock = vi.fn<typeof fetch>();

function renderPage() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  const router = createMemoryRouter([{ path: "/", element: <ChatApp /> }]);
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

function mountConfig(
  initial: ChatAppConfig = BASE_CONFIG,
  options?: { services?: MagpieService[]; servicesStatus?: number },
) {
  let current = initial;
  const services = options?.services ?? SERVICES;
  fetchMock.mockImplementation((input, init) => {
    const url = String(input);
    const method = (init as RequestInit | undefined)?.method ?? "GET";
    if (url === "/api/apps/magpie/services" && method === "GET") {
      if (options?.servicesStatus) {
        return Promise.resolve(
          json({ code: "E_INTERNAL", message: "Magpie 管理暂时不可用" }, options.servicesStatus),
        );
      }
      return Promise.resolve(json({ items: services }));
    }
    if (url === "/api/apps/chat/config" && method === "GET") {
      return Promise.resolve(json(current));
    }
    if (url === "/api/apps/chat/config" && method === "PUT") {
      const body = JSON.parse(String((init as RequestInit | undefined)?.body ?? "{}")) as Record<
        string,
        unknown
      >;
      const service = services.find((item) => item.id === body.magpieServiceId);
      current = {
        ...current,
        enabled: Boolean(body.enabled),
        magpieServiceId: String(body.magpieServiceId ?? current.magpieServiceId),
        magpieServiceName: service?.name ?? current.magpieServiceName,
        baseUrl: service?.baseUrl ?? current.baseUrl,
        showModelSelector:
          typeof body.showModelSelector === "boolean"
            ? body.showModelSelector
            : current.showModelSelector,
        model: String(body.model ?? current.model),
        models: Array.isArray(body.models) ? (body.models as string[]) : current.models,
        systemPrompt: String(body.systemPrompt ?? current.systemPrompt),
        updatedBy: "admin",
      };
      return Promise.resolve(json(current));
    }
    if (url === "/api/apps/chat/test" && method === "POST") {
      return Promise.resolve(
        json({
          ok: true,
          baseUrl: current.baseUrl,
          models: [
            { id: "auto/deepseek-v4.1-flash", displayName: "DeepSeek V4.1 Flash" },
            { id: "openai/gpt-5", displayName: "GPT-5" },
          ],
          count: 2,
          latencyMs: 42,
        }),
      );
    }
    return Promise.resolve(json({ code: "E_NOT_FOUND", message: "not found" }, 404));
  });
  vi.stubGlobal("fetch", fetchMock);
}

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
});

describe("ChatApp", () => {
  it("渲染已加载配置：网关地址只读、无共享 Key、模型选择器开关默认开、无改动时保存键禁用", async () => {
    mountConfig();
    renderPage();

    expect(await screen.findByText(/FDE2E 默认（默认） · https:\/\/fde2e\.aiweb\.xin/)).toBeInTheDocument();
    const baseInput = (await screen.findByLabelText("派生网关地址（只读）")) as HTMLInputElement;
    expect(baseInput.value).toBe("https://fde2e.aiweb.xin");
    expect(baseInput.readOnly).toBe(true);
    expect((screen.getByLabelText("默认模型") as HTMLInputElement).value).toBe(
      "auto/deepseek-v4.1-flash",
    );
    expect(screen.getByRole("switch", { name: "显示模型选择器" })).toHaveAttribute(
      "aria-checked",
      "true",
    );
    expect(screen.getByText(/关闭后聊天页隐藏模型选择器/)).toBeInTheDocument();
    expect(screen.getByText(/Key 按登录用户下发/)).toBeInTheDocument();
    expect(screen.queryByLabelText("API Key")).toBeNull();
    expect(screen.queryByLabelText("网关地址")).toBeNull();
    expect(screen.queryByDisplayValue("sk-")).toBeNull();
    expect((screen.getByRole("button", { name: "保存修改" }) as HTMLButtonElement).disabled).toBe(
      true,
    );
    // Disabled services are not offered in the binding dropdown.
    expect(screen.queryByText(/已停用实例/)).toBeNull();
  });

  it("启用并修改提示词保存 → PUT 载荷带 magpieServiceId 与 showModelSelector，不含 baseUrl/apiKey", async () => {
    mountConfig();
    renderPage();

    await screen.findByText(/FDE2E 默认（默认）/);
    fireEvent.click(screen.getByRole("switch", { name: "启用公开聊天配置" }));
    fireEvent.change(screen.getByLabelText("附加系统提示词"), {
      target: { value: "你是 fde2e 助手" },
    });

    const save = screen.getByRole("button", { name: "保存修改" }) as HTMLButtonElement;
    await waitFor(() => expect(save.disabled).toBe(false));
    fireEvent.click(save);

    await waitFor(() => {
      const put = calledRequests().find((item) => item.method === "PUT");
      expect(put).toBeTruthy();
      expect(put?.url).toBe("/api/apps/chat/config");
      expect(put?.body).toEqual({
        enabled: true,
        magpieServiceId: SERVICES[0].id,
        showModelSelector: true,
        model: "auto/deepseek-v4.1-flash",
        models: ["auto/deepseek-v4.1-flash"],
        systemPrompt: "你是 fde2e 助手",
      });
      expect(put?.body).not.toHaveProperty("apiKey");
      expect(put?.body).not.toHaveProperty("baseUrl");
      expect(put?.body).not.toHaveProperty("clearApiKey");
    });

    await waitFor(() => expect(screen.getByText("所有修改已保存")).toBeInTheDocument());
  });

  it("关闭模型选择器开关后保存 → PUT 载荷 showModelSelector=false", async () => {
    mountConfig();
    renderPage();

    await screen.findByText(/FDE2E 默认（默认）/);
    fireEvent.click(screen.getByRole("switch", { name: "显示模型选择器" }));

    const save = screen.getByRole("button", { name: "保存修改" }) as HTMLButtonElement;
    await waitFor(() => expect(save.disabled).toBe(false));
    fireEvent.click(save);

    await waitFor(() => {
      const put = calledRequests().find((item) => item.method === "PUT");
      expect(put?.body).toMatchObject({ showModelSelector: false });
    });
  });

  it("测试连接必须填写临时 Key 并使用所选 Magpie 服务 id 探测网关", async () => {
    mountConfig();
    renderPage();

    await screen.findByText(/FDE2E 默认（默认）/);
    fireEvent.click(screen.getByRole("button", { name: "测试连接并获取模型" }));
    await waitFor(() => {
      expect(calledRequests().find((item) => item.url === "/api/apps/chat/test")).toBeUndefined();
    });

    fireEvent.change(screen.getByLabelText("测试用 API Key"), {
      target: { value: "sk-temp-probe-key-0001" },
    });
    fireEvent.click(screen.getByRole("button", { name: "测试连接并获取模型" }));

    expect(await screen.findByText(/连接成功：2 个可用模型（42 ms）/)).toBeInTheDocument();
    const testReq = calledRequests().find((item) => item.url === "/api/apps/chat/test");
    expect(testReq?.body).toEqual({
      magpieServiceId: SERVICES[0].id,
      apiKey: "sk-temp-probe-key-0001",
    });
    // The temporary probe key is never persisted into a PUT payload.
    expect(calledRequests().some((item) => item.method === "PUT")).toBe(false);

    fireEvent.click(screen.getByRole("button", { name: "填入可选模型" }));
    const textarea = screen.getByLabelText("可选模型列表") as HTMLTextAreaElement;
    expect(textarea.value).toBe("auto/deepseek-v4.1-flash\nopenai/gpt-5");

    const save = screen.getByRole("button", { name: "保存修改" }) as HTMLButtonElement;
    await waitFor(() => expect(save.disabled).toBe(false));
    fireEvent.click(save);

    await waitFor(() => {
      const put = calledRequests().find((item) => item.method === "PUT");
      expect(put?.body).toMatchObject({
        models: ["auto/deepseek-v4.1-flash", "openai/gpt-5"],
      });
      expect(put?.body).not.toHaveProperty("apiKey");
    });
  });

  it("非法默认模型就地报错并阻止保存", async () => {
    mountConfig();
    renderPage();

    const modelInput = (await screen.findByLabelText("默认模型")) as HTMLInputElement;
    fireEvent.change(modelInput, { target: { value: "bad model!" } });

    expect(await screen.findByText(/默认模型只能包含字母、数字/)).toBeInTheDocument();
    expect((screen.getByRole("button", { name: "保存修改" }) as HTMLButtonElement).disabled).toBe(
      true,
    );
  });

  it("无可用 Magpie 服务时提示去 Magpie 页配置且保存禁用", async () => {
    mountConfig(
      {
        ...BASE_CONFIG,
        magpieServiceId: "",
        magpieServiceName: undefined,
        baseUrl: "",
      },
      { services: [SERVICES[2]] },
    );
    renderPage();

    expect(await screen.findByText("还没有可用的 Magpie 服务")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Magpie 服务页" })).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("默认模型"), { target: { value: "other/model" } });
    expect((screen.getByRole("button", { name: "保存修改" }) as HTMLButtonElement).disabled).toBe(
      true,
    );
  });

  it("Magpie 服务列表加载失败时展示告警但仍可查看配置", async () => {
    mountConfig(BASE_CONFIG, { servicesStatus: 500 });
    renderPage();

    expect(await screen.findByText("Magpie 服务列表暂时无法加载")).toBeInTheDocument();
    expect(screen.getByLabelText("默认模型")).toBeInTheDocument();
  });

  it("加载失败展示错误态并可重试", async () => {
    fetchMock.mockImplementation(() =>
      Promise.resolve(json({ code: "E_INTERNAL", message: "服务暂时不可用" }, 500)),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    expect(await screen.findByText("Chat 应用配置暂时无法加载")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /重试/ })).toBeInTheDocument();
  });
});
