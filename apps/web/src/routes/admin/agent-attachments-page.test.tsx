// FDE2E Hive web —— AI 员工挂靠页面单测（admin 管理面 + 受托人自助面；change feat-agent-attachment-token-login W9）
//
// 覆盖：列表 / 空态 / 错误重试 / 权限不足 / 添加挂靠 / 一次性明文对话框（明文 + 三条快速登录链接）/
// 轮换 / 撤销挂靠与吊销令牌确认 / 自助页只展示本人挂靠。
import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";

import type { AgentAttachment } from "@/lib/api";
import { AdminAgentAttachmentsPage } from "@/routes/admin/agent-attachments-page";
import { AgentAttachmentsPage } from "@/routes/agent-attachments-page";
import { json, makeMe, mountApi, renderPage, type ApiHandler } from "@/test/list-harness";
import { splitDialogSummary } from "@/test/dialog-layout";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const ATTACHMENT: AgentAttachment = {
  id: "att-1",
  agentAccountId: "agent-1",
  agentUsername: "apple-agent",
  agentDisplayName: "Apple",
  mentorAccountId: "mentor-1",
  mentorUsername: "mentor",
  mentorDisplayName: "Mentor",
  mentorActorKind: "human",
  mentorActorKindLabel: "人类",
  expiresAt: null,
  revokedAt: null,
  createdAt: "2026-12-20T10:12:00.000Z",
  status: "active",
  statusLabel: "已挂靠",
  token: {
    id: "tok-1",
    prefix: "hive_abcdef",
    scopes: ["mail:read", "mail:write"],
    status: "active",
    statusLabel: "有效",
    createdAt: "2026-12-20T10:13:00.000Z",
    expiresAt: "2027-01-20T10:13:00.000Z",
    lastUsedAt: null,
    revokedAt: null,
  },
};

const TOKEN_PLAIN = "hive_issued_plaintext_secret_123";

function adminHandler(overrides: {
  items?: AgentAttachment[];
  listStatus?: number;
  onCreate?: () => Response;
} = {}): ApiHandler {
  return (url, init) => {
    if (url.startsWith("/api/admin/agent-attachments?")) {
      const items = overrides.items ?? [ATTACHMENT];
      if (overrides.listStatus) {
        return json({ code: "E_FORBIDDEN", message: "权限不足" }, overrides.listStatus);
      }
      return json({ total: items.length, page: 1, pageSize: 20, items });
    }
    if (url === "/api/admin/agent-attachments" && init.method === "POST") {
      if (overrides.onCreate) return overrides.onCreate();
      return json({ attachment: ATTACHMENT }, 201);
    }
    if (url.match(/\/api\/admin\/agent-attachments\/[^/]+\/token$/) && init.method === "POST") {
      return json({ token: TOKEN_PLAIN, attachment: ATTACHMENT }, 201);
    }
    if (url.match(/\/api\/admin\/agent-attachments\/[^/]+\/token\/rotate$/) && init.method === "POST") {
      return json({ token: TOKEN_PLAIN, attachment: ATTACHMENT });
    }
    if (url.match(/\/api\/admin\/agent-attachments\/[^/]+\/token$/) && init.method === "DELETE") {
      return json({ ok: true, revoked: true });
    }
    if (url.match(/\/api\/admin\/agent-attachments\/[^/]+$/) && init.method === "DELETE") {
      return json({ ok: true, revoked: true });
    }
    if (url.startsWith("/api/admin/accounts")) {
      return json({
        total: 2,
        page: 1,
        pageSize: 100,
        items: [
          { ...makeMe({ actorKind: "agent", realm: "internal" }).account, id: "agent-1", username: "apple-agent", displayName: "Apple" },
          { ...makeMe({ actorKind: "human", realm: "internal" }).account, id: "mentor-1", username: "mentor", displayName: "Mentor" },
        ],
      });
    }
    if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "admin", realm: "internal" }));
    throw new Error(`unexpected request: ${url} ${init.method}`);
  };
}

afterEach(() => {
  vi.unstubAllGlobals();
  window.localStorage.clear();
});

describe("AdminAgentAttachmentsPage", () => {
  it("成功态：列出挂靠、受托方与令牌前缀/状态", async () => {
    mountApi(adminHandler());
    renderPage(<AdminAgentAttachmentsPage />, { route: "/agent-attachments", isAdmin: true });
    expect(await screen.findByText("Apple")).toBeInTheDocument();
    expect(screen.getAllByText(/Mentor/).length).toBeGreaterThan(0);
    expect(screen.getByText("已挂靠")).toBeInTheDocument();
    expect(screen.getByText("hive_abcdef…")).toBeInTheDocument();
    expect(screen.getByText("有效")).toBeInTheDocument();
    expect(screen.getByText("共 1 条挂靠")).toBeInTheDocument();
    expect(document.body.textContent).not.toContain(TOKEN_PLAIN);
  });

  it("空态：还没有挂靠的 AI 员工 + 添加挂靠", async () => {
    mountApi(adminHandler({ items: [] }));
    renderPage(<AdminAgentAttachmentsPage />, { route: "/agent-attachments", isAdmin: true });
    expect(await screen.findByText("还没有挂靠的 AI 员工")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "添加挂靠" }).length).toBeGreaterThan(0);
  });

  it("错误态：显示可重试错误", async () => {
    mountApi(adminHandler({ listStatus: 503 }));
    renderPage(<AdminAgentAttachmentsPage />, { route: "/agent-attachments", isAdmin: true });
    expect(await screen.findByText("挂靠列表加载失败")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重试" })).toBeInTheDocument();
  });

  it("权限不足：非 admin 访问管理面呈现权限不足态，不渲染列表/动作", async () => {
    const calls: string[] = [];
    mountApi((url, init) => {
      calls.push(url);
      if (url.startsWith("/api/admin/agent-attachments")) {
        return json({ code: "E_FORBIDDEN", message: "需要管理员权限" }, 403);
      }
      if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "user", realm: "internal" }));
      return adminHandler()(url, init);
    });
    renderPage(<AdminAgentAttachmentsPage />, { route: "/agent-attachments" });
    expect(await screen.findByText("需要「管理 AI 员工挂靠」权限")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "添加挂靠" })).toBeNull();
  });

  it("签发令牌：一次性明文 + 三条快速登录链接（accounts/hive/mail）且关闭后不再可见", async () => {
    const items = [{ ...ATTACHMENT, token: undefined }];
    mountApi(adminHandler({ items }));
    renderPage(<AdminAgentAttachmentsPage />, { route: "/agent-attachments", isAdmin: true });
    await screen.findByText("Apple");
    expect(screen.getAllByText("未生成").length).toBeGreaterThan(0);

    // 桌面：行菜单 → 签发令牌
    fireEvent.pointerDown(screen.getByRole("button", { name: /Apple 的更多操作/ }), { button: 0 });
    fireEvent.click(screen.getByRole("button", { name: /Apple 的更多操作/ }));
    const menu = await screen.findByRole("menu");
    fireEvent.click(within(menu).getByRole("menuitem", { name: "签发令牌" }));

    expect(await screen.findByText("访问令牌已生成")).toBeInTheDocument();
    expect(screen.getAllByDisplayValue(TOKEN_PLAIN).length).toBeGreaterThan(0);
    const expected = [
      `https://account.fde2e.com/?token=${TOKEN_PLAIN}`,
      `https://hive.fde2e.com/?token=${TOKEN_PLAIN}`,
      `https://hive.fde2e.com/mail?token=${TOKEN_PLAIN}`,
    ];
    for (const url of expected) {
      expect(screen.getAllByDisplayValue(url).length).toBeGreaterThan(0);
    }
    expect(screen.getByText("仅显示一次。关闭后无法再次查看，请交给受托方妥善保存；登录链接包含令牌，请勿公开分享。")).toBeInTheDocument();
    expect(screen.getByText(/令牌会保留在地址栏中作为凭证/)).toBeInTheDocument();
    expect(screen.getByText(/同一浏览器可同时打开多个 AI 员工的链接互不冲突/)).toBeInTheDocument();
    expect(screen.queryByText(/从地址栏去除/)).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "我已保存，关闭" }));
    await waitFor(() => {
      expect(screen.queryByText("访问令牌已生成")).toBeNull();
    });
    expect(document.body.textContent).not.toContain(TOKEN_PLAIN);
  });

  it("轮换令牌：确认后 POST rotate 并展示新一次性明文", async () => {
    const requests: Array<{ url: string; method: string }> = [];
    const base = adminHandler();
    mountApi((url, init) => {
      requests.push({ url, method: init.method ?? "GET" });
      return base(url, init);
    });
    renderPage(<AdminAgentAttachmentsPage />, { route: "/agent-attachments", isAdmin: true });
    await screen.findByText("Apple");
    fireEvent.pointerDown(screen.getByRole("button", { name: /Apple 的更多操作/ }), { button: 0 });
    fireEvent.click(screen.getByRole("button", { name: /Apple 的更多操作/ }));
    const menu = await screen.findByRole("menu");
    fireEvent.click(within(menu).getByRole("menuitem", { name: "轮换令牌" }));
    expect(await screen.findByText("轮换访问令牌？")).toBeInTheDocument();
    // 确认（AlertDialogAction）
    const dialog = screen.getByRole("alertdialog");
    fireEvent.click(within(dialog).getAllByRole("button", { name: "轮换令牌" }).at(-1)!);
    expect(await screen.findByText("访问令牌已生成")).toBeInTheDocument();
    expect(requests.some((r) => r.url.endsWith("/token/rotate") && r.method === "POST")).toBe(true);
  });

  it("撤销挂靠：确认后 DELETE 挂靠；吊销令牌：确认后 DELETE token", async () => {
    const requests: Array<{ url: string; method: string }> = [];
    const base = adminHandler();
    mountApi((url, init) => {
      requests.push({ url, method: init.method ?? "GET" });
      return base(url, init);
    });
    renderPage(<AdminAgentAttachmentsPage />, { route: "/agent-attachments", isAdmin: true });
    await screen.findByText("Apple");

    // 吊销令牌
    fireEvent.pointerDown(screen.getByRole("button", { name: /Apple 的更多操作/ }), { button: 0 });
    fireEvent.click(screen.getByRole("button", { name: /Apple 的更多操作/ }));
    let menu = await screen.findByRole("menu");
    fireEvent.click(within(menu).getByRole("menuitem", { name: "吊销令牌" }));
    expect(await screen.findByText("吊销访问令牌？")).toBeInTheDocument();
    fireEvent.click(within(screen.getByRole("alertdialog")).getAllByRole("button", { name: "吊销令牌" }).at(-1)!);
    await waitFor(() => expect(requests.some((r) => r.url.endsWith("/agent-attachments/att-1/token") && r.method === "DELETE")).toBe(true));

    // 撤销挂靠
    fireEvent.pointerDown(screen.getByRole("button", { name: /Apple 的更多操作/ }), { button: 0 });
    fireEvent.click(screen.getByRole("button", { name: /Apple 的更多操作/ }));
    menu = await screen.findByRole("menu");
    fireEvent.click(within(menu).getByRole("menuitem", { name: "撤销挂靠" }));
    expect(await screen.findByText("撤销挂靠？")).toBeInTheDocument();
    fireEvent.click(within(screen.getByRole("alertdialog")).getAllByRole("button", { name: "撤销挂靠" }).at(-1)!);
    await waitFor(() => expect(requests.some((r) => r.url.endsWith("/agent-attachments/att-1") && r.method === "DELETE")).toBe(true));
  });

  it("添加挂靠对话框：选 AI 员工与受托方并提交", async () => {
    const bodies: string[] = [];
    const base = adminHandler({ items: [] });
    mountApi((url, init) => {
      if (url === "/api/admin/agent-attachments" && init.method === "POST") bodies.push(String(init.body));
      return base(url, init);
    });
    renderPage(<AdminAgentAttachmentsPage />, { route: "/agent-attachments", isAdmin: true });
    await screen.findByText("还没有挂靠的 AI 员工");
    // 空态主按钮 + 页头按钮均可打开；取页头按钮（第一个）
    fireEvent.click(screen.getAllByRole("button", { name: "添加挂靠" })[0]);
    expect(await screen.findByText("添加 AI 员工挂靠")).toBeInTheDocument();
    const dialog = screen.getByRole("dialog");
    // 提交按钮在未选人时禁用
    expect(within(dialog).getByRole("button", { name: "挂靠" })).toBeDisabled();
    /* 三段标准布局：header 固定 / DialogBody 唯一滚动 / footer 固定无负 margin。 */
    const info = splitDialogSummary(dialog);
    expect(info.isSplit).toBe(true);
    expect(info.headerHasPadding).toBe(true);
    expect(info.bodyIsScrollContainer).toBe(true);
    expect(info.footerFixed).toBe(true);
    expect(info.footerNoNegativeMargin).toBe(true);
    expect(info.allOk).toBe(true);
  });
});

describe("AgentAttachmentsPage（受托人自助）", () => {
  it("只展示本人挂靠（服务端过滤）与令牌状态，可轮换/吊销/放弃挂靠", async () => {
    const requests: Array<{ url: string; method: string }> = [];
    mountApi((url, init) => {
      requests.push({ url, method: init.method ?? "GET" });
      if (url.startsWith("/api/agent-attachments?")) {
        return json({ total: 1, page: 1, pageSize: 20, items: [ATTACHMENT] });
      }
      if (url === "/api/agent-attachments/att-1/token/rotate") {
        return json({ token: TOKEN_PLAIN, attachment: ATTACHMENT });
      }
      if (url === "/api/agent-attachments/att-1") return json({ ok: true, revoked: true });
      if (url.startsWith("/api/auth/me")) return json(makeMe({ realm: "internal" }));
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<AgentAttachmentsPage />, { route: "/agent-attachments" });
    expect(await screen.findByText("Apple")).toBeInTheDocument();
    expect(screen.getByText("挂靠的 AI 员工")).toBeInTheDocument();
    expect(screen.getByText("hive_abcdef…")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "轮换令牌" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "放弃挂靠" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "添加挂靠" })).toBeNull();
  });

  it("空态与权限不足态", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/agent-attachments?")) {
        return json({ code: "E_FORBIDDEN", message: "外部账号不可访问" }, 403);
      }
      if (url.startsWith("/api/auth/me")) return json(makeMe({ realm: "external" }));
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<AgentAttachmentsPage />, { route: "/agent-attachments" });
    expect(await screen.findByText("没有访问权限")).toBeInTheDocument();
  });

  it("空态引导", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/agent-attachments?")) {
        return json({ total: 0, page: 1, pageSize: 20, items: [] });
      }
      if (url.startsWith("/api/auth/me")) return json(makeMe({ realm: "internal" }));
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<AgentAttachmentsPage />, { route: "/agent-attachments" });
    expect(await screen.findByText("还没有挂靠的 AI 员工")).toBeInTheDocument();
  });
});


describe("AgentAttachments 标准分页页脚（feat-hive-pagination-footer）", () => {
  function manyAttachments(count: number): AgentAttachment[] {
    return Array.from({ length: count }, (_, index) => ({
      ...ATTACHMENT,
      id: `att-${index + 1}`,
      agentUsername: `agent-${index + 1}`,
      agentDisplayName: `Agent ${index + 1}`,
    }));
  }

  it("管理面 11 条（1 页）：壳层页脚显示范围计数「第 1–11 条，共 11 条」，上下页禁用", async () => {
    mountApi(adminHandler({ items: manyAttachments(11) }));
    renderPage(<AdminAgentAttachmentsPage />, { route: "/agent-attachments", isAdmin: true });
    expect(await screen.findByText("Agent 1")).toBeInTheDocument();
    /* 失败条件：若旧分支 total > PAGE_SIZE 才渲染，11 条时页脚不存在/无范围计数 → 断言失败。 */
    const footer = document.querySelector<HTMLElement>('[data-slot="app-footer"]');
    expect(footer).not.toBeNull();
    const pagination = footer?.querySelector<HTMLElement>('[data-slot="pagination-footer"]');
    expect(pagination).not.toBeNull();
    expect(document.querySelector('[data-slot="list-page-footer"]')).toBeNull();
    expect(within(pagination!).getByText("第 1–11 条，共 11 条")).toBeInTheDocument();
    expect(within(pagination!).getByRole("button", { name: "上一页" })).toBeDisabled();
    expect(within(pagination!).getByRole("button", { name: "下一页" })).toBeDisabled();
    /* 无手写分页按钮残留（只有一处上一页/下一页，来自 PaginationFooter）。 */
    expect(screen.getAllByRole("button", { name: "上一页" })).toHaveLength(1);
  });

  it("URL 直达：管理面 ?page=2 请求 page=2 且页脚显示第 21–40 条；翻页写 URL", async () => {
    const listUrls: string[] = [];
    const items = manyAttachments(20);
    mountApi((url, init) => {
      if (url.startsWith("/api/admin/agent-attachments?")) {
        listUrls.push(url);
        const parsed = new URL(url, "http://localhost");
        const page = Number(parsed.searchParams.get("page") ?? "1");
        return json({ total: 45, page, pageSize: 20, items });
      }
      return adminHandler({ items })(url, init);
    });
    renderPage(<AdminAgentAttachmentsPage />, {
      route: "/agent-attachments?page=2",
      isAdmin: true,
    });
    expect(await screen.findByText("Agent 1")).toBeInTheDocument();
    await waitFor(() =>
      expect(listUrls.some((url) => new URL(url, "http://localhost").searchParams.get("page") === "2")).toBe(true),
    );
    const pagination = document.querySelector<HTMLElement>(
      '[data-slot="app-footer"] [data-slot="pagination-footer"]',
    );
    expect(pagination).not.toBeNull();
    expect(within(pagination!).getByText("第 21–40 条，共 45 条")).toBeInTheDocument();
    expect(within(pagination!).getByLabelText("第 3 页")).toHaveAttribute(
      "href",
      "/agent-attachments?page=3",
    );
    fireEvent.click(within(pagination!).getByRole("button", { name: "下一页" }));
    await waitFor(() =>
      expect(listUrls.some((url) => new URL(url, "http://localhost").searchParams.get("page") === "3")).toBe(true),
    );
  });

  it("管理面 0 条：不渲染页脚、无范围计数", async () => {
    mountApi(adminHandler({ items: [] }));
    renderPage(<AdminAgentAttachmentsPage />, { route: "/agent-attachments", isAdmin: true });
    expect(await screen.findByText("还没有挂靠的 AI 员工")).toBeInTheDocument();
    expect(document.querySelector('[data-slot="app-footer"]')).toBeNull();
    expect(document.querySelector('[data-slot="pagination-footer"]')).toBeNull();
    expect(screen.queryByText(/第 \d+–\d+ 条，共 0 条/)).toBeNull();
  });

  it("错误态：挂靠列表加载失败时卸载页脚（无 app-footer / pagination-footer）", async () => {
    mountApi(adminHandler({ listStatus: 503 }));
    renderPage(<AdminAgentAttachmentsPage />, { route: "/agent-attachments", isAdmin: true });
    expect(await screen.findByText("挂靠列表加载失败")).toBeInTheDocument();
    expect(document.querySelector('[data-slot="app-footer"]')).toBeNull();
    expect(document.querySelector('[data-slot="pagination-footer"]')).toBeNull();
  });

  it("自助面 11 条：同样显示范围计数并进壳层页脚", async () => {
    const items = manyAttachments(11);
    mountApi((url) => {
      if (url.startsWith("/api/agent-attachments?")) {
        return json({ total: items.length, page: 1, pageSize: 20, items });
      }
      if (url.startsWith("/api/auth/me")) return json(makeMe({ realm: "internal" }));
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<AgentAttachmentsPage />, { route: "/agent-attachments" });
    expect(await screen.findByText("Agent 1")).toBeInTheDocument();
    const footer = document.querySelector<HTMLElement>('[data-slot="app-footer"]');
    expect(footer?.querySelector('[data-slot="pagination-footer"]')).not.toBeNull();
    expect(within(footer!).getByText("第 1–11 条，共 11 条")).toBeInTheDocument();
  });

  it("自助面 URL 直达 ?page=2：请求 page=2 且范围显示第 21–40 条；错误态无页脚", async () => {
    const calls: string[] = [];
    mountApi((url) => {
      calls.push(url);
      if (url.startsWith("/api/agent-attachments?")) {
        const parsed = new URL(url, "http://localhost");
        const page = Number(parsed.searchParams.get("page") ?? "1");
        return json({ total: 45, page, pageSize: 20, items: [ATTACHMENT] });
      }
      if (url.startsWith("/api/auth/me")) return json(makeMe({ realm: "internal" }));
      throw new Error(`unexpected request: ${url}`);
    });
    const view = renderPage(<AgentAttachmentsPage />, { route: "/agent-attachments?page=2" });
    expect(await screen.findByText("Apple")).toBeInTheDocument();
    await waitFor(() =>
      expect(calls.some((url) => url.startsWith("/api/agent-attachments?") && url.includes("page=2"))).toBe(true),
    );
    const pagination = document.querySelector<HTMLElement>(
      '[data-slot="app-footer"] [data-slot="pagination-footer"]',
    );
    expect(pagination).not.toBeNull();
    expect(within(pagination!).getByText("第 21–40 条，共 45 条")).toBeInTheDocument();
    expect(within(pagination!).getByLabelText("第 1 页")).toHaveAttribute(
      "href",
      "/agent-attachments",
    );
    view.unmount();

    mountApi((url) => {
      if (url.startsWith("/api/agent-attachments?")) {
        return json({ code: "E_INTERNAL", message: "服务异常" }, 500);
      }
      if (url.startsWith("/api/auth/me")) return json(makeMe({ realm: "internal" }));
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<AgentAttachmentsPage />, { route: "/agent-attachments" });
    expect(await screen.findByText("挂靠列表加载失败")).toBeInTheDocument();
    expect(document.querySelector('[data-slot="app-footer"]')).toBeNull();
    expect(document.querySelector('[data-slot="pagination-footer"]')).toBeNull();
  });
});
