// FDE2E Hive web —— Chat 应用管理页单测（五态 / 无共享 Key / Magpie 服务绑定 / 模型对象编辑 / 分组覆盖 / 保存载荷）
//
// 页面用 `useBlocker` 做脏态离开确认 → 必须以 data router（createMemoryRouter）挂载。
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { RouterProvider, createMemoryRouter } from "react-router";
import { toast } from "sonner";

import { PageChromeProvider } from "@/components/blocks/page-chrome";
import type { ChatAppConfig, ChatModelConfig, MagpieService } from "@/lib/api";
import { ChatApp } from "@/routes/apps/chat-app";
import { ChromeFooterProbe } from "@/test/list-harness";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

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

const BASE_MODELS: ChatModelConfig[] = [
  {
    id: "auto/deepseek-v4.1-flash",
    displayName: "DeepSeek V4.1 Flash",
    thinkingEffort: "high",
    maxContextTokens: 128000,
    temperature: 0.2,
    thinkingBudgetTokens: 4096,
  },
  {
    id: "other/model",
    displayName: "other/model",
    thinkingEffort: null,
    maxContextTokens: null,
    temperature: null,
    thinkingBudgetTokens: null,
  },
];

const BASE_CONFIG: ChatAppConfig = {
  enabled: false,
  magpieServiceId: SERVICES[0].id,
  magpieServiceName: SERVICES[0].name,
  baseUrl: SERVICES[0].baseUrl,
  showModelSelector: true,
  model: "auto/deepseek-v4.1-flash",
  models: BASE_MODELS,
  systemPrompt: "",
  groupOverrides: {
    vip: { mode: "inherit", model: null, models: [] },
    svip: { mode: "inherit", model: null, models: [] },
  },
  updatedAt: "2026-12-27T10:00:00.000Z",
  updatedBy: "admin",
};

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
          <ChatApp />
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

/** 当前是否渲染了 SaveBar（无未保存改动时不渲染 PageFooter → 无 app-footer）。 */
function hasSaveBar(): boolean {
  return document.querySelector('[data-slot="app-footer"] [data-slot="page-footer"]') !== null;
}

/** 等待 SaveBar 出现并返回「保存修改」按钮。 */
async function findSaveButton(): Promise<HTMLButtonElement> {
  return waitFor(() => {
    const button = screen.getByRole("button", { name: "保存修改" }) as HTMLButtonElement;
    expect(hasSaveBar()).toBe(true);
    return button;
  });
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
        models: Array.isArray(body.models) ? (body.models as ChatModelConfig[]) : current.models,
        systemPrompt: String(body.systemPrompt ?? current.systemPrompt),
        groupOverrides:
          body.groupOverrides && typeof body.groupOverrides === "object"
            ? (body.groupOverrides as ChatAppConfig["groupOverrides"])
            : current.groupOverrides,
        updatedBy: "admin",
      };
      return Promise.resolve(json(current));
    }
    if (url === "/api/apps/chat/recharge-config" && method === "GET") {
      return Promise.resolve(
        json({ enabled: false, payAppId: "", updatedBy: "" }),
      );
    }
    if (url === "/api/pay/apps" && method === "GET") {
      return Promise.resolve(
        json({
          items: [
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
          ],
          total: 1,
        }),
      );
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

// Base UI Select opens on pointerDown + click and selects on pointerDown +
// pointerUp + click of the option.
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

describe("ChatApp", () => {
  it("渲染已加载配置：网关地址只读、无共享 Key、模型对象列表显示元数据、无改动时保存键禁用", async () => {
    mountConfig();
    renderPage();

    expect(
      await screen.findByText(/FDE2E 默认（默认） https:\/\/fde2e\.aiweb\.xin/),
    ).toBeInTheDocument();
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
    // Models render as object rows with display name / effort / max context.
    expect((screen.getByLabelText("模型 1 ID") as HTMLInputElement).value).toBe(
      "auto/deepseek-v4.1-flash",
    );
    expect((screen.getByLabelText("模型 1 展示名") as HTMLInputElement).value).toBe(
      "DeepSeek V4.1 Flash",
    );
    expect((screen.getByLabelText("模型 1 最大上下文") as HTMLInputElement).value).toBe("128000");
    expect((screen.getByLabelText("模型 2 展示名") as HTMLInputElement).value).toBe(
      "other/model",
    );
    expect((screen.getByLabelText("模型 2 最大上下文") as HTMLInputElement).value).toBe("");
    expect(screen.getByLabelText("模型 1 推理强度")).toHaveTextContent("high");
    expect(screen.getByLabelText("模型 2 推理强度")).toHaveTextContent("未设置");
    expect(screen.getByText(/Key 按登录用户下发/)).toBeInTheDocument();
    expect(screen.queryByLabelText("API Key")).toBeNull();
    expect(screen.queryByLabelText("网关地址")).toBeNull();
    expect(screen.queryByDisplayValue("sk-")).toBeNull();
    /* 无改动：SaveBar 按需隐藏（无保存键、无 app-footer）。 */
    expect(screen.queryByRole("button", { name: "保存修改" })).toBeNull();
    expect(document.querySelector('[data-slot="app-footer"]')).toBeNull();
    // Disabled services are not offered in the binding dropdown.
    expect(screen.queryByText(/已停用实例/)).toBeNull();
    // Group overrides start in inherit mode and hide their editors.
    expect(screen.getAllByText("沿用 normal 组").length).toBeGreaterThanOrEqual(1);
    expect(screen.queryByLabelText("VIP 组默认模型")).toBeNull();
  });

  it("旧空 models 配置可渲染（空列表提示）并仍能保存", async () => {
    mountConfig({
      ...BASE_CONFIG,
      models: [],
      groupOverrides: {},
    });
    renderPage();

    await screen.findByText(/FDE2E 默认（默认）/);
    expect(
      screen.getAllByText("尚未配置模型").length,
    ).toBeGreaterThanOrEqual(1);
    expect(screen.queryByLabelText("模型 1 ID")).toBeNull();
    fireEvent.click(screen.getByRole("switch", { name: "启用公开聊天配置" }));
    const save = await findSaveButton();
    await waitFor(() => expect(save.disabled).toBe(false));
    fireEvent.click(save);
    await waitFor(() => {
      const put = calledRequests().find((item) => item.method === "PUT");
      expect(put?.body).toMatchObject({ models: [] });
      expect((put?.body as Record<string, unknown>)?.groupOverrides).toEqual({
        vip: { mode: "inherit" },
        svip: { mode: "inherit" },
      });
    });
  });

  it("修改模型元数据并保存 → PUT 载荷带完整 models 对象与 groupOverrides", async () => {
    mountConfig();
    renderPage();

    await screen.findByText(/FDE2E 默认（默认）/);
    fireEvent.change(screen.getByLabelText("模型 1 展示名"), {
      target: { value: "DeepSeek 旗舰" },
    });
    fireEvent.change(screen.getByLabelText("模型 1 最大上下文"), {
      target: { value: "64000" },
    });
    await chooseOption(screen.getByLabelText("模型 1 推理强度"), "max");

    const save = await findSaveButton();
    await waitFor(() => expect(save.disabled).toBe(false));
    fireEvent.click(save);

    await waitFor(() => {
      const put = calledRequests().find((item) => item.method === "PUT");
      expect(put?.url).toBe("/api/apps/chat/config");
      expect(put?.body).toEqual({
        enabled: false,
        magpieServiceId: SERVICES[0].id,
        showModelSelector: true,
        model: "auto/deepseek-v4.1-flash",
        models: [
          {
            id: "auto/deepseek-v4.1-flash",
            displayName: "DeepSeek 旗舰",
            thinkingEffort: "max",
            maxContextTokens: 64000,
            temperature: 0.2,
            thinkingBudgetTokens: 4096,
          },
          {
            id: "other/model",
            displayName: "other/model",
            thinkingEffort: null,
            maxContextTokens: null,
            temperature: null,
            thinkingBudgetTokens: null,
          },
        ],
        systemPrompt: "",
        groupOverrides: {
          vip: { mode: "inherit" },
          svip: { mode: "inherit" },
        },
      });
      expect(put?.body).not.toHaveProperty("apiKey");
      expect(put?.body).not.toHaveProperty("baseUrl");
    });

    /* 保存成功：dirty 归 false → SaveBar 消失（无 app-footer）+ toast 反馈。 */
    await waitFor(() => expect(screen.queryByRole("button", { name: "保存修改" })).toBeNull());
    expect(document.querySelector('[data-slot="app-footer"]')).toBeNull();
    expect(toast.success).toHaveBeenCalledWith("Chat 应用配置已保存");
  });

  it("添加/删除模型行并清空最大上下文 → 保存载荷 maxContextTokens=null", async () => {
    mountConfig();
    renderPage();

    await screen.findByText(/FDE2E 默认（默认）/);
    const addButtons = screen.getAllByRole("button", { name: "添加模型" });
    fireEvent.click(addButtons[0]);
    fireEvent.change(screen.getByLabelText("模型 3 ID"), { target: { value: "new/model" } });
    fireEvent.change(screen.getByLabelText("模型 3 最大上下文"), { target: { value: "0" } });
    // Removing model 2 leaves model 1 + the new row.
    fireEvent.click(screen.getByRole("button", { name: "删除模型 2" }));
    fireEvent.change(screen.getByLabelText("模型 1 最大上下文"), { target: { value: "" } });

    const save = await findSaveButton();
    await waitFor(() => expect(save.disabled).toBe(false));
    fireEvent.click(save);

    await waitFor(() => {
      const put = calledRequests().find((item) => item.method === "PUT");
      expect((put?.body as Record<string, unknown>)?.models).toEqual([
        {
          id: "auto/deepseek-v4.1-flash",
          displayName: "DeepSeek V4.1 Flash",
          thinkingEffort: "high",
          maxContextTokens: null,
          temperature: 0.2,
          thinkingBudgetTokens: 4096,
        },
        {
          id: "new/model",
          displayName: "new/model",
          thinkingEffort: null,
          maxContextTokens: null,
          temperature: null,
          thinkingBudgetTokens: null,
        },
      ]);
    });
  });

  it("VIP 切换 append 模式并编辑模型 → PUT 载荷含 groupOverrides.vip 追加对象", async () => {
    mountConfig();
    renderPage();

    await screen.findByText(/FDE2E 默认（默认）/);
    const modeTrigger = screen.getByLabelText("VIP 组 模型覆盖模式");
    await chooseOption(modeTrigger, "按 id 覆盖/追加（append）");

    expect(await screen.findByLabelText("VIP 组默认模型")).toBeInTheDocument();
    expect(screen.queryByText("沿用 normal 组")).toBeNull();
    // Append mode keeps a compact group table (not seeded by the base list),
    // so add one appended model.
    fireEvent.click(screen.getAllByRole("button", { name: "添加模型" })[1]);
    fireEvent.change(screen.getByLabelText("VIP 组 模型 1 ID"), { target: { value: "vip/extra" } });
    fireEvent.change(screen.getByLabelText("VIP 组 模型 1 展示名"), {
      target: { value: "VIP Extra" },
    });
    await chooseOption(screen.getByLabelText("VIP 组 模型 1 推理强度"), "xhigh");

    const save = await findSaveButton();
    await waitFor(() => expect(save.disabled).toBe(false));
    fireEvent.click(save);

    await waitFor(() => {
      const put = calledRequests().find((item) => item.method === "PUT");
      expect((put?.body as Record<string, unknown>)?.groupOverrides).toEqual({
        vip: {
          mode: "append",
          model: null,
          models: [
            {
              id: "vip/extra",
              displayName: "VIP Extra",
              thinkingEffort: "xhigh",
              maxContextTokens: null,
              temperature: null,
              thinkingBudgetTokens: null,
            },
          ],
        },
        svip: { mode: "inherit" },
      });
    });
  });

  it("SVIP overwrite 模式必须提供非空模型列表，缺失时报错并阻止保存", async () => {
    mountConfig();
    renderPage();

    await screen.findByText(/FDE2E 默认（默认）/);
    await chooseOption(screen.getByLabelText("SVIP 组 模型覆盖模式"), "完全覆盖（overwrite）");
    // Overwrite seeds the current normal models, so remove them all to trigger
    // the validation error.
    while (screen.queryAllByRole("button", { name: /^删除SVIP 组 模型/ }).length > 0) {
      fireEvent.click(screen.getAllByRole("button", { name: /^删除SVIP 组 模型/ })[0]);
    }

    expect(
      await screen.findByText(/SVIP 组：完全覆盖模式至少需要一个模型/),
    ).toBeInTheDocument();
    expect((await findSaveButton()).disabled).toBe(
      true,
    );
  });

  it("分组显式默认模型必须在本组可选模型中，否则报错并阻止保存", async () => {
    mountConfig();
    renderPage();

    await screen.findByText(/FDE2E 默认（默认）/);
    await chooseOption(screen.getByLabelText("VIP 组 模型覆盖模式"), "按 id 覆盖/追加（append）");
    fireEvent.change(await screen.findByLabelText("VIP 组默认模型"), {
      target: { value: "missing/model" },
    });

    expect(
      await screen.findByText(/VIP 组：默认模型必须是本组可选模型之一/),
    ).toBeInTheDocument();
    expect((await findSaveButton()).disabled).toBe(
      true,
    );
  });

  it("基础模型行非法 ID / 重复 ID / 最大上下文越界就地报错并阻止保存", async () => {
    mountConfig();
    renderPage();

    await screen.findByText(/FDE2E 默认（默认）/);
    fireEvent.change(screen.getByLabelText("模型 1 ID"), { target: { value: "bad model!" } });
    expect(await screen.findByText(/第 1 行：模型 ID 只能包含字母、数字/)).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("模型 1 ID"), {
      target: { value: "auto/deepseek-v4.1-flash" },
    });

    fireEvent.change(screen.getByLabelText("模型 2 ID"), {
      target: { value: "auto/deepseek-v4.1-flash" },
    });
    expect(await screen.findByText(/第 2 行：模型 ID 重复/)).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("模型 2 ID"), { target: { value: "other/model" } });

    fireEvent.change(screen.getByLabelText("模型 1 最大上下文"), {
      target: { value: "10000001" },
    });
    expect(
      await screen.findByText(/第 1 行：最大上下文 token 必须在 1 到 10000000 之间/),
    ).toBeInTheDocument();
    expect((await findSaveButton()).disabled).toBe(
      true,
    );
  });

  it("默认模型不在可选模型列表中时提示并阻止保存", async () => {
    mountConfig();
    renderPage();

    await screen.findByText(/FDE2E 默认（默认）/);
    fireEvent.change(screen.getByLabelText("默认模型"), { target: { value: "absent/model" } });
    expect(await screen.findByText(/默认模型必须是可选模型之一/)).toBeInTheDocument();
    expect((await findSaveButton()).disabled).toBe(
      true,
    );
  });

  it("非法默认模型格式就地报错并阻止保存", async () => {
    mountConfig();
    renderPage();

    const modelInput = (await screen.findByLabelText("默认模型")) as HTMLInputElement;
    fireEvent.change(modelInput, { target: { value: "bad model!" } });

    expect(await screen.findByText(/模型 ID 只能包含字母、数字/)).toBeInTheDocument();
    expect((await findSaveButton()).disabled).toBe(
      true,
    );
  });

  it("关闭模型选择器开关后保存 → PUT 载荷 showModelSelector=false", async () => {
    mountConfig();
    renderPage();

    await screen.findByText(/FDE2E 默认（默认）/);
    fireEvent.click(screen.getByRole("switch", { name: "显示模型选择器" }));

    const save = await findSaveButton();
    await waitFor(() => expect(save.disabled).toBe(false));
    fireEvent.click(save);

    await waitFor(() => {
      const put = calledRequests().find((item) => item.method === "PUT");
      expect(put?.body).toMatchObject({ showModelSelector: false });
    });
  });

  it("测试连接必须填写临时 Key 并使用所选 Magpie 服务 id 探测网关，填入可选模型保留元数据", async () => {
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
    expect(calledRequests().some((item) => item.method === "PUT")).toBe(false);

    fireEvent.click(screen.getByRole("button", { name: "填入可选模型" }));
    expect((screen.getByLabelText("模型 1 ID") as HTMLInputElement).value).toBe(
      "auto/deepseek-v4.1-flash",
    );
    // Existing metadata is preserved for the same id; the gateway model gets
    // default metadata.
    expect((screen.getByLabelText("模型 1 展示名") as HTMLInputElement).value).toBe(
      "DeepSeek V4.1 Flash",
    );
    expect((screen.getByLabelText("模型 2 ID") as HTMLInputElement).value).toBe("openai/gpt-5");

    const save = await findSaveButton();
    await waitFor(() => expect(save.disabled).toBe(false));
    fireEvent.click(save);

    await waitFor(() => {
      const put = calledRequests().find((item) => item.method === "PUT");
      expect(put?.body).toMatchObject({
        models: [
          {
            id: "auto/deepseek-v4.1-flash",
            displayName: "DeepSeek V4.1 Flash",
            thinkingEffort: "high",
            maxContextTokens: 128000,
            temperature: 0.2,
            thinkingBudgetTokens: 4096,
          },
          {
            id: "openai/gpt-5",
            displayName: "GPT-5",
            thinkingEffort: null,
            maxContextTokens: null,
            temperature: null,
            thinkingBudgetTokens: null,
          },
        ],
      });
      expect(put?.body).not.toHaveProperty("apiKey");
    });
  });

  it("模型行支持编辑温度与最大思考量（0 温度合法）并就地校验非法值", async () => {
    mountConfig();
    renderPage();

    await screen.findByText(/FDE2E 默认（默认）/);
    expect((screen.getByLabelText("模型 1 温度") as HTMLInputElement).value).toBe("0.2");
    expect((screen.getByLabelText("模型 1 最大思考量") as HTMLInputElement).value).toBe("4096");

    fireEvent.change(screen.getByLabelText("模型 1 温度"), { target: { value: "1.5" } });
    expect(await screen.findByText(/第 1 行：采样温度必须是 0 到 1 之间的数值/)).toBeInTheDocument();
    expect((await findSaveButton()).disabled).toBe(
      true,
    );

    fireEvent.change(screen.getByLabelText("模型 1 温度"), { target: { value: "0" } });
    fireEvent.change(screen.getByLabelText("模型 1 最大思考量"), { target: { value: "512" } });
    expect(await screen.findByText(/第 1 行：最大思考量必须在 1024 到 1000000 之间/)).toBeInTheDocument();
    expect((await findSaveButton()).disabled).toBe(
      true,
    );

    fireEvent.change(screen.getByLabelText("模型 1 最大思考量"), { target: { value: "8192" } });
    fireEvent.change(screen.getByLabelText("模型 2 温度"), { target: { value: "" } });
    const save = await findSaveButton();
    await waitFor(() => expect(save.disabled).toBe(false));
    fireEvent.click(save);

    await waitFor(() => {
      const put = calledRequests().find((item) => item.method === "PUT");
      const models = (put?.body as Record<string, unknown>)?.models as Array<
        Record<string, unknown>
      >;
      expect(models[0]).toMatchObject({
        id: "auto/deepseek-v4.1-flash",
        temperature: 0,
        thinkingBudgetTokens: 8192,
      });
      expect(models[1]).toMatchObject({
        id: "other/model",
        temperature: null,
        thinkingBudgetTokens: null,
      });
    });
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
    expect((await findSaveButton()).disabled).toBe(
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
