// FDE2E Hive web —— 管理组 · 邀请注册页单测（列表渲染/吊销确认/创建一次性呈现/空态/错误）
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter, useLocation } from "react-router";

import { AdminInviteRegistrationsPage } from "@/routes/admin/invite-registrations-page";
import type { InviteRegistration, InviteRegistrationsPage } from "@/lib/api";
import { PageChromeProvider } from "@/components/blocks/page-chrome";
import { ChromeFooterProbe, ChromeTitleProbe } from "@/test/list-harness";
import { splitDialogSummary } from "@/test/dialog-layout";

function inviteRegistration(over: Partial<InviteRegistration>): InviteRegistration {
  return {
    id: over.id ?? "i1",
    code: over.code ?? "HIVE-ABCD-1234",
    createdBy: "u-admin",
    note: over.note ?? null,
    maxUses: over.maxUses ?? 1,
    usedCount: over.usedCount ?? 0,
    grants: over.grants ?? [],
    expiresAt: over.expiresAt ?? null,
    revokedAt: over.revokedAt ?? null,
    createdAt: over.createdAt ?? "2026-11-01T08:00:00.000Z",
    status: over.status ?? "active",
    ...over,
  };
}

const PAGE: InviteRegistrationsPage = {
  total: 2,
  page: 1,
  pageSize: 20,
  items: [
    inviteRegistration({ id: "i1", code: "HIVE-AAAA-0001" }),
    inviteRegistration({
      id: "i2",
      code: "HIVE-BBBB-0002",
      status: "revoked",
      revokedAt: "2026-11-02T00:00:00.000Z",
    }),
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

function renderPage(route = "/invite-registrations") {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[route]}>
        <PageChromeProvider>
          <ChromeTitleProbe />
          <ChromeFooterProbe />
          <AdminInviteRegistrationsPage />
          <LocationProbe />
        </PageChromeProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

function calledUrls(): string[] {
  return fetchMock.mock.calls.map((call) => String(call[0]));
}

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
});

describe("AdminInviteRegistrationsPage", () => {
  it("列表渲染：邀请注册与四态状态徽章", async () => {
    fetchMock.mockResolvedValue(json(PAGE));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    /* 邀请码默认打码（首尾段可见）；复制按钮读屏名不带完整码（不能从 aria-label 漏出打码值） */
    expect(await screen.findByText("HIVE-••••-0001")).toBeInTheDocument();
    expect(screen.getByText("HIVE-••••-0002")).toBeInTheDocument();
    const copyButtons = screen.getAllByRole("button", { name: "复制邀请码" });
    expect(copyButtons).toHaveLength(2);
    expect(
      copyButtons.every((button) => button.getAttribute("aria-label") === "复制邀请码"),
    ).toBe(true);
    expect(screen.getByText("有效")).toBeInTheDocument();
    expect(screen.getByText("已吊销")).toBeInTheDocument();
  });

  it("a11y：行操作菜单读屏名稳定且不含任何邀请码", async () => {
    fetchMock.mockResolvedValue(json(PAGE));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    const triggers = await screen.findAllByRole("button", { name: "打开邀请注册操作菜单" });
    expect(triggers).toHaveLength(2);

    /* 全页 a11y 属性扫描：aria-label / title / alt 不得出现凭据明文。 */
    for (const element of document.querySelectorAll("[aria-label], [title], [alt]")) {
      const values = [
        element.getAttribute("aria-label"),
        element.getAttribute("title"),
        element.getAttribute("alt"),
      ].filter((value): value is string => Boolean(value));
      for (const value of values) {
        expect(value).not.toMatch(/HIVE-[A-Z0-9]{4}-[A-Z0-9]{4}/);
      }
    }
  });

  it("吊销邀请注册：可逆确认（无需键入）→ POST /revoke", async () => {
    fetchMock.mockImplementation((input) => {
      const url = String(input);
      if (url.includes("/revoke"))
        return Promise.resolve(json({ ok: true, inviteRegistration: inviteRegistration({}) }));
      return Promise.resolve(json(PAGE));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    const triggers = await screen.findAllByRole("button", { name: "打开邀请注册操作菜单" });
    fireEvent.pointerDown(triggers[0], { button: 0, ctrlKey: false });
    fireEvent.click(triggers[0]);
    fireEvent.click(await screen.findByRole("menuitem", { name: "吊销邀请注册" }));

    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText("吊销邀请注册？")).toBeInTheDocument();
    /* 二次确认里的邀请码同样打码。 */
    expect(within(dialog).getByText("HIVE-••••-0001")).toBeInTheDocument();
    expect(within(dialog).queryByText("HIVE-AAAA-0001")).toBeNull();
    fireEvent.click(within(dialog).getByRole("button", { name: "吊销邀请注册" }));

    await waitFor(() => {
      expect(
        calledUrls().some((url) => url.includes("/api/admin/invite-registrations/i1/revoke")),
      ).toBe(true);
    });
  });

  it("创建邀请注册：选择预置能力后 grants 原样提交，成功后一次性呈现", async () => {
    const code = "HIVE-NEWW-9999";
    const bodies: string[] = [];
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      if (
        url === "/api/admin/invite-registrations" &&
        (init as RequestInit | undefined)?.method === "POST"
      ) {
        bodies.push(String((init as RequestInit | undefined)?.body));
        return Promise.resolve(json({ inviteRegistration: inviteRegistration({ id: "i3", code }) }));
      }
      return Promise.resolve(json(PAGE));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    await screen.findByText("HIVE-••••-0001");
    fireEvent.click(screen.getByRole("button", { name: /创建邀请注册/ }));

    const dialog = await screen.findByRole("dialog");
    /* 选择器默认空选；勾选「查看域名」后创建按钮才可用。 */
    const createButton = within(dialog).getByRole("button", { name: "创建邀请注册" });
    expect(createButton).toBeDisabled();
    fireEvent.click(within(dialog).getByRole("checkbox", { name: "查看域名" }));
    expect(within(dialog).getByRole("button", { name: "创建邀请注册" })).toBeEnabled();
    fireEvent.click(within(dialog).getByRole("button", { name: "创建邀请注册" }));

    expect(await screen.findByText("邀请注册已创建")).toBeInTheDocument();
    expect(screen.getByDisplayValue(code)).toBeInTheDocument();
    expect(screen.getByText("请安全送达")).toBeInTheDocument();

    const post = JSON.parse(bodies[0] ?? "{}") as { grants?: string[] };
    expect(post.grants).toEqual(["domains:read"]);
  });

  it("创建邀请注册：可以显式跳过预置能力（grants 不提交）", async () => {
    const bodies: string[] = [];
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      if (
        url === "/api/admin/invite-registrations" &&
        (init as RequestInit | undefined)?.method === "POST"
      ) {
        bodies.push(String((init as RequestInit | undefined)?.body));
        return Promise.resolve(
          json({ inviteRegistration: inviteRegistration({ id: "i4", code: "HIVE-SKIP-0001" }) }),
        );
      }
      return Promise.resolve(json(PAGE));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    await screen.findByText("HIVE-••••-0001");
    fireEvent.click(screen.getByRole("button", { name: /创建邀请注册/ }));

    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "不预置能力，直接创建" }));

    expect(await screen.findByText("邀请注册已创建")).toBeInTheDocument();
    const post = JSON.parse(bodies[0] ?? "{}") as { grants?: string[] };
    expect(post.grants).toBeUndefined();
  });

  it("创建对话框取消不提交", async () => {
    fetchMock.mockResolvedValue(json(PAGE));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    await screen.findByText("HIVE-••••-0001");
    fireEvent.click(screen.getByRole("button", { name: /创建邀请注册/ }));

    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("checkbox", { name: "查看域名" }));
    fireEvent.click(within(dialog).getByRole("button", { name: "取消" }));

    await waitFor(() => {
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    });
    expect(
      fetchMock.mock.calls.some(
        (call) =>
          String(call[0]) === "/api/admin/invite-registrations" && call[1]?.method === "POST",
      ),
    ).toBe(false);
  });

  it("空态：含直达主操作「创建邀请注册」", async () => {
    fetchMock.mockResolvedValue(json({ total: 0, page: 1, pageSize: 20, items: [] }));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    expect(await screen.findByText("还没有邀请注册")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: /创建邀请注册/ }).length).toBeGreaterThan(0);
    /* 空表不渲染分页控件 */
    expect(screen.queryByRole("button", { name: "下一页" })).not.toBeInTheDocument();
    expect(screen.queryByText(/第 \d+ \/ \d+ 页/)).not.toBeInTheDocument();
  });

  it("错误态：可重试", async () => {
    fetchMock.mockResolvedValue(json({ code: "E_INTERNAL", message: "服务异常" }, 500));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    expect(await screen.findByText("邀请注册列表暂时无法加载")).toBeInTheDocument();
    const before = fetchMock.mock.calls.length;
    fireEvent.click(screen.getByRole("button", { name: "重试" }));
    await waitFor(() => expect(fetchMock.mock.calls.length).toBeGreaterThan(before));
  });

describe("AdminInviteRegistrationsPage · 创建对话框三段标准布局", () => {
  it("创建邀请对话框为 split 三段：header 固定、DialogBody 唯一滚动、footer 固定无负 margin", async () => {
    fetchMock.mockResolvedValue(json(PAGE));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();
    await screen.findByText("HIVE-••••-0001");
    fireEvent.click(screen.getByRole("button", { name: /创建邀请注册/ }));
    const dialog = await screen.findByRole("dialog");
    const info = splitDialogSummary(dialog);
    expect(info.isSplit).toBe(true);
    expect(info.header).not.toBeNull();
    expect(info.body).not.toBeNull();
    expect(info.headerHasPadding).toBe(true);
    expect(info.headerShrink0).toBe(true);
    expect(info.bodyIsScrollContainer).toBe(true);
    expect(info.bodyHasPadding).toBe(true);
    /* 该对话框无 DialogFooter（动作在 PermissionPicker 摘要条内），三段中 footer 由选择器自带。 */
    expect(info.footer).toBeNull();
    expect(info.isSplit && Boolean(info.header) && Boolean(info.body) && info.bodyIsScrollContainer).toBe(true);
    /* 390 触控：选择器摘要条动作与「不预置能力，直接创建」带 44px 触控类。 */
    const directCreate = within(dialog).getByRole("button", { name: "不预置能力，直接创建" });
    expect(directCreate.className).toContain("max-md:h-11");
    expect(directCreate.className).toContain("pointer-coarse:h-11");
    const save = within(dialog).getByRole("button", { name: "创建邀请注册" });
    expect(save.className).toContain("max-md:h-11");
    expect(save.className).toContain("pointer-coarse:h-11");
  });
});

});


describe("AdminInviteRegistrationsPage 标准分页页脚（feat-hive-pagination-footer）", () => {
  it("有数据：分页为 PaginationFooter（范围计数 + 每页 Select + 真实页码链接），进壳层 app-footer", async () => {
    fetchMock.mockResolvedValue(json({ ...PAGE, total: 45 }));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();
    await screen.findByText("HIVE-••••-0001");
    /* 失败条件：若仍保留内联「第 x / y 页 / 首页 / 末页」手写分页条或漏挂壳层页脚 → 断言失败。 */
    const footer = document.querySelector<HTMLElement>('[data-slot="app-footer"]');
    expect(footer).not.toBeNull();
    const pagination = footer?.querySelector<HTMLElement>('[data-slot="pagination-footer"]');
    expect(pagination).not.toBeNull();
    expect(document.querySelector('[data-slot="list-page-footer"]')).toBeNull();
    expect(pagination!.textContent?.replace(/\s+/g, "")).toContain("第1-20条，共45条");
    expect(within(pagination!).getByLabelText("每页条数")).toBeInTheDocument();
    // 仅窄屏 compact 页数在 pagination-footer 内（非旧内联手写分页条）
    expect(pagination!.querySelector('[data-slot="pagination-compact"]')).not.toBeNull();
    expect(within(pagination!).getByLabelText("第 2 页")).toHaveAttribute(
      "href",
      "/invite-registrations?page=2",
    );
    /* 旧手写首页/末页按钮已移除；仅壳层一份上一页/下一页。 */
    expect(screen.queryByRole("button", { name: /末页/ })).toBeNull();
    expect(screen.getAllByRole("button", { name: "下一页" })).toHaveLength(1);
  });

  it("URL 直达：?page=2 请求第 2 页；翻页回写 URL；搜索/筛选回第 1 页", async () => {
    const listRequests: URL[] = [];
    fetchMock.mockImplementation((input) => {
      const url = new URL(String(input), "http://localhost");
      if (url.pathname === "/api/admin/invite-registrations") listRequests.push(url);
      return Promise.resolve(json({ ...PAGE, total: 45 }));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage("/invite-registrations?page=2");
    await screen.findByText("HIVE-••••-0001");
    expect(listRequests.length).toBeGreaterThan(0);
    expect(listRequests[0].searchParams.get("page")).toBe("2");
    /* 直开保留 page=2；下一页写 page=3。 */
    expect(screen.getByTestId("location")).toHaveTextContent("page=2");
    fireEvent.click(screen.getByRole("button", { name: "下一页" }));
    await waitFor(() => expect(screen.getByTestId("location")).toHaveTextContent("page=3"));
    await waitFor(() =>
      expect(listRequests.some((url) => url.searchParams.get("page") === "3")).toBe(true),
    );
    /* 搜索清 page 回第 1 页。 */
    fireEvent.change(screen.getByLabelText("搜索邀请码"), { target: { value: "AAAA" } });
    await waitFor(() => expect(screen.getByTestId("location")).not.toHaveTextContent("page="));
  });

  it("错误态：列表失败时卸载页脚（无 app-footer / pagination-footer）", async () => {
    fetchMock.mockResolvedValue(json({ code: "E_INTERNAL", message: "服务异常" }, 500));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();
    expect(await screen.findByText("邀请注册列表暂时无法加载")).toBeInTheDocument();
    expect(document.querySelector('[data-slot="app-footer"]')).toBeNull();
    expect(document.querySelector('[data-slot="pagination-footer"]')).toBeNull();
  });
});
