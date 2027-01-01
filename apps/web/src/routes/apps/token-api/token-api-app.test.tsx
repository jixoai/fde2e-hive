// FDE2E Hive web —— Token API 页单测（五态/成员账号/授权码/模板/批量应用/设备解绑）
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { toast } from "sonner";

import type {
  Account,
  TokenAPICode,
  TokenAPITemplate,
  TokenAPITemplateParam,
} from "@/lib/api";
import { TokenApiApp } from "@/routes/apps/token-api-app";
import { DEFAULT_TEMPLATE_BODY } from "@/routes/apps/token-api/token-api-model";
import { json, makeMe, mountApi, renderPage } from "@/test/list-harness";
import { splitDialogSummary } from "@/test/dialog-layout";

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
    kind: "guest",
    member: null,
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

function makeMember(overrides: Partial<TokenAPICode> = {}): TokenAPICode {
  return {
    id: "m-1",
    accountId: "u-self",
    kind: "member",
    member: { accountId: "acc-1", username: "zhangsan", displayName: "张三" },
    name: "设计部 张三",
    codeMasked: "",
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

function makeSubAccount(overrides: Partial<Account> = {}): Account {
  return {
    ...makeMe().account,
    id: "acc-2",
    username: "lisi",
    displayName: "李四",
    email: "lisi@users.hive.internal",
    kind: "sub",
    parentAccountId: "u-self",
    ...overrides,
  };
}

type ApiErrorSpec = { code: string; message: string; status?: number };
type RecordedRequest = { raw: string; path: string; method: string; body: unknown };

function mountTokenApi(
  options: {
    templates?: TokenAPITemplate[];
    codes?: TokenAPICode[];
    members?: TokenAPICode[];
    subAccounts?: Account[];
    templatesError?: ApiErrorSpec;
    codesError?: ApiErrorSpec;
    membersError?: ApiErrorSpec;
    createTemplateError?: ApiErrorSpec;
    applyError?: ApiErrorSpec;
    deleteTemplateError?: ApiErrorSpec;
    updateCodeError?: ApiErrorSpec;
    revealError?: ApiErrorSpec;
    createMemberError?: ApiErrorSpec;
    updateMemberError?: ApiErrorSpec;
  } = {},
): { requests: RecordedRequest[] } {
  const templates = [...(options.templates ?? [])];
  const codes = [...(options.codes ?? [])];
  const members = [...(options.members ?? [])];
  const subAccounts = [...(options.subAccounts ?? [])];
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

    if (url.pathname === "/api/accounts/sub" && method === "GET") {
      return json({
        total: subAccounts.length,
        page: 1,
        pageSize: 100,
        limit: 10,
        items: subAccounts.map((account) => ({ ...account, parentUsername: "alice" })),
      });
    }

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
        const codeIndex = codes.findIndex((code) => code.id === item.codeId);
        const memberIndex = members.findIndex((member) => member.id === item.codeId);
        if (!template) continue;
        if (codeIndex < 0 && memberIndex < 0) continue;
        const current = codeIndex >= 0 ? codes[codeIndex]! : members[memberIndex]!;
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
        if (codeIndex >= 0) codes[codeIndex] = next;
        else members[memberIndex] = next;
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

    // —— 成员账号 endpoints ——
    if (url.pathname === "/api/token-api/members" && method === "GET") {
      if (options.membersError) {
        return json(
          { code: options.membersError.code, message: options.membersError.message },
          options.membersError.status ?? 500,
        );
      }
      return json({ items: members.map(({ devices: _devices, ...rest }) => rest) });
    }
    if (url.pathname === "/api/token-api/members" && method === "POST") {
      if (options.createMemberError) {
        return json(
          { code: options.createMemberError.code, message: options.createMemberError.message },
          options.createMemberError.status ?? 400,
        );
      }
      const payload = (body ?? {}) as { username?: string; name?: string; maxDevices?: number };
      const username = payload.username ?? "member";
      const existing = members.find((item) => item.member?.username === username);
      if (existing) {
        return json(
          { code: "E_CONFLICT", message: "该成员账号已启用 Token API" },
          409,
        );
      }
      const known = subAccounts.find((account) => account.username === username);
      const created = makeMember({
        id: "m-new",
        member: {
          accountId: known?.id ?? "acc-new",
          username,
          displayName: known?.displayName ?? username,
        },
        name: payload.name || known?.displayName || username,
        maxDevices: payload.maxDevices ?? 3,
        deviceCount: 0,
        onlineCount: 0,
        template: null,
        params: {},
        appliedAt: null,
        createdAt: NOW,
        updatedAt: NOW,
      });
      members.unshift(created);
      return json({ member: created }, 201);
    }

    const memberDeviceMatch = /^\/api\/token-api\/members\/([^/]+)\/devices\/([^/]+)$/.exec(
      url.pathname,
    );
    if (memberDeviceMatch && method === "DELETE") {
      const memberId = decodeURIComponent(memberDeviceMatch[1] ?? "");
      const deviceId = decodeURIComponent(memberDeviceMatch[2] ?? "");
      const index = members.findIndex((member) => member.id === memberId);
      const current = members[index];
      if (current) {
        const devices = (current.devices ?? []).filter((device) => device.deviceId !== deviceId);
        members[index] = {
          ...current,
          devices,
          deviceCount: devices.length,
          onlineCount: devices.filter((device) => device.online).length,
          updatedAt: NOW,
        };
      }
      return json({ ok: true });
    }

    const memberActionMatch = /^\/api\/token-api\/members\/([^/]+)\/(revoke|restore)$/.exec(
      url.pathname,
    );
    if (memberActionMatch && method === "POST") {
      const memberId = decodeURIComponent(memberActionMatch[1] ?? "");
      const action = memberActionMatch[2];
      const index = members.findIndex((member) => member.id === memberId);
      const current = members[index];
      if (!current) return json({ code: "E_NOT_FOUND", message: "未找到" }, 404);
      const next: TokenAPICode =
        action === "revoke"
          ? { ...current, status: "revoked", revokedAt: NOW, updatedAt: NOW }
          : { ...current, status: "active", revokedAt: null, updatedAt: NOW };
      members[index] = next;
      return json({ member: next });
    }

    const memberMatch = /^\/api\/token-api\/members\/([^/]+)$/.exec(url.pathname);
    if (memberMatch && method === "GET") {
      const memberId = decodeURIComponent(memberMatch[1] ?? "");
      const member = members.find((item) => item.id === memberId);
      if (!member) return json({ code: "E_NOT_FOUND", message: "未找到" }, 404);
      return json({ member: { ...member, devices: member.devices ?? [] } });
    }
    if (memberMatch && method === "PATCH") {
      if (options.updateMemberError) {
        return json(
          { code: options.updateMemberError.code, message: options.updateMemberError.message },
          options.updateMemberError.status ?? 409,
        );
      }
      const memberId = decodeURIComponent(memberMatch[1] ?? "");
      const index = members.findIndex((item) => item.id === memberId);
      const current = members[index] ?? makeMember({ id: memberId });
      const patch = (body ?? {}) as { name?: string; maxDevices?: number };
      const next: TokenAPICode = {
        ...current,
        name: patch.name ?? current.name,
        maxDevices: patch.maxDevices ?? current.maxDevices,
        updatedAt: NOW,
      };
      if (index >= 0) members[index] = next;
      return json({ member: next });
    }
    if (memberMatch && method === "DELETE") {
      const memberId = decodeURIComponent(memberMatch[1] ?? "");
      const index = members.findIndex((item) => item.id === memberId);
      if (index >= 0) members.splice(index, 1);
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
  it("加载态：成员账号与授权码面板分别显示骨架", async () => {
    mountApi(() => new Promise<Response>(() => {}) as unknown as Response);
    renderPage(<TokenApiApp />, { route: "/apps/token-api" });

    expect(
      screen.getByRole("status", { name: "Token API 成员账号加载中" }),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByRole("tab", { name: "访客授权码" }));
    expect(
      await screen.findByRole("status", { name: "Token API 授权码加载中" }),
    ).toBeInTheDocument();
  });

  it("空态：成员、授权码与配置模板三个面板都给出引导且仅一个 primary CTA", async () => {
    mountTokenApi({ templates: [], codes: [], members: [] });

    expect(await screen.findByRole("heading", { name: "Token API" })).toBeInTheDocument();
    expect(await screen.findByText("还没有成员账号")).toBeInTheDocument();
    const memberCtas = screen.getAllByRole("button", { name: /启用成员账号/ });
    expect(memberCtas.length).toBe(2);
    expect(memberCtas.filter((button) => button.getAttribute("data-variant") === "default")).toHaveLength(1);

    fireEvent.click(screen.getByRole("tab", { name: "访客授权码" }));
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
      membersError: { code: "E_INTERNAL", message: "服务端异常", status: 500 },
    });

    expect(await screen.findByText("Token API 成员账号暂时无法加载")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重试" })).toBeInTheDocument();

    fireEvent.click(screen.getByRole("tab", { name: "访客授权码" }));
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

    fireEvent.click(screen.getByRole("tab", { name: "访客授权码" }));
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
      membersError: { code: "E_FORBIDDEN", message: "当前账号没有执行此操作的权限", status: 403 },
    });

    expect(await screen.findByText("权限不足")).toBeInTheDocument();
    expect(screen.getByText(/tokenapi:read/)).toBeInTheDocument();
    expect(screen.queryByText("Token API 授权码暂时无法加载")).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("tab", { name: "访客授权码" }));
    expect(await screen.findByText("权限不足")).toBeInTheDocument();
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

    fireEvent.click(screen.getByRole("tab", { name: "访客授权码" }));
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

    fireEvent.click(screen.getByRole("tab", { name: "访客授权码" }));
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

    fireEvent.click(screen.getByRole("tab", { name: "访客授权码" }));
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

    fireEvent.click(screen.getByRole("tab", { name: "访客授权码" }));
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

    fireEvent.click(screen.getByRole("tab", { name: "访客授权码" }));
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

    fireEvent.click(screen.getByRole("tab", { name: "访客授权码" }));
    expect(await screen.findByText("设计部")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "设备详情" }));
    const dialog = await screen.findByRole("dialog", { name: /设备详情/ });
    expect(splitDialogSummary(dialog).allOk).toBe(true);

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

    fireEvent.click(screen.getByRole("tab", { name: "访客授权码" }));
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
    expect(splitDialogSummary(dialog).allOk).toBe(true);

    const bodyInput = within(dialog).getByLabelText("模板内容（JSON）");
    expect(bodyInput).toHaveValue(DEFAULT_TEMPLATE_BODY);
    expect(within(dialog).getByText("{{apiKey}}")).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "FDE2E 默认线路" })).toHaveAttribute("aria-pressed", "true");
    expect(within(dialog).getByRole("button", { name: "Magpie 旧线路" })).toBeInTheDocument();
    expect(DEFAULT_TEMPLATE_BODY).toContain("fde2e.aiweb.xin");
    expect(DEFAULT_TEMPLATE_BODY).toContain("154.81.12.236:28444");
    expect(DEFAULT_TEMPLATE_BODY).toContain('"client"');
    expect(DEFAULT_TEMPLATE_BODY).toContain('"server"');
    expect(DEFAULT_TEMPLATE_BODY).not.toContain("{{MAGPIE_WEB_KEY}}");
    expect(DEFAULT_TEMPLATE_BODY).toContain('"url": "https://fde2e.aiweb.xin"');
    fireEvent.click(within(dialog).getByRole("button", { name: "Magpie 旧线路" }));
    expect((bodyInput as HTMLTextAreaElement).value).toContain("magpie.aiweb.xin:443");
    expect((bodyInput as HTMLTextAreaElement).value).toContain('"serverName": "magpie.aiweb.xin"');
    expect(within(dialog).getByRole("button", { name: "Magpie 旧线路" })).toHaveAttribute("aria-pressed", "true");
    fireEvent.click(within(dialog).getByRole("button", { name: "FDE2E 默认线路" }));
    expect(bodyInput).toHaveValue(DEFAULT_TEMPLATE_BODY);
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

    fireEvent.click(screen.getByRole("tab", { name: "访客授权码" }));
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

    fireEvent.click(screen.getByRole("tab", { name: "访客授权码" }));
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

    fireEvent.click(screen.getByRole("tab", { name: "访客授权码" }));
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

  // —— 企业成员账号 ——

  it("启用概览：由真实成员/授权码数据计算有效数与在线设备，并切到对应 Tab", async () => {
    mountTokenApi({
      templates: [makeTemplate()],
      members: [
        makeMember({ id: "m-1", onlineCount: 2, deviceCount: 2, maxDevices: 3 }),
        makeMember({
          id: "m-2",
          name: "运营部 李四",
          member: { accountId: "acc-2", username: "lisi", displayName: "李四" },
          status: "revoked",
          onlineCount: 0,
          deviceCount: 0,
          maxDevices: 4,
          template: null,
          params: {},
        }),
      ],
      codes: [
        makeCode({ id: "c-1", onlineCount: 1, deviceCount: 2, maxDevices: 3 }),
        makeCode({ id: "c-2", onlineCount: 0, deviceCount: 0, maxDevices: 5, status: "revoked" }),
      ],
    });

    expect(await screen.findByText("启用概览")).toBeInTheDocument();
    expect(await screen.findByText("在线设备 3 台 · 已用席位 4/15")).toBeInTheDocument();
    expect(screen.getByText("个有效成员账号")).toBeInTheDocument();
    expect(screen.getByText("个有效授权码")).toBeInTheDocument();
    expect(screen.getByText("共 2 个 · 在线 2 台")).toBeInTheDocument();
    expect(screen.getByText("共 2 个 · 在线 1 台")).toBeInTheDocument();

    const overview = screen.getByText("启用概览").closest("[data-slot=token-api-overview]")!;
    expect((overview as HTMLElement).querySelectorAll(".text-2xl")).toHaveLength(0);
    fireEvent.click(within(overview as HTMLElement).getByRole("button", { name: /管理授权码/ }));
    expect((await screen.findAllByRole("button", { name: "查看授权码" })).length).toBeGreaterThan(0);
    expect(screen.getByRole("tab", { name: "访客授权码" })).toHaveAttribute("aria-selected", "true");
  });

  it("启用概览：单侧加载失败时显示不可用而不编造数字，另一侧仍可进入", async () => {
    mountTokenApi({
      templates: [makeTemplate()],
      membersError: { code: "E_INTERNAL", message: "服务端异常", status: 500 },
      codes: [makeCode({ id: "c-1" })],
    });

    expect(await screen.findByText("启用概览")).toBeInTheDocument();
    expect(await screen.findByText("部分数据暂时无法加载")).toBeInTheDocument();
    expect(await screen.findByText("暂时无法加载")).toBeInTheDocument();
    const overview = screen.getByText("启用概览").closest("[data-slot=token-api-overview]")!;
    fireEvent.click(within(overview as HTMLElement).getByRole("button", { name: /管理授权码/ }));
    expect(screen.getByRole("tab", { name: "访客授权码" })).toHaveAttribute("aria-selected", "true");
    expect(await screen.findByText("TK-AB12…WXYZ")).toBeInTheDocument();
  });

  it("成员列表：显示用户名/显示名/席位/在线/模板参数/状态，且不存在查看授权码或明文按钮", async () => {
    mountTokenApi({
      templates: [makeTemplate()],
      members: [
        makeMember({
          id: "m-1",
          name: "设计部 张三",
          deviceCount: 2,
          maxDevices: 3,
          onlineCount: 1,
          template: { id: "t-1", name: "Magpie 线路", version: 2 },
          params: { apiKey: "••••••••" },
        }),
        makeMember({
          id: "m-2",
          name: "",
          member: { accountId: "acc-2", username: "lisi", displayName: "李四" },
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

    expect(await screen.findByText("设计部 张三")).toBeInTheDocument();
    expect(screen.getByText("@zhangsan")).toBeInTheDocument();
    expect(screen.getByText("显示名 张三")).toBeInTheDocument();
    expect(screen.getByText("设备席位 2/3")).toBeInTheDocument();
    expect(screen.getByText("在线 1")).toBeInTheDocument();
    expect(screen.getByText("Magpie 线路 v2")).toBeInTheDocument();
    expect(screen.getByText("应用参数")).toBeInTheDocument();
    expect(screen.getByText("apiKey: ••••••••")).toBeInTheDocument();
    // 名称为空时回退到 Hive 显示名
    expect(screen.getByText("李四")).toBeInTheDocument();
    expect(screen.getByText("@lisi")).toBeInTheDocument();
    expect(screen.getByText("设备席位 0/5")).toBeInTheDocument();
    expect(screen.getByText("未应用模板")).toBeInTheDocument();
    expect(screen.getByText("已注销")).toBeInTheDocument();

    expect(screen.queryByRole("button", { name: /查看授权码/ })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /复制授权码/ })).not.toBeInTheDocument();
    expect(screen.queryByText(/TK-/)).not.toBeInTheDocument();
  });

  it("启用成员：可点击名下成员填入，提交 POST /members 并提示 FDE2E 账号密码登录且无明文", async () => {
    const { requests } = mountTokenApi({
      templates: [],
      codes: [],
      members: [],
      subAccounts: [makeSubAccount({ id: "acc-2", username: "lisi", displayName: "李四" })],
    });

    expect(await screen.findByText("还没有成员账号")).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole("button", { name: /启用成员账号/ })[0]!);
    const dialog = await screen.findByRole("dialog", { name: "启用成员账号" });

    await waitFor(() => {
      expect(requests.some((request) => request.path === "/api/accounts/sub")).toBe(true);
    });
    const pick = await within(dialog).findByRole("button", { name: /lisi/ });
    fireEvent.click(pick);
    expect(within(dialog).getByLabelText("成员用户名")).toHaveValue("lisi");
    expect(within(dialog).getByLabelText("名称（可选）")).toHaveValue("李四");
    expect(within(dialog).getByLabelText("设备席位上限")).toHaveValue(3);

    fireEvent.change(within(dialog).getByLabelText("设备席位上限"), { target: { value: "5" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "启用成员" }));

    await waitFor(() => {
      const post = requests.find(
        (request) => request.method === "POST" && request.path === "/api/token-api/members",
      );
      expect(post?.body).toEqual({ username: "lisi", name: "李四", maxDevices: 5 });
    });

    const createdDialog = await screen.findByRole("dialog", { name: "成员账号已启用" });
    expect(within(createdDialog).getByText("使用 FDE2E 账号密码直接登录")).toBeInTheDocument();
    expect(within(createdDialog).getByText(/Token API 客户端使用 FDE2E 账号密码直接登录/)).toBeInTheDocument();
    expect(within(createdDialog).queryByRole("button", { name: /复制/ })).not.toBeInTheDocument();
    expect(within(createdDialog).queryByDisplayValue(/TK-/)).not.toBeInTheDocument();
    expect(createdDialog.querySelector("input")).toBeNull();

    fireEvent.click(within(createdDialog).getByRole("button", { name: "完成" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(await screen.findByText("李四")).toBeInTheDocument();
    expect(screen.getByText("@lisi")).toBeInTheDocument();
    expect(screen.getByText("设备席位 0/5")).toBeInTheDocument();
    expect(toast.success).not.toHaveBeenCalled();
  });

  it("启用成员：服务端失败（409/无权/用户名不存在）在弹窗内可读", async () => {
    mountTokenApi({
      templates: [],
      codes: [],
      members: [],
      createMemberError: {
        code: "E_CONFLICT",
        message: "该成员账号已启用 Token API",
        status: 409,
      },
    });

    expect(await screen.findByText("还没有成员账号")).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole("button", { name: /启用成员账号/ })[0]!);
    const dialog = await screen.findByRole("dialog", { name: "启用成员账号" });

    fireEvent.change(within(dialog).getByLabelText("成员用户名"), { target: { value: "zhangsan" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "启用成员" }));

    expect(await within(dialog).findByText("该成员账号已启用 Token API")).toBeInTheDocument();
    expect(within(dialog).getByText("启用失败")).toBeInTheDocument();
    // 输入保留，弹窗不关闭
    expect(within(dialog).getByLabelText("成员用户名")).toHaveValue("zhangsan");
    expect(screen.getByRole("dialog", { name: "启用成员账号" })).toBeInTheDocument();
  });

  it("启用成员：空用户名/非法席位在客户端校验，不发请求", async () => {
    const { requests } = mountTokenApi({ templates: [], codes: [], members: [] });

    fireEvent.click(screen.getAllByRole("button", { name: /启用成员账号/ })[0]!);
    const dialog = await screen.findByRole("dialog", { name: "启用成员账号" });
    fireEvent.change(within(dialog).getByLabelText("设备席位上限"), { target: { value: "0" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "启用成员" }));

    expect(await within(dialog).findByText("请输入成员用户名")).toBeInTheDocument();
    expect(within(dialog).getByText("设备席位上限须为 1–100 的整数")).toBeInTheDocument();
    expect(
      requests.some((request) => request.method === "POST" && request.path === "/api/token-api/members"),
    ).toBe(false);
  });

  it("修改成员名称与席位：PATCH /members/{id} 后列表反映新值", async () => {
    const { requests } = mountTokenApi({
      templates: [makeTemplate()],
      members: [makeMember({ id: "m-1", name: "设计部 张三", maxDevices: 3 })],
    });

    expect(await screen.findByText("设计部 张三")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "修改席位" }));
    const dialog = await screen.findByRole("dialog", { name: "修改名称与席位" });
    expect(within(dialog).getByLabelText("名称")).toHaveValue("设计部 张三");
    expect(within(dialog).getByLabelText("设备席位上限")).toHaveValue(3);

    fireEvent.change(within(dialog).getByLabelText("名称"), { target: { value: "设计部 张三（新）" } });
    fireEvent.change(within(dialog).getByLabelText("设备席位上限"), { target: { value: "4" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "保存席位" }));

    await waitFor(() => {
      const patch = requests.find(
        (request) => request.method === "PATCH" && request.path === "/api/token-api/members/m-1",
      );
      expect(patch?.body).toEqual({ name: "设计部 张三（新）", maxDevices: 4 });
    });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(await screen.findByText("设计部 张三（新）")).toBeInTheDocument();
    expect(screen.getByText("设备席位 1/4")).toBeInTheDocument();
    expect(toast.success).toHaveBeenCalled();
  });

  it("修改成员：服务端冲突错误在弹窗内可读", async () => {
    mountTokenApi({
      templates: [makeTemplate()],
      members: [makeMember({ id: "m-1", name: "设计部 张三", deviceCount: 2, maxDevices: 3 })],
      updateMemberError: {
        code: "E_CONFLICT",
        message: "席位上限不能低于已绑定设备数（2）",
        status: 409,
      },
    });

    expect(await screen.findByText("设计部 张三")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "修改席位" }));
    const dialog = await screen.findByRole("dialog", { name: "修改名称与席位" });
    fireEvent.change(within(dialog).getByLabelText("设备席位上限"), { target: { value: "1" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "保存席位" }));

    expect(
      await within(dialog).findByText("席位上限不能低于已绑定设备数（2）"),
    ).toBeInTheDocument();
    expect(within(dialog).getByText("保存失败")).toBeInTheDocument();
    expect(screen.getByRole("dialog", { name: "修改名称与席位" })).toBeInTheDocument();
  });

  it("成员注销/恢复：确认后调用 revoke，恢复调用 restore 并反映状态", async () => {
    const { requests } = mountTokenApi({
      templates: [makeTemplate()],
      members: [makeMember({ id: "m-1", name: "设计部 张三", status: "active" })],
    });

    expect(await screen.findByText("设计部 张三")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "注销" }));
    const confirmDialog = await screen.findByRole("alertdialog");
    expect(within(confirmDialog).getByText("注销成员账号？")).toBeInTheDocument();
    fireEvent.click(within(confirmDialog).getByRole("button", { name: "注销成员账号" }));

    await waitFor(() => {
      expect(
        requests.find(
          (request) =>
            request.method === "POST" && request.path === "/api/token-api/members/m-1/revoke",
        ),
      ).toBeTruthy();
    });
    expect(await screen.findByText("已注销")).toBeInTheDocument();

    fireEvent.click(await screen.findByRole("button", { name: "恢复" }));
    await waitFor(() => {
      expect(
        requests.find(
          (request) =>
            request.method === "POST" && request.path === "/api/token-api/members/m-1/restore",
        ),
      ).toBeTruthy();
    });
    expect(await screen.findByText("有效")).toBeInTheDocument();
    expect(toast.success).toHaveBeenCalled();
  });

  it("删除成员：确认后 DELETE /members/{id} 并从列表移除", async () => {
    const { requests } = mountTokenApi({
      templates: [makeTemplate()],
      members: [makeMember({ id: "m-1", name: "设计部 张三" })],
    });

    expect(await screen.findByText("设计部 张三")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "删除" }));
    const confirmDialog = await screen.findByRole("alertdialog");
    expect(within(confirmDialog).getByText("删除成员账号？")).toBeInTheDocument();
    fireEvent.click(within(confirmDialog).getByRole("button", { name: "删除成员账号" }));

    await waitFor(() => {
      expect(
        requests.find(
          (request) =>
            request.method === "DELETE" && request.path === "/api/token-api/members/m-1",
        ),
      ).toBeTruthy();
    });
    await waitFor(() => {
      expect(screen.queryByText("设计部 张三")).not.toBeInTheDocument();
    });
    expect(await screen.findByText("还没有成员账号")).toBeInTheDocument();
    expect(toast.success).toHaveBeenCalled();
  });

  it("成员设备：查看设备走 /members/{id} 并在解绑时确认后调用成员设备端点", async () => {
    const memberWithDevices = makeMember({
      id: "m-1",
      name: "设计部 张三",
      deviceCount: 2,
      maxDevices: 3,
      onlineCount: 1,
      devices: [
        {
          deviceId: "mdev-1",
          name: "MacBook Pro",
          platform: "macOS",
          appVersion: "1.2.3",
          online: true,
          lastSeenAt: "2026-12-21T09:59:00.000Z",
          createdAt: "2026-12-01T08:00:00.000Z",
          updatedAt: "2026-12-21T09:59:00.000Z",
        },
        {
          deviceId: "mdev-2",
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
      members: [memberWithDevices],
    });

    expect(await screen.findByText("设计部 张三")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "查看设备" }));
    const dialog = await screen.findByRole("dialog", { name: /设备详情/ });
    expect(await within(dialog).findByText("MacBook Pro")).toBeInTheDocument();
    expect(await within(dialog).findByText("Office Linux")).toBeInTheDocument();
    expect(within(dialog).getByText("设备席位 2/3")).toBeInTheDocument();
    await waitFor(() => {
      expect(
        requests.find(
          (request) => request.method === "GET" && request.path === "/api/token-api/members/m-1",
        ),
      ).toBeTruthy();
    });

    fireEvent.click(within(dialog).getAllByRole("button", { name: "解绑设备" })[0]!);
    const confirmDialog = await screen.findByRole("alertdialog");
    expect(within(confirmDialog).getByText("解绑设备？")).toBeInTheDocument();
    fireEvent.click(within(confirmDialog).getByRole("button", { name: "解绑设备" }));

    await waitFor(() => {
      expect(
        requests.find(
          (request) =>
            request.method === "DELETE" && request.path === "/api/token-api/members/m-1/devices/mdev-1",
        ),
      ).toBeTruthy();
    });
    await waitFor(() => {
      expect(within(dialog).queryByText("MacBook Pro")).not.toBeInTheDocument();
    });
    expect(toast.success).toHaveBeenCalled();
  });

  it("成员应用模板：单对象填参后 POST /templates/{id}/apply（codeId=成员 access id）", async () => {
    const { requests } = mountTokenApi({
      templates: [makeTemplate({ id: "t-1", name: "Magpie 线路" })],
      members: [
        makeMember({
          id: "m-1",
          name: "设计部 张三",
          template: { id: "t-1", name: "Magpie 线路", version: 2 },
        }),
      ],
    });

    expect(await screen.findByText("设计部 张三")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "应用模板" }));
    const dialog = await screen.findByRole("dialog", { name: "应用模板" });
    expect(within(dialog).getByText("应用对象")).toBeInTheDocument();
    expect(within(dialog).queryByRole("checkbox")).not.toBeInTheDocument();
    expect(within(dialog).getAllByText("@zhangsan").length).toBeGreaterThan(0);

    const input = within(dialog).getByLabelText("API Key");
    expect(input).toHaveAttribute("placeholder", "••••••••");
    fireEvent.change(input, { target: { value: "sk-member" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "应用模板" }));

    await waitFor(() => {
      const post = requests.find(
        (request) =>
          request.method === "POST" && request.path === "/api/token-api/templates/t-1/apply",
      );
      expect(post?.body).toEqual({
        items: [{ codeId: "m-1", params: { apiKey: "sk-member" } }],
      });
    });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(toast.success).toHaveBeenCalled();
  });

  it("批量应用：候选同时包含成员账号与访客授权码，按各自 id 提交", async () => {
    const { requests } = mountTokenApi({
      templates: [makeTemplate({ id: "t-1", name: "Magpie 线路" })],
      members: [makeMember({ id: "m-1", name: "设计部 张三", template: null, params: {} })],
      codes: [makeCode({ id: "c-1", name: "设计部", template: null, params: {} })],
    });

    expect(await screen.findByText("设计部 张三")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "配置模板" }));
    expect(await screen.findByText("Magpie 线路")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "批量应用" }));
    const dialog = await screen.findByRole("dialog", { name: "批量应用模板" });

    expect(within(dialog).getByText("选择授权码或成员账号")).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("checkbox", { name: "选择成员 设计部 张三" }));
    fireEvent.click(within(dialog).getByRole("checkbox", { name: "选择授权码 设计部" }));

    const inputs = within(dialog).getAllByLabelText("API Key");
    expect(inputs).toHaveLength(2);
    fireEvent.change(inputs[0]!, { target: { value: "sk-member" } });
    fireEvent.change(inputs[1]!, { target: { value: "sk-guest" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "应用模板" }));

    await waitFor(() => {
      const post = requests.find(
        (request) =>
          request.method === "POST" && request.path === "/api/token-api/templates/t-1/apply",
      );
      expect(post?.body).toEqual({
        items: [
          { codeId: "m-1", params: { apiKey: "sk-member" } },
          { codeId: "c-1", params: { apiKey: "sk-guest" } },
        ],
      });
    });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(toast.success).toHaveBeenCalled();
  });

describe("TokenApiApp · 对话框三段标准布局", () => {
  it("批量应用模板对话框为 split 三段（header 固定 / DialogBody 唯一滚动 / footer 固定）", async () => {
    mountTokenApi({
      templates: [makeTemplate()],
      codes: [makeCode({ id: "c-1", name: "设计部" }), makeCode({ id: "c-2", name: "运营部" })],
    });
    fireEvent.click(screen.getByRole("tab", { name: "访客授权码" }));
    await screen.findByText("设计部");
    fireEvent.click(screen.getByRole("tab", { name: "配置模板" }));
    await screen.findByText("Magpie 线路");
    fireEvent.click(screen.getByRole("button", { name: "批量应用" }));
    const dialog = await screen.findByRole("dialog", { name: "批量应用模板" });
    const info = splitDialogSummary(dialog);
    expect(info.isSplit).toBe(true);
    expect(info.headerHasPadding).toBe(true);
    expect(info.bodyIsScrollContainer).toBe(true);
    expect(info.footerFixed).toBe(true);
    expect(info.footerNoNegativeMargin).toBe(true);
    expect(info.allOk).toBe(true);
  });
});

});
