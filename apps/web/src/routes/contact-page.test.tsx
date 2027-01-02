// FDE2E Hive web —— 联系线索工作区单测（contact-hub）
//
// 锁定工作区的关键事实：
// ① 三栏结构（线索箱/列表/阅读区）与选中后完整详情；
// ② 空态、错误重试、权限不足；无 contact:read 不发列表请求；
// ③ 动作能力门：无 write 不出状态下拉；无 manage 订阅只读且文案点明 contact:manage；
//    具备能力时 PATCH / POST / DELETE 才真的发出（停用先确认）；
// ④ 筛选/搜索/分页与 URL 同步；导出格式菜单按当前筛选计数并带 format；
//    选中模式只导出选中项；下载文件名取 Content-Disposition。
import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";

import type { ContactStatus, ContactSubmission } from "@/lib/contact-api";
import { ContactPage } from "@/routes/contact-page";
import {
  json,
  makeMe,
  mountApi,
  mountMobileViewport,
  renderPage,
  resetViewport,
} from "@/test/list-harness";

afterEach(() => {
  resetViewport();
  vi.unstubAllGlobals();
});

function submission(overrides: Partial<ContactSubmission> = {}): ContactSubmission {
  return {
    id: "c-1",
    source: "form",
    company: "起点鞋业",
    industry: "供应链电商",
    contactName: "张三",
    contact: "wxid_zhangsan",
    payload: {},
    status: "new",
    createdAt: "2026-12-17T08:00:00.000Z",
    ...overrides,
  };
}

const PERSONAL = submission({
  id: "c-personal",
  company: "小王",
  industry: "个人联系",
  contactName: "小王",
  contact: "wxid_xiaowang",
  status: "new",
  payload: {
    openA: "想了解你们的服务。\n预算大概五万。",
    openB: "page=contact-personal;mode=personal",
    profileCompany: "一家小公司",
    profileRole: "产品经理",
    profileIndustry: "SaaS",
  },
});

const ENTERPRISE = submission({
  id: "c-enterprise",
  company: "起点鞋业",
  industry: "供应链电商",
  contactName: "张三",
  contact: "wxid_zhangsan",
  status: "reached",
  payload: {
    openA: "企业管理诊断摘要",
    depts: [
      { name: "财务部", headcount: 3 },
      { name: "销售部", headcount: 0 },
    ],
    painPoints: [{ task: "核算考勤", freq: "每周", hours: "3" }],
    humanReview: "工资表必须人工复核",
    expectation: "希望考勤与工资自动化",
  },
});

function meWith(capabilities: string[]) {
  return {
    ...makeMe({ role: "user" }),
    capabilities: capabilities.map((capability) => ({
      capability,
      source: "manual",
      expiresAt: null,
    })),
  };
}

type StatsCounts = {
  total: number;
  personal: number;
  company: number;
  byStatus: Record<ContactStatus, number>;
};

const DEFAULT_STATS: StatsCounts = {
  total: 2,
  personal: 1,
  company: 1,
  byStatus: { new: 1, reached: 1, won: 0, archived: 0 },
};

/** 同一个 fetch 桩同时服务列表（pageSize=20）与统计（pageSize=1 的 7 个 total 查询）。 */
function mountContactApi(options: {
  capabilities: string[];
  page: { total: number; items: ContactSubmission[] };
  stats?: StatsCounts;
  subscriptions?: Array<{ id: string; email: string; active: boolean; createdAt: string }>;
  listErrorOnce?: boolean;
}) {
  const stats = options.stats ?? DEFAULT_STATS;
  const subscriptions = options.subscriptions ?? [
    {
      id: "s-1",
      email: "ops@example.com",
      active: true,
      createdAt: "2026-12-16T08:00:00.000Z",
    },
  ];
  const requests: Array<{ url: string; init: RequestInit }> = [];
  let listFailed = false;
  const api = mountApi((url, init) => {
    requests.push({ url, init });
    const parsed = new URL(url, "http://localhost");
    if (parsed.pathname === "/api/auth/me") {
      return json(meWith(options.capabilities));
    }
    if (parsed.pathname === "/api/admin/contact/submissions") {
      if (parsed.searchParams.get("pageSize") === "1") {
        const type = parsed.searchParams.get("type");
        const status = parsed.searchParams.get("status");
        const total = type === "personal"
          ? stats.personal
          : type === "company"
            ? stats.company
            : status && status in stats.byStatus
              ? stats.byStatus[status as ContactStatus]
              : stats.total;
        return json({ total, page: 1, pageSize: 1, items: [] });
      }
      if (options.listErrorOnce && !listFailed) {
        listFailed = true;
        return json({ code: "E_INTERNAL", message: "服务异常" }, 500);
      }
      return json({
        total: options.page.total,
        page: 1,
        pageSize: 20,
        items: options.page.items,
      });
    }
    if (parsed.pathname === "/api/admin/contact/export") {
      const format = parsed.searchParams.get("format") ?? "csv";
      const contentType: Record<string, string> = {
        csv: "text/csv; charset=utf-8",
        xlsx: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
        html: "text/html; charset=utf-8",
        pdf: "application/pdf",
        png: "image/png",
      };
      /* jsdom 的 Blob 没有 stream()，Response 用字符串体仍会生成 Blob，避免消费响应体时抛错。 */
      return new Response(`export:${format}\n`, {
        status: 200,
        headers: {
          "Content-Type": contentType[format] ?? "application/octet-stream",
          "Content-Disposition": `attachment; filename=fde2e-leads-2026-12-21.${format}`,
        },
      });
    }
    if (parsed.pathname === "/api/admin/contact/subscriptions" && init.method === "POST") {
      const body = JSON.parse(String(init.body)) as { email: string };
      return json({
        id: "s-new",
        email: body.email,
        active: true,
        createdAt: "2026-12-17T09:00:00.000Z",
      });
    }
    if (parsed.pathname === "/api/admin/contact/subscriptions") {
      return json({ items: subscriptions });
    }
    if (
      parsed.pathname.startsWith("/api/admin/contact/subscriptions/") &&
      init.method === "DELETE"
    ) {
      return json({ ok: true });
    }
    if (
      parsed.pathname.startsWith("/api/admin/contact/submissions/") &&
      init.method === "PATCH"
    ) {
      return json({ ok: true });
    }
    return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
  });
  return { ...api, requests };
}

/** 打开导出格式菜单并点选指定格式项。 */
async function chooseExportFormat(triggerName: string, format: "CSV" | "Excel" | "HTML" | "PDF" | "PNG") {
  const trigger = screen.getByRole("button", { name: triggerName });
  fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false });
  fireEvent.click(trigger);
  fireEvent.click(await screen.findByRole("menuitem", { name: new RegExp(`^${format}`) }));
}

/** jsdom 没有 createObjectURL：桩掉下载链路并记录 anchor.download / href。 */
function stubDownload() {
  const downloads: Array<{ download: string; href: string }> = [];
  Object.defineProperty(URL, "createObjectURL", {
    configurable: true,
    writable: true,
    value: vi.fn(() => "blob:mock-download"),
  });
  Object.defineProperty(URL, "revokeObjectURL", {
    configurable: true,
    writable: true,
    value: vi.fn(),
  });
  const clickSpy = vi
    .spyOn(HTMLAnchorElement.prototype, "click")
    .mockImplementation(function (this: HTMLAnchorElement) {
      downloads.push({ download: this.download, href: this.href });
    });
  return { downloads, clickSpy };
}

async function selectFirstPersonal() {
  fireEvent.click(await screen.findByRole("button", { name: "查看线索：小王" }));
  expect(await screen.findByRole("heading", { name: "小王" })).toBeInTheDocument();
}

async function chooseStatus(title: string, label: string) {
  const trigger = screen.getByLabelText(`更新「${title}」的跟进状态`);
  fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false });
  fireEvent.click(trigger);
  const option = await screen.findByRole("option", { name: label });
  fireEvent.pointerDown(option, { button: 0, ctrlKey: false });
  fireEvent.pointerUp(option, { button: 0, ctrlKey: false });
  fireEvent.click(option);
}

describe("ContactPage workspace", () => {
  it("三栏成功态：线索箱计数、紧凑列表、选中后个人/企业详情", async () => {
    const api = mountContactApi({
      capabilities: ["contact:read", "contact:write", "contact:manage"],
      page: { total: 2, items: [PERSONAL, ENTERPRISE] },
    });
    renderPage(<ContactPage />, { route: "/contact" });

    expect(await screen.findByRole("navigation", { name: "线索箱" })).toBeInTheDocument();
    expect(document.querySelectorAll("h1")).toHaveLength(0);
    expect(screen.getByRole("heading", { level: 2, name: "线索箱" })).toBeInTheDocument();
    expect(screen.getByRole("navigation", { name: "线索类型" })).toBeInTheDocument();
    expect(await screen.findByRole("button", { name: "查看线索：小王" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "查看线索：起点鞋业" })).toBeInTheDocument();
    expect(screen.getByText("选择一条线索")).toBeInTheDocument();
    // 实时同步是应用默认行为，不再占用列表/线索箱的可见文案。
    expect(screen.queryByText(/实时同步|15 秒轮询/)).not.toBeInTheDocument();
    // 导出按钮直接显示当前筛选的记录数。
    expect(screen.getByRole("button", { name: "导出当前筛选的 2 条线索" })).toBeEnabled();

    /* 工作区须在 AppShell 的 max-w-page-wide 容器内（不再用负横向外边距越出容器） */
    const statusNav = screen.getByRole("navigation", { name: "线索箱" });
    const workspaceLine = statusNav.closest(".border-t");
    expect(workspaceLine).not.toBeNull();
    expect(workspaceLine?.className).not.toMatch(/(?:^|\s)-mx-/);
    expect(workspaceLine?.className).not.toMatch(/lg:-mx-/);
    /* 底部贴边与高度扣除改由壳层变量 `--content-inset` 单源驱动（<1024 16px / ≥1024 24px）。 */
    expect(workspaceLine?.className).toContain("-mb-(--content-inset)");
    expect(workspaceLine?.className).toContain(
      "h-[calc(100dvh-var(--header-height)-var(--content-inset)-var(--footer-height))]",
    );

    const pendingButton = within(statusNav).getByRole("button", { name: /未处理/ });
    expect(within(pendingButton).getByText("1")).toBeInTheDocument();

    await selectFirstPersonal();
    const personalReader = screen.getByRole("region", { name: "线索详情" });
    expect(within(personalReader).getByText(/想了解你们的服务/)).toHaveClass(
      "whitespace-pre-wrap",
    );
    expect(within(personalReader).getByText("公司 · 一家小公司")).toBeInTheDocument();
    expect(within(personalReader).getByText("职务 · 产品经理")).toBeInTheDocument();
    expect(within(personalReader).getByText("行业 · SaaS")).toBeInTheDocument();
    expect(screen.getByLabelText("更新「小王」的跟进状态")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "查看线索：起点鞋业" }));
    const companyReader = screen.getByRole("region", { name: "线索详情" });
    expect(within(companyReader).getByText("财务部 · 3 人")).toBeInTheDocument();
    expect(within(companyReader).getByText("销售部")).toBeInTheDocument();
    expect(within(companyReader).getByText("核算考勤")).toBeInTheDocument();
    expect(within(companyReader).getByText("频率 每周")).toBeInTheDocument();
    expect(within(companyReader).getByText("耗时 3")).toBeInTheDocument();
    expect(within(companyReader).getByText("工资表必须人工复核")).toBeInTheDocument();
    expect(within(companyReader).getByText("希望考勤与工资自动化")).toBeInTheDocument();

    expect(
      api.calls.some((url) => url.startsWith("/api/admin/contact/submissions?page=1&pageSize=20")),
    ).toBe(true);
    expect(api.calls).toContain(
      "/api/admin/contact/submissions?page=1&pageSize=1&type=company",
    );
  });

  it("空态：「筛选无结果」给清除筛选；无筛选时给还没有线索", async () => {
    mountContactApi({
      capabilities: ["contact:read"],
      page: { total: 0, items: [] },
      stats: { total: 0, personal: 0, company: 0, byStatus: { new: 0, reached: 0, won: 0, archived: 0 } },
    });
    renderPage(<ContactPage />, { route: "/contact?status=won" });

    expect(await screen.findByText("没有匹配的联系线索")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "清除筛选" }).length).toBeGreaterThan(0);
  });

  it("无筛选且没有线索：给「还没有联系线索」", async () => {
    mountContactApi({
      capabilities: ["contact:read"],
      page: { total: 0, items: [] },
      stats: { total: 0, personal: 0, company: 0, byStatus: { new: 0, reached: 0, won: 0, archived: 0 } },
    });
    renderPage(<ContactPage />, { route: "/contact" });

    expect(await screen.findByText("还没有联系线索")).toBeInTheDocument();
  });

  it("列表加载失败：错误态重试后恢复", async () => {
    const api = mountContactApi({
      capabilities: ["contact:read"],
      page: { total: 0, items: [] },
      stats: { total: 0, personal: 0, company: 0, byStatus: { new: 0, reached: 0, won: 0, archived: 0 } },
      listErrorOnce: true,
    });
    renderPage(<ContactPage />, { route: "/contact" });

    expect(await screen.findByText("联系线索加载失败")).toBeInTheDocument();
    /* 错误态不渲染分页页脚（避免停留在旧数据页脚上继续翻页）。 */
    expect(document.querySelector('[data-slot="app-footer"]')).toBeNull();
    expect(document.querySelector('[data-slot="pagination-footer"]')).toBeNull();
    const listCalls = () =>
      api.calls.filter((url) => url.startsWith("/api/admin/contact/submissions?page=1&pageSize=20")).length;
    const before = listCalls();
    fireEvent.click(screen.getAllByRole("button", { name: "重试" })[0]);
    await waitFor(() => expect(listCalls()).toBeGreaterThan(before));
    expect(await screen.findByText("还没有联系线索")).toBeInTheDocument();
  });

  it("无 contact:read：权限不足且不请求线索数据", async () => {
    const api = mountContactApi({
      capabilities: [],
      page: { total: 1, items: [PERSONAL] },
    });
    renderPage(<ContactPage />, { route: "/contact" });

    expect(await screen.findByText("无法查看联系线索")).toBeInTheDocument();
    expect(api.calls.some((url) => url.startsWith("/api/admin/contact/submissions"))).toBe(false);
    expect(screen.queryByText("小王")).not.toBeInTheDocument();
  });

  it("只有 contact:read：状态不可改、订阅只读且文案点明 contact:manage", async () => {
    mountContactApi({
      capabilities: ["contact:read"],
      page: { total: 1, items: [ENTERPRISE] },
      subscriptions: [],
    });
    renderPage(<ContactPage />, { route: "/contact" });

    fireEvent.click(await screen.findByRole("button", { name: "查看线索：起点鞋业" }));
    expect(screen.queryByLabelText(/的跟进状态/)).not.toBeInTheDocument();
    expect(
      within(screen.getByRole("region", { name: "线索详情" })).getByText("已跟进"),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "打开订阅邮箱" }));
    expect(await screen.findByText("订阅管理只读")).toBeInTheDocument();
    expect(screen.getAllByText(/contact:manage/).length).toBeGreaterThan(0);
    expect(screen.queryByLabelText("新增订阅邮箱")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /停用订阅/ })).not.toBeInTheDocument();
    expect(await screen.findByText("还没有订阅邮箱")).toBeInTheDocument();
    expect(
      screen.getAllByText(/新增\/停用需 contact:manage/).length,
    ).toBeGreaterThan(0);
  });

  it("具备 write/manage：状态下拉 PATCH，订阅新增/停用（停用先确认）", async () => {
    const api = mountContactApi({
      capabilities: ["contact:read", "contact:write", "contact:manage"],
      page: { total: 1, items: [ENTERPRISE] },
    });
    renderPage(<ContactPage />, { route: "/contact" });

    fireEvent.click(await screen.findByRole("button", { name: "查看线索：起点鞋业" }));
    await chooseStatus("起点鞋业", "已成交");
    await waitFor(() => {
      const request = api.requests.find(
        (entry) =>
          entry.url.startsWith("/api/admin/contact/submissions/c-enterprise") &&
          entry.init.method === "PATCH",
      );
      if (!request) throw new Error("未发出状态更新请求");
      expect(JSON.parse(String(request.init.body))).toEqual({ status: "won" });
    });

    fireEvent.click(screen.getByRole("button", { name: "打开订阅邮箱" }));
    const emailInput = await screen.findByLabelText("新增订阅邮箱");
    fireEvent.change(emailInput, { target: { value: "new@example.com" } });
    fireEvent.click(screen.getByRole("button", { name: "添加" }));
    await waitFor(() => {
      const request = api.requests.find(
        (entry) => entry.url === "/api/admin/contact/subscriptions" && entry.init.method === "POST",
      );
      if (!request) throw new Error("未发出新增订阅请求");
      expect(JSON.parse(String(request.init.body))).toEqual({ email: "new@example.com" });
    });

    fireEvent.click(await screen.findByRole("button", { name: "停用订阅 ops@example.com" }));
    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText("停用订阅邮箱？")).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "停用" }));
    await waitFor(() => {
      const request = api.requests.find(
        (entry) =>
          entry.url.startsWith("/api/admin/contact/subscriptions/s-1") &&
          entry.init.method === "DELETE",
      );
      if (!request) throw new Error("未发出停用订阅请求");
    });
  });

  it("选中模式：按筛选计数导出，选中后只导出选中项", async () => {
    stubDownload();
    const api = mountContactApi({
      capabilities: ["contact:read", "contact:write"],
      page: { total: 2, items: [PERSONAL, ENTERPRISE] },
    });
    renderPage(<ContactPage />, { route: "/contact" });

    await screen.findByRole("button", { name: "查看线索：小王" });
    expect(screen.getByRole("button", { name: "导出当前筛选的 2 条线索" })).toBeEnabled();
    expect(screen.queryByText(/实时同步|15 秒轮询/)).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "选择" }));
    expect(await screen.findByText("0 条已选")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "导出选中" })).toBeDisabled();

    fireEvent.click(screen.getByRole("checkbox", { name: "选择线索：小王" }));
    expect(await screen.findByText("1 条已选")).toBeInTheDocument();
    expect(screen.getByRole("checkbox", { name: "全选本页线索" })).toHaveAttribute(
      "data-indeterminate",
    );
    await chooseExportFormat("导出选中", "CSV");
    await waitFor(() => {
      const request = api.requests.find((entry) => {
        const parsed = new URL(entry.url, "http://localhost");
        return (
          parsed.pathname === "/api/admin/contact/export" &&
          parsed.searchParams.get("ids") === "c-personal" &&
          parsed.searchParams.get("format") === "csv"
        );
      });
      if (!request) throw new Error("未发出选中导出请求");
    });

    fireEvent.click(screen.getByRole("checkbox", { name: "全选本页线索" }));
    expect(await screen.findByText("2 条已选")).toBeInTheDocument();
    expect(screen.getByRole("checkbox", { name: "取消全选本页" })).toBeChecked();
    fireEvent.click(screen.getByRole("button", { name: "退出选择模式" }));
    expect(await screen.findByRole("button", { name: "选择" })).toBeInTheDocument();
  });

  it("导出格式菜单：默认筛选带 format，多种格式各自请求并用 Content-Disposition 文件名下载", async () => {
    const { downloads } = stubDownload();
    const api = mountContactApi({
      capabilities: ["contact:read"],
      page: { total: 2, items: [PERSONAL, ENTERPRISE] },
    });
    renderPage(<ContactPage />, { route: "/contact?status=new&type=personal&q=小王" });

    await screen.findByRole("button", { name: "查看线索：小王" });
    const trigger = screen.getByRole("button", { name: "导出当前筛选的 2 条线索" });
    fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false });
    fireEvent.click(trigger);
    expect(await screen.findByRole("menuitem", { name: /^CSV 表格 · \.csv/ })).toBeInTheDocument();
    expect(screen.getByRole("menuitem", { name: /^Excel 工作簿 · \.xlsx/ })).toBeInTheDocument();
    expect(screen.getByRole("menuitem", { name: /^HTML 网页 · \.html/ })).toBeInTheDocument();
    expect(screen.getByRole("menuitem", { name: /^PDF 文档 · \.pdf/ })).toBeInTheDocument();
    expect(screen.getByRole("menuitem", { name: /^PNG 长图 · \.png/ })).toBeInTheDocument();
    fireEvent.keyDown(document.body, { key: "Escape" });

    await chooseExportFormat("导出当前筛选的 2 条线索", "Excel");
    await waitFor(() => {
      const request = api.requests.find((entry) => {
        const parsed = new URL(entry.url, "http://localhost");
        return (
          parsed.pathname === "/api/admin/contact/export" &&
          parsed.searchParams.get("format") === "xlsx" &&
          parsed.searchParams.get("status") === "new" &&
          parsed.searchParams.get("type") === "personal" &&
          parsed.searchParams.get("q") === "小王"
        );
      });
      if (!request) throw new Error("未发出 Excel 导出请求");
      expect((request.init.headers as Record<string, string>).Accept).toBe(
        "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
      );
    });
    await waitFor(() =>
      expect(downloads.map((entry) => entry.download)).toContain(
        "fde2e-leads-2026-12-21.xlsx",
      ),
    );

    await chooseExportFormat("导出当前筛选的 2 条线索", "PDF");
    await waitFor(() => {
      const request = api.requests.find((entry) => {
        const parsed = new URL(entry.url, "http://localhost");
        return (
          parsed.pathname === "/api/admin/contact/export" &&
          parsed.searchParams.get("format") === "pdf"
        );
      });
      if (!request) throw new Error("未发出 PDF 导出请求");
    });
    await waitFor(() =>
      expect(downloads.map((entry) => entry.download)).toContain(
        "fde2e-leads-2026-12-21.pdf",
      ),
    );
  });

  it("导出：没有线索时导出菜单触发器禁用", async () => {
    mountContactApi({
      capabilities: ["contact:read"],
      page: { total: 0, items: [] },
      stats: { total: 0, personal: 0, company: 0, byStatus: { new: 0, reached: 0, won: 0, archived: 0 } },
    });
    renderPage(<ContactPage />, { route: "/contact" });

    expect(await screen.findByText("还没有联系线索")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "导出当前筛选的 0 条线索" })).toBeDisabled();
  });

  it("标准分页页脚：PaginationFooter 经壳层 app-footer 渲染（范围/Select/真实链接），无内联 list-page-footer 残留", async () => {
    mountContactApi({
      capabilities: ["contact:read"],
      page: { total: 25, items: [PERSONAL, ENTERPRISE] },
      stats: {
        total: 25,
        personal: 13,
        company: 12,
        byStatus: { new: 5, reached: 6, won: 7, archived: 7 },
      },
    });
    renderPage(<ContactPage />, { route: "/contact" });
    await screen.findByRole("button", { name: "查看线索：小王" });
    /* 失败条件：若仍内联手写 ContactListPagination（按钮组在列表内、无 pagination-footer）→ 断言失败。 */
    const footer = document.querySelector<HTMLElement>('[data-slot="app-footer"]');
    expect(footer).not.toBeNull();
    const pagination = footer?.querySelector<HTMLElement>('[data-slot="pagination-footer"]');
    expect(pagination).not.toBeNull();
    expect(within(pagination!).getByText("第 1–20 条，共 25 条")).toBeInTheDocument();
    expect(within(pagination!).getByLabelText("每页条数")).toBeInTheDocument();
    const page2 = within(pagination!).getByLabelText("第 2 页");
    expect(page2.tagName).toBe("A");
    expect(page2).toHaveAttribute("href", "/contact?page=2");
    /* 仅壳层页脚一份分页，内容区无旧内联分页条。 */
    expect(screen.getAllByRole("button", { name: "上一页" })).toHaveLength(1);
    expect(document.querySelector('[data-slot="list-page-footer"]')).toBeNull();
  });

  it("390 窄屏阅读态：列表容器隐藏时不分页页脚（不渲染/不注册 app-footer），返回列表后恢复", async () => {
    mountMobileViewport();
    const api = mountContactApi({
      capabilities: ["contact:read"],
      page: { total: 25, items: [PERSONAL, ENTERPRISE] },
      stats: {
        total: 25,
        personal: 13,
        company: 12,
        byStatus: { new: 5, reached: 6, won: 7, archived: 7 },
      },
    });
    renderPage(<ContactPage />, { route: "/contact" });

    /* 列表态（未选中）：有壳层分页页脚，可点下一页并请求 page=2。 */
    expect(await screen.findByRole("button", { name: "查看线索：小王" })).toBeInTheDocument();
    const listFooter = document.querySelector<HTMLElement>('[data-slot="app-footer"]');
    expect(listFooter).not.toBeNull();
    expect(listFooter?.querySelector('[data-slot="pagination-footer"]')).not.toBeNull();
    fireEvent.click(within(listFooter!).getByRole("button", { name: "下一页" }));
    await waitFor(() =>
      expect(
        api.calls.some((url) => new URL(url, "http://localhost").searchParams.get("page") === "2"),
      ).toBe(true),
    );

    /* 进入阅读态：列表容器隐藏 → 页脚必须整件卸载（不能只靠 CSS 隐藏留下可点的空页脚）。 */
    fireEvent.click(screen.getByRole("button", { name: "查看线索：小王" }));
    expect(await screen.findByRole("heading", { name: "小王" })).toBeInTheDocument();
    await waitFor(() => expect(document.querySelector('[data-slot="app-footer"]')).toBeNull());
    expect(document.querySelector('[data-slot="pagination-footer"]')).toBeNull();
    expect(screen.queryByRole("button", { name: "下一页" })).toBeNull();
    /* 阅读态返回按钮仍可见（窄屏）。 */
    expect(screen.getByRole("button", { name: "返回线索列表" })).toBeInTheDocument();

    /* 返回列表态：页脚恢复注册并可翻页。 */
    fireEvent.click(screen.getByRole("button", { name: "返回线索列表" }));
    await waitFor(() =>
      expect(document.querySelector('[data-slot="app-footer"] [data-slot="pagination-footer"]')).not.toBeNull(),
    );
    const restored = document.querySelector<HTMLElement>('[data-slot="app-footer"]')!;
    fireEvent.click(within(restored).getByRole("button", { name: "上一页" }));
    await waitFor(() =>
      expect(
        api.calls.filter((url) => new URL(url, "http://localhost").searchParams.get("page") === "1").length,
      ).toBeGreaterThan(0),
    );
  });

  it("容器宽度判据：容器 <640 且已选中 → 列表栏隐藏且无 app-footer；容器 ≥640（视口 640–959）→ 列表栏与页脚保留", async () => {
    const originalObserver = globalThis.ResizeObserver;
    const observers: Array<{
      callback: ResizeObserverCallback;
      observe: ReturnType<typeof vi.fn>;
      disconnect: ReturnType<typeof vi.fn>;
    }> = [];
    class FakeResizeObserver {
      callback: ResizeObserverCallback;
      observe = vi.fn();
      disconnect = vi.fn();
      constructor(callback: ResizeObserverCallback) {
        this.callback = callback;
        observers.push(this);
      }
    }
    vi.stubGlobal("ResizeObserver", FakeResizeObserver);
    const emitWidth = (width: number) => {
      const observer = observers.at(-1);
      if (!observer) throw new Error("ResizeObserver 未挂载");
      const workspace = document.querySelector<HTMLElement>('[data-slot="contact-workspace"]');
      if (!workspace) throw new Error("workspace 未挂载");
      workspace.getBoundingClientRect = () =>
        ({ width, height: 700, top: 0, left: 0, right: width, bottom: 700, x: 0, y: 0, toJSON: () => ({}) }) as DOMRect;
      observer.callback(
        [{ target: workspace, contentRect: { width, height: 700 } } as unknown as ResizeObserverEntry],
        observer as unknown as ResizeObserver,
      );
    };
    try {
      mountContactApi({
        capabilities: ["contact:read"],
        page: { total: 25, items: [PERSONAL, ENTERPRISE] },
        stats: {
          total: 25,
          personal: 13,
          company: 12,
          byStatus: { new: 5, reached: 6, won: 7, archived: 7 },
        },
      });
      renderPage(<ContactPage />, { route: "/contact" });
      expect(await screen.findByRole("button", { name: "查看线索：小王" })).toBeInTheDocument();
      /* 容器 ≥640（视口 640–959 侧栏占 288px 后容器仍 ≥640）：选中后列表与页脚保留。 */
      emitWidth(240);
      fireEvent.click(screen.getByRole("button", { name: "查看线索：小王" }));
      expect(await screen.findByRole("heading", { name: "小王" })).toBeInTheDocument();
      await waitFor(() =>
        expect(document.querySelector('[data-slot="contact-list-pane"]')).toHaveAttribute(
          "data-list-pane-hidden",
          "true",
        ),
      );
      expect(document.querySelector('[data-slot="app-footer"]')).toBeNull();
      emitWidth(640);
      expect(await screen.findByRole("heading", { name: "小王" })).toBeInTheDocument();
      await waitFor(() =>
        expect(document.querySelector('[data-slot="contact-list-pane"]')).not.toHaveAttribute(
          "data-list-pane-hidden",
        ),
      );
      expect(document.querySelector('[data-slot="app-footer"] [data-slot="pagination-footer"]')).not.toBeNull();

      /* 容器 <640（视口 640–671 或 768–959 侧栏占位后容器更窄）：列表栏隐藏 → 页脚同步卸载。 */
      emitWidth(639);
      await waitFor(() =>
        expect(document.querySelector('[data-slot="contact-list-pane"]')).toHaveAttribute(
          "data-list-pane-hidden",
          "true",
        ),
      );
      expect(document.querySelector('[data-slot="app-footer"]')).toBeNull();
      expect(document.querySelector('[data-slot="pagination-footer"]')).toBeNull();

      /* 容器回到 ≥640：列表栏与页脚恢复。 */
      emitWidth(641);
      await waitFor(() =>
        expect(document.querySelector('[data-slot="contact-list-pane"]')).not.toHaveAttribute(
          "data-list-pane-hidden",
        ),
      );
      await waitFor(() =>
        expect(document.querySelector('[data-slot="app-footer"] [data-slot="pagination-footer"]')).not.toBeNull(),
      );
    } finally {
      vi.stubGlobal("ResizeObserver", originalObserver);
    }
  });

  it("URL 直达：?page=2&pageSize=10 首屏请求同页参数，页脚显示第 11–20 条并保留链接语义", async () => {
    const api = mountContactApi({
      capabilities: ["contact:read"],
      page: { total: 45, items: [PERSONAL, ENTERPRISE] },
      stats: {
        total: 45,
        personal: 20,
        company: 25,
        byStatus: { new: 10, reached: 10, won: 10, archived: 15 },
      },
    });
    renderPage(<ContactPage />, { route: "/contact?page=2&pageSize=10" });
    expect(await screen.findByRole("button", { name: "查看线索：小王" })).toBeInTheDocument();
    await waitFor(() =>
      expect(
        api.calls.some((url) => {
          const params = new URL(url, "http://localhost").searchParams;
          return params.get("page") === "2" && params.get("pageSize") === "10";
        }),
      ).toBe(true),
    );
    const pagination = document.querySelector<HTMLElement>(
      '[data-slot="app-footer"] [data-slot="pagination-footer"]',
    );
    expect(pagination).not.toBeNull();
    expect(within(pagination!).getByText("第 11–20 条，共 45 条")).toBeInTheDocument();
    expect(within(pagination!).getByLabelText("第 1 页")).toHaveAttribute("href", "/contact?pageSize=10");
    expect(within(pagination!).getByLabelText("第 3 页")).toHaveAttribute(
      "href",
      "/contact?page=3&pageSize=10",
    );
  });

  it("筛选/搜索/分页与 URL 同步", async () => {
    const api = mountContactApi({
      capabilities: ["contact:read"],
      page: { total: 25, items: [PERSONAL, ENTERPRISE] },
      stats: {
        total: 25,
        personal: 13,
        company: 12,
        byStatus: { new: 5, reached: 6, won: 7, archived: 7 },
      },
    });
    renderPage(<ContactPage />, { route: "/contact" });

    await screen.findByRole("button", { name: "查看线索：小王" });

    const statusNav = screen.getByRole("navigation", { name: "线索箱" });
    fireEvent.click(within(statusNav).getByRole("button", { name: /未处理/ }));
    await waitFor(() =>
      expect(
        api.calls.some((url) => {
          const params = new URL(url, "http://localhost").searchParams;
          return params.get("pageSize") === "20" && params.get("status") === "new";
        }),
      ).toBe(true),
    );

    fireEvent.change(screen.getByLabelText("搜索联系线索"), { target: { value: "小王" } });
    await waitFor(
      () =>
        expect(
          api.calls.some(
            (url) => new URL(url, "http://localhost").searchParams.get("q") === "小王",
          ),
        ).toBe(true),
      { timeout: 2_000 },
    );

    fireEvent.click(screen.getByRole("button", { name: "下一页" }));
    await waitFor(() =>
      expect(
        api.calls.some(
          (url) => new URL(url, "http://localhost").searchParams.get("page") === "2",
        ),
      ).toBe(true),
    );
  });
});
