import { describe, expect, it } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { useLocation } from "react-router";

import type { Mailbox } from "@/lib/api";
import { AdminMailboxesPage } from "@/routes/admin/mailboxes-page";
import { json, makeMe, mountApi, renderPage } from "@/test/list-harness";

function makeMailbox(overrides: Partial<Mailbox> = {}): Mailbox {
  return {
    id: "mb-1",
    address: "alice@fde2e.com",
    localPart: "alice",
    domain: "fde2e.com",
    ownerType: "account",
    ownerAccountId: "u-1",
    ownerUsername: "alice",
    ownerDisplayName: "Alice",
    displayName: "Alice",
    status: "active",
    quotaBytes: 512 * 1024 * 1024,
    usedBytes: 0,
    passwordSetAt: null,
    createdAt: "2026-12-01T07:00:00.000Z",
    ...overrides,
  };
}

const health = {
  enabled: true,
  engineOk: true,
  spfOk: true,
  dmarcOk: true,
  relayConfigured: false,
  pendingJobs: 0,
  failedJobs: 0,
  mxHost: "mail.fde2e.com",
  memoryAllocBytes: 128 * 1024 * 1024,
  memoryUsedBytes: 96 * 1024 * 1024,
  memorySysBytes: 160 * 1024 * 1024,
  memoryLimitBytes: 512 * 1024 * 1024,
  memoryWarning: false,
};

function adminMe() {
  return makeMe({ role: "admin" });
}

describe("AdminMailboxesPage", () => {
  it("列表 + 健康条", async () => {
    mountApi((url) => {
      if (url === "/api/auth/me") return json(adminMe());
      if (url.startsWith("/api/admin/mailboxes?")) {
        return json({ total: 1, page: 1, pageSize: 20, items: [makeMailbox()] });
      }
      if (url === "/api/admin/mail/health") return json(health);
      if (url.startsWith("/api/admin/accounts?")) {
        return json({ total: 0, page: 1, pageSize: 100, items: [] });
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    renderPage(<AdminMailboxesPage />, { route: "/mailboxes", isAdmin: true });

    expect(await screen.findByText("alice@fde2e.com")).toBeInTheDocument();
    expect(await screen.findByText("引擎正常")).toBeInTheDocument();
    expect(screen.getByText(/MX：mail\.fde2e\.com/)).toBeInTheDocument();
    expect(screen.getByText("内存：96 MiB / 512 MiB")).toBeInTheDocument();
  });

  it("健康条：内存字段缺失时不显示占位值", async () => {
    mountApi((url) => {
      if (url === "/api/auth/me") return json(adminMe());
      if (url.startsWith("/api/admin/mailboxes?")) {
        return json({ total: 1, page: 1, pageSize: 20, items: [makeMailbox()] });
      }
      if (url === "/api/admin/mail/health") {
        return json({
          enabled: true,
          engineOk: true,
          spfOk: true,
          dmarcOk: true,
          relayConfigured: false,
          pendingJobs: 0,
          failedJobs: 0,
          mxHost: "mail.fde2e.com",
        });
      }
      if (url.startsWith("/api/admin/accounts?")) {
        return json({ total: 0, page: 1, pageSize: 100, items: [] });
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    renderPage(<AdminMailboxesPage />, { route: "/mailboxes", isAdmin: true });

    expect(await screen.findByText("引擎正常")).toBeInTheDocument();
    expect(screen.queryByText(/内存：/)).toBeNull();
  });

  it("健康条：内存告警用 destructive 样式", async () => {
    mountApi((url) => {
      if (url === "/api/auth/me") return json(adminMe());
      if (url.startsWith("/api/admin/mailboxes?")) {
        return json({ total: 1, page: 1, pageSize: 20, items: [makeMailbox()] });
      }
      if (url === "/api/admin/mail/health") {
        return json({
          ...health,
          memoryAllocBytes: 128 * 1024 * 1024,
          memoryUsedBytes: 500 * 1024 * 1024,
          memoryLimitBytes: 512 * 1024 * 1024,
          memoryWarning: true,
        });
      }
      if (url.startsWith("/api/admin/accounts?")) {
        return json({ total: 0, page: 1, pageSize: 100, items: [] });
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    renderPage(<AdminMailboxesPage />, { route: "/mailboxes", isAdmin: true });

    const memory = await screen.findByText("内存：500 MiB / 512 MiB（接近上限）");
    expect(memory.closest("span")).toHaveClass("text-destructive");
  });

  it("空态：引导开通第一个邮箱", async () => {
    mountApi((url) => {
      if (url === "/api/auth/me") return json(adminMe());
      if (url.startsWith("/api/admin/mailboxes?")) {
        return json({ total: 0, page: 1, pageSize: 20, items: [] });
      }
      if (url === "/api/admin/mail/health") return json(health);
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    renderPage(<AdminMailboxesPage />, { route: "/mailboxes", isAdmin: true });

    expect(await screen.findByText("还没有工作邮箱")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: /新建邮箱/ }).length).toBeGreaterThan(0);
  });

  it("筛选无结果：给出清除筛选", async () => {
    mountApi((url) => {
      if (url === "/api/auth/me") return json(adminMe());
      if (url.startsWith("/api/admin/mailboxes?")) {
        return json({ total: 0, page: 1, pageSize: 20, items: [] });
      }
      if (url === "/api/admin/mail/health") return json(health);
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    renderPage(<AdminMailboxesPage />, { route: "/mailboxes?status=suspended", isAdmin: true });

    expect(await screen.findByText("没有匹配的邮箱")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "清除筛选" })).toBeInTheDocument();
  });

  it("设置密码（随机）：请求体只含 mode，不把路径 id 混进 body", async () => {
    const api = mountApi((url, init) => {
      if (url === "/api/auth/me") return json(adminMe());
      if (url.startsWith("/api/admin/mailboxes?")) {
        return json({ total: 1, page: 1, pageSize: 20, items: [makeMailbox()] });
      }
      if (url === "/api/admin/mail/health") return json(health);
      if (url === "/api/admin/mailboxes/mb-1/reset-password" && init.method === "POST") {
        const body = JSON.parse(String(init.body)) as Record<string, unknown>;
        if ("id" in body) {
          return json({ code: "E_VALIDATION", message: "请求参数校验失败" }, 422);
        }
        return json({ ok: true, mode: "random", password: "one-time-secret" });
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    renderPage(<AdminMailboxesPage />, { route: "/mailboxes", isAdmin: true });

    fireEvent.click(await screen.findByRole("button", { name: "操作 alice@fde2e.com" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "设置密码" }));
    const dialog = await screen.findByRole("dialog", { name: "设置邮箱密码" });
    fireEvent.click(within(dialog).getByRole("button", { name: "保存" }));

    await waitFor(() => {
      const reset = api.initOf("/api/admin/mailboxes/mb-1/reset-password");
      expect(reset.method).toBe("POST");
      expect(JSON.parse(String(reset.body))).toEqual({ mode: "random" });
    });
    expect(await screen.findByDisplayValue("one-time-secret")).toBeInTheDocument();
  });
});

function LocationProbe() {
  const location = useLocation();
  return <div data-testid="location">{location.pathname + location.search}</div>;
}

describe("AdminMailboxesPage · AI 员工邮箱归属", () => {
  const agentMailbox = makeMailbox({
    id: "0190f0aa-1111-7abc-8def-0123456789ab",
    address: "aloe1996@fde2e.com",
    localPart: "aloe1996",
    ownerAccountId: "u-agent",
    ownerUsername: "aloe1996",
    ownerDisplayName: "Aloe AI",
    client: {
      imapHost: "mail.fde2e.com",
      imapPort: 993,
      imapSecure: true,
      smtpHost: "mail.fde2e.com",
      smtpPort: 465,
      smtpSecure: true,
      submissionPort: 587,
      username: "aloe1996@fde2e.com",
    },
  });

  function mountAgentPage() {
    return mountApi((url) => {
      if (url === "/api/auth/me") return json(adminMe());
      if (url.startsWith("/api/admin/mailboxes?")) {
        return json({ total: 1, page: 1, pageSize: 20, items: [agentMailbox] });
      }
      if (url === "/api/admin/mail/health") return json(health);
      if (url.startsWith("/api/admin/accounts?")) {
        return json({
          total: 2,
          page: 1,
          pageSize: 100,
          items: [
            {
              id: "u-agent",
              username: "aloe1996",
              displayName: "Aloe AI",
              actorKind: "agent",
              realm: "internal",
              banned: false,
              capabilities: [],
            },
            {
              id: "u-h1",
              username: "alice",
              displayName: "Alice",
              actorKind: "human",
              realm: "internal",
              banned: false,
              capabilities: [],
            },
          ],
        });
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
  }

  it("列表标注独立邮箱密码，归属账号包含 AI 员工", async () => {
    mountAgentPage();
    renderPage(<AdminMailboxesPage />, { route: "/mailboxes", isAdmin: true });

    expect(await screen.findByText("aloe1996@fde2e.com")).toBeInTheDocument();
    expect(screen.getAllByText(/独立邮箱密码/).length).toBeGreaterThan(0);
    expect(screen.getByText(/aloe1996 · Aloe AI/)).toBeInTheDocument();
  });

  it("新建邮箱：只能选账号归属（含 AI 员工），请求体只带 ownerType=account 与 ownerAccountId", async () => {
    const api = mountApi((url, init) => {
      if (url === "/api/admin/mailboxes" && init.method === "POST") {
        return json({ mailbox: agentMailbox }, 201);
      }
      if (url === "/api/auth/me") return json(adminMe());
      if (url.startsWith("/api/admin/mailboxes?")) {
        return json({ total: 1, page: 1, pageSize: 20, items: [agentMailbox] });
      }
      if (url === "/api/admin/mail/health") return json(health);
      if (url.startsWith("/api/admin/accounts?")) {
        return json({
          total: 2,
          page: 1,
          pageSize: 100,
          items: [
            {
              id: "u-agent",
              username: "aloe1996",
              displayName: "Aloe AI",
              actorKind: "agent",
              realm: "internal",
              banned: false,
              capabilities: [],
            },
            {
              id: "u-h1",
              username: "alice",
              displayName: "Alice",
              actorKind: "human",
              realm: "internal",
              banned: true,
              capabilities: [],
            },
          ],
        });
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    renderPage(<AdminMailboxesPage />, { route: "/mailboxes", isAdmin: true });
    fireEvent.click(await screen.findByRole("button", { name: "新建邮箱" }));
    const dialog = await screen.findByRole("dialog", { name: "新建工作邮箱" });
    expect(within(dialog).queryByText("归属类型")).not.toBeInTheDocument();
    expect(within(dialog).queryByText("AI 员工标识")).not.toBeInTheDocument();
    const option0 = await screen.findByText(/aloe1996 · Aloe AI（AI 员工）/);
    expect(option0).toBeInTheDocument();
    // 账号下拉选择 AI 员工
    const trigger = within(dialog).getByLabelText("选择账号");
    fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false });
    fireEvent.click(trigger);
    const option = await screen.findByRole("option", { name: /aloe1996 · Aloe AI（AI 员工）/ });
    fireEvent.pointerDown(option, { button: 0, ctrlKey: false });
    fireEvent.pointerUp(option, { button: 0, ctrlKey: false });
    fireEvent.click(option);

    fireEvent.click(within(dialog).getByRole("button", { name: "提交开通" }));
    await waitFor(() => {
      expect(api.calls.includes("/api/admin/mailboxes")).toBe(true);
      expect(api.initOf("/api/admin/mailboxes").method).toBe("POST");
    });
    const body = JSON.parse(String(api.initOf("/api/admin/mailboxes").body));
    expect(body).toEqual({ ownerType: "account", ownerAccountId: "u-agent" });
    expect(body).not.toHaveProperty("ownerRef");
  });

  it("筛选不再提供 AI 员工归属选项，请求不带 ownerType", async () => {
    const api = mountAgentPage();
    renderPage(<AdminMailboxesPage />, { route: "/mailboxes", isAdmin: true });
    expect(await screen.findByText("aloe1996@fde2e.com")).toBeInTheDocument();
    expect(screen.queryByLabelText("按归属筛选")).not.toBeInTheDocument();
    expect(api.calls.some((url) => url.includes("ownerType="))).toBe(false);
  });

  it("打开邮箱跳到 /mail?mailbox=<id>", async () => {
    mountAgentPage();
    renderPage(
      <>
        <AdminMailboxesPage />
        <LocationProbe />
      </>,
      { route: "/mailboxes", isAdmin: true },
    );

    fireEvent.click(await screen.findByRole("button", { name: "操作 aloe1996@fde2e.com" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "打开邮箱" }));

    await waitFor(() => {
      expect(screen.getByTestId("location")).toHaveTextContent(
        `/mail?mailbox=${agentMailbox.id}`,
      );
    });
  });
});
