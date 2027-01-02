// FDE2E Hive web —— 管理组 · 账户管理页单测（列表渲染/确认流/一次性明文/错误可重试）
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter, useLocation } from "react-router";

import { AdminAccountsPage } from "@/routes/admin/accounts-page";
import type { AdminAccount, AccountsPage } from "@/lib/api";
import { PageChromeProvider } from "@/components/blocks/page-chrome";
import { ChromeFooterProbe, ChromeTitleProbe } from "@/test/list-harness";

function account(over: Partial<AdminAccount>): AdminAccount {
  return {
    id: over.id ?? "u1",
    username: over.username ?? "alice",
    displayName: over.displayName ?? "Alice",
    email: over.email ?? "alice@users.hive.internal",
    role: over.role ?? null,
    banned: over.banned ?? false,
    parentAccountId: null,
    realm: over.realm ?? "internal",
    actorKind: over.actorKind ?? "human",
    createdVia: over.createdVia ?? "internal",
    mustChangePassword: false,
    initialPasswordExpiresAt: null,
    createdAt: over.createdAt ?? "2026-11-01T08:00:00.000Z",
    banReason: null,
    banExpires: null,
    capabilities: over.capabilities ?? [],
    ...over,
  };
}

const PAGE: AccountsPage = {
  total: 6,
  page: 1,
  pageSize: 20,
  items: [
    account({
      id: "u1",
      username: "alice",
      displayName: "Alice",
      capabilities: [{ capability: "chat.basic", source: "manual", expiresAt: null }],
    }),
    account({ id: "u2", username: "bob", displayName: "Bob", banned: true }),
    account({ id: "u3", username: "carol", displayName: "Carol", role: "admin" }),
    account({ id: "u4", username: "dave", displayName: "Dave", mustChangePassword: true }),
    account({ id: "u5", username: "agent1", displayName: "Agent One", actorKind: "agent" }),
    account({ id: "u6", username: "ext1", displayName: "Ext One", realm: "external" }),
  ],
};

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

function renderPage(route = "/users") {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[route]}>
        <PageChromeProvider>
          <ChromeTitleProbe />
          <ChromeFooterProbe />
          <AdminAccountsPage />
          <LocationProbe />
        </PageChromeProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

function calledUrls(): string[] {
  return fetchMock.mock.calls.map((call) => String(call[0]));
}

async function openRowMenu(index = 0) {
  const triggers = await screen.findAllByRole("button", { name: /更多操作/ });
  fireEvent.pointerDown(triggers[index], { button: 0, ctrlKey: false });
  fireEvent.click(triggers[index]);
}

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
});

describe("AdminAccountsPage", () => {
  it("列表渲染并携带服务端分页参数", async () => {
    fetchMock.mockResolvedValue(json(PAGE));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    expect(await screen.findByText("alice")).toBeInTheDocument();
    expect(screen.getByText("bob")).toBeInTheDocument();
    // 状态徽章走语义色调：正常 success / 已禁用 danger / 待改初始密码 warning。
    expect(screen.getByText("已禁用")).toHaveAttribute("data-tone", "danger");
    for (const badge of screen.getAllByText("正常")) {
      expect(badge).toHaveAttribute("data-tone", "success");
    }
    expect(screen.getByText("待改初始密码")).toHaveAttribute("data-tone", "warning");
    // 角色：管理员 info、普通 neutral（不是状态色）。
    expect(screen.getByText("管理员")).toHaveAttribute("data-tone", "info");
    for (const badge of screen.getAllByText("普通用户")) {
      expect(badge).toHaveAttribute("data-tone", "neutral");
    }
    // 能力数不是状态：中性文本，不带语义徽章。
    expect(screen.getByText("1 项")).not.toHaveAttribute("data-tone");
    const url = calledUrls().find((value) => value.startsWith("/api/admin/accounts?"));
    expect(url).toContain("page=1");
    expect(url).toContain("pageSize=20");
  });

  it("禁用账户：原因必填（拒空/纯空白）→ 携带原因 POST /ban", async () => {
    fetchMock.mockImplementation((input) => {
      const url = String(input);
      if (url.includes("/ban")) return Promise.resolve(json({ ok: true }));
      return Promise.resolve(json(PAGE));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    await openRowMenu(0);
    fireEvent.click(await screen.findByRole("menuitem", { name: "禁用员工" }));

    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText("禁用员工？")).toBeInTheDocument();
    expect(within(dialog).getByText(/吊销/)).toBeInTheDocument();

    const confirm = within(dialog).getByRole("button", { name: "禁用员工" }) as HTMLButtonElement;
    // 原因为空 → 不可提交
    expect(confirm.disabled).toBe(true);

    const reason = within(dialog).getByRole("textbox");
    // 纯空白 → 仍不可提交（trim 非空校验）
    fireEvent.change(reason, { target: { value: "   " } });
    expect(confirm.disabled).toBe(true);

    fireEvent.change(reason, { target: { value: "违反使用条款" } });
    await waitFor(() => expect(confirm.disabled).toBe(false));

    fireEvent.click(confirm);

    await waitFor(() => {
      const banCall = fetchMock.mock.calls.find((call) =>
        String(call[0]).includes("/api/admin/accounts/u1/ban"),
      );
      if (!banCall) throw new Error("未发出 /ban 请求");
      const body = JSON.parse(String((banCall[1] as RequestInit).body));
      expect(body).toEqual({ reason: "违反使用条款" });
    });
  });

  it("解禁账户：点击不直接发请求，确认后才发 POST /unban", async () => {
    fetchMock.mockImplementation((input) => {
      const url = String(input);
      if (url.includes("/unban")) return Promise.resolve(json({ ok: true }));
      return Promise.resolve(json(PAGE));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    await openRowMenu(1);
    fireEvent.click(await screen.findByRole("menuitem", { name: "解禁员工" }));

    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText("解禁员工？")).toBeInTheDocument();
    expect(within(dialog).getByText(/恢复/)).toBeInTheDocument();
    /* 确认前不得发出请求（与同组禁用/重置一致）。 */
    expect(calledUrls().some((url) => url.includes("/unban"))).toBe(false);

    /* 取消同样不发出请求。 */
    fireEvent.click(within(dialog).getByRole("button", { name: "取消" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    expect(calledUrls().some((url) => url.includes("/unban"))).toBe(false);

    /* 再次打开并确认 → 才发请求。 */
    await openRowMenu(1);
    fireEvent.click(await screen.findByRole("menuitem", { name: "解禁员工" }));
    const confirmDialog = await screen.findByRole("alertdialog");
    fireEvent.click(within(confirmDialog).getByRole("button", { name: "解禁员工" }));

    await waitFor(() => {
      const unbanCall = fetchMock.mock.calls.find((call) =>
        String(call[0]).includes("/api/admin/accounts/u2/unban"),
      );
      if (!unbanCall) throw new Error("未发出 /unban 请求");
      expect((unbanCall[1] as RequestInit).method).toBe("POST");
    });
  });

  it("重置密码：type-to-confirm 用户名方可确认 → 一次性明文（仅显示一次）", async () => {
    const oneTime = "init-9f2a";
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      if (url.includes("/reset-initial-password")) {
        expect((init as RequestInit).method).toBe("POST");
        return Promise.resolve(json({ initialPassword: oneTime, mustChangePassword: true }));
      }
      return Promise.resolve(json(PAGE));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    await openRowMenu(0);
    fireEvent.click(await screen.findByRole("menuitem", { name: "重置密码" }));

    const dialog = await screen.findByRole("alertdialog");
    const confirm = within(dialog).getByRole("button", { name: "重置密码" }) as HTMLButtonElement;
    expect(confirm.disabled).toBe(true);

    const input = within(dialog).getByRole("textbox");
    fireEvent.change(input, { target: { value: "alice" } });
    await waitFor(() => expect(confirm.disabled).toBe(false));

    fireEvent.click(confirm);

    // 结果一次性明文对话框
    expect(await screen.findByText("新的初始密码")).toBeInTheDocument();
    expect(screen.getByText("仅显示一次")).toBeInTheDocument();
    expect(screen.getByDisplayValue(oneTime)).toBeInTheDocument();
    /* 共享一次性凭据件（OneTimeSecretDialog）：字段复制入口统一。 */
    expect(screen.getByRole("button", { name: "复制初始密码" })).toBeInTheDocument();
  });

  it("创建账户：成功后一次性出示用户名与初始密码（仅显示一次）", async () => {
    const oneTime = "init-7c3d";
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      if (url === "/api/admin/accounts" && (init as RequestInit | undefined)?.method === "POST") {
        return Promise.resolve(
          json({
            account: account({ id: "u9", username: "erin", displayName: "Erin" }),
            initialPassword: oneTime,
            generated: true,
          }),
        );
      }
      return Promise.resolve(json(PAGE));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    fireEvent.click(await screen.findByRole("button", { name: "创建员工" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("用户名"), { target: { value: "erin" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "创建员工" }));

    expect(await screen.findByText("员工已创建")).toBeInTheDocument();
    expect(screen.getByText("仅显示一次")).toBeInTheDocument();
    expect(screen.getByDisplayValue("erin")).toBeInTheDocument();
    expect(screen.getByDisplayValue(oneTime)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "复制初始密码" })).toBeInTheDocument();
  });

  it("服务端状态筛选：选「已禁用」请求 status=banned 并展示结果", async () => {
    fetchMock.mockImplementation((input) => {
      const url = String(input);
      if (url.startsWith("/api/admin/accounts?")) {
        if (url.includes("status=banned")) {
          return Promise.resolve(json({ ...PAGE, total: 1, items: [PAGE.items[1]] }));
        }
        return Promise.resolve(json(PAGE));
      }
      return Promise.resolve(json(PAGE));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    await screen.findByText("alice");
    const trigger = screen.getByLabelText("按状态筛选");
    fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false });
    fireEvent.click(trigger);
    const option = await screen.findByRole("option", { name: "已禁用" });
    fireEvent.pointerDown(option, { button: 0, ctrlKey: false });
    fireEvent.pointerUp(option, { button: 0, ctrlKey: false });
    fireEvent.click(option);

    await waitFor(() => expect(calledUrls().some((url) => url.includes("status=banned"))).toBe(true));
    await waitFor(() => expect(screen.queryByText("alice")).not.toBeInTheDocument());
    expect(screen.getByText("bob")).toBeInTheDocument();
  });

  it("服务端主体类型筛选：选「AI 员工」请求 actorKind=agent", async () => {
    fetchMock.mockImplementation((input) => {
      const url = String(input);
      if (url.startsWith("/api/admin/accounts?")) {
        if (url.includes("actorKind=agent")) {
          return Promise.resolve(
            json({ ...PAGE, total: 1, items: [account({ id: "u5", username: "agent1", displayName: "Agent One", actorKind: "agent" })] }),
          );
        }
        return Promise.resolve(json(PAGE));
      }
      return Promise.resolve(json(PAGE));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    await screen.findByText("alice");
    const trigger = screen.getByLabelText("按主体类型筛选");
    fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false });
    fireEvent.click(trigger);
    const option = await screen.findByRole("option", { name: "AI 员工" });
    fireEvent.pointerDown(option, { button: 0, ctrlKey: false });
    fireEvent.pointerUp(option, { button: 0, ctrlKey: false });
    fireEvent.click(option);

    await waitFor(() => expect(calledUrls().some((url) => url.includes("actorKind=agent"))).toBe(true));
    await waitFor(() => expect(screen.queryByText("alice")).not.toBeInTheDocument());
    expect(screen.getByText("agent1")).toBeInTheDocument();
  });

  it("创建 AI 员工：提交 actorKind=agent、realm=internal，且不发送联系方式字段", async () => {
    const oneTime = "init-agent1";
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      if (url === "/api/admin/accounts" && (init as RequestInit | undefined)?.method === "POST") {
        return Promise.resolve(
          json({
            account: account({ id: "u-agent", username: "echo", displayName: "Echo", actorKind: "agent", realm: "internal" }),
            initialPassword: oneTime,
            generated: true,
          }),
        );
      }
      return Promise.resolve(json(PAGE));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    fireEvent.click(await screen.findByRole("button", { name: "创建员工" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("用户名"), { target: { value: "echo" } });
    // 主体类型 → AI 员工
    const kindTrigger = within(dialog).getByLabelText("选择主体类型");
    fireEvent.pointerDown(kindTrigger, { button: 0, ctrlKey: false });
    fireEvent.click(kindTrigger);
    const agentOption = await screen.findByRole("option", { name: "AI 员工" });
    fireEvent.pointerDown(agentOption, { button: 0, ctrlKey: false });
    fireEvent.pointerUp(agentOption, { button: 0, ctrlKey: false });
    fireEvent.click(agentOption);
    // 联系方式输入隐藏
    expect(within(dialog).queryByLabelText(/联系邮箱/)).not.toBeInTheDocument();

    fireEvent.click(within(dialog).getByRole("button", { name: "创建员工" }));
    await waitFor(() => {
      const call = fetchMock.mock.calls.find(
        ([u, init]) => String(u) === "/api/admin/accounts" && (init as RequestInit | undefined)?.method === "POST",
      );
      expect(call).toBeTruthy();
      const body = JSON.parse(String(((call?.[1] ?? {}) as RequestInit).body));
      expect(body).toEqual({ username: "echo", displayName: undefined, realm: "internal", actorKind: "agent" });
      expect(body).not.toHaveProperty("kind");
      expect(body).not.toHaveProperty("parentAccountId");
      expect(body).not.toHaveProperty("contactEmail");
    });
  });

  it("创建人类员工：支持 realm=external 与联系方式字段", async () => {
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      if (url === "/api/admin/accounts" && (init as RequestInit | undefined)?.method === "POST") {
        return Promise.resolve(
          json({
            account: account({ id: "u-new", username: "linxiao", displayName: "林晓", realm: "external", actorKind: "human" }),
            initialPassword: "init-x",
            generated: true,
          }),
        );
      }
      return Promise.resolve(json(PAGE));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    fireEvent.click(await screen.findByRole("button", { name: "创建员工" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("用户名"), { target: { value: "linxiao" } });
    fireEvent.change(within(dialog).getByLabelText("显示名"), { target: { value: "林晓" } });
    const realmTrigger = within(dialog).getByLabelText("选择账号归属");
    fireEvent.pointerDown(realmTrigger, { button: 0, ctrlKey: false });
    fireEvent.click(realmTrigger);
    const extOption = await screen.findByRole("option", { name: "外部" });
    fireEvent.pointerDown(extOption, { button: 0, ctrlKey: false });
    fireEvent.pointerUp(extOption, { button: 0, ctrlKey: false });
    fireEvent.click(extOption);
    fireEvent.change(within(dialog).getByLabelText(/联系人姓名/), { target: { value: "林晓" } });
    fireEvent.change(within(dialog).getByLabelText(/联系邮箱/), { target: { value: "lin@example.com" } });
    fireEvent.change(within(dialog).getByLabelText(/联系电话/), { target: { value: "13800000000" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "创建员工" }));

    await waitFor(() => {
      const call = fetchMock.mock.calls.find(
        ([u, init]) => String(u) === "/api/admin/accounts" && (init as RequestInit | undefined)?.method === "POST",
      );
      expect(call).toBeTruthy();
      expect(JSON.parse(String(((call?.[1] ?? {}) as RequestInit).body))).toEqual({
        username: "linxiao",
        displayName: "林晓",
        realm: "external",
        actorKind: "human",
        contactName: "林晓",
        contactEmail: "lin@example.com",
        contactPhone: "13800000000",
      });
    });
  });

  it("更改角色：internal human 行菜单显示入口 → PATCH /role；外部/AI 员工不显示入口", async () => {
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      if (url === "/api/admin/accounts/u1/role" && (init as RequestInit | undefined)?.method === "PATCH") {
        return Promise.resolve(json({ account: PAGE.items[0], effectiveCapabilities: [], effectiveCount: 0 }));
      }
      if (url === "/api/admin/accounts/u1") {
        return Promise.resolve(json({ account: PAGE.items[0], effectiveCapabilities: [], effectiveCount: 0 }));
      }
      return Promise.resolve(json(PAGE));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    // internal human：有入口
    await openRowMenu(0);
    expect(await screen.findByRole("menuitem", { name: "更改角色" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("menuitem", { name: "更改角色" }));
    const dialog = await screen.findByRole("dialog", { name: /更改「alice」的角色/ });
    const roleTrigger = within(dialog).getByLabelText("选择角色");
    fireEvent.pointerDown(roleTrigger, { button: 0, ctrlKey: false });
    fireEvent.click(roleTrigger);
    const adminOption = await screen.findByRole("option", { name: "管理员" });
    fireEvent.pointerDown(adminOption, { button: 0, ctrlKey: false });
    fireEvent.pointerUp(adminOption, { button: 0, ctrlKey: false });
    fireEvent.click(adminOption);
    fireEvent.click(within(dialog).getByRole("button", { name: "保存角色" }));

    await waitFor(() => {
      const call = fetchMock.mock.calls.find(
        ([u, init]) => String(u) === "/api/admin/accounts/u1/role" && (init as RequestInit | undefined)?.method === "PATCH",
      );
      expect(call).toBeTruthy();
      expect(JSON.parse(String(((call?.[1] ?? {}) as RequestInit).body))).toEqual({ role: "admin" });
    });

    // external 行（u6）没有更改角色入口
    await openRowMenu(5);
    expect(await screen.findByRole("menuitem", { name: "查看详情" })).toBeInTheDocument();
    expect(screen.queryByRole("menuitem", { name: "更改角色" })).not.toBeInTheDocument();
  });

  it("错误态：可重试（重试触发重新请求）", async () => {
    fetchMock.mockResolvedValue(json({ code: "E_INTERNAL", message: "服务异常" }, 500));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    expect(await screen.findByText("员工列表暂时无法加载")).toBeInTheDocument();
    const before = fetchMock.mock.calls.length;
    fireEvent.click(screen.getByRole("button", { name: "重试" }));
    await waitFor(() => expect(fetchMock.mock.calls.length).toBeGreaterThan(before));
  });

  it("详情抽屉承载邮箱身份区块：查看详情后按账号 id 拉取身份列表", async () => {
    fetchMock.mockImplementation((input) => {
      const url = String(input);
      if (url === "/api/admin/accounts/u1") {
        return Promise.resolve(
          json({
            account: account({
              id: "u1",
              username: "alice",
              displayName: "Alice",
              realm: "internal",
              actorKind: "human",
              contactName: "Alice Wu",
              contactEmail: "a***@example.com",
              capabilities: [{ capability: "chat.basic", source: "manual", expiresAt: null }],
            }),
            effectiveCapabilities: [
              { capability: "chat.basic", name: "基础对话", source: "manual", expiresAt: null },
            ],
            effectiveCount: 1,
          }),
        );
      }
      if (url.startsWith("/api/admin/accounts/") && url.endsWith("/emails")) {
        return Promise.resolve(
          json({
            primaryEmail: "alice@fde2e.com",
            items: [
              {
                id: "e1",
                address: "alice@fde2e.com",
                source: "mailbox",
                isPrimary: true,
                active: true,
                status: "active",
                verified: true,
              },
            ],
          }),
        );
      }
      return Promise.resolve(json(PAGE));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    await screen.findByText("alice");
    await openRowMenu(0);
    fireEvent.click(await screen.findByRole("menuitem", { name: "查看详情" }));

    /* 详情面是右侧 Sheet；账户事实与邮箱身份在同一处。 */
    expect(await screen.findByText("员工详情")).toBeInTheDocument();
    expect(await screen.findByText("邮箱身份")).toBeInTheDocument();
    expect(await screen.findByText("alice@fde2e.com")).toBeInTheDocument();
    expect(screen.getByText("主邮箱")).toBeInTheDocument();
    expect(
      calledUrls().some((url) => url === "/api/admin/accounts/u1/emails"),
    ).toBe(true);
    // 详情按需 GET 完整快照（realm/actorKind/联系方式/有效能力），不再用旧 kind 标签。
    expect(calledUrls()).toContain("/api/admin/accounts/u1");
    expect(await screen.findByText("内部")).toBeInTheDocument();
    expect(screen.getByText("人类")).toBeInTheDocument();
    expect(screen.getAllByText("基础对话").length).toBeGreaterThan(0);
    expect(screen.queryByText("个人账号")).not.toBeInTheDocument();
    expect(screen.queryByText("普通员工")).not.toBeInTheDocument();
  });
});


describe("AdminAccountsPage 标准分页页脚（feat-hive-pagination-footer）", () => {
  it("列表有数据：分页为 PaginationFooter（范围计数 + 每页 Select + 页码链接），内容区无手写「第 x / y 页」条", async () => {
    fetchMock.mockImplementation((input) => {
      const url = String(input);
      if (url.startsWith("/api/admin/accounts?")) {
        return Promise.resolve(json({ ...PAGE, total: 45, items: PAGE.items }));
      }
      return Promise.resolve(json(PAGE));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    await screen.findByText("alice");
    /* 失败条件：若仍保留内联手写分页（第 x / y 页 + 图标按钮）→ pagination-footer 不存在 / 断言失败。 */
    /* 失败条件：若仍内联手写分页（第 x / y 页 + 图标按钮）或漏挂壳层页脚 → app-footer/pagination-footer 不存在。 */
    const footer = document.querySelector<HTMLElement>('[data-slot="app-footer"]');
    expect(footer).not.toBeNull();
    const pagination = footer?.querySelector<HTMLElement>('[data-slot="pagination-footer"]');
    expect(pagination).not.toBeNull();
    expect(document.querySelector('[data-slot="list-page-footer"]')).toBeNull();
    expect(within(pagination!).getByText("第 1–20 条，共 45 条")).toBeInTheDocument();
    expect(within(pagination!).getByLabelText("每页条数")).toBeInTheDocument();
    // 仅窄屏 compact 页数在 pagination-footer 内（非旧内联手写分页条）
    expect(pagination!.querySelector('[data-slot="pagination-compact"]')).not.toBeNull();
    expect(within(pagination!).getByLabelText("第 2 页")).toHaveAttribute(
      "href",
      "/users?page=2",
    );
    fireEvent.click(within(pagination!).getByRole("button", { name: "下一页" }));
    await waitFor(() =>
      expect(calledUrls().some((url) => url.startsWith("/api/admin/accounts?") && url.includes("page=2"))).toBe(true),
    );
    expect(screen.getByTestId("location")).toHaveTextContent("/users?page=2");
  });

  it("URL 直达：?page=2&pageSize=10 首屏请求同页参数，筛选/搜索变化清 page 回第 1 页", async () => {
    fetchMock.mockImplementation(() =>
      Promise.resolve(json({ ...PAGE, total: 45, items: PAGE.items, page: 2, pageSize: 10 })),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderPage("/users?page=2&pageSize=10");
    await screen.findByText("alice");
    await waitFor(() =>
      expect(calledUrls().some((url) => url.startsWith("/api/admin/accounts?") && url.includes("page=2") && url.includes("pageSize=10"))).toBe(true),
    );
    /* 直开不重置页码：仍有 page=2。 */
    expect(screen.getByTestId("location")).toHaveTextContent("page=2");

    /* 搜索输入立即清 page（并保留 search）。 */
    fireEvent.change(screen.getByLabelText("搜索员工"), { target: { value: "ali" } });
    await waitFor(() => expect(screen.getByTestId("location")).not.toHaveTextContent("page=2"));
    expect(screen.getByTestId("location")).toHaveTextContent("search=ali");
    await waitFor(() =>
      expect(calledUrls().some((url) => url.startsWith("/api/admin/accounts?") && url.includes("search=ali") && url.includes("page=1"))).toBe(true),
    );
  });

  it("空态（total=0）：不渲染分页页脚", async () => {
    fetchMock.mockResolvedValue(json({ total: 0, page: 1, pageSize: 20, items: [] }));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();
    await waitFor(() => expect(screen.getByText("还没有员工")).toBeInTheDocument());
    expect(document.querySelector('[data-slot="app-footer"]')).toBeNull();
    expect(document.querySelector('[data-slot="pagination-footer"]')).toBeNull();
  });

  it("错误态：列表失败时卸载页脚（不渲染 app-footer / pagination-footer）", async () => {
    fetchMock.mockResolvedValue(json({ code: "E_INTERNAL", message: "服务异常" }, 500));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();
    expect(await screen.findByText("员工列表暂时无法加载")).toBeInTheDocument();
    expect(document.querySelector('[data-slot="app-footer"]')).toBeNull();
    expect(document.querySelector('[data-slot="pagination-footer"]')).toBeNull();
  });
});
