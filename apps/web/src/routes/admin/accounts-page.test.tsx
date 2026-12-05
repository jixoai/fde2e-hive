// FDE2E Hive web —— 管理组 · 账户管理页单测（列表渲染/确认流/一次性明文/错误可重试）
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";

import { AdminAccountsPage } from "@/routes/admin/accounts-page";
import type { AdminAccount, AccountsPage } from "@/lib/api";

function account(over: Partial<AdminAccount>): AdminAccount {
  return {
    id: over.id ?? "u1",
    username: over.username ?? "alice",
    displayName: over.displayName ?? "Alice",
    email: over.email ?? "alice@users.hive.internal",
    role: over.role ?? null,
    banned: over.banned ?? false,
    kind: over.kind ?? "personal",
    parentAccountId: null,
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
  total: 4,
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
  ],
};

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const fetchMock = vi.fn<typeof fetch>();

function renderPage() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={["/users"]}>
        <AdminAccountsPage />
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
    fireEvent.click(await screen.findByRole("menuitem", { name: "禁用账户" }));

    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText("禁用账户？")).toBeInTheDocument();
    expect(within(dialog).getByText(/吊销/)).toBeInTheDocument();

    const confirm = within(dialog).getByRole("button", { name: "禁用账户" }) as HTMLButtonElement;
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
    fireEvent.click(await screen.findByRole("menuitem", { name: "解禁账户" }));

    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText("解禁账户？")).toBeInTheDocument();
    expect(within(dialog).getByText(/恢复/)).toBeInTheDocument();
    /* 确认前不得发出请求（与同组禁用/重置一致）。 */
    expect(calledUrls().some((url) => url.includes("/unban"))).toBe(false);

    /* 取消同样不发出请求。 */
    fireEvent.click(within(dialog).getByRole("button", { name: "取消" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    expect(calledUrls().some((url) => url.includes("/unban"))).toBe(false);

    /* 再次打开并确认 → 才发请求。 */
    await openRowMenu(1);
    fireEvent.click(await screen.findByRole("menuitem", { name: "解禁账户" }));
    const confirmDialog = await screen.findByRole("alertdialog");
    fireEvent.click(within(confirmDialog).getByRole("button", { name: "解禁账户" }));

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

    fireEvent.click(await screen.findByRole("button", { name: "创建账户" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("用户名"), { target: { value: "erin" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "创建账户" }));

    expect(await screen.findByText("账户已创建")).toBeInTheDocument();
    expect(screen.getByText("仅显示一次")).toBeInTheDocument();
    expect(screen.getByDisplayValue("erin")).toBeInTheDocument();
    expect(screen.getByDisplayValue(oneTime)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "复制初始密码" })).toBeInTheDocument();
  });

  it("本页内状态筛选：选「已禁用」只保留被禁用账户", async () => {
    fetchMock.mockResolvedValue(json(PAGE));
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

    await waitFor(() => expect(screen.queryByText("alice")).not.toBeInTheDocument());
    expect(screen.getByText("bob")).toBeInTheDocument();
  });

  it("错误态：可重试（重试触发重新请求）", async () => {
    fetchMock.mockResolvedValue(json({ code: "E_INTERNAL", message: "服务异常" }, 500));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    expect(await screen.findByText("账户列表暂时无法加载")).toBeInTheDocument();
    const before = fetchMock.mock.calls.length;
    fireEvent.click(screen.getByRole("button", { name: "重试" }));
    await waitFor(() => expect(fetchMock.mock.calls.length).toBeGreaterThan(before));
  });

  it("详情抽屉承载邮箱身份区块：查看详情后按账号 id 拉取身份列表", async () => {
    fetchMock.mockImplementation((input) => {
      const url = String(input);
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
    expect(await screen.findByText("账户详情")).toBeInTheDocument();
    expect(await screen.findByText("邮箱身份")).toBeInTheDocument();
    expect(await screen.findByText("alice@fde2e.com")).toBeInTheDocument();
    expect(screen.getByText("主邮箱")).toBeInTheDocument();
    expect(
      calledUrls().some((url) => url === "/api/admin/accounts/u1/emails"),
    ).toBe(true);
  });
});
