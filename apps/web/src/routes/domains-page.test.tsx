// FDE2E Hive web —— 域名管理 `/domains` 页单测（无权限态 / 无通道引导 / 通道+域名+记录 / 新建记录提交体 / 删除确认 / 写能力门）
import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";

import type { DnsDomain, DnsRecord, DomainChannel } from "@/lib/domains-api";
import { DomainsPage } from "@/routes/domains-page";
import { json, makeMe, mountApi, mountMobileViewport, renderPage, resetViewport } from "@/test/list-harness";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const CHANNEL: DomainChannel = {
  id: "ch-1",
  name: "主域名通道",
  provider: "aliyun",
  ramAccountId: "ram-1",
  ramAccountName: "短信主账号",
  ramAccountStatus: "active",
  accessKeyIdMask: "LTAI••••••••7X2Q",
  secretsConfigured: true,
  endpoint: "https://alidns.aliyuncs.com/",
  status: "active",
  priority: 100,
  lastCheckedAt: "2026-12-28T08:00:00.000Z",
  lastCheckOk: true,
  createdAt: "2026-12-20T08:00:00.000Z",
  updatedAt: "2026-12-28T08:00:00.000Z",
};

const DOMAIN: DnsDomain = {
  domainName: "example.com",
  domainId: "d-1",
  channelId: "ch-1",
  channelName: "主域名通道",
};

const RECORD: DnsRecord = {
  recordId: "r-1",
  domainName: "example.com",
  rr: "www",
  type: "A",
  value: "203.0.113.10",
  ttl: 600,
  priority: 0,
  line: "default",
  status: "ENABLE",
};

function capabilities(extra: string[]) {
  return [
    { capability: "domains:read", source: "manual", expiresAt: null },
    ...extra.map((capability) => ({ capability, source: "manual", expiresAt: null })),
  ];
}

function makeMeWithDomains(extra: string[] = []) {
  const me = makeMe();
  me.capabilities = capabilities(extra);
  return me;
}

afterEach(() => {
  vi.unstubAllGlobals();
  window.localStorage.clear();
});

describe("DomainsPage", () => {
  it("无 domains:read：显示带页头的权限不足态，不请求域名接口", async () => {
    const calls = mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe());
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<DomainsPage />);
    expect(await screen.findByText("无法查看域名管理")).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "域名管理" })).toBeInTheDocument();
    expect(calls.calls.some((url) => url.startsWith("/api/domains"))).toBe(false);
  });

  it("无通道：引导式空态 + 新建入口（可写能力）", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithDomains(["domains:write"]));
      if (url === "/api/domains/channels") return json({ items: [] });
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<DomainsPage />);
    expect(await screen.findByText("还没有域名通道")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: /新建通道/ }).length).toBeGreaterThan(0);
  });

  it("只读能力（无 domains:write）：空态不出现写操作按钮", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithDomains());
      if (url === "/api/domains/channels") return json({ items: [] });
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<DomainsPage />);
    expect(await screen.findByText("还没有域名通道")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /新建通道/ })).toBeNull();
  });

  it("通道 + 域名 + 记录：选择通道、查看记录、展示通道名/掩码/状态与记录表", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithDomains(["domains:write"]));
      if (url === "/api/domains/channels") return json({ items: [CHANNEL] });
      if (url.startsWith("/api/domains?") || url === "/api/domains") {
        return json({ items: [DOMAIN], total: 1, page: 1, pageSize: 20 });
      }
      if (url.startsWith("/api/domains/example.com/records")) {
        return json({ items: [RECORD], total: 1, page: 1, pageSize: 20 });
      }
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<DomainsPage />);

    expect(await screen.findByText("example.com")).toBeInTheDocument();
    expect(screen.getByText("LTAI••••••••7X2Q")).toBeInTheDocument();
    expect(screen.getByText("主域名通道")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "查看记录" }));
    expect(await screen.findByText("解析记录 · example.com")).toBeInTheDocument();
    expect(await screen.findByText("203.0.113.10")).toBeInTheDocument();
    expect(screen.getByText("A")).toBeInTheDocument();
  });

  it("默认选择最高优先级 active 通道：忽略更高优先级的 disabled 通道", async () => {
    const disabledHigh: DomainChannel = {
      ...CHANNEL,
      id: "ch-2",
      name: "停用高优通道",
      status: "disabled",
      ramAccountStatus: "disabled",
      accessKeyIdMask: "LTAI••••••••3K9P",
      priority: 200,
      createdAt: "2026-12-19T08:00:00.000Z",
    };
    let listUrl = "";
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithDomains(["domains:write"]));
      if (url === "/api/domains/channels") return json({ items: [disabledHigh, CHANNEL] });
      if (url.startsWith("/api/domains?") || url === "/api/domains") {
        listUrl = url;
        return json({ items: [DOMAIN], total: 1, page: 1, pageSize: 20 });
      }
      if (url.startsWith("/api/domains/example.com/records")) {
        return json({ items: [RECORD], total: 1, page: 1, pageSize: 20 });
      }
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<DomainsPage />);
    expect(await screen.findByText("example.com")).toBeInTheDocument();
    expect(listUrl).toContain("channelId=ch-1");
    expect(listUrl).not.toContain("channelId=ch-2");
  });

  it("仅有一个停用通道时：不请求域名列表，给出停用提示并保留启用入口", async () => {
    const disabledOnly: DomainChannel = {
      ...CHANNEL,
      id: "ch-2",
      name: "停用通道",
      status: "disabled",
      ramAccountStatus: "disabled",
      priority: 200,
    };
    const calls = mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithDomains(["domains:write"]));
      if (url === "/api/domains/channels") return json({ items: [disabledOnly] });
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<DomainsPage />);
    expect(await screen.findByText("当前域名通道已停用")).toBeInTheDocument();
    expect(screen.getByText("通道已停用")).toBeInTheDocument();
    expect(calls.calls.some((url) => url.startsWith("/api/domains?"))).toBe(false);
    expect(screen.getByRole("button", { name: "编辑" })).toBeInTheDocument();
  });

  it("原地停用当前选中通道后：记录区不再请求已停用通道", async () => {
    let updatedStatus: string | null = null;
    let channels: DomainChannel[] = [CHANNEL];
    const calls = mountApi((url, init) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithDomains(["domains:write"]));
      if (url === "/api/domains/channels") return json({ items: channels });
      if (url === "/api/domains/channels/ch-1" && init.method === "PUT") {
        const body = JSON.parse(String(init.body ?? "{}"));
        updatedStatus = body.status;
        channels = [{ ...CHANNEL, status: body.status === "disabled" ? "disabled" : "active" }];
        return json({ channel: channels[0] });
      }
      if (url.startsWith("/api/domains?") || url === "/api/domains") {
        return json({ items: [DOMAIN], total: 1, page: 1, pageSize: 20 });
      }
      if (url.startsWith("/api/domains/example.com/records")) {
        return json({ items: [RECORD], total: 1, page: 1, pageSize: 20 });
      }
      throw new Error(`unexpected request: ${url} ${init.method ?? "GET"}`);
    });
    renderPage(<DomainsPage />);
    await screen.findByText("example.com");
    fireEvent.click(screen.getByRole("button", { name: "查看记录" }));
    await screen.findByText("203.0.113.10");
    const recordsBefore = calls.calls.filter((url) => url.startsWith("/api/domains/example.com/records")).length;
    expect(recordsBefore).toBeGreaterThan(0);

    // The channel header edit button comes before the per-record 编辑 buttons in DOM order.
    fireEvent.click(screen.getAllByRole("button", { name: "编辑" })[0]);
    const dialog = await screen.findByRole("dialog");
    // Base UI Select opens on pointerDown + click, selects on pointer events + click.
    const statusTrigger = within(dialog).getByLabelText("状态");
    fireEvent.pointerDown(statusTrigger, { button: 0, ctrlKey: false });
    fireEvent.click(statusTrigger);
    const option = await screen.findByRole("option", { name: "已停用" });
    fireEvent.pointerDown(option, { button: 0, ctrlKey: false });
    fireEvent.pointerUp(option, { button: 0, ctrlKey: false });
    fireEvent.click(option);
    fireEvent.click(within(dialog).getByRole("button", { name: "保存修改" }));
    expect(await screen.findByText("当前域名通道已停用")).toBeInTheDocument();
    expect(updatedStatus).toBe("disabled");
    const recordsAfter = calls.calls.filter((url) => url.startsWith("/api/domains/example.com/records")).length;
    expect(recordsAfter).toBe(recordsBefore);
  });

  it("新建记录：提交体带 rr/type/value/ttl/priority/line 与 channelId", async () => {
    let posted: Record<string, unknown> | null = null;
    mountApi((url, init) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithDomains(["domains:write"]));
      if (url === "/api/domains/channels") return json({ items: [CHANNEL] });
      if (url.startsWith("/api/domains?") || url === "/api/domains") {
        return json({ items: [DOMAIN], total: 1, page: 1, pageSize: 20 });
      }
      if (url.startsWith("/api/domains/example.com/records")) {
        if (init.method === "POST") {
          posted = JSON.parse(String(init.body ?? "{}"));
          return json({ record: { ...RECORD, recordId: "r-new" } }, 201);
        }
        return json({ items: [RECORD], total: 1, page: 1, pageSize: 20 });
      }
      throw new Error(`unexpected request: ${url} ${init.method ?? "GET"}`);
    });
    renderPage(<DomainsPage />);
    await screen.findByText("example.com");
    fireEvent.click(screen.getByRole("button", { name: "查看记录" }));
    await screen.findByText("203.0.113.10");

    fireEvent.click(await screen.findByRole("button", { name: "新建记录" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("主机记录"), { target: { value: "api" } });
    fireEvent.change(within(dialog).getByLabelText("记录值"), {
      target: { value: "api.example.com" },
    });
    fireEvent.change(within(dialog).getByLabelText("TTL"), { target: { value: "120" } });
    fireEvent.change(within(dialog).getByLabelText("优先级"), { target: { value: "10" } });
    fireEvent.change(within(dialog).getByLabelText("线路"), { target: { value: "default" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "创建记录" }));

    await waitFor(() => expect(posted).not.toBeNull());
    expect(posted).toEqual({
      channelId: "ch-1",
      rr: "api",
      type: "A",
      value: "api.example.com",
      ttl: 120,
      priority: 10,
      line: "default",
    });
  });

  it("删除记录：确认后 DELETE /api/domains/records/{id}?channelId=", async () => {
    let deleted = "";
    mountApi((url, init) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithDomains(["domains:write"]));
      if (url === "/api/domains/channels") return json({ items: [CHANNEL] });
      if (url.startsWith("/api/domains?") || url === "/api/domains") {
        return json({ items: [DOMAIN], total: 1, page: 1, pageSize: 20 });
      }
      if (url.startsWith("/api/domains/example.com/records")) {
        return json({ items: [RECORD], total: 1, page: 1, pageSize: 20 });
      }
      if (url.startsWith("/api/domains/records/r-1") && init.method === "DELETE") {
        deleted = url;
        return json({ ok: true });
      }
      throw new Error(`unexpected request: ${url} ${init.method ?? "GET"}`);
    });
    renderPage(<DomainsPage />);
    await screen.findByText("example.com");
    fireEvent.click(screen.getByRole("button", { name: "查看记录" }));
    await screen.findByText("203.0.113.10");

    fireEvent.click(screen.getByRole("button", { name: /删除记录/ }));
    const confirm = await screen.findByRole("alertdialog");
    fireEvent.click(within(confirm).getByRole("button", { name: "删除记录" }));
    await waitFor(() => expect(deleted).toBe("/api/domains/records/r-1?channelId=ch-1"));
  });

  it("只读能力（无 domains:write）：通道/记录均无写操作按钮", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithDomains());
      if (url === "/api/domains/channels") return json({ items: [CHANNEL] });
      if (url.startsWith("/api/domains?") || url === "/api/domains") {
        return json({ items: [DOMAIN], total: 1, page: 1, pageSize: 20 });
      }
      if (url.startsWith("/api/domains/example.com/records")) {
        return json({ items: [RECORD], total: 1, page: 1, pageSize: 20 });
      }
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<DomainsPage />);
    await screen.findByText("example.com");
    expect(screen.queryByRole("button", { name: /新建通道/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /编辑/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /删除通道/ })).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "查看记录" }));
    await screen.findByText("203.0.113.10");
    expect(screen.queryByRole("button", { name: /新建记录/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /编辑/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /删除记录/ })).toBeNull();
  });

  it("移动端（<1024）：渲染卡片列表", async () => {
    mountMobileViewport();
    try {
      mountApi((url) => {
        if (url.startsWith("/api/auth/me")) return json(makeMeWithDomains(["domains:write"]));
        if (url === "/api/domains/channels") return json({ items: [CHANNEL] });
        if (url.startsWith("/api/domains?") || url === "/api/domains") {
          return json({ items: [DOMAIN], total: 1, page: 1, pageSize: 20 });
        }
        if (url.startsWith("/api/domains/example.com/records")) {
          return json({ items: [RECORD], total: 1, page: 1, pageSize: 20 });
        }
        throw new Error(`unexpected request: ${url}`);
      });
      renderPage(<DomainsPage />);
      expect(await screen.findByText("example.com")).toBeInTheDocument();
      expect(document.querySelector('[role="listitem"]')).toBeTruthy();
    } finally {
      resetViewport();
      vi.unstubAllGlobals();
    }
  });

  it("390 触控目标：页头刷新/通道芯片/记录操作/弹层按钮带 44px 触控类", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithDomains(["domains:write"]));
      if (url === "/api/domains/channels") return json({ items: [CHANNEL] });
      if (url.startsWith("/api/domains?") || url === "/api/domains") {
        return json({ items: [DOMAIN], total: 1, page: 1, pageSize: 20 });
      }
      if (url.startsWith("/api/domains/example.com/records")) {
        return json({ items: [RECORD], total: 1, page: 1, pageSize: 20 });
      }
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<DomainsPage />);
    await screen.findByText("example.com");
    expect(screen.getByRole("button", { name: /刷新/ }).className).toContain("max-md:h-11");
    expect(screen.getByRole("button", { name: /刷新/ }).className).toContain("pointer-coarse:h-11");
    expect(screen.getByRole("button", { name: /新建通道/ }).className).toContain("max-md:h-11");
    expect(screen.getByRole("button", { name: /主域名通道/ }).className).toContain("max-md:h-11");
    for (const name of ["测试", "编辑", "删除通道", "查看记录"]) {
      expect(screen.getByRole("button", { name }).className).toContain("max-md:h-11");
    }

    fireEvent.click(screen.getByRole("button", { name: "编辑" }));
    const channelDialog = await screen.findByRole("dialog");
    expect(within(channelDialog).getByRole("button", { name: "取消" }).className).toContain("max-md:h-11");
    expect(within(channelDialog).getByRole("button", { name: "保存修改" }).className).toContain(
      "pointer-coarse:h-11",
    );
    fireEvent.click(within(channelDialog).getByRole("button", { name: "取消" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

    fireEvent.click(screen.getByRole("button", { name: "查看记录" }));
    await screen.findByText("203.0.113.10");
    for (const name of ["新建记录", "编辑", "删除记录"]) {
      expect(screen.getAllByRole("button", { name })[0].className).toContain("max-md:h-11");
    }
  });
});
