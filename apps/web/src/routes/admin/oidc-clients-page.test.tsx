// FDE2E Hive web —— 管理组 · OIDC 应用页单测（列表/创建一次性 secret/停用/空态/错误态/
// 注册向导 Steps 步骤流，change feat-hive-oidc-clients-steps）
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter, useLocation } from "react-router";

import { toast } from "sonner";

import { OIDCClientsPage } from "@/routes/admin/oidc-clients-page";
import type { OIDCClient } from "@/lib/api";
import { PageChromeProvider } from "@/components/blocks/page-chrome";
import { ChromeFooterProbe, ChromeTitleProbe, mountMobileViewport, resetViewport } from "@/test/list-harness";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

function client(over: Partial<OIDCClient> = {}): OIDCClient {
  return {
    clientId: "echo-web",
    name: "Echo Web",
    kind: "public",
    redirectUris: ["https://echo.example.com/v1/auth/oidc/hive/callback"],
    postLogoutRedirectUris: [],
    scopes: ["openid", "profile", "email"],
    requirePkce: true,
    hasSecret: false,
    disabled: false,
    createdAt: "2026-12-01T08:00:00.000Z",
    updatedAt: "2026-12-01T08:00:00.000Z",
    ...over,
  };
}

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const fetchMock = vi.fn<typeof fetch>();

function LocationProbe() {
  const location = useLocation();
  return <div data-testid="location">{location.pathname + location.search}</div>;
}

function renderPage(route = "/oauth-clients") {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[route]}>
        <PageChromeProvider>
          <ChromeTitleProbe />
          <ChromeFooterProbe />
          <OIDCClientsPage />
          <LocationProbe />
        </PageChromeProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
  resetViewport();
  vi.mocked(toast.success).mockClear();
  vi.mocked(toast.error).mockClear();
});

const CREATE_STEPS = ["identity", "callback"] as const;

/** 注册向导的步骤条状态（Steps 组件 data-slot=step；不依赖视觉类）。 */
function stepOf(dialog: HTMLElement, id: string): HTMLElement {
  const el = dialog.querySelector(`[data-slot="step"][data-step="${id}"]`);
  if (!el) throw new Error(`step ${id} not found`);
  return el as HTMLElement;
}

async function openCreateDialog(name = "注册应用"): Promise<HTMLElement> {
  fireEvent.click(screen.getAllByRole("button", { name })[0]);
  return screen.findByRole("dialog", { name: "注册 OIDC 应用" });
}

function fillIdentity(dialog: HTMLElement, over: { clientId?: string; name?: string } = {}) {
  fireEvent.change(within(dialog).getByLabelText("client_id"), {
    target: { value: over.clientId ?? "new-app" },
  });
  fireEvent.change(within(dialog).getByLabelText("展示名"), {
    target: { value: over.name ?? "New App" },
  });
}

describe("OIDCClientsPage", () => {
  it("列表渲染：名称、client_id、类型与状态", async () => {
    fetchMock.mockResolvedValue(
      json({
        total: 2,
        items: [
          client(),
          client({
            clientId: "internal-admin",
            name: "Internal Admin",
            kind: "confidential",
            disabled: true,
            hasSecret: true,
          }),
        ],
      }),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    expect((await screen.findAllByText("Echo Web")).length).toBeGreaterThan(0);
    expect(screen.getAllByText("echo-web").length).toBeGreaterThan(0);
    expect(screen.getAllByText("Internal Admin").length).toBeGreaterThan(0);
    expect(screen.getAllByText("启用").length).toBeGreaterThan(0);
    expect(screen.getAllByText("已停用").length).toBeGreaterThan(0);
  });

  it("注册 public 应用：POST 载荷正确，secret 一次性呈现", async () => {
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      if (url.endsWith("/api/admin/oauth/clients") && init?.method === "POST") {
        const body = JSON.parse(String(init.body)) as Record<string, unknown>;
        expect(body).toMatchObject({
          clientId: "new-app",
          name: "New App",
          kind: "public",
          redirectUris: ["https://new.example.com/callback"],
          requirePkce: true,
        });
        return Promise.resolve(json({ client: client({ clientId: "new-app", name: "New App" }), secret: "s3cr3t-value" }));
      }
      return Promise.resolve(json({ total: 0, items: [] }));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    expect(await screen.findByText("还没有 OIDC 应用")).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole("button", { name: "注册应用" })[0]);

    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("client_id"), { target: { value: "new-app" } });
    fireEvent.change(within(dialog).getByLabelText("展示名"), { target: { value: "New App" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "下一步" }));
    fireEvent.change(within(dialog).getByLabelText("回调地址"), {
      target: { value: "https://new.example.com/callback" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: "注册应用" }));

    expect(await screen.findByDisplayValue("s3cr3t-value")).toBeInTheDocument();
    expect(screen.getByText(/关闭后无法再次查看/)).toBeInTheDocument();
  });

  it("停用应用：详情 → 二次确认 → POST /disable", async () => {
    fetchMock.mockImplementation((input) => {
      const url = String(input);
      if (url.includes("/disable")) return Promise.resolve(json({ ok: true }));
      return Promise.resolve(json({ total: 1, items: [client()] }));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    const trigger = await screen.findByRole("button", { name: "Echo Web 的更多操作" });
    fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false });
    fireEvent.click(trigger);
    fireEvent.click(await screen.findByRole("menuitem", { name: "查看详情" }));
    const detail = await screen.findByRole("dialog");
    fireEvent.click(within(detail).getByRole("button", { name: "停用应用" }));

    const confirm = await screen.findByRole("alertdialog");
    fireEvent.click(within(confirm).getByRole("button", { name: "停用应用" }));

    await waitFor(() => {
      const call = fetchMock.mock.calls.find(([input]) =>
        String(input).includes("/api/admin/oauth/clients/echo-web/disable"),
      );
      expect(call).toBeTruthy();
      expect(call?.[1]?.method).toBe("POST");
    });
  });

  it("启用已停用应用：详情 → PATCH disabled=false", async () => {
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      if (url.includes("/api/admin/oauth/clients/echo-web") && init?.method === "PATCH") {
        return Promise.resolve(json({ client: client({ disabled: false }) }));
      }
      return Promise.resolve(json({ total: 1, items: [client({ disabled: true })] }));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    const trigger = await screen.findByRole("button", { name: "Echo Web 的更多操作" });
    fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false });
    fireEvent.click(trigger);
    fireEvent.click(await screen.findByRole("menuitem", { name: "启用应用" }));

    await waitFor(() => {
      const call = fetchMock.mock.calls.find(([input]) =>
        String(input).includes("/api/admin/oauth/clients/echo-web"),
      );
      expect(call).toBeTruthy();
      expect(call?.[1]?.method).toBe("PATCH");
      expect(JSON.parse(String(call?.[1]?.body))).toEqual({ disabled: false });
    });
  });

  it("空态：没有应用时给出注册入口", async () => {
    fetchMock.mockResolvedValue(json({ total: 0, items: [] }));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    expect(await screen.findByText("还没有 OIDC 应用")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "注册应用" }).length).toBeGreaterThan(0);
  });

  it("错误态：加载失败可重试；错误态不渲染分页页脚", async () => {
    fetchMock.mockResolvedValue(json({ error: "boom" }, 500));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    expect(await screen.findByText("加载失败")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重试" })).toBeInTheDocument();
    expect(document.querySelector('[data-slot="app-footer"]')).toBeNull();
    expect(document.querySelector('[data-slot="pagination-footer"]')).toBeNull();
  });

  it("标准分页页脚：分页为 PaginationFooter（进壳层 app-footer，范围 + Select + 真实页码链接），无内联分页", async () => {
    const items = Array.from({ length: 25 }, (_, index) =>
      client({ clientId: `app-${index + 1}`, name: `App ${index + 1}` }),
    );
    fetchMock.mockResolvedValue(json({ total: items.length, items }));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    expect((await screen.findAllByText("App 1")).length).toBeGreaterThan(0);
    /* 失败条件：若仍把手写/DataPagination 内联在列表容器内或漏挂壳层页脚 → app-footer/pagination-footer 不存在。 */
    const footer = document.querySelector<HTMLElement>('[data-slot="app-footer"]');
    expect(footer).not.toBeNull();
    const pagination = footer?.querySelector<HTMLElement>('[data-slot="pagination-footer"]');
    expect(pagination).not.toBeNull();
    expect(document.querySelector('[data-slot="list-page-footer"]')).toBeNull();
    expect(within(pagination!).getByText("第 1–20 条，共 25 条")).toBeInTheDocument();
    expect(within(pagination!).getByLabelText("每页条数")).toBeInTheDocument();
    expect(within(pagination!).getByLabelText("第 2 页")).toHaveAttribute(
      "href",
      "/oauth-clients?page=2",
    );
    fireEvent.click(within(pagination!).getByRole("button", { name: "下一页" }));
    await waitFor(() =>
      expect(screen.getByTestId("location")).toHaveTextContent("page=2"),
    );
    /* 客户端切片：第 2 页显示 App 21–25，不再显示 App 1。 */
    expect((await screen.findAllByText("App 21")).length).toBeGreaterThan(0);
    expect(screen.queryByText("App 1")).toBeNull();
  });

  it("URL 直达：?page=2&pageSize=10 首屏显示第 2 页切片与范围；筛选变化清 page 回第 1 页", async () => {
    const items = Array.from({ length: 25 }, (_, index) =>
      client({ clientId: `app-${index + 1}`, name: `App ${index + 1}` }),
    );
    fetchMock.mockResolvedValue(json({ total: items.length, items }));
    vi.stubGlobal("fetch", fetchMock);
    renderPage("/oauth-clients?page=2&pageSize=10");

    expect((await screen.findAllByText("App 11")).length).toBeGreaterThan(0);
    expect(screen.queryByText("App 1")).toBeNull();
    const pagination = document.querySelector<HTMLElement>(
      '[data-slot="app-footer"] [data-slot="pagination-footer"]',
    );
    expect(pagination).not.toBeNull();
    expect(within(pagination!).getByText("第 11–20 条，共 25 条")).toBeInTheDocument();
    /* 直开保留 page=2（筛选 effect 首次不重置）。 */
    expect(screen.getByTestId("location")).toHaveTextContent("page=2");

    fireEvent.change(screen.getByLabelText("搜索应用"), { target: { value: "App 1" } });
    await waitFor(() => expect(screen.getByTestId("location")).not.toHaveTextContent("page=2"));
    expect((await screen.findAllByText("App 15")).length).toBeGreaterThan(0);
  });
});

describe("OIDCClientsPage · 注册向导 Steps 步骤流", () => {
  function emptyList() {
    return json({ total: 0, items: [] });
  }

  it("Steps 语义：2 步 ol/li、aria-current=step、标题固定「注册 OIDC 应用」、无手写「· 1/2」/「第一步」文案", async () => {
    fetchMock.mockResolvedValue(emptyList());
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    const dialog = await openCreateDialog();

    const nav = within(dialog).getByRole("navigation", { name: "注册 OIDC 应用步骤" });
    const list = within(nav).getByRole("list");
    expect(list.tagName).toBe("OL");
    expect(within(list).getAllByRole("listitem")).toHaveLength(2);
    const steps = Array.from(dialog.querySelectorAll<HTMLElement>('[data-slot="step"]'));
    expect(steps.map((step) => step.getAttribute("data-step"))).toEqual([...CREATE_STEPS]);
    expect(steps.map((step) => step.getAttribute("data-status"))).toEqual(["current", "upcoming"]);
    expect(steps[0]).toHaveAttribute("aria-current", "step");
    expect(within(steps[0]).getByText("填写应用标识")).toBeInTheDocument();
    expect(within(steps[1]).getByText("配置回调与权限")).toBeInTheDocument();

    /* 手写「注册 OIDC 应用 · 1/2」与「第一步：……」说明文案已移除（删除测试）。 */
    expect(within(dialog).getByRole("heading", { name: "注册 OIDC 应用" })).toBeInTheDocument();
    expect(within(dialog).queryByText(/·\s*1\s*\/\s*2/)).toBeNull();
    expect(within(dialog).queryByText(/第\s*1\s*步|第一步/)).toBeNull();
    expect(within(dialog).queryByRole("progressbar")).toBeNull();
    /* 当前步内容区由当前步标题命名（role=region + aria-labelledby）。 */
    expect(within(dialog).getByRole("region", { name: "填写应用标识" })).toHaveTextContent(
      "client_id",
    );
    /* 步骤条是 Steps 的 dialog 内嵌形态（data-variant=dialog）。 */
    const stepsRoot = dialog.querySelector('[data-slot="steps"]') as HTMLElement;
    expect(stepsRoot).toHaveAttribute("data-variant", "dialog");
  });

  it("前进/后退与已完成步回跳：草稿保留、步骤状态随动、焦点落到当前步标签", async () => {
    fetchMock.mockResolvedValue(emptyList());
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    const dialog = await openCreateDialog();
    fillIdentity(dialog, { clientId: "echo-web", name: "Echo Web" });
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));

    expect(stepOf(dialog, "identity")).toHaveAttribute("data-status", "done");
    expect(stepOf(dialog, "callback")).toHaveAttribute("aria-current", "step");
    expect(within(dialog).getByRole("region", { name: "配置回调与权限" })).toBeInTheDocument();
    fireEvent.change(within(dialog).getByLabelText("回调地址"), {
      target: { value: "https://echo.example.com/callback" },
    });

    /* 上一步回退：步骤 1 草稿保留。 */
    fireEvent.click(within(dialog).getByRole("button", { name: /上一步/ }));
    expect(stepOf(dialog, "identity")).toHaveAttribute("aria-current", "step");
    expect(within(dialog).getByLabelText("client_id")).toHaveValue("echo-web");
    expect(within(dialog).getByLabelText("展示名")).toHaveValue("Echo Web");

    /* 前进回步骤 2：回调草稿保留。 */
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));
    expect(within(dialog).getByLabelText("回调地址")).toHaveValue("https://echo.example.com/callback");

    /* 已完成步（步骤 1 是原生的回跳按钮）：点击直接回到步骤 1，草稿不丢、焦点落到当前步标签。 */
    const identityTrigger = within(stepOf(dialog, "identity")).getByRole("button");
    expect(identityTrigger).toHaveAttribute("data-slot", "button");
    fireEvent.click(identityTrigger);
    expect(stepOf(dialog, "identity")).toHaveAttribute("aria-current", "step");
    expect(stepOf(dialog, "callback")).toHaveAttribute("data-status", "upcoming");
    expect(within(stepOf(dialog, "callback")).queryByRole("button")).toBeNull();
    const currentLabel = stepOf(dialog, "identity").querySelector('[data-slot="step-label"]');
    expect(currentLabel).toHaveAttribute("tabindex", "-1");
    expect(document.activeElement).toBe(currentLabel);
    expect(within(dialog).getByLabelText("client_id")).toHaveValue("echo-web");
  });

  it("步骤 1 校验拦截：非法 client_id 与空展示名均驻留步骤 1、就地报错、不发 POST", async () => {
    fetchMock.mockResolvedValue(emptyList());
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    const dialog = await openCreateDialog();
    fireEvent.change(within(dialog).getByLabelText("client_id"), { target: { value: "Bad_Id!" } });
    fireEvent.change(within(dialog).getByLabelText("展示名"), { target: { value: "Echo Web" } });
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));

    expect(stepOf(dialog, "identity")).toHaveAttribute("aria-current", "step");
    const alert = within(dialog).getByRole("alert");
    expect(alert).toHaveTextContent("无法注册");
    expect(alert).toHaveTextContent("client_id 只能使用小写字母、数字、点、下划线或短横线（2–64 位）。");
    expect(within(dialog).queryByLabelText("回调地址")).toBeNull();

    /* 改为合法 client_id 但展示名为空 → 依然驻留步骤 1。 */
    fireEvent.change(within(dialog).getByLabelText("client_id"), { target: { value: "echo-web" } });
    fireEvent.change(within(dialog).getByLabelText("展示名"), { target: { value: "   " } });
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));
    expect(stepOf(dialog, "identity")).toHaveAttribute("aria-current", "step");
    expect(within(dialog).getByRole("alert")).toHaveTextContent("请填写展示名。");

    /* 补齐后前进 → 错误清空，进入步骤 2。 */
    fillIdentity(dialog, { clientId: "echo-web", name: "Echo Web" });
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));
    expect(stepOf(dialog, "callback")).toHaveAttribute("aria-current", "step");
    expect(within(dialog).queryByRole("alert")).toBeNull();
    expect(fetchMock.mock.calls.some(([, init]) => init?.method === "POST")).toBe(false);
  });

  it("步骤 2 校验拦截：回调地址为空点「注册应用」→ 不提交、驻留步骤 2、就地报错", async () => {
    fetchMock.mockResolvedValue(emptyList());
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    const dialog = await openCreateDialog();
    fillIdentity(dialog);
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: /注册应用/ }));

    expect(stepOf(dialog, "callback")).toHaveAttribute("aria-current", "step");
    expect(within(dialog).getByRole("alert")).toHaveTextContent("无法注册");
    expect(within(dialog).getByRole("alert")).toHaveTextContent("至少填写一条回调地址。");
    expect(fetchMock.mock.calls.some(([, init]) => init?.method === "POST")).toBe(false);

    /* 回跳步骤 1 时清空错误（草稿保留）。 */
    fireEvent.click(within(stepOf(dialog, "identity")).getByRole("button"));
    expect(within(dialog).queryByRole("alert")).toBeNull();
    expect(within(dialog).getByLabelText("client_id")).toHaveValue("new-app");
  });

  it("提交 payload：confidential 分支（显式关闭 PKCE）、登出/后台登出/scopes 字段齐备，secret 一次性展示", async () => {
    let posted: Record<string, unknown> | null = null;
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      if (url.endsWith("/api/admin/oauth/clients") && init?.method === "POST") {
        posted = JSON.parse(String(init.body)) as Record<string, unknown>;
        return Promise.resolve(
          json({
            client: client({
              clientId: "internal-admin",
              name: "Internal Admin",
              kind: "confidential",
              hasSecret: true,
              requirePkce: false,
              redirectUris: ["https://a.example.com/callback", "https://b.example.com/callback"],
            }),
            secret: "conf-secret-once",
          }),
        );
      }
      return Promise.resolve(emptyList());
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    const dialog = await openCreateDialog();
    fillIdentity(dialog, { clientId: "internal-admin", name: "Internal Admin" });
    /* 类型切 confidential：Base UI Select pointerDown + click 打开，pointer 事件选中。 */
    const kindTrigger = within(dialog).getByRole("combobox", { name: "应用类型" });
    fireEvent.pointerDown(kindTrigger, { button: 0, ctrlKey: false });
    fireEvent.click(kindTrigger);
    const option = await screen.findByRole("option", { name: /confidential/ });
    fireEvent.pointerDown(option, { button: 0, ctrlKey: false });
    fireEvent.pointerUp(option, { button: 0, ctrlKey: false });
    fireEvent.click(option);
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));

    fireEvent.change(within(dialog).getByLabelText("回调地址"), {
      target: { value: "https://a.example.com/callback\nhttps://b.example.com/callback\n" },
    });
    fireEvent.change(within(dialog).getByLabelText("登出回调（可选）"), {
      target: { value: "https://a.example.com/logout" },
    });
    fireEvent.change(within(dialog).getByLabelText("后台登出通知（可选）"), {
      target: { value: "https://a.example.com/backchannel" },
    });
    fireEvent.click(within(dialog).getByRole("checkbox", { name: "offline_access" }));
    const pkce = within(dialog).getByRole("switch", { name: /强制 PKCE/ });
    expect(pkce).toHaveAttribute("aria-checked", "true");
    fireEvent.click(pkce);
    expect(within(dialog).getByRole("switch", { name: /强制 PKCE/ })).toHaveAttribute(
      "aria-checked",
      "false",
    );
    fireEvent.click(within(dialog).getByRole("button", { name: /注册应用/ }));

    await waitFor(() => expect(posted).not.toBeNull());
    expect(posted).toEqual({
      clientId: "internal-admin",
      name: "Internal Admin",
      kind: "confidential",
      redirectUris: ["https://a.example.com/callback", "https://b.example.com/callback"],
      postLogoutRedirectUris: ["https://a.example.com/logout"],
      backchannelLogoutUri: "https://a.example.com/backchannel",
      scopes: ["openid", "profile", "email", "offline_access"],
      requirePkce: false,
    });

    /* secret 只在一次性对话框出现；注册对话框关闭。 */
    const secretDialog = await screen.findByRole("dialog", { name: "应用 secret 已生成" });
    expect(within(secretDialog).getByDisplayValue("conf-secret-once")).toBeInTheDocument();
    expect(screen.queryByRole("dialog", { name: "注册 OIDC 应用" })).toBeNull();
    expect(screen.getByText(/关闭后无法再次查看/)).toBeInTheDocument();
  });

  it("提交在途：步骤条不可回跳（完成步降级为标签）、上一步与注册应用禁用；完成后一次性 secret 出现", async () => {
    let resolveCreate: (response: Response) => void = () => undefined;
    let postBody: Record<string, unknown> | null = null;
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      if (url.endsWith("/api/admin/oauth/clients") && init?.method === "POST") {
        postBody = JSON.parse(String(init.body)) as Record<string, unknown>;
        return new Promise<Response>((resolve) => {
          resolveCreate = resolve;
        });
      }
      return Promise.resolve(emptyList());
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    const dialog = await openCreateDialog();
    fillIdentity(dialog);
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));
    fireEvent.change(within(dialog).getByLabelText("回调地址"), {
      target: { value: "https://new.example.com/callback" },
    });
    fireEvent.click(within(dialog).getByRole("button", { name: /注册应用/ }));

    await waitFor(() => expect(postBody).not.toBeNull());
    /* 在途：注册按钮禁用（含 Spinner），上一步禁用，已完成步触发器降级为标签（点不动）。 */
    expect(within(dialog).getByRole("button", { name: /注册应用/ })).toBeDisabled();
    expect(within(dialog).getByRole("button", { name: /上一步/ })).toBeDisabled();
    expect(within(stepOf(dialog, "identity")).queryByRole("button")).toBeNull();
    expect(stepOf(dialog, "identity").querySelector('[data-slot="step-label"]')).not.toBeNull();
    fireEvent.click(stepOf(dialog, "identity"));
    expect(stepOf(dialog, "callback")).toHaveAttribute("aria-current", "step");
    expect(postBody).toMatchObject({ clientId: "new-app", kind: "public", requirePkce: true });

    resolveCreate(
      json({
        client: client({ clientId: "new-app", name: "New App", kind: "public", hasSecret: false }),
        secret: null,
      }),
    );
    await waitFor(() => expect(toast.success).toHaveBeenCalledWith("已注册 New App"));
    await waitFor(() =>
      expect(screen.queryByRole("dialog", { name: "注册 OIDC 应用" })).toBeNull(),
    );
    expect(screen.queryByRole("dialog", { name: "应用 secret 已生成" })).toBeNull();
  });

  it("390 窄屏：步骤条 dialog 内嵌形态、内容区独立滚动、步骤触发器与页脚按钮 44px 触控类齐备", async () => {
    mountMobileViewport();
    fetchMock.mockResolvedValue(emptyList());
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    const dialog = await openCreateDialog();
    const stepsRoot = dialog.querySelector('[data-slot="steps"]') as HTMLElement;
    expect(stepsRoot).toHaveAttribute("data-variant", "dialog");
    expect(stepsRoot.className).toContain("min-h-0");
    expect(stepsRoot.className).toContain("flex-1");
    const content = dialog.querySelector('[data-slot="steps-content"]') as HTMLElement;
    expect(content.className).toContain("overflow-y-auto");
    expect(content.className).toContain("min-h-0");
    expect(content.className).toContain("flex-1");

    /* 步骤 1 的「下一步」页脚按钮 44px。 */
    const step1Buttons = Array.from(
      dialog.querySelectorAll('[data-slot="steps-footer"] button'),
    ) as HTMLButtonElement[];
    expect(step1Buttons.length).toBe(2);
    for (const button of step1Buttons) {
      expect(button.className).toContain("max-md:h-11");
      expect(button.className).toContain("pointer-coarse:h-11");
    }

    fillIdentity(dialog);
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));
    /* 已完成步触发器是 Button 且窄屏 44px；步骤 2 页脚两个按钮 44px。 */
    const stepTrigger = within(stepOf(dialog, "identity")).getByRole("button");
    expect(stepTrigger.className).toContain("max-md:min-h-11");
    expect(stepTrigger.className).toContain("pointer-coarse:min-h-11");
    const step2Buttons = Array.from(
      dialog.querySelectorAll('[data-slot="steps-footer"] button'),
    ) as HTMLButtonElement[];
    expect(step2Buttons.length).toBe(2);
    for (const button of step2Buttons) {
      expect(button.className).toContain("max-md:h-11");
      expect(button.className).toContain("pointer-coarse:h-11");
    }
    /* 注册对话框内容区在 dialog 内独立滚动（DialogContent 不承担滚动）。 */
    const dialogContent = dialog.matches('[data-slot="dialog-content"]')
      ? dialog
      : (dialog.closest('[data-slot="dialog-content"]') as HTMLElement);
    expect(dialogContent).toHaveAttribute("data-layout", "split");
    expect(dialogContent.className).toContain("flex-col");
    expect(dialogContent.className).toContain("p-0");
    expect(dialogContent.className).toContain("max-h-");
    /* 三段标准：header 固定并带三段内距（px-4 pt-4 pb-2），步骤条在 DialogBody 内（不滚动，
       由 steps-content 自身滚动）；DialogFooter 抵消官方负 margin、固定底部。 */
    const header = dialogContent.querySelector('[data-slot="dialog-header"]') as HTMLElement;
    expect(header.className).toContain("shrink-0");
    expect(header.className).toContain("px-4");
    expect(header.className).toContain("pt-4");
    expect(header.className).toContain("pb-2");
    const body = dialogContent.querySelector('[data-slot="dialog-body"]') as HTMLElement;
    expect(body).toHaveAttribute("data-scrollable", "false");
    expect(body.className).not.toContain("overflow-y-auto");
    expect(body.className).not.toContain("px-4");
    expect(body.className).not.toContain("py-2");
    const dialogFooter = dialogContent.querySelector('[data-slot="dialog-footer"]') as HTMLElement;
    expect(dialogFooter.className).toContain("shrink-0");
    expect(dialogFooter.className).not.toContain("-mx-4");
    expect(dialogFooter.className).not.toContain("-mb-4");
    /* 唯一滚动区仍是步骤内容区：dialog-content 内只有 steps-content 带 overflow-y-auto。 */
    const scrollables = Array.from(dialogContent.querySelectorAll("*")).filter(
      (el) => (el.className && typeof el.className === "string") ? el.className.includes("overflow-y-auto") : false,
    );
    expect(scrollables.length).toBeGreaterThan(0);
    expect(scrollables.every((el) => el.getAttribute("data-slot") === "steps-content")).toBe(true);
  });

  it("步骤 1「取消」关闭对话框并重置向导；重新打开从步骤 1 开始且无残留错误", async () => {
    fetchMock.mockResolvedValue(emptyList());
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    let dialog = await openCreateDialog();
    fireEvent.change(within(dialog).getByLabelText("client_id"), { target: { value: "Bad_Id!" } });
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));
    expect(within(dialog).getByRole("alert")).toBeInTheDocument();

    fireEvent.click(within(dialog).getByRole("button", { name: "取消" }));
    await waitFor(() =>
      expect(screen.queryByRole("dialog", { name: "注册 OIDC 应用" })).toBeNull(),
    );

    dialog = await openCreateDialog();
    expect(stepOf(dialog, "identity")).toHaveAttribute("aria-current", "step");
    expect(within(dialog).getByLabelText("client_id")).toHaveValue("");
    expect(within(dialog).queryByRole("alert")).toBeNull();
  });

  it("步骤 2 用右上角关闭按钮关闭后重新打开：回到步骤 1 且表单与错误已重置", async () => {
    fetchMock.mockResolvedValue(emptyList());
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    let dialog = await openCreateDialog();
    fillIdentity(dialog, { clientId: "step2-app", name: "Step2 App" });
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步/ }));
    expect(stepOf(dialog, "callback")).toHaveAttribute("aria-current", "step");

    /* 步骤 2 通过右上角关闭（X）退出：向导关闭。 */
    fireEvent.click(within(dialog).getByRole("button", { name: "关闭" }));
    await waitFor(() =>
      expect(screen.queryByRole("dialog", { name: "注册 OIDC 应用" })).toBeNull(),
    );

    /* 重新打开：回到步骤 1（而非停在上次步骤 2），字段与错误清空。 */
    dialog = await openCreateDialog();
    expect(stepOf(dialog, "identity")).toHaveAttribute("aria-current", "step");
    expect(stepOf(dialog, "callback")).toHaveAttribute("data-status", "upcoming");
    expect(within(dialog).getByLabelText("client_id")).toHaveValue("");
    expect(within(dialog).getByLabelText("展示名")).toHaveValue("");
    expect(within(dialog).queryByRole("alert")).toBeNull();
  });
});
