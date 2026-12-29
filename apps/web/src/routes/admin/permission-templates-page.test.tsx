// FDE2E Hive web —— 管理端 · 权限模板页单测（CRUD / apply 两段式 / batch-apply / 409）
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";

import { AdminPermissionTemplatesPage } from "@/routes/admin/permission-templates-page";
import type { PermissionTemplate } from "@/lib/api";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const TEMPLATE: PermissionTemplate = {
  id: "tpl-1",
  name: "客户默认",
  description: "外部客户默认能力包",
  scope: "external",
  slugs: ["chat.basic"],
  builtin: false,
};

const BUILTIN: PermissionTemplate = {
  id: "tpl-seed",
  name: "客户默认种子",
  description: "种子模板",
  scope: "both",
  slugs: ["tunnels:read"],
  builtin: true,
};

const CATALOG = {
  groups: [
    { id: "chat", name: "对话" },
    { id: "tunnels", name: "隧道" },
  ],
  items: [
    { slug: "chat.basic", name: "基础对话", group: "chat", risk: "write", description: "对话能力" },
    { slug: "tunnels:read", name: "查看隧道", group: "tunnels", risk: "read", description: "读隧道" },
  ],
};

const ACCOUNTS = [
  { id: "u1", username: "linxiao", displayName: "林晓", email: "a@fde2e.com", role: null, banned: false, createdVia: "internal", mustChangePassword: false, initialPasswordExpiresAt: null, createdAt: "2026-12-01T00:00:00.000Z", banReason: null, banExpires: null, capabilities: [] },
];

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

function renderPage() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter>
        <AdminPermissionTemplatesPage />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

const fetchMock = vi.fn<typeof fetch>();

function callsMatching(url: string, method?: string) {
  return fetchMock.mock.calls.filter(
    ([input, init]) =>
      String(input) === url &&
      (method === undefined || ((init as RequestInit | undefined)?.method ?? "GET") === method),
  );
}

function lastBody(url: string, method: string) {
  const matches = callsMatching(url, method);
  const call = matches.at(-1);
  return call ? JSON.parse(String((call[1] as RequestInit).body ?? "null")) : null;
}

function mockApi(overrides: {
  create?: () => Response;
  update?: () => Response;
  remove?: () => Response;
  apply?: (body: Record<string, unknown>) => Response;
  batchApply?: (body: Record<string, unknown>) => Response;
} = {}) {
  fetchMock.mockImplementation((input, init) => {
    const url = String(input);
    const method = (init as RequestInit | undefined)?.method ?? "GET";
    const body = (init as RequestInit | undefined)?.body
      ? (JSON.parse(String((init as RequestInit).body)) as Record<string, unknown>)
      : {};
    if (url === "/api/admin/permission-templates" && method === "GET") {
      return Promise.resolve(json({ items: [TEMPLATE, BUILTIN] }));
    }
    if (url === "/api/admin/permission-templates" && method === "POST") {
      return Promise.resolve(overrides.create?.() ?? json({ template: { ...TEMPLATE, id: "tpl-new" } }));
    }
    if (url === "/api/admin/permission-templates/tpl-1" && method === "PUT") {
      return Promise.resolve(overrides.update?.() ?? json({ template: TEMPLATE }));
    }
    if (url === "/api/admin/permission-templates/tpl-1" && method === "DELETE") {
      return Promise.resolve(overrides.remove?.() ?? json({ ok: true }));
    }
    if (url === "/api/admin/permission-templates/tpl-1/apply" && method === "POST") {
      return Promise.resolve(
        overrides.apply?.(body) ??
          json({
            templateId: "tpl-1",
            mode: body.mode ?? "replace",
            preview: body.dryRun === true,
            applied: body.confirmed ? 1 : 0,
            results: [
              {
                targetType: "account",
                targetId: "u1",
                added: body.confirmed ? ["tunnels:read"] : ["chat.basic"],
                removed: body.dryRun ? ["tunnels:read"] : [],
                unchanged: body.dryRun ? [] : ["chat.basic"],
                skipped: [],
                previewHash: "hash-1",
                applied: body.confirmed ? true : undefined,
              },
            ],
          }),
      );
    }
    if (url === "/api/admin/permission-templates/tpl-1/batch-apply" && method === "POST") {
      return Promise.resolve(
        overrides.batchApply?.(body) ??
          json({
            templateId: "tpl-1",
            mode: body.mode ?? "replace",
            preview: body.dryRun === true,
            applied: body.confirmed ? 1 : 0,
            results: [
              {
                targetType: "account",
                targetId: "u1",
                added: ["chat.basic"],
                removed: [],
                unchanged: [],
                skipped: [],
                previewHash: "hash-batch",
                applied: body.confirmed ? true : undefined,
              },
            ],
          }),
      );
    }
    if (url === "/api/capabilities/catalog") return Promise.resolve(json(CATALOG));
    if (url.startsWith("/api/admin/accounts?")) return Promise.resolve(json({ total: ACCOUNTS.length, page: 1, pageSize: 100, items: ACCOUNTS }));
    if (url.startsWith("/api/admin/customers?")) return Promise.resolve(json({ total: 0, page: 1, pageSize: 100, items: [] }));
    if (url.startsWith("/api/admin/orgs?")) return Promise.resolve(json({ total: 1, page: 1, pageSize: 100, items: [{ id: "o1", name: "远山设计", role: "owner", status: "active", seatLimit: 5, seatsUsed: 1 }] }));
    return Promise.resolve(json({ code: "E_NOT_FOUND", message: "not found" }, 404));
  });
  vi.stubGlobal("fetch", fetchMock);
}

async function openRowMenu(name: string) {
  const trigger = await screen.findByRole("button", { name: `模板 ${name} 的更多操作` });
  fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false });
  fireEvent.click(trigger);
}

async function selectOption(label: string, optionName: RegExp) {
  const trigger = screen.getByLabelText(label);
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

describe("AdminPermissionTemplatesPage", () => {
  it("列表：scope 中文映射（外部/通用）且英文 scope 不渲染", async () => {
    mockApi();
    renderPage();
    expect(await screen.findByText("客户默认")).toBeInTheDocument();
    expect(screen.getByText(/外部，1 项能力/)).toBeInTheDocument();
    expect(screen.getByText(/通用，1 项能力/)).toBeInTheDocument();
    expect(screen.queryByText("external")).toBeNull();
    expect(screen.queryByText("both")).toBeNull();
    expect(screen.getAllByText("种子").length).toBe(1);
  });

  it("创建模板：选择能力并提交 POST body {name,scope,slugs,description}", async () => {
    mockApi();
    renderPage();
    await screen.findByText("客户默认");
    fireEvent.click(screen.getByRole("button", { name: "创建模板" }));
    const dialog = await screen.findByRole("dialog", { name: "创建权限模板" });
    fireEvent.change(within(dialog).getByLabelText("模板名称"), { target: { value: "尝鲜试用" } });
    fireEvent.change(within(dialog).getByLabelText("说明"), { target: { value: "内部试用" } });
    const chatBox = (await within(dialog).findByRole("checkbox", { name: /基础对话 chat.basic/ })) as HTMLButtonElement;
    fireEvent.click(chatBox);
    fireEvent.click(within(dialog).getByRole("button", { name: "创建模板" }));

    await waitFor(() => {
      expect(lastBody("/api/admin/permission-templates", "POST")).toEqual({
        name: "尝鲜试用",
        description: "内部试用",
        scope: "both",
        slugs: ["chat.basic"],
      });
    });
  });

  it("编辑模板：PUT body 含完整字段；种子模板不可编辑", async () => {
    mockApi();
    renderPage();
    await screen.findByText("客户默认");
    await openRowMenu("客户默认");
    fireEvent.click(await screen.findByRole("menuitem", { name: /编辑模板/ }));
    const dialog = await screen.findByRole("dialog", { name: /编辑模板「客户默认」/ });
    fireEvent.change(within(dialog).getByLabelText("模板名称"), { target: { value: "客户默认改" } });
    fireEvent.click(within(dialog).getByRole("radio", { name: "通用" }));
    fireEvent.click(within(dialog).getByRole("button", { name: "保存模板" }));

    await waitFor(() => {
      expect(lastBody("/api/admin/permission-templates/tpl-1", "PUT")).toEqual({
        name: "客户默认改",
        description: "外部客户默认能力包",
        scope: "both",
        slugs: ["chat.basic"],
      });
    });

    /* 种子模板的编辑菜单项禁用 */
    await openRowMenu("客户默认种子");
    const editItem = await screen.findByRole("menuitem", { name: /编辑模板/ });
    expect(editItem.getAttribute("aria-disabled")).toBe("true");
  });

  it("删除模板：种子禁用；被引用 409 在对话框内可读展示", async () => {
    mockApi({
      remove: () => json({ code: "E_CONFLICT", message: "模板正在被邀请或应用引用，不可删除" }, 409),
    });
    renderPage();
    await screen.findByText("客户默认");
    await openRowMenu("客户默认");
    fireEvent.click(await screen.findByRole("menuitem", { name: /删除模板/ }));
    const dialog = await screen.findByRole("dialog", { name: "删除权限模板？" });
    fireEvent.click(within(dialog).getByRole("button", { name: "删除模板" }));
    expect(await within(dialog).findByText("模板正在被邀请或应用引用，不可删除")).toBeInTheDocument();
  });

  it("套用：先 dryRun 预览（added/removed/unchanged/skipped + previewHash），确认带 previewHash", async () => {
    mockApi();
    renderPage();
    await screen.findByText("客户默认");
    await openRowMenu("客户默认");
    fireEvent.click(await screen.findByRole("menuitem", { name: /套用模板/ }));
    const dialog = await screen.findByRole("dialog", { name: /套用模板「客户默认」/ });

    const accountBox = await within(dialog).findByRole("checkbox", { name: /选择 林晓/ });
    fireEvent.click(accountBox);
    fireEvent.click(within(dialog).getByRole("button", { name: "预览差异" }));

    await waitFor(() => {
      expect(lastBody("/api/admin/permission-templates/tpl-1/apply", "POST")).toEqual({
        dryRun: true,
        mode: "replace",
        accountIds: ["u1"],
      });
    });
    expect(await within(dialog).findByText("预览标识：")).toBeInTheDocument();
    expect(within(dialog).getByText("hash-1")).toBeInTheDocument();
    expect(within(dialog).getByText("新增 1")).toBeInTheDocument();
    expect(within(dialog).getByText("回收 1")).toBeInTheDocument();

    fireEvent.click(within(dialog).getByRole("button", { name: /确认写入（1）/ }));
    await waitFor(() => {
      expect(lastBody("/api/admin/permission-templates/tpl-1/apply", "POST")).toEqual({
        mode: "replace",
        accountIds: ["u1"],
        confirmed: true,
        previewHash: "hash-1",
      });
    });
  });

  it("套用：预览变化 409 提示重新预览并禁用确认", async () => {
    let applyCount = 0;
    mockApi({
      apply: (body) => {
        if (body.dryRun === true) {
          applyCount += 1;
          return json({
            templateId: "tpl-1",
            mode: "replace",
            preview: true,
            applied: 0,
            results: [
              {
                targetType: "account",
                targetId: "u1",
                added: ["chat.basic"],
                removed: [],
                unchanged: [],
                skipped: [],
                previewHash: "hash-old",
              },
            ],
          });
        }
        applyCount += 1;
        return json({ code: "E_CONFLICT", message: "套用预览已变化，请重新预览确认" }, 409);
      },
    });
    renderPage();
    await screen.findByText("客户默认");
    await openRowMenu("客户默认");
    fireEvent.click(await screen.findByRole("menuitem", { name: /套用模板/ }));
    const dialog = await screen.findByRole("dialog", { name: /套用模板「客户默认」/ });
    fireEvent.click(await within(dialog).findByRole("checkbox", { name: /选择 林晓/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: "预览差异" }));
    await waitFor(() => expect(applyCount).toBe(1));
    fireEvent.click(within(dialog).getByRole("button", { name: /确认写入（1）/ }));
    await waitFor(() => expect(applyCount).toBe(2));

    expect(await within(dialog).findByText("授权已变化，需要重新预览")).toBeInTheDocument();
    const confirm = within(dialog).getByRole("button", { name: /确认写入（1）/ }) as HTMLButtonElement;
    expect(confirm.disabled).toBe(true);
  });

  it("套用到组织：发送 orgId", async () => {
    mockApi();
    renderPage();
    await screen.findByText("客户默认");
    await openRowMenu("客户默认");
    fireEvent.click(await screen.findByRole("menuitem", { name: /套用模板/ }));
    const dialog = await screen.findByRole("dialog", { name: /套用模板「客户默认」/ });
    fireEvent.click(within(dialog).getByRole("radio", { name: "组织" }));
    await selectOption("选择组织", /远山设计/);
    fireEvent.click(within(dialog).getByRole("button", { name: "预览差异" }));
    await waitFor(() => {
      expect(lastBody("/api/admin/permission-templates/tpl-1/apply", "POST")).toEqual({
        dryRun: true,
        mode: "replace",
        orgId: "o1",
      });
    });
  });

  it("批量套用：多选账号与组织 → dryRun 预览 → confirmed 提交并展示逐项结果", async () => {
    mockApi();
    renderPage();
    await screen.findByText("客户默认");
    fireEvent.click(screen.getByRole("button", { name: "批量套用" }));
    const dialog = await screen.findByRole("dialog", { name: "批量套用权限模板" });
    expect(await within(dialog).findByLabelText("权限模板")).toBeInTheDocument();

    fireEvent.click(await within(dialog).findByRole("checkbox", { name: /账号 林晓/ }));
    fireEvent.click(await within(dialog).findByRole("checkbox", { name: /组织 远山设计/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: "预览差异" }));

    await waitFor(() => {
      expect(lastBody("/api/admin/permission-templates/tpl-1/batch-apply", "POST")).toEqual({
        dryRun: true,
        mode: "replace",
        accountIds: ["u1"],
        orgIds: ["o1"],
      });
    });
    expect(await within(dialog).findByText("逐项结果")).toBeInTheDocument();

    fireEvent.click(within(dialog).getByRole("button", { name: /确认写入（1）/ }));
    await waitFor(() => {
      expect(lastBody("/api/admin/permission-templates/tpl-1/batch-apply", "POST")).toEqual({
        mode: "replace",
        accountIds: ["u1"],
        orgIds: ["o1"],
        confirmed: true,
      });
    });
  });
});

describe("AdminPermissionTemplatesPage 触控面（390）", () => {
  it("页头主按钮与行操作菜单带 44px 触控类", async () => {
    mockApi();
    renderPage();
    await screen.findByText("客户默认");
    expect(screen.getByRole("button", { name: /创建模板/ }).className).toContain("max-md:h-11");
    expect(screen.getByRole("button", { name: /刷新/ }).className).toContain("pointer-coarse:h-11");
    const trigger = screen.getByRole("button", { name: "模板 客户默认 的更多操作" });
    expect(trigger.className).toContain("max-md:size-11");
    expect(trigger.className).toContain("pointer-coarse:size-11");
  });
});
