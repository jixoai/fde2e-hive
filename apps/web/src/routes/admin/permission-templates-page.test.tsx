// FDE2E Hive web —— 管理端 · 权限模板页单测（CRUD / apply 两段式 / batch-apply / 409）
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";

import { AdminPermissionTemplatesPage } from "@/routes/admin/permission-templates-page";
import { mountMobileViewport, resetViewport } from "@/test/list-harness";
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
  apply?: (body: Record<string, unknown>) => Response | Promise<Response>;
  batchApply?: (body: Record<string, unknown>) => Response | Promise<Response>;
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

function stepOf(dialog: HTMLElement, id: string): HTMLElement {
  const el = dialog.querySelector(`[data-slot="step"][data-step="${id}"]`);
  if (!el) throw new Error(`step ${id} not found`);
  return el as HTMLElement;
}

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
  resetViewport();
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

  it("套用：Steps 三步（选择目标与方式 → 预览差异 → 确认写入）；dryRun 预览后确认带 previewHash", async () => {
    mockApi();
    renderPage();
    await screen.findByText("客户默认");
    await openRowMenu("客户默认");
    fireEvent.click(await screen.findByRole("menuitem", { name: /套用模板/ }));
    const dialog = await screen.findByRole("dialog", { name: /套用模板「客户默认」/ });

    /* 对话框标题固定、无手写步骤文案；步骤条为 3 步 Steps（ol/li + aria-current）。 */
    expect(within(dialog).getByRole("navigation", { name: "套用模板步骤" })).toBeInTheDocument();
    expect(dialog.querySelectorAll('[data-slot="step"]')).toHaveLength(3);
    expect(stepOf(dialog, "select")).toHaveAttribute("aria-current", "step");
    expect(within(dialog).queryByText(/第\s*[一二三1-3]\s*步|\d+\s*\/\s*3/)).toBeNull();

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
    expect(stepOf(dialog, "preview")).toHaveAttribute("aria-current", "step");
    expect(stepOf(dialog, "select")).toHaveAttribute("data-status", "done");
    expect(await within(dialog).findByText("预览标识：")).toBeInTheDocument();
    expect(within(dialog).getByText("hash-1")).toBeInTheDocument();
    expect(within(dialog).getByText("新增 1")).toBeInTheDocument();
    expect(within(dialog).getByText("回收 1")).toBeInTheDocument();

    fireEvent.click(within(dialog).getByRole("button", { name: /下一步：确认写入/ }));
    expect(stepOf(dialog, "confirm")).toHaveAttribute("aria-current", "step");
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

  it("套用：已完成步回跳保留草稿；前进/后退与焦点归还", async () => {
    mockApi();
    renderPage();
    await screen.findByText("客户默认");
    await openRowMenu("客户默认");
    fireEvent.click(await screen.findByRole("menuitem", { name: /套用模板/ }));
    const dialog = await screen.findByRole("dialog", { name: /套用模板「客户默认」/ });
    fireEvent.click(await within(dialog).findByRole("checkbox", { name: /选择 林晓/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: "预览差异" }));
    await waitFor(() => expect(stepOf(dialog, "preview")).toHaveAttribute("aria-current", "step"));

    /* 上一步回退到选择步：目标勾选保留。 */
    fireEvent.click(within(dialog).getByRole("button", { name: /上一步/ }));
    expect(stepOf(dialog, "select")).toHaveAttribute("aria-current", "step");
    expect(within(dialog).getByRole("checkbox", { name: /选择 林晓/ })).toHaveAttribute("aria-checked", "true");

    /* 重跑预览后进入确认步，再点已完成步（预览差异）回跳，草稿与预览结果保留。 */
    fireEvent.click(within(dialog).getByRole("button", { name: "预览差异" }));
    await waitFor(() => expect(stepOf(dialog, "preview")).toHaveAttribute("aria-current", "step"));
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步：确认写入/ }));
    expect(stepOf(dialog, "confirm")).toHaveAttribute("aria-current", "step");
    const previewTrigger = within(stepOf(dialog, "preview")).getByRole("button");
    previewTrigger.focus();
    fireEvent.click(previewTrigger);
    expect(stepOf(dialog, "preview")).toHaveAttribute("aria-current", "step");
    const currentLabel = stepOf(dialog, "preview").querySelector('[data-slot="step-label"]');
    expect(currentLabel).toHaveAttribute("tabindex", "-1");
    expect(document.activeElement).toBe(currentLabel);
    expect(within(dialog).getByText("hash-1")).toBeInTheDocument();
  });

  it("套用：未选目标时预览按钮禁用；预览变化 409 提示重新预览并退回预览步禁用确认", async () => {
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
    expect(within(dialog).getByRole("button", { name: "预览差异" })).toBeDisabled();

    fireEvent.click(await within(dialog).findByRole("checkbox", { name: /选择 林晓/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: "预览差异" }));
    await waitFor(() => expect(applyCount).toBe(1));
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步：确认写入/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: /确认写入（1）/ }));
    await waitFor(() => expect(applyCount).toBe(2));

    expect(await within(dialog).findByText("授权已变化，需要重新预览")).toBeInTheDocument();
    expect(stepOf(dialog, "preview")).toHaveAttribute("aria-current", "step");
    expect(within(dialog).getByRole("button", { name: /下一步：确认写入/ })).toBeDisabled();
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

  it("套用：在途禁回跳（完成步降级为标签）、禁用页脚与关闭；取消后重开回到选择步并重置", async () => {
    let resolvePreview: (response: Response) => void = () => undefined;
    mockApi({
      apply: (body) => {
        if (body.dryRun === true) {
          return new Promise<Response>((resolve) => {
            resolvePreview = resolve;
          });
        }
        return json({ templateId: "tpl-1", mode: "replace", preview: false, applied: 1, results: [] });
      },
    });
    renderPage();
    await screen.findByText("客户默认");
    await openRowMenu("客户默认");
    fireEvent.click(await screen.findByRole("menuitem", { name: /套用模板/ }));
    let dialog = await screen.findByRole("dialog", { name: /套用模板「客户默认」/ });
    fireEvent.click(await within(dialog).findByRole("checkbox", { name: /选择 林晓/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: "预览差异" }));
    /* 等 dryRun 请求真正发出（在途）：预览按钮禁用（含 Spinner）、取消禁用、对话框不可关闭。 */
    await waitFor(() => expect(fetchMock.mock.calls.some(([u, init]) => String(u).endsWith("/tpl-1/apply") && (init as RequestInit | undefined)?.method === "POST")).toBe(true));
    expect(within(dialog).getByRole("button", { name: /预览差异/ })).toBeDisabled();
    expect(within(dialog).getByRole("button", { name: "取消" })).toBeDisabled();

    resolvePreview(
      json({
        templateId: "tpl-1",
        mode: "replace",
        preview: true,
        applied: 0,
        results: [
          { targetType: "account", targetId: "u1", added: ["chat.basic"], removed: [], unchanged: [], skipped: [], previewHash: "hash-1" },
        ],
      }),
    );
    await waitFor(() => expect(stepOf(dialog, "preview")).toHaveAttribute("aria-current", "step"));

    /* 取消关闭后重新打开：步骤回到选择步、勾选清空、预览结果重置。 */
    fireEvent.click(within(dialog).getByRole("button", { name: /上一步/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: "取消" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: /套用模板「客户默认」/ })).toBeNull());
    await openRowMenu("客户默认");
    fireEvent.click(await screen.findByRole("menuitem", { name: /套用模板/ }));
    dialog = await screen.findByRole("dialog", { name: /套用模板「客户默认」/ });
    expect(stepOf(dialog, "select")).toHaveAttribute("aria-current", "step");
    expect(stepOf(dialog, "preview")).toHaveAttribute("data-status", "upcoming");
    expect(within(dialog).getByRole("checkbox", { name: /选择 林晓/ })).toHaveAttribute("aria-checked", "false");
  });

  it("批量套用：Steps 三步 → dryRun 预览 → confirmed 提交并展示逐项结果；已有完成步回跳", async () => {
    mockApi();
    renderPage();
    await screen.findByText("客户默认");
    fireEvent.click(screen.getByRole("button", { name: "批量套用" }));
    const dialog = await screen.findByRole("dialog", { name: "批量套用权限模板" });
    expect(await within(dialog).findByLabelText("权限模板")).toBeInTheDocument();
    expect(within(dialog).getByRole("navigation", { name: "批量套用权限模板步骤" })).toBeInTheDocument();
    expect(stepOf(dialog, "select")).toHaveAttribute("aria-current", "step");
    /* 未选目标时预览禁用。 */
    expect(within(dialog).getByRole("button", { name: "预览差异" })).toBeDisabled();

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
    expect(stepOf(dialog, "preview")).toHaveAttribute("aria-current", "step");
    expect(await within(dialog).findByText("逐项结果")).toBeInTheDocument();

    fireEvent.click(within(dialog).getByRole("button", { name: /下一步：确认写入/ }));
    expect(stepOf(dialog, "confirm")).toHaveAttribute("aria-current", "step");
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

  it("批量套用：取消后重开重置步骤与勾选", async () => {
    mockApi();
    renderPage();
    await screen.findByText("客户默认");
    fireEvent.click(screen.getByRole("button", { name: "批量套用" }));
    let dialog = await screen.findByRole("dialog", { name: "批量套用权限模板" });
    fireEvent.click(await within(dialog).findByRole("checkbox", { name: /账号 林晓/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: "预览差异" }));
    await waitFor(() => expect(stepOf(dialog, "preview")).toHaveAttribute("aria-current", "step"));
    fireEvent.click(within(dialog).getByRole("button", { name: "关闭" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "批量套用权限模板" })).toBeNull());

    fireEvent.click(screen.getByRole("button", { name: "批量套用" }));
    dialog = await screen.findByRole("dialog", { name: "批量套用权限模板" });
    expect(stepOf(dialog, "select")).toHaveAttribute("aria-current", "step");
    expect(within(dialog).getByRole("checkbox", { name: /账号 林晓/ })).toHaveAttribute("aria-checked", "false");
  });
});

describe("AdminPermissionTemplatesPage 套用流程 · 窄屏触控与可访问性（390）", () => {
  it("390 窄屏：Steps dialog 内嵌、内容区独立滚动、步骤触发器与页脚按钮 44px 触控类", async () => {
    mountMobileViewport();
    mockApi();
    renderPage();
    await screen.findByText("客户默认");
    await openRowMenu("客户默认");
    fireEvent.click(await screen.findByRole("menuitem", { name: /套用模板/ }));
    const dialog = await screen.findByRole("dialog", { name: /套用模板「客户默认」/ });
    const stepsRoot = dialog.querySelector('[data-slot="steps"]') as HTMLElement;
    expect(stepsRoot).toHaveAttribute("data-variant", "dialog");
    expect(stepsRoot.className).toContain("min-h-0");
    const content = dialog.querySelector('[data-slot="steps-content"]') as HTMLElement;
    expect(content.className).toContain("overflow-y-auto");

    const footerButtons = Array.from(
      dialog.querySelectorAll('[data-slot="steps-footer"] button'),
    ) as HTMLButtonElement[];
    expect(footerButtons.length).toBe(2);
    for (const button of footerButtons) {
      expect(button.className).toContain("max-md:h-11");
      expect(button.className).toContain("pointer-coarse:h-11");
    }
    fireEvent.click(await within(dialog).findByRole("checkbox", { name: /选择 林晓/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: "预览差异" }));
    await waitFor(() => expect(stepOf(dialog, "preview")).toHaveAttribute("aria-current", "step"));
    const doneTrigger = within(stepOf(dialog, "select")).getByRole("button");
    expect(doneTrigger.className).toContain("max-md:min-h-11");
    expect(doneTrigger.className).toContain("pointer-coarse:min-h-11");
    /* 对话框内容区在 dialog 内独立滚动（DialogContent 不承担滚动）。 */
    const dialogContent = dialog.matches('[data-slot="dialog-content"]')
      ? dialog
      : (dialog.closest('[data-slot="dialog-content"]') as HTMLElement);
    expect(dialogContent).toHaveAttribute("data-layout", "split");
    expect(dialogContent.className).toContain("flex-col");
    expect(dialogContent.className).toContain("p-0");
    expect(dialogContent.className).toContain("max-h-");
    /* 三段标准：header 带三段内距并固定、steps 位于不滚动的 DialogBody 内、footer 固定无负 margin。 */
    const header = dialogContent.querySelector('[data-slot="dialog-header"]') as HTMLElement;
    expect(header.className).toContain("shrink-0");
    expect(header.className).toContain("px-4");
    expect(header.className).toContain("pt-4");
    expect(header.className).toContain("pb-2");
    const body = dialogContent.querySelector('[data-slot="dialog-body"]') as HTMLElement;
    expect(body).toHaveAttribute("data-scrollable", "false");
    expect(body.className).not.toContain("px-4");
    expect(body.className).not.toContain("py-2");
    const dialogFooter = dialogContent.querySelector('[data-slot="dialog-footer"]') as HTMLElement;
    expect(dialogFooter.className).toContain("shrink-0");
    expect(dialogFooter.className).not.toContain("-mx-4");
    /* 三段自身不滚动（header/body/footer 均无 overflow-y-auto）；滚动发生在步骤内容区。
       步骤内容内部的候选列表（max-h-56 overflow-y-auto）是嵌套内滚，不属三段框架。 */
    for (const el of [header, body, dialogFooter]) {
      expect(String(el.className)).not.toContain("overflow-y-auto");
    }
    expect(content.className).toContain("overflow-y-auto");
    /* 当前步内容区由当前步标题命名。 */
    expect(within(dialog).getByRole("region", { name: "预览差异" })).toBeInTheDocument();
  });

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
