// FDE2E Hive web —— 管理组 · 能力分配页单测
// 覆盖：未选空态 / 选择器接入（主体 + 目录 + 明细四态）/ 回收确认 / 保存 payload /
// 破坏性移除二次确认（取消拦截）/ 搜索无结果 / 加载失败隐藏保存入口。
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";

import { AdminCapabilitiesPage } from "@/routes/admin/capabilities-page";
import type { AccountsPage, CapabilityAdminResponse } from "@/lib/api";

const ACCOUNTS: AccountsPage = {
  total: 1,
  page: 1,
  pageSize: 20,
  items: [
    {
      id: "u1",
      username: "alice",
      displayName: "Alice",
      email: "alice@users.hive.internal",
      role: "运维",
      banned: false,
      kind: "sub",
      parentAccountId: "u0",
      createdVia: "internal",
      mustChangePassword: false,
      initialPasswordExpiresAt: null,
      createdAt: "2026-11-01T08:00:00.000Z",
      banReason: null,
      banExpires: null,
      capabilities: [],
    },
  ],
};

const CAPS: CapabilityAdminResponse = {
  items: [
    { capability: "domains:read", source: "manual", expiresAt: null },
    { capability: "tunnels:release", source: "manual", expiresAt: null },
    { capability: "files.read", source: "invite", expiresAt: "2026-01-01T00:00:00.000Z" },
  ],
  effective: [
    { capability: "domains:read", source: "manual", expiresAt: null },
    { capability: "tunnels:release", source: "manual", expiresAt: null },
    { capability: "files.read", source: "invite", expiresAt: "2026-01-01T00:00:00.000Z" },
    {
      capability: "audit:read",
      source: "parent",
      expiresAt: null,
      inheritedFromParent: true,
    },
  ],
  parentAccountId: "u0",
  inheritedFromParent: true,
};

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const fetchMock = vi.fn<typeof fetch>();

function mockApi(options: { capsError?: boolean } = {}) {
  fetchMock.mockImplementation((input, init) => {
    const url = String(input);
    const method = (init as RequestInit | undefined)?.method ?? "GET";
    if (url.includes("/capabilities")) {
      if (options.capsError) {
        return Promise.resolve(json({ code: "E_INTERNAL", message: "服务异常" }, 500));
      }
      return Promise.resolve(json(CAPS));
    }
    if (url.startsWith("/api/admin/accounts?") && method === "GET") {
      return Promise.resolve(json(ACCOUNTS));
    }
    return Promise.resolve(json({ ok: true }));
  });
  vi.stubGlobal("fetch", fetchMock);
}

function renderPage(entry = "/capabilities") {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[entry]}>
        <AdminCapabilitiesPage />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

function calledUrls(): string[] {
  return fetchMock.mock.calls.map((call) => String(call[0]));
}

function putCalls() {
  return fetchMock.mock.calls.filter(
    (call) => (call[1] as RequestInit | undefined)?.method === "PUT",
  );
}

function saveButton(): HTMLElement {
  return screen.getByRole("button", { name: /保存变更/ });
}

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
});

describe("AdminCapabilitiesPage", () => {
  it("未选账户：能力区显示「先选择一个账户」空态，且不请求能力端点", async () => {
    mockApi();
    renderPage();

    expect(await screen.findByText("先选择一个账户")).toBeInTheDocument();
    expect(calledUrls().some((url) => url.includes("/capabilities"))).toBe(false);
  });

  it("已选账户：主体面板 + 能力目录 + 直接能力明细（含继承与过期状态）", async () => {
    mockApi();
    renderPage("/capabilities?accountId=u1");

    /* 主体面板：显示名 / 用户名 / 组织成员 / 所属组织 */
    expect(await screen.findByRole("heading", { name: "Alice" })).toBeInTheDocument();
    expect(screen.getAllByText("alice").length).toBeGreaterThan(0);
    expect(screen.getByText("组织成员")).toBeInTheDocument();
    expect(screen.getByText("u0")).toBeInTheDocument();

    /* 能力目录：标准目录全量在，可勾选 */
    expect(await screen.findByText("能力目录")).toBeInTheDocument();
    expect(screen.getAllByText("查看域名").length).toBeGreaterThan(0);
    expect(screen.getAllByText("申请与修改").length).toBeGreaterThan(0);

    /* 继承项：显示继承徽章与原因 */
    expect(screen.getAllByText(/继承.*不可在此移除/).length).toBeGreaterThan(0);

    /* 直接能力明细：人话名 + 来源 + 有效期（已过期项仍列出） */
    const detailCard = screen.getByText("直接能力明细").closest('[data-slot="card"]');
    expect(detailCard).not.toBeNull();
    const list = within(detailCard as HTMLElement).getByRole("list");
    expect(within(list).getAllByRole("listitem")).toHaveLength(3);
    expect(within(list).getByText("读取文件")).toBeInTheDocument();
    expect(
      within(list).getByText(/来源：邀请注册 · 有效至 \d{4}-\d{2}-\d{2} \d{2}:\d{2}$/),
    ).toBeInTheDocument();
    expect(within(list).getByText("已过期")).toHaveAttribute("data-tone", "warning");

    /* 旧的「当前生效能力」卡片已被选择器取代（不重复铺同一组数据） */
    expect(screen.queryByText("当前生效能力")).not.toBeInTheDocument();
  });

  it("搜索无结果：选择器内显示「没有匹配的能力」并可一键清空", async () => {
    mockApi();
    renderPage("/capabilities?accountId=u1");

    const search = await screen.findByRole("searchbox", { name: "搜索能力" });
    fireEvent.change(search, { target: { value: "zzzz" } });

    expect(screen.getByText("没有匹配的能力")).toBeInTheDocument();
    /* 搜索框的清空按钮与空态 CTA 同名（「清空搜索」），任一都清空查询。 */
    fireEvent.click(screen.getAllByRole("button", { name: "清空搜索" })[0]);
    expect(screen.queryByText("没有匹配的能力")).not.toBeInTheDocument();
  });

  it("回收单个能力：确认后 DELETE，文案用中文名而不是 slug", async () => {
    mockApi();
    renderPage("/capabilities?accountId=u1");

    fireEvent.click(await screen.findByRole("button", { name: "回收 读取文件" }));
    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText(/将从该账户移除「读取文件」/)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "回收能力" }));

    await waitFor(() => {
      expect(
        calledUrls().some((url) => url.includes("/api/admin/accounts/u1/capabilities/files.read")),
      ).toBe(true);
    });
  });

  it("保存变更：继承项不提交、既有项保留 expiresAt、新增项不带过期", async () => {
    mockApi();
    renderPage("/capabilities?accountId=u1");

    /* 回收 domains:read，授予 domains:write；继承的 audit:read 不在提交面里。 */
    fireEvent.click(await screen.findByRole("checkbox", { name: "查看域名" }));
    fireEvent.click(screen.getByRole("checkbox", { name: "申请与修改" }));
    fireEvent.click(saveButton());

    await waitFor(() => expect(putCalls()).toHaveLength(1));
    const body = JSON.parse(String((putCalls()[0][1] as RequestInit).body)) as {
      grants: Array<{ capability: string; expiresAt?: string }>;
    };

    expect(body.grants.map((grant) => grant.capability)).toEqual([
      "domains:write",
      "files.read",
      "tunnels:release",
    ]);
    expect(body.grants.find((grant) => grant.capability === "files.read")?.expiresAt).toBe(
      "2026-01-01T00:00:00.000Z",
    );
    expect(body.grants.some((grant) => grant.capability === "audit:read")).toBe(false);
  });

  it("破坏性移除：先弹二次确认，取消不保存，确认后才 PUT", async () => {
    mockApi();
    renderPage("/capabilities?accountId=u1");

    fireEvent.click(await screen.findByRole("checkbox", { name: "释放隧道" }));
    fireEvent.click(saveButton());

    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText("保存会回收破坏性能力")).toBeInTheDocument();
    expect(within(dialog).getByText(/不可逆/)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "取消" }));
    expect(putCalls()).toHaveLength(0);
    expect(saveButton()).toBeEnabled();

    fireEvent.click(saveButton());
    const retryDialog = await screen.findByRole("alertdialog");
    fireEvent.click(within(retryDialog).getByRole("button", { name: "回收 1 项并保存" }));

    await waitFor(() => expect(putCalls()).toHaveLength(1));
    const body = JSON.parse(String((putCalls()[0][1] as RequestInit).body)) as {
      grants: Array<{ capability: string }>;
    };
    expect(body.grants.map((grant) => grant.capability)).not.toContain("tunnels:release");
  });

  it("能力清单加载失败：显示错误块且不渲染保存入口（防误清空）", async () => {
    mockApi({ capsError: true });
    renderPage("/capabilities?accountId=u1");

    expect(await screen.findByText("能力清单暂时无法加载")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /保存变更/ })).not.toBeInTheDocument();
  });
});
