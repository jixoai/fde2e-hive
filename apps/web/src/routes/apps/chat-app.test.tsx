// FDE2E Hive web —— Chat 应用管理页单测（五态 / 掩码 / 保存载荷 / 清除 Key / 连通性测试）
//
// 页面用 `useBlocker` 做脏态离开确认 → 必须以 data router（createMemoryRouter）挂载。
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { RouterProvider, createMemoryRouter } from "react-router";

import type { ChatAppConfig } from "@/lib/api";
import { ChatApp } from "@/routes/apps/chat-app";

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const BASE_CONFIG: ChatAppConfig = {
  enabled: false,
  baseUrl: "https://fde2e.aiweb.xin",
  apiKeyConfigured: true,
  apiKeyMask: "••••••••",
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

function mountConfig(initial: ChatAppConfig = BASE_CONFIG, putResponse?: Partial<ChatAppConfig>) {
  let current = initial;
  fetchMock.mockImplementation((input, init) => {
    const url = String(input);
    const method = (init as RequestInit | undefined)?.method ?? "GET";
    if (url === "/api/apps/chat/config" && method === "GET") {
      return Promise.resolve(json(current));
    }
    if (url === "/api/apps/chat/config" && method === "PUT") {
      const body = JSON.parse(String((init as RequestInit | undefined)?.body ?? "{}")) as Record<
        string,
        unknown
      >;
      current = {
        ...current,
        ...putResponse,
        enabled: Boolean(body.enabled),
        baseUrl: String(body.baseUrl ?? current.baseUrl),
        model: String(body.model ?? current.model),
        models: Array.isArray(body.models) ? (body.models as string[]) : current.models,
        systemPrompt: String(body.systemPrompt ?? current.systemPrompt),
        apiKeyConfigured:
          body.clearApiKey === true ? false : body.apiKey ? true : current.apiKeyConfigured,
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
  it("渲染已加载配置与掩码，无改动时保存键禁用", async () => {
    mountConfig();
    renderPage();

    expect(await screen.findByDisplayValue("https://fde2e.aiweb.xin")).toBeInTheDocument();
    expect((screen.getByLabelText("默认模型") as HTMLInputElement).value).toBe(
      "auto/deepseek-v4.1-flash",
    );
    expect(screen.getByText(/当前状态：已配置/)).toBeInTheDocument();
    expect(screen.getByText(/（••••••••）/)).toBeInTheDocument();
    expect((screen.getByRole("button", { name: "保存修改" }) as HTMLButtonElement).disabled).toBe(
      true,
    );
    expect(screen.queryByDisplayValue("sk-")).toBeNull();
  });

  it("启用并填写新 Key 保存 → PUT 载荷正确且界面不回显明文", async () => {
    const secret = "sk-chat-super-secret-key-0001";
    mountConfig();
    renderPage();

    await screen.findByDisplayValue("https://fde2e.aiweb.xin");
    fireEvent.click(screen.getByRole("switch", { name: "启用公开聊天配置" }));
    fireEvent.change(screen.getByLabelText("API Key"), { target: { value: secret } });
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
        baseUrl: "https://fde2e.aiweb.xin",
        apiKey: secret,
        model: "auto/deepseek-v4.1-flash",
        models: ["auto/deepseek-v4.1-flash"],
        systemPrompt: "你是 fde2e 助手",
      });
    });

    await waitFor(() => expect(screen.getByText("所有修改已保存")).toBeInTheDocument());
    expect(document.body.textContent ?? "").not.toContain(secret);
    expect((screen.getByLabelText("API Key") as HTMLInputElement).value).toBe("");
  });

  it("清除已保存的 Key → PUT clearApiKey=true 且不带 apiKey", async () => {
    mountConfig();
    renderPage();

    await screen.findByDisplayValue("https://fde2e.aiweb.xin");
    fireEvent.click(screen.getByRole("button", { name: "清除已保存的 Key" }));
    const save = screen.getByRole("button", { name: "保存修改" }) as HTMLButtonElement;
    await waitFor(() => expect(save.disabled).toBe(false));
    fireEvent.click(save);

    await waitFor(() => {
      const put = calledRequests().find((item) => item.method === "PUT");
      expect(put?.body).toMatchObject({ enabled: false, clearApiKey: true });
      expect(put?.body).not.toHaveProperty("apiKey");
    });
  });

  it("未配置 Key 时启用被拦截并就地提示", async () => {
    mountConfig({ ...BASE_CONFIG, apiKeyConfigured: false, apiKeyMask: "" });
    renderPage();

    await screen.findByDisplayValue("https://fde2e.aiweb.xin");
    fireEvent.click(screen.getByRole("switch", { name: "启用公开聊天配置" }));

    expect(await screen.findByText("启用前需要填写 API Key（或保留已保存的 Key）")).toBeInTheDocument();
    expect((screen.getByRole("button", { name: "保存修改" }) as HTMLButtonElement).disabled).toBe(
      true,
    );
  });

  it("测试连接展示模型并可填入可选模型后保存", async () => {
    mountConfig();
    renderPage();

    await screen.findByDisplayValue("https://fde2e.aiweb.xin");
    fireEvent.click(screen.getByRole("button", { name: "测试连接并获取模型" }));

    expect(await screen.findByText(/连接成功：2 个可用模型（42 ms）/)).toBeInTheDocument();
    const testReq = calledRequests().find((item) => item.url === "/api/apps/chat/test");
    expect(testReq?.body).toEqual({ baseUrl: "https://fde2e.aiweb.xin" });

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
    });
  });

  it("非法网关地址就地报错并阻止保存", async () => {
    mountConfig();
    renderPage();

    const baseInput = (await screen.findByLabelText("网关地址")) as HTMLInputElement;
    fireEvent.change(baseInput, { target: { value: "http://gateway.example.com" } });

    expect(await screen.findByText(/网关地址必须使用 https/)).toBeInTheDocument();
    expect((screen.getByRole("button", { name: "保存修改" }) as HTMLButtonElement).disabled).toBe(
      true,
    );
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
