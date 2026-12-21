// FDE2E Hive web —— Token API 页单测（五态/授权码/模板/批量应用/设备解绑）
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { toast } from "sonner";

import type {
  TokenAPICode,
  TokenAPITemplate,
  TokenAPITemplateParam,
} from "@/lib/api";
import { TokenApiApp } from "@/routes/apps/token-api-app";
import { DEFAULT_TEMPLATE_BODY } from "@/routes/apps/token-api/token-api-model";
import { json, makeMe, mountApi, renderPage } from "@/test/list-harness";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const NOW = "2026-12-21T10:00:00.000Z";

function makeTemplate(overrides: Partial<TokenAPITemplate> = {}): TokenAPITemplate {
  return {
    id: "t-1",
    accountId: "u-self",
    name: "Magpie 线路",
    description: "Magpie 默认线路配置",
    body: '{"listen":"127.0.0.1:18899","apiKey":"{{apiKey}}","routes":[{"id":"magpie","server":"magpie.aiweb.xin:28444"}]}',
    params: [
      {
        key: "apiKey",
        label: "API Key",
        secret: true,
        placeholder: "输入 Magpie API Key",
      },
    ],
    version: 2,
    usedBy: 1,
    createdAt: "2026-12-10T08:00:00.000Z",
    updatedAt: "2026-12-18T09:30:00.000Z",
    ...overrides,
  };
}

function makeCode(overrides: Partial<TokenAPICode> = {}): TokenAPICode {
  return {
    id: "c-1",
    accountId: "u-self",
    name: "设计部",
    codeMasked: "TK-AB12…WXYZ",
    status: "active",
    maxDevices: 3,
    deviceCount: 1,
    onlineCount: 1,
    template: { id: "t-1", name: "Magpie 线路", version: 2 },
    params: { apiKey: "••••••••" },
    appliedAt: "2026-12-18T09:35:00.000Z",
    revokedAt: null,
    createdAt: "2026-12-17T10:00:00.000Z",
    updatedAt: "2026-12-18T09:35:00.000Z",
    ...overrides,
  };
}

type ApiErrorSpec = { code: string; message: string; status?: number };
type RecordedRequest = { raw: string; path: string; method: string; body: unknown };

function mountTokenApi(
  options: {
    templates?: TokenAPITemplate[];
    codes?: TokenAPICode[];
    templatesError?: ApiErrorSpec;
    codesError?: ApiErrorSpec;
    createTemplateError?: ApiErrorSpec;
    applyError?: ApiErrorSpec;
    deleteTemplateError?: ApiErrorSpec;
    updateCodeError?: ApiErrorSpec;
    revealError?: ApiErrorSpec;
  } = {},
): { requests: RecordedRequest[] } {
  const templates = [...(options.templates ?? [])];
  const codes = [...(options.codes ?? [])];
  const requests: RecordedRequest[] = [];

  mountApi((raw, init) => {
    const url = new URL(raw, "http://localhost");
    const method = init.method ?? "GET";
    let body: unknown;
    if (typeof init.body === "string" && init.body.length > 0) {
      try {
        body = JSON.parse(init.body);
      } catch {
        body = init.body;
      }
    }
    requests.push({ raw, path: url.pathname, method, body });

    if (url.pathname === "/api/auth/me") return json(makeMe());

    if (url.pathname === "/api/token-api/templates" && method === "GET") {
      if (options.templatesError) {
        return json(
          { code: options.templatesError.code, message: options.templatesError.message },
          options.templatesError.status ?? 500,
        );
      }
      return json({ items: templates });
    }

    if (url.pathname === "/api/token-api/templates" && method === "POST") {
      if (options.createTemplateError) {
        return json(
          { code: options.createTemplateError.code, message: options.createTemplateError.message },
          options.createTemplateError.status ?? 400,
        );
      }
      const payload = (body ?? {}) as {
        name?: string;
        description?: string;
        body?: string;
        params?: TokenAPITemplateParam[];
      };
      const created = makeTemplate({
        id: "t-new",
        name: payload.name ?? "新模板",
        description: payload.description ?? "",
        body: payload.body ?? "",
        params: (payload.params ?? []).map((param) => ({
          key: param.key,
          label: param.label ?? param.key,
          secret: param.secret ?? false,
          ...(param.placeholder ? { placeholder: param.placeholder } : {}),
        })),
        version: 1,
        usedBy: 0,
        createdAt: NOW,
        updatedAt: NOW,
      });
      templates.unshift(created);
      return json({ template: created }, 201);
    }

    const applyMatch = /^\/api\/token-api\/templates\/([^/]+)\/apply$/.exec(url.pathname);
    if (applyMatch && method === "POST") {
      if (options.applyError) {
        return json(
          { code: options.applyError.code, message: options.applyError.message },
          options.applyError.status ?? 400,
        );
      }
      const templateId = decodeURIComponent(applyMatch[1] ?? "");
      const template = templates.find((item) => item.id === templateId);
      const payload = (body ?? {}) as {
        items?: Array<{ codeId: string; params: Record<string, string> }>;
      };
      const updated: TokenAPICode[] = [];
      for (const item of payload.items ?? []) {
        const index = codes.findIndex((code) => code.id === item.codeId);
        if (index < 0 || !template) continue;
        const current = codes[index]!;
        const params: Record<string, string> = {};
        for (const param of template.params) {
          const value = item.params[param.key] ?? "";
          params[param.key] = param.secret ? "••••••••" : value;
        }
        const next: TokenAPICode = {
          ...current,
          template: { id: template.id, name: template.name, version: template.version },
          params,
          appliedAt: NOW,
          updatedAt: NOW,
        };
        codes[index] = next;
        updated.push(next);
      }
      return json({ count: updated.length, items: updated });
    }

    const templateMatch = /^\/api\/token-api\/templates\/([^/]+)$/.exec(url.pathname);
    if (templateMatch && method === "PUT") {
      const id = decodeURIComponent(templateMatch[1] ?? "");
      const index = templates.findIndex((item) => item.id === id);
      const current = templates[index] ?? makeTemplate({ id });
      const patch = (body ?? {}) as {
        name?: string;
        description?: string;
        body?: string;
        params?: TokenAPITemplateParam[];
      };
      const updated: TokenAPITemplate = {
        ...current,
        name: patch.name ?? current.name,
        description: patch.description ?? current.description,
        body: patch.body ?? current.body,
        params: patch.params
          ? patch.params.map((param) => ({
              key: param.key,
              label: param.label ?? param.key,
              secret: param.secret ?? false,
              ...(param.placeholder ? { placeholder: param.placeholder } : {}),
            }))
          : current.params,
        version: current.version + 1,
        updatedAt: NOW,
      };
      if (index >= 0) templates[index] = updated;
      return json({ template: updated });
    }

    if (templateMatch && method === "DELETE") {
      if (options.deleteTemplateError) {
        return json(
          { code: options.deleteTemplateError.code, message: options.deleteTemplateError.message },
          options.deleteTemplateError.status ?? 409,
        );
      }
      const id = decodeURIComponent(templateMatch[1] ?? "");
      const index = templates.findIndex((item) => item.id === id);
      if (index >= 0) templates.splice(index, 1);
      return json({ ok: true });
    }

    if (url.pathname === "/api/token-api/codes" && method === "GET") {
      if (options.codesError) {
        return json(
          { code: options.codesError.code, message: options.codesError.message },
          options.codesError.status ?? 500,
        );
      }
      return json({ items: codes.map(({ devices: _devices, ...rest }) => rest) });
    }

    if (url.pathname === "/api/token-api/codes" && method === "POST") {
      const payload = (body ?? {}) as { name?: string; maxDevices?: number };
      const created = makeCode({
        id: "c-new",
        name: payload.name ?? "新授权码",
        codeMasked: "TK-ABCD…MNOP",
        maxDevices: payload.maxDevices ?? 3,
        deviceCount: 0,
        onlineCount: 0,
        template: null,
        params: {},
        appliedAt: null,
        createdAt: NOW,
        updatedAt: NOW,
      });
      codes.unshift(created);
      return json({ code: created, plaintext: "TK-ABCD-EFGH-IJKL-MNOP" }, 201);
    }

    const deviceMatch = /^\/api\/token-api\/codes\/([^/]+)\/devices\/([^/]+)$/.exec(url.pathname);
    if (deviceMatch && method === "DELETE") {
      const codeId = decodeURIComponent(deviceMatch[1] ?? "");
      const deviceId = decodeURIComponent(deviceMatch[2] ?? "");
      const index = codes.findIndex((code) => code.id === codeId);
      const current = codes[index];
      if (current) {
        const devices = (current.devices ?? []).filter((device) => device.deviceId !== deviceId);
        codes[index] = {
          ...current,
          devices,
          deviceCount: devices.length,
          onlineCount: devices.filter((device) => device.online).length,
          updatedAt: NOW,
        };
      }
      return json({ ok: true });
    }

    const codeActionMatch = /^\/api\/token-api\/codes\/([^/]+)\/(revoke|restore|reveal)$/.exec(
      url.pathname,
    );
    if (codeActionMatch && method === "POST") {
      const codeId = decodeURIComponent(codeActionMatch[1] ?? "");
      const action = codeActionMatch[2];
      const index = codes.findIndex((code) => code.id === codeId);
      const current = codes[index];
      if (!current) return json({ code: "E_NOT_FOUND", message: "未找到" }, 404);
      if (action === "reveal") {
        if (options.revealError) {
          return json(
            { code: options.revealError.code, message: options.revealError.message },
            options.revealError.status ?? 500,
          );
        }
        return json({ plaintext: "TK-PLAIN-SECRET-9999" });
      }
      const next: TokenAPICode =
        action === "revoke"
          ? { ...current, status: "revoked", revokedAt: NOW, updatedAt: NOW }
          : { ...current, status: "active", revokedAt: null, updatedAt: NOW };
      codes[index] = next;
      return json({ code: next });
    }

    const detachMatch = /^\/api\/token-api\/codes\/([^/]+)\/template$/.exec(url.pathname);
    if (detachMatch && method === "DELETE") {
      const codeId = decodeURIComponent(detachMatch[1] ?? "");
      const index = codes.findIndex((code) => code.id === codeId);
      if (index >= 0) {
        const current = codes[index]!;
        codes[index] = { ...current, template: null, params: {}, appliedAt: null, updatedAt: NOW };
      }
      return json({ code: codes.find((code) => code.id === codeId) });
    }

    const codeMatch = /^\/api\/token-api\/codes\/([^/]+)$/.exec(url.pathname);
    if (codeMatch && method === "GET") {
      const codeId = decodeURIComponent(codeMatch[1] ?? "");
      const code = codes.find((item) => item.id === codeId);
      if (!code) return json({ code: "E_NOT_FOUND", message: "未找到" }, 404);
      return json({ code: { ...code, devices: code.devices ?? [] } });
    }
    if (codeMatch && method === "PATCH") {
      if (options.updateCodeError) {
        return json(
          { code: options.updateCodeError.code, message: options.updateCodeError.message },
          options.updateCodeError.status ?? 409,
        );
      }
      const codeId = decodeURIComponent(codeMatch[1] ?? "");
      const index = codes.findIndex((item) => item.id === codeId);
      const current = codes[index] ?? makeCode({ id: codeId });
      const patch = (body ?? {}) as { name?: string; maxDevices?: number };
      const next: TokenAPICode = {
        ...current,
        name: patch.name ?? current.name,
        maxDevices: patch.maxDevices ?? current.maxDevices,
        updatedAt: NOW,
      };
      if (index >= 0) codes[index] = next;
      return json({ code: next });
    }
    if (codeMatch && method === "DELETE") {
      const codeId = decodeURIComponent(codeMatch[1] ?? "");
      const index = codes.findIndex((item) => item.id === codeId);
      if (index >= 0) codes.splice(index, 1);
      return json({ ok: true });
    }

    return json({ code: "E_NOT_FOUND", message: "未找到" }, 404);
  });

  renderPage(<TokenApiApp />, { route: "/apps/token-api" });
  return { requests };
}

const writeText = vi.fn<(text: string) => Promise<void>>();

beforeEach(() => {
  writeText.mockReset();
  writeText.mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", {
    configurable: true,
    value: { writeText },
  });
  vi.mocked(toast.success).mockClear();
  vi.mocked(toast.error).mockClear();
});

afterEach(() => {
  vi.unstubAllGlobals();
  window.localStorage.clear();
});

describe("Token API /apps/token-api", () => {
  it("加载态：显示骨架", () => {
    mountApi(() => new Promise<Response>(() => {}) as unknown as Response);
    renderPage(<TokenApiApp />, { route: "/apps/token-api" });

    expect(
      screen.getByRole("status", { name: "Token API 授权码加载中" }),
    ).toBeInTheDocument();
  });

  it("空态：授权码与配置模板两个面板都给出引导", async () => {
    mountTokenApi({ templates: [], codes: [] });

    expect(await screen.findByRole("heading", { name: "Token API" })).toBeInTheDocument();
    expect(await screen.findByText("还没有授权码")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: /生成授权码/ }).length).toBeGreaterThan(0);

    fireEvent.click(screen.getByRole("tab", { name: "配置模板" }));
    expect(await screen.findByText("还没有配置模板")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: /新建模板/ }).length).toBeGreaterThan(0);
  });

  it("错误态：列表失败显示错误并可重试", async () => {
    mountTokenApi({
      codesError: { code: "E_INTERNAL", message: "服务端异常", status: 500 },
      templatesError: { code: "E_INTERNAL", message: "服务端异常", status: 500 },
    });

    expect(await screen.findByText("Token API 授权码暂时无法加载")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重试" })).toBeInTheDocument();

    fireEvent.click(screen.getByRole("tab", { name: "配置模板" }));
    expect(await screen.findByText("Token API 模板暂时无法加载")).toBeInTheDocument();
  });

  it("错误态：带警示图标，技术详情为 muted 次级层级", async () => {
    mountTokenApi({
      codesError: { code: "E_INTERNAL", message: "服务端异常", status: 500 },
      templatesError: { code: "E_INTERNAL", message: "服务端异常", status: 500 },
    });

    expect(await screen.findByText("Token API 授权码暂时无法加载")).toBeInTheDocument();
    const alert = screen.getByRole("alert");
    expect(alert.querySelector("svg")).not.toBeNull();
    const details = screen.getByText("技术详情");
    expect(details.closest(".text-muted-foreground")).not.toBeNull();
  });

  it("权限不足（403）：显示权限态而不白屏", async () => {
    mountTokenApi({
      codesError: { code: "E_FORBIDDEN", message: "当前账号没有执行此操作的权限", status: 403 },
      templatesError: { code: "E_FORBIDDEN", message: "当前账号没有执行此操作的权限", status: 403 },
    });

    expect(await screen.findByText("权限不足")).toBeInTheDocument();
    expect(screen.getByText(/tokenapi:read/)).toBeInTheDocument();
    expect(screen.queryByText("Token API 授权码暂时无法加载")).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("tab", { name: "配置模板" }));
    expect(await screen.findByText("权限不足")).toBeInTheDocument();
  });

  it("授权码列表：显示名称/掩码/状态/席位/在线/模板与创建时间", async () => {
    mountTokenApi({
      templates: [makeTemplate()],
      codes: [
        makeCode({
          id: "c-1",
          name: "设计部",
          deviceCount: 1,
          maxDevices: 3,
          onlineCount: 1,
          template: { id: "t-1", name: "Magpie 线路", version: 2 },
        }),
        makeCode({
          id: "c-2",
          name: "运营部",
          codeMasked: "TK-CDEF…ZZZZ",
          status: "revoked",
          deviceCount: 0,
          maxDevices: 5,
          onlineCount: 0,
          template: null,
          params: {},
          revokedAt: NOW,
        }),
      ],
    });

    expect(await screen.findByText("设计部")).toBeInTheDocument();
    expect(screen.getByText("TK-AB12…WXYZ")).toBeInTheDocument();
    expect(screen.getByText("有效")).toBeInTheDocument();
    expect(screen.getByText("设备席位 1/3")).toBeInTheDocument();
    expect(screen.getByText("在线 1")).toBeInTheDocument();
    expect(screen.getByText("Magpie 线路 v2")).toBeInTheDocument();
    expect(screen.getByText("运营部")).toBeInTheDocument();
    expect(screen.getByText("已注销")).toBeInTheDocument();
    expect(screen.getByText("设备席位 0/5")).toBeInTheDocument();
    expect(screen.getByText("未应用模板")).toBeInTheDocument();
    expect(screen.getAllByText(/创建于 /).length).toBe(2);
  });

  it("生成授权码：创建成功后可复制明文，并提示可随时再次查看", async () => {
    const { requests } = mountTokenApi({ templates: [], codes: [] });

    expect(await screen.findByText("还没有授权码")).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole("button", { name: /生成授权码/ })[0]!);
    const dialog = await screen.findByRole("dialog", { name: "生成授权码" });

    expect(within(dialog).getByLabelText("最大设备数")).toHaveValue(3);
    fireEvent.change(within(dialog).getByLabelText("名称"), { target: { value: "设计部" } });
    fireEvent.change(within(dialog).getByLabelText("最大设备数"), { target: { value: "5" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "生成授权码" }));

    await waitFor(() => {
      const post = requests.find(
        (request) => request.method === "POST" && request.path === "/api/token-api/codes",
      );
      expect(post).toBeTruthy();
      expect(post?.body).toEqual({ name: "设计部", maxDevices: 5 });
    });

    const plaintextDialog = await screen.findByRole("dialog", { name: "授权码已创建" });
    expect(within(plaintextDialog).getByText("可随时再次查看")).toBeInTheDocument();
    expect(within(plaintextDialog).getAllByText(/随时再次查看/).length).toBeGreaterThan(0);
    expect(within(plaintextDialog).queryByText(/仅显示一次/)).not.toBeInTheDocument();
    expect(within(plaintextDialog).queryByText(/无法再次查看/)).not.toBeInTheDocument();
    expect(
      within(plaintextDialog).getByDisplayValue("TK-ABCD-EFGH-IJKL-MNOP"),
    ).toBeInTheDocument();
    const copyButton = within(plaintextDialog).getByRole("button", { name: "复制授权码" });
    fireEvent.click(copyButton);
    await waitFor(() => {
      expect(writeText).toHaveBeenCalledWith("TK-ABCD-EFGH-IJKL-MNOP");
    });
    expect(toast.success).toHaveBeenCalled();

    fireEvent.click(within(plaintextDialog).getByRole("button", { name: "完成" }));
    await waitFor(() => {
      expect(screen.queryByText("TK-ABCD-EFGH-IJKL-MNOP")).not.toBeInTheDocument();
    });
    expect(await screen.findByText("设计部")).toBeInTheDocument();
  });

  it("查看授权码：点击 reveal 打开弹窗显示完整明文，可复制，关闭后可再次查看", async () => {
    const { requests } = mountTokenApi({
      templates: [makeTemplate()],
      codes: [makeCode({ id: "c-1", name: "设计部" })],
    });

    expect(await screen.findByText("设计部")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "查看授权码" }));
    const revealDialog = await screen.findByRole("dialog", { name: "查看授权码" });
    expect(within(revealDialog).getByRole("status")).toBeInTheDocument();

    await waitFor(() => {
      expect(
        requests.find(
          (request) =>
            request.method === "POST" && request.path === "/api/token-api/codes/c-1/reveal",
        ),
      ).toBeTruthy();
    });
    expect(
      await within(revealDialog).findByDisplayValue("TK-PLAIN-SECRET-9999"),
    ).toBeInTheDocument();
    expect(within(revealDialog).getByText(/关闭后仍可.*重新查看/)).toBeInTheDocument();

    fireEvent.click(within(revealDialog).getByRole("button", { name: "复制授权码" }));
    await waitFor(() => {
      expect(writeText).toHaveBeenCalledWith("TK-PLAIN-SECRET-9999");
    });

    fireEvent.click(within(revealDialog).getByRole("button", { name: "关闭" }));
    await waitFor(() => {
      expect(screen.queryByRole("dialog", { name: "查看授权码" })).not.toBeInTheDocument();
    });

    // Reopen: reveal is called again and the full plaintext is shown again.
    fireEvent.click(screen.getByRole("button", { name: "查看授权码" }));
    const reopened = await screen.findByRole("dialog", { name: "查看授权码" });
    expect(
      await within(reopened).findByDisplayValue("TK-PLAIN-SECRET-9999"),
    ).toBeInTheDocument();
    await waitFor(() => {
      const reveals = requests.filter(
        (request) =>
          request.method === "POST" && request.path === "/api/token-api/codes/c-1/reveal",
      );
      expect(reveals).toHaveLength(2);
    });
  });

  it("查看授权码：reveal 失败时在弹窗内显示错误", async () => {
    mountTokenApi({
      templates: [makeTemplate()],
      codes: [makeCode({ id: "c-1", name: "设计部" })],
      revealError: { code: "E_FORBIDDEN", message: "此令牌没有该操作的权限", status: 403 },
    });

    expect(await screen.findByText("设计部")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "查看授权码" }));
    const revealDialog = await screen.findByRole("dialog", { name: "查看授权码" });
    expect(
      await within(revealDialog).findByText("此令牌没有该操作的权限"),
    ).toBeInTheDocument();
    expect(toast.error).toHaveBeenCalledWith("此令牌没有该操作的权限");
  });

  it("注销/恢复：确认后调用 revoke，恢复直接调用 restore", async () => {
    const { requests } = mountTokenApi({
      templates: [makeTemplate()],
      codes: [makeCode({ id: "c-1", name: "设计部", status: "active" })],
    });

    expect(await screen.findByText("设计部")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "注销" }));
    const confirmDialog = await screen.findByRole("alertdialog");
    expect(within(confirmDialog).getByText("注销授权码？")).toBeInTheDocument();
    fireEvent.click(within(confirmDialog).getByRole("button", { name: "注销授权码" }));

    await waitFor(() => {
      expect(
        requests.find(
          (request) =>
            request.method === "POST" && request.path === "/api/token-api/codes/c-1/revoke",
        ),
      ).toBeTruthy();
    });
    expect(await screen.findByText("已注销")).toBeInTheDocument();

    fireEvent.click(await screen.findByRole("button", { name: "恢复" }));
    await waitFor(() => {
      expect(
        requests.find(
          (request) =>
            request.method === "POST" && request.path === "/api/token-api/codes/c-1/restore",
        ),
      ).toBeTruthy();
    });
    expect(await screen.findByText("有效")).toBeInTheDocument();
  });

  it("设备详情：显示席位与设备列表，逐设备解绑需确认", async () => {
    const codeWithDevices = makeCode({
      id: "c-1",
      name: "设计部",
      deviceCount: 2,
      maxDevices: 3,
      onlineCount: 1,
      devices: [
        {
          deviceId: "dev-12345678",
          name: "MacBook Pro",
          platform: "macOS",
          appVersion: "1.2.3",
          online: true,
          lastSeenAt: "2026-12-21T09:59:00.000Z",
          createdAt: "2026-12-01T08:00:00.000Z",
          updatedAt: "2026-12-21T09:59:00.000Z",
        },
        {
          deviceId: "dev-87654321",
          name: "Office Linux",
          platform: "Linux",
          appVersion: "1.0.0",
          online: false,
          lastSeenAt: null,
          createdAt: "2026-12-02T08:00:00.000Z",
          updatedAt: "2026-12-02T08:00:00.000Z",
        },
      ],
    });
    const { requests } = mountTokenApi({
      templates: [makeTemplate()],
      codes: [codeWithDevices],
    });

    expect(await screen.findByText("设计部")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "设备详情" }));
    const dialog = await screen.findByRole("dialog", { name: /设备详情/ });

    expect(await within(dialog).findByText("MacBook Pro")).toBeInTheDocument();
    expect(within(dialog).getByText("设备席位 2/3")).toBeInTheDocument();
    expect(within(dialog).getByText("在线 1")).toBeInTheDocument();
    expect(within(dialog).getByText("Office Linux")).toBeInTheDocument();
    expect(within(dialog).getByText("macOS · 1.2.3")).toBeInTheDocument();
    expect(within(dialog).getByText("Linux · 1.0.0")).toBeInTheDocument();
    expect(within(dialog).getByText("在线")).toBeInTheDocument();
    expect(within(dialog).getByText("离线")).toBeInTheDocument();
    expect(within(dialog).getByText("从未在线")).toBeInTheDocument();
    expect(within(dialog).getByText(/最近在线：/)).toBeInTheDocument();

    const unbindButtons = within(dialog).getAllByRole("button", { name: "解绑设备" });
    fireEvent.click(unbindButtons[0]!);
    const confirmDialog = await screen.findByRole("alertdialog");
    expect(within(confirmDialog).getByText("解绑设备？")).toBeInTheDocument();
    fireEvent.click(within(confirmDialog).getByRole("button", { name: "解绑设备" }));

    await waitFor(() => {
      expect(
        requests.find(
          (request) =>
            request.method === "DELETE" &&
            request.path === "/api/token-api/codes/c-1/devices/dev-12345678",
        ),
      ).toBeTruthy();
    });
    expect(toast.success).toHaveBeenCalled();
    await waitFor(() => {
      expect(within(dialog).queryByText("MacBook Pro")).not.toBeInTheDocument();
    });
  });

  it("配置模板：列表显示参数 chip/敏感标记/版本/使用数", async () => {
    mountTokenApi({
      templates: [makeTemplate({ version: 3, usedBy: 2 })],
      codes: [makeCode()],
    });

    expect(await screen.findByText("设计部")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "配置模板" }));
    expect(await screen.findByText("Magpie 线路")).toBeInTheDocument();
    expect(screen.getByText("v3")).toBeInTheDocument();
    expect(screen.getByText("已被 2 个授权码使用")).toBeInTheDocument();
    expect(screen.getByText("apiKey")).toBeInTheDocument();
    expect(screen.getByText("敏感")).toBeInTheDocument();
  });

  it("新建模板：实时识别 {{apiKey}} 并提交 params 元数据", async () => {
    const { requests } = mountTokenApi({ templates: [], codes: [] });

    fireEvent.click(await screen.findByRole("tab", { name: "配置模板" }));
    expect(await screen.findByText("还没有配置模板")).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole("button", { name: /新建模板/ })[0]!);
    const dialog = await screen.findByRole("dialog", { name: "新建模板" });

    const bodyInput = within(dialog).getByLabelText("模板内容（JSON）");
    expect(bodyInput).toHaveValue(DEFAULT_TEMPLATE_BODY);
    expect(within(dialog).getByText("{{apiKey}}")).toBeInTheDocument();
    const labelInput = within(dialog).getByLabelText("apiKey 展示名");
    expect(labelInput).toHaveValue("apiKey");
    const secretSwitch = within(dialog).getByRole("switch", { name: "apiKey 敏感字段" });
    expect(secretSwitch).toHaveAttribute("aria-checked", "true");

    fireEvent.change(within(dialog).getByLabelText("名称"), {
      target: { value: "Magpie 模板" },
    });
    fireEvent.change(labelInput, { target: { value: "API Key" } });
    fireEvent.change(within(dialog).getByLabelText("apiKey 输入提示"), {
      target: { value: "输入 Magpie API Key" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "创建模板" }));

    await waitFor(() => {
      const post = requests.find(
        (request) => request.method === "POST" && request.path === "/api/token-api/templates",
      );
      expect(post).toBeTruthy();
      expect(post?.body).toEqual({
        name: "Magpie 模板",
        description: "",
        body: DEFAULT_TEMPLATE_BODY,
        params: [
          {
            key: "apiKey",
            label: "API Key",
            placeholder: "输入 Magpie API Key",
            secret: true,
          },
        ],
      });
    });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(await screen.findByText("Magpie 模板")).toBeInTheDocument();
  });

  it("新建模板：服务端校验错误在弹窗内可见", async () => {
    const { requests } = mountTokenApi({
      templates: [],
      codes: [],
      createTemplateError: {
        code: "E_VALIDATION",
        message: "模板 body 必须包含 routes 数组（reply9842 线路配置）",
        status: 400,
      },
    });

    fireEvent.click(await screen.findByRole("tab", { name: "配置模板" }));
    expect(await screen.findByText("还没有配置模板")).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole("button", { name: /新建模板/ })[0]!);
    const dialog = await screen.findByRole("dialog", { name: "新建模板" });
    fireEvent.change(within(dialog).getByLabelText("名称"), { target: { value: "坏模板" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "创建模板" }));

    expect(
      await within(dialog).findByText("模板 body 必须包含 routes 数组（reply9842 线路配置）"),
    ).toBeInTheDocument();
    await waitFor(() => {
      expect(requests.some((request) => request.method === "POST")).toBe(true);
    });
  });

  it("批量应用：为每个授权码提交各自参数", async () => {
    const { requests } = mountTokenApi({
      templates: [makeTemplate({ id: "t-1", name: "Magpie 线路", usedBy: 1 })],
      codes: [
        makeCode({ id: "c-1", name: "设计部", params: { apiKey: "••••••••" } }),
        makeCode({
          id: "c-2",
          name: "运营部",
          codeMasked: "TK-CDEF…ZZZZ",
          template: null,
          params: {},
        }),
      ],
    });

    expect(await screen.findByText("设计部")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "配置模板" }));
    expect(await screen.findByText("Magpie 线路")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "批量应用" }));
    const dialog = await screen.findByRole("dialog", { name: "批量应用模板" });

    expect(within(dialog).getByText("当前模板：Magpie 线路 v2")).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("checkbox", { name: "选择授权码 设计部" }));
    fireEvent.click(within(dialog).getByRole("checkbox", { name: "选择授权码 运营部" }));

    const inputs = within(dialog).getAllByLabelText("API Key");
    expect(inputs).toHaveLength(2);
    expect(inputs[0]).toHaveAttribute("type", "password");
    expect(inputs[0]).toHaveAttribute("placeholder", "••••••••");
    expect(inputs[1]).toHaveAttribute("placeholder", "输入 Magpie API Key");

    fireEvent.change(inputs[0]!, { target: { value: "sk-design" } });
    fireEvent.change(inputs[1]!, { target: { value: "sk-ops" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "应用模板" }));

    await waitFor(() => {
      const post = requests.find(
        (request) =>
          request.method === "POST" &&
          request.path === "/api/token-api/templates/t-1/apply",
      );
      expect(post).toBeTruthy();
      expect(post?.body).toEqual({
        items: [
          { codeId: "c-1", params: { apiKey: "sk-design" } },
          { codeId: "c-2", params: { apiKey: "sk-ops" } },
        ],
      });
    });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(toast.success).toHaveBeenCalled();
  });

  it("批量应用：参数缺失时显示校验错误（mock 400）", async () => {
    const { requests } = mountTokenApi({
      templates: [makeTemplate()],
      codes: [makeCode({ id: "c-1", name: "设计部" })],
      applyError: {
        code: "E_VALIDATION",
        message: "模板参数未填写完整：请为每个识别到的参数字段填写值",
        status: 400,
      },
    });

    expect(await screen.findByText("设计部")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "配置模板" }));
    expect(await screen.findByText("Magpie 线路")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "批量应用" }));
    const dialog = await screen.findByRole("dialog", { name: "批量应用模板" });

    fireEvent.click(within(dialog).getByRole("checkbox", { name: "选择授权码 设计部" }));
    fireEvent.click(within(dialog).getByRole("button", { name: "应用模板" }));

    expect(
      await within(dialog).findByText(
        "模板参数未填写完整：请为每个识别到的参数字段填写值",
      ),
    ).toBeInTheDocument();
    expect(within(dialog).getByText("请填写API Key")).toBeInTheDocument();
    await waitFor(() => {
      const post = requests.find(
        (request) =>
          request.method === "POST" &&
          request.path === "/api/token-api/templates/t-1/apply",
      );
      expect(post?.body).toEqual({ items: [{ codeId: "c-1", params: { apiKey: "" } }] });
    });
    expect(screen.getByRole("dialog", { name: "批量应用模板" })).toBeInTheDocument();
  });

  it("删除模板：409 冲突以错误 toast 呈现", async () => {
    mountTokenApi({
      templates: [makeTemplate({ usedBy: 4 })],
      codes: [makeCode()],
      deleteTemplateError: {
        code: "E_CONFLICT",
        message: "模板仍被 4 个授权码使用，无法删除",
        status: 409,
      },
    });

    expect(await screen.findByText("设计部")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "配置模板" }));
    expect(await screen.findByText("Magpie 线路")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "删除" }));
    const dialog = await screen.findByRole("alertdialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "删除模板" }));

    await waitFor(() => {
      expect(toast.error).toHaveBeenCalledWith("模板仍被 4 个授权码使用，无法删除");
    });
  });
});
