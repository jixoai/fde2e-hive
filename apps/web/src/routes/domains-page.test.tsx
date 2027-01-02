// FDE2E Hive web —— 域名管理 `/domains` 页单测
// 覆盖：无权限态 / 无通道引导 / 通道上下文条（RAM 绑定 + admin 回链）/ 双栏工作台
// （默认选中域名 + 切换 + 记录筛选 chips）/ 新建记录提交体 / TTL 约束 / 长 TXT 值保护 /
// 删除确认 / 写能力门 / 移动端卡片。
import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";

import type { DnsDomain, DnsRecord, DomainChannel, DomainRamAccount } from "@/lib/domains-api";
import { DomainsPage } from "@/routes/domains-page";
import { EntryProvider } from "@/lib/entry-context";
import { hiveOrigin } from "@/lib/entry";
import { json, makeMe, mountApi, mountMobileViewport, renderPage, resetViewport } from "@/test/list-harness";
import { splitDialogSummary } from "@/test/dialog-layout";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const RAM_ACCOUNT: DomainRamAccount = {
  id: "ram-1",
  name: "短信主账号",
  description: "运营与通知共用",
  accessKeyIdMask: "LTAI••••••••7X2Q",
  status: "active",
};

const RAM_ACCOUNTS: DomainRamAccount[] = [
  RAM_ACCOUNT,
  {
    id: "ram-2",
    name: "备用账号",
    description: "灰度与灾备",
    accessKeyIdMask: "LTAI••••••••3K9P",
    status: "disabled",
  },
];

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

const OTHER_DOMAIN: DnsDomain = {
  domainName: "other.example",
  domainId: "d-2",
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

const LONG_TXT_VALUE =
  "v=DKIM1; k=rsa; p=MIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEAv3x7lZ0uYb1q2s6jJk8fD9WdX3cV7bN4mQp2rT" +
  "5yH8kL1sA6zX0cV3bN7mQp4rT9yH2kL5sA8zX1cV6bN3mQp8rT4yH7kL0sA3zX9cV2bN5mQp7rT1yH6kL" +
  "8sA4zX5cV9bN0mQp3rT2yH8kL7sA1zX6cV4bN9mQp5rT0yH3kL2sA7zX8cV1bN6mQp9rT5yH4kL3sA9zX0";

const LONG_TXT_RECORD: DnsRecord = {
  recordId: "r-txt",
  domainName: "example.com",
  rr: "_domainkey",
  type: "TXT",
  value: LONG_TXT_VALUE,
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

function makeMeWithDomains(extra: string[] = [], role = "user") {
  const me = makeMe({ role });
  me.capabilities = capabilities(extra);
  return me;
}

type ApiOptions = {
  me?: ReturnType<typeof makeMe>;
  channels?: DomainChannel[];
  ramAccounts?: DomainRamAccount[];
  domains?: DnsDomain[];
  records?: DnsRecord[];
  recordsByDomain?: Record<string, DnsRecord[]>;
  onRecordsQuery?: (url: URL, init: RequestInit) => Response | null;
  onPostRecord?: (body: Record<string, unknown>) => void;
  onPutRecord?: (body: Record<string, unknown>) => void;
  onPostChannel?: (body: Record<string, unknown>) => void;
};

function mountDomainsApi(options: ApiOptions = {}) {
  const channels = options.channels ?? [CHANNEL];
  const domains = options.domains ?? [DOMAIN];
  const records = options.records ?? [RECORD];
  return mountApi((url, init) => {
    if (url.startsWith("/api/auth/me")) return json(options.me ?? makeMeWithDomains(["domains:write"]));
    if (url === "/api/domains/ram-accounts") return json({ items: options.ramAccounts ?? RAM_ACCOUNTS });
    if (url === "/api/domains/channels") {
      if (init.method === "POST") {
        const body = JSON.parse(String(init.body ?? "{}")) as Record<string, unknown>;
        options.onPostChannel?.(body);
        return json({ channel: { ...CHANNEL, ...body, id: "ch-new" } }, 201);
      }
      return json({ items: channels });
    }
    if (url.startsWith("/api/domains/records/") && init.method === "PUT") {
      const body = JSON.parse(String(init.body ?? "{}")) as Record<string, unknown>;
      options.onPutRecord?.(body);
      return json({ record: { ...RECORD, ...body } });
    }
    if (url.startsWith("/api/domains?") || url === "/api/domains") {
      return json({ items: domains, total: domains.length, page: 1, pageSize: 20 });
    }
    const recordMatch = /^\/api\/domains\/([^/?]+)\/records/.exec(url);
    if (recordMatch) {
      const domainName = decodeURIComponent(recordMatch[1]);
      const parsed = new URL(url, "http://localhost");
      if (parsed.pathname === `/api/domains/${encodeURIComponent(domainName)}/records`) {
        if (init.method === "POST") {
          const body = JSON.parse(String(init.body ?? "{}")) as Record<string, unknown>;
          options.onPostRecord?.(body);
          return json({ record: { ...RECORD, recordId: "r-new" } }, 201);
        }
        const override = options.onRecordsQuery?.(parsed, init);
        if (override) return override;
        const list =
          options.recordsByDomain?.[domainName] ?? (domainName === "example.com" || !options.recordsByDomain ? records : []);
        return json({ items: list, total: list.length, page: 1, pageSize: 20 });
      }
    }
    throw new Error(`unexpected request: ${url} ${init.method ?? "GET"}`);
  });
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
    // 非 admin：空态不出现 RAM 管理回链
    expect(screen.queryByRole("link", { name: /管理 RAM 账户/ })).toBeNull();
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

  it("通道 + 域名 + 记录：上下文条展示通道/RAM/状态，默认选中域名并展示记录表", async () => {
    mountDomainsApi();
    renderPage(<DomainsPage />);

    expect(await screen.findByText("1 个通道 · 1 个域名")).toBeInTheDocument();
    expect(document.querySelectorAll("h1")).toHaveLength(0);
    expect(screen.getByRole("heading", { level: 1, name: "域名管理" })).toBeInTheDocument();
    const channelBar = await screen.findByRole("region", { name: "域名通道" });
    const select = within(channelBar).getByRole("combobox", { name: "选择域名通道" });
    expect(select).toHaveTextContent("主域名通道 · 优先级 100");
    expect(within(channelBar).getByText("短信主账号")).toBeInTheDocument();
    expect(within(channelBar).getByText("LTAI••••••••7X2Q")).toBeInTheDocument();
    expect(within(channelBar).getByText("通道正常")).toBeInTheDocument();

    const domainPanel = await screen.findByRole("region", { name: "域名" });
    const domainRow = await within(domainPanel).findByRole("button", { name: "example.com" });
    expect(domainRow).toHaveAttribute("aria-current", "true");

    const recordsPanel = await screen.findByRole("region", { name: "解析记录" });
    expect(within(recordsPanel).getByText("example.com")).toBeInTheDocument();
    expect(await within(recordsPanel).findByText("203.0.113.10")).toBeInTheDocument();
    const table = within(recordsPanel).getByRole("table");
    expect(within(table).getByText("www")).toBeInTheDocument();
    expect(within(table).getByText("A")).toBeInTheDocument();
  });

  it("双栏工作台：点击另一个域名切换选中并请求对应记录", async () => {
    const calls = mountDomainsApi({
      domains: [DOMAIN, OTHER_DOMAIN],
      recordsByDomain: {
        "example.com": [RECORD],
        "other.example": [
          {
            ...RECORD,
            recordId: "r-2",
            domainName: "other.example",
            rr: "api",
            value: "198.51.100.7",
          },
        ],
      },
    });
    renderPage(<DomainsPage />);

    const domainPanel = await screen.findByRole("region", { name: "域名" });
    expect(await within(domainPanel).findByRole("button", { name: "example.com" })).toHaveAttribute(
      "aria-current",
      "true",
    );
    expect(await screen.findByText("203.0.113.10")).toBeInTheDocument();

    fireEvent.click(within(domainPanel).getByRole("button", { name: "other.example" }));
    expect(await screen.findByText("198.51.100.7")).toBeInTheDocument();
    expect(within(domainPanel).getByRole("button", { name: "other.example" })).toHaveAttribute(
      "aria-current",
      "true",
    );
    expect(
      calls.calls.some((url) => url.startsWith("/api/domains/other.example/records")),
    ).toBe(true);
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
    mountApi((url, init) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithDomains(["domains:write"]));
      if (url === "/api/domains/ram-accounts") return json({ items: RAM_ACCOUNTS });
      if (url === "/api/domains/channels") return json({ items: [disabledHigh, CHANNEL] });
      if (url.startsWith("/api/domains?") || url === "/api/domains") {
        listUrl = url;
        return json({ items: [DOMAIN], total: 1, page: 1, pageSize: 20 });
      }
      if (url.startsWith("/api/domains/example.com/records")) {
        return json({ items: [RECORD], total: 1, page: 1, pageSize: 20 });
      }
      throw new Error(`unexpected request: ${url} ${init.method ?? "GET"}`);
    });
    renderPage(<DomainsPage />);
    expect(await screen.findByText("203.0.113.10")).toBeInTheDocument();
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
      if (url === "/api/domains/ram-accounts") return json({ items: RAM_ACCOUNTS });
      if (url === "/api/domains/channels") return json({ items: [disabledOnly] });
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<DomainsPage />);
    expect(await screen.findByText("当前域名通道已停用")).toBeInTheDocument();
    expect(screen.getByText("通道已停用")).toBeInTheDocument();
    // 无可用通道时页头只显示通道数，不展示误导的「0 个域名」
    expect(screen.getByText("1 个通道")).toBeInTheDocument();
    expect(screen.queryByText(/个域名/)).toBeNull();
    expect(calls.calls.some((url) => url.startsWith("/api/domains?"))).toBe(false);
    expect(screen.getByRole("button", { name: "编辑" })).toBeInTheDocument();
  });

  it("原地停用当前选中通道后：记录区不再请求已停用通道", async () => {
    let updatedStatus: string | null = null;
    let channels: DomainChannel[] = [CHANNEL];
    const calls = mountApi((url, init) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithDomains(["domains:write"]));
      if (url === "/api/domains/ram-accounts") return json({ items: RAM_ACCOUNTS });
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
    expect(await screen.findByText("203.0.113.10")).toBeInTheDocument();
    const recordsBefore = calls.calls.filter((url) =>
      url.startsWith("/api/domains/example.com/records"),
    ).length;
    expect(recordsBefore).toBeGreaterThan(0);

    // The channel context bar 编辑 button is the only exact "编辑" button (record actions are icon buttons).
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
    const recordsAfter = calls.calls.filter((url) =>
      url.startsWith("/api/domains/example.com/records"),
    ).length;
    expect(recordsAfter).toBe(recordsBefore);
  });

  it("新建记录：提交体带 rr/type/value/ttl/priority/line 与 channelId", async () => {
    let posted: Record<string, unknown> | null = null;
    mountDomainsApi({
      onPostRecord: (body) => {
        posted = body;
      },
    });
    renderPage(<DomainsPage />);
    await screen.findByText("203.0.113.10");

    fireEvent.click(await screen.findByRole("button", { name: "新建记录" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("主机记录"), { target: { value: "api" } });
    fireEvent.change(within(dialog).getByLabelText("记录值"), {
      target: { value: "api.example.com" },
    });
    fireEvent.change(within(dialog).getByLabelText("TTL"), { target: { value: "900" } });
    fireEvent.change(within(dialog).getByLabelText("优先级"), { target: { value: "10" } });
    fireEvent.change(within(dialog).getByLabelText("线路"), { target: { value: "default" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "创建记录" }));

    await waitFor(() => expect(posted).not.toBeNull());
    expect(posted).toEqual({
      channelId: "ch-1",
      rr: "api",
      type: "A",
      value: "api.example.com",
      ttl: 900,
      priority: 10,
      line: "default",
    });
  });

  it("TTL 约束：输入 min=600/max=86400，越界（599/86401）字段级报错且不提交", async () => {
    let posted: Record<string, unknown> | null = null;
    mountDomainsApi({
      onPostRecord: (body) => {
        posted = body;
      },
    });
    renderPage(<DomainsPage />);
    await screen.findByText("203.0.113.10");

    fireEvent.click(await screen.findByRole("button", { name: "新建记录" }));
    const dialog = await screen.findByRole("dialog");
    const ttlInput = within(dialog).getByLabelText("TTL");
    expect(ttlInput).toHaveAttribute("min", "600");
    expect(ttlInput).toHaveAttribute("max", "86400");
    fireEvent.change(within(dialog).getByLabelText("主机记录"), { target: { value: "api" } });
    fireEvent.change(within(dialog).getByLabelText("记录值"), {
      target: { value: "api.example.com" },
    });

    fireEvent.change(ttlInput, { target: { value: "599" } });
    expect(await within(dialog).findByText("TTL 须在 600–86400 秒")).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "创建记录" })).toBeDisabled();

    fireEvent.change(ttlInput, { target: { value: "86401" } });
    expect(within(dialog).getByText("TTL 须在 600–86400 秒")).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "创建记录" })).toBeDisabled();

    fireEvent.click(within(dialog).getByRole("button", { name: "创建记录" }));
    await waitFor(() => expect(posted).toBeNull());

    // 合法边界值可提交
    fireEvent.change(ttlInput, { target: { value: "600" } });
    expect(within(dialog).queryByText("TTL 须在 600–86400 秒")).toBeNull();
    fireEvent.click(within(dialog).getByRole("button", { name: "创建记录" }));
    await waitFor(() => expect(posted).not.toBeNull());
    expect(posted).toMatchObject({ ttl: 600 });
  });

  it("长 TXT 记录值：值列限定宽度换行/截断并带完整 title，不覆盖其它列", async () => {
    mountDomainsApi({ records: [LONG_TXT_RECORD] });
    renderPage(<DomainsPage />);

    const valueEl = await screen.findByTitle(LONG_TXT_VALUE);
    expect(valueEl).toHaveTextContent(LONG_TXT_VALUE);
    expect(valueEl.className).toContain("break-all");
    expect(valueEl.className).toContain("line-clamp-2");
    expect(valueEl.className).toContain("max-w-md");
    expect(valueEl.closest("td")?.className).toContain("whitespace-normal");

    const recordsPanel = screen.getByRole("region", { name: "解析记录" });
    const table = within(recordsPanel).getByRole("table");
    expect(table.className).toContain("table-fixed");
    // 其它列仍完整存在
    expect(within(table).getByText("_domainkey")).toBeInTheDocument();
    expect(within(table).getByText("TXT", { selector: "[data-slot=badge]" })).toBeInTheDocument();
    expect(within(table).getByText("default")).toBeInTheDocument();
    expect(within(table).getByText("600")).toBeInTheDocument();
    expect(within(table).getByText("启用")).toBeInTheDocument();
    expect(
      within(table).getByRole("button", { name: "编辑记录 _domainkey TXT" }),
    ).toBeInTheDocument();
    expect(
      within(table).getByRole("button", { name: "删除记录 _domainkey TXT" }),
    ).toBeInTheDocument();
  });

  it("记录类型筛选 chips：选择类型走服务端过滤，无结果空态可清除筛选", async () => {
    const calls: string[] = [];
    mountApi((url, init) => {
      calls.push(url);
      if (url.startsWith("/api/auth/me")) return json(makeMeWithDomains(["domains:write"]));
      if (url === "/api/domains/ram-accounts") return json({ items: RAM_ACCOUNTS });
      if (url === "/api/domains/channels") return json({ items: [CHANNEL] });
      if (url.startsWith("/api/domains?") || url === "/api/domains") {
        return json({ items: [DOMAIN], total: 1, page: 1, pageSize: 20 });
      }
      if (url.startsWith("/api/domains/example.com/records")) {
        const parsed = new URL(url, "http://localhost");
        if (parsed.searchParams.get("typeKeyword") === "TXT") {
          return json({ items: [], total: 0, page: 1, pageSize: 20 });
        }
        return json({ items: [RECORD], total: 1, page: 1, pageSize: 20 });
      }
      throw new Error(`unexpected request: ${url} ${init.method ?? "GET"}`);
    });
    renderPage(<DomainsPage />);
    await screen.findByText("203.0.113.10");

    const typeChips = screen.getByRole("group", { name: "记录类型" });
    fireEvent.click(within(typeChips).getByRole("button", { name: "TXT" }));
    expect(await screen.findByText("没有匹配的记录")).toBeInTheDocument();
    expect(calls.some((url) => url.includes("/records") && url.includes("typeKeyword=TXT"))).toBe(
      true,
    );
    expect(
      within(typeChips).getByRole("button", { name: "TXT" }),
    ).toHaveAttribute("aria-pressed", "true");

    fireEvent.click(screen.getByRole("button", { name: "清除筛选" }));
    expect(await screen.findByText("203.0.113.10")).toBeInTheDocument();
    expect(within(typeChips).getByRole("button", { name: "全部" })).toHaveAttribute(
      "aria-pressed",
      "true",
    );
  });

  it("搜索关键字（主机记录/记录值）保留服务端过滤参数", async () => {
    const calls: string[] = [];
    mountApi((url, init) => {
      calls.push(url);
      if (url.startsWith("/api/auth/me")) return json(makeMeWithDomains(["domains:write"]));
      if (url === "/api/domains/ram-accounts") return json({ items: RAM_ACCOUNTS });
      if (url === "/api/domains/channels") return json({ items: [CHANNEL] });
      if (url.startsWith("/api/domains?") || url === "/api/domains") {
        return json({ items: [DOMAIN], total: 1, page: 1, pageSize: 20 });
      }
      if (url.startsWith("/api/domains/example.com/records")) {
        return json({ items: [RECORD], total: 1, page: 1, pageSize: 20 });
      }
      throw new Error(`unexpected request: ${url} ${init.method ?? "GET"}`);
    });
    renderPage(<DomainsPage />);
    await screen.findByText("203.0.113.10");

    fireEvent.change(screen.getByLabelText("搜索主机记录"), { target: { value: "www" } });
    await waitFor(
      () => expect(calls.some((url) => url.includes("/records") && url.includes("rrKeyword=www"))).toBe(true),
      { timeout: 2000 },
    );
    fireEvent.change(screen.getByLabelText("搜索记录值"), { target: { value: "203" } });
    await waitFor(
      () => expect(calls.some((url) => url.includes("/records") && url.includes("valueKeyword=203"))).toBe(true),
      { timeout: 2000 },
    );
  });

  it("删除记录：确认后 DELETE /api/domains/records/{id}?channelId=", async () => {
    let deleted = "";
    mountApi((url, init) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithDomains(["domains:write"]));
      if (url === "/api/domains/ram-accounts") return json({ items: RAM_ACCOUNTS });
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
    await screen.findByText("203.0.113.10");

    fireEvent.click(screen.getByRole("button", { name: /删除记录/ }));
    const confirm = await screen.findByRole("alertdialog");
    fireEvent.click(within(confirm).getByRole("button", { name: "删除记录" }));
    await waitFor(() => expect(deleted).toBe("/api/domains/records/r-1?channelId=ch-1"));
  });

  it("只读能力（无 domains:write）：通道/记录均无写操作按钮", async () => {
    mountDomainsApi({ me: makeMeWithDomains() });
    renderPage(<DomainsPage />);
    await screen.findByText("203.0.113.10");
    expect(screen.queryByRole("button", { name: /新建通道/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /编辑/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /删除通道/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /新建记录/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /删除记录/ })).toBeNull();
  });

  it("admin：上下文条显示「管理 RAM 账户」链接跳 /aliyun-ram", async () => {
    mountDomainsApi({ me: makeMeWithDomains(["domains:write"], "admin") });
    renderPage(<DomainsPage />);
    const adminLink = await screen.findByRole("link", { name: /管理 RAM 账户/ });
    expect(adminLink).toHaveAttribute("href", "/aliyun-ram");
  });

  it("非 admin：不显示「管理 RAM 账户」链接", async () => {
    mountDomainsApi({ me: makeMeWithDomains(["domains:write"], "user") });
    renderPage(<DomainsPage />);
    await screen.findByText("203.0.113.10");
    expect(screen.queryByRole("link", { name: /管理 RAM 账户/ })).toBeNull();
  });

  it("移动端（<1024）：域名与记录均渲染卡片列表，长值卡片 break-all 展示", async () => {
    mountMobileViewport();
    try {
      mountDomainsApi({ records: [LONG_TXT_RECORD] });
      renderPage(<DomainsPage />);
      expect((await screen.findAllByText("example.com")).length).toBeGreaterThan(0);
      expect(document.querySelector('[role="listitem"]')).toBeTruthy();

      const valueEl = await screen.findByTitle(LONG_TXT_VALUE);
      expect(valueEl).toHaveTextContent(LONG_TXT_VALUE);
      expect(valueEl.className).toContain("break-all");
      expect(valueEl.tagName).toBe("P");
    } finally {
      resetViewport();
      vi.unstubAllGlobals();
    }
  });

  it("390 触控目标：页头刷新/通道选择/移动卡片/记录操作/弹层按钮带 44px 触控类", async () => {
    mountMobileViewport();
    try {
      mountDomainsApi({
        domains: [DOMAIN, OTHER_DOMAIN],
        recordsByDomain: {
          "example.com": [RECORD],
          "other.example": [
            { ...RECORD, recordId: "r-2", domainName: "other.example", rr: "api", value: "198.51.100.7" },
          ],
        },
      });
      renderPage(<DomainsPage />);
      const domainPanel = await screen.findByRole("region", { name: "域名" });
      const firstRecordButton = await within(domainPanel).findByRole("button", {
        name: "查看记录 example.com",
      });
      expect(firstRecordButton.className).toContain("max-md:h-11");
      expect(firstRecordButton.className).toContain("pointer-coarse:h-11");
      const otherRecordButton = within(domainPanel).getByRole("button", {
        name: "查看记录 other.example",
      });
      expect(otherRecordButton.className).toContain("max-md:h-11");
      expect(otherRecordButton.className).toContain("pointer-coarse:h-11");

      // 点击移动卡片「查看记录」选中该域名并加载其解析记录
      fireEvent.click(otherRecordButton);
      expect(await screen.findByText("198.51.100.7")).toBeInTheDocument();
      expect(
        within(domainPanel).getByRole("button", { name: "查看记录 other.example" }),
      ).toHaveAttribute("aria-current", "true");

      expect(screen.getByRole("button", { name: /刷新/ }).className).toContain("max-md:h-11");
      expect(screen.getByRole("button", { name: /刷新/ }).className).toContain(
        "pointer-coarse:h-11",
      );
      expect(screen.getByRole("button", { name: /新建通道/ }).className).toContain("max-md:h-11");
      expect(screen.getByRole("combobox", { name: "选择域名通道" }).className).toContain(
        "max-md:h-11",
      );
      for (const name of ["测试", "编辑", "删除通道"]) {
        expect(screen.getByRole("button", { name }).className).toContain("max-md:h-11");
      }

      fireEvent.click(screen.getByRole("button", { name: "编辑" }));
      const channelDialog = await screen.findByRole("dialog");
      expect(within(channelDialog).getByRole("button", { name: "取消" }).className).toContain(
        "max-md:h-11",
      );
      expect(within(channelDialog).getByRole("button", { name: "保存修改" }).className).toContain(
        "pointer-coarse:h-11",
      );
      fireEvent.click(within(channelDialog).getByRole("button", { name: "取消" }));
      await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

      const recordsPanel = await screen.findByRole("region", { name: "解析记录" });
      await within(recordsPanel).findByText("198.51.100.7");
      expect(within(recordsPanel).getByRole("button", { name: "新建记录" }).className).toContain(
        "max-md:h-11",
      );
      for (const name of [/编辑记录/, /删除记录/]) {
        expect(within(recordsPanel).getByRole("button", { name }).className).toContain(
          "max-md:h-11",
        );
      }

      fireEvent.click(within(recordsPanel).getByRole("button", { name: "新建记录" }));
      const recordDialog = await screen.findByRole("dialog");
      expect(within(recordDialog).getByRole("button", { name: "取消" }).className).toContain(
        "max-md:h-11",
      );
      expect(within(recordDialog).getByRole("button", { name: "创建记录" }).className).toContain(
        "max-md:h-11",
      );
    } finally {
      resetViewport();
      vi.unstubAllGlobals();
    }
  });

  it("编辑 legacy TTL=300 记录：改主机记录保存 PUT 省略 ttl；改 TTL 才提交并校验", async () => {
    const legacyRecord: DnsRecord = { ...RECORD, ttl: 300 };
    const puts: Array<Record<string, unknown>> = [];
    mountDomainsApi({ records: [legacyRecord], onPutRecord: (body) => puts.push(body) });
    renderPage(<DomainsPage />);
    await screen.findByText("203.0.113.10");

    fireEvent.click(screen.getByRole("button", { name: "编辑记录 www A" }));
    const dialog = await screen.findByRole("dialog");
    // 未改动 TTL 不报错，可直接保存
    expect(within(dialog).queryByText("TTL 须在 600–86400 秒")).toBeNull();
    fireEvent.change(within(dialog).getByLabelText("主机记录"), { target: { value: "www2" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "保存修改" }));
    await waitFor(() => expect(puts.length).toBe(1));
    expect(puts[0]).toMatchObject({ rr: "www2", channelId: "ch-1" });
    expect(puts[0]).not.toHaveProperty("ttl");

    // 再编辑：显式改 TTL 为 900 才提交 ttl
    fireEvent.click(await screen.findByRole("button", { name: "编辑记录 www A" }));
    const dialog2 = await screen.findByRole("dialog");
    fireEvent.change(within(dialog2).getByLabelText("TTL"), { target: { value: "900" } });
    fireEvent.click(within(dialog2).getByRole("button", { name: "保存修改" }));
    await waitFor(() => expect(puts.length).toBe(2));
    expect(puts[1]).toMatchObject({ ttl: 900 });

    // 显式改为 599：报错且不提交
    fireEvent.click(await screen.findByRole("button", { name: "编辑记录 www A" }));
    const dialog3 = await screen.findByRole("dialog");
    fireEvent.change(within(dialog3).getByLabelText("TTL"), { target: { value: "599" } });
    expect(await within(dialog3).findByText("TTL 须在 600–86400 秒")).toBeInTheDocument();
    expect(within(dialog3).getByRole("button", { name: "保存修改" })).toBeDisabled();
    fireEvent.click(within(dialog3).getByRole("button", { name: "保存修改" }));
    await waitFor(() => expect(puts.length).toBe(2));
  });

  it("TTL 空值/NaN/小数：报错并阻止提交", async () => {
    let posted: Record<string, unknown> | null = null;
    mountDomainsApi({ onPostRecord: (body) => { posted = body; } });
    renderPage(<DomainsPage />);
    await screen.findByText("203.0.113.10");
    fireEvent.click(await screen.findByRole("button", { name: "新建记录" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("主机记录"), { target: { value: "api" } });
    fireEvent.change(within(dialog).getByLabelText("记录值"), { target: { value: "api.example.com" } });
    const ttl = within(dialog).getByLabelText("TTL");
    for (const bad of ["", "abc", "900.5"]) {
      fireEvent.change(ttl, { target: { value: bad } });
      expect(await within(dialog).findByText("TTL 须在 600–86400 秒")).toBeInTheDocument();
      expect(within(dialog).getByRole("button", { name: "创建记录" })).toBeDisabled();
    }
    fireEvent.click(within(dialog).getByRole("button", { name: "创建记录" }));
    await waitFor(() => expect(posted).toBeNull());
  });

  it("域名通道对话框：RAM 账户未选（失焦/提交后）显示字段级错误，非 admin 空 RAM 也有引导", async () => {
    let postedChannel: Record<string, unknown> | null = null;
    mountDomainsApi({
      ramAccounts: [],
      me: makeMeWithDomains(["domains:write"]),
      onPostChannel: (body) => { postedChannel = body; },
    });
    renderPage(<DomainsPage />);
    await screen.findByText("203.0.113.10");
    fireEvent.click(screen.getAllByRole("button", { name: /新建通道/ })[0]);
    const dialog = await screen.findByRole("dialog");
    expect(
      await within(dialog).findByText("请先在阿里云 RAM 管理登记账户"),
    ).toBeInTheDocument();
    expect(within(dialog).queryByRole("link", { name: /管理 RAM 账户/ })).toBeNull();
    fireEvent.change(within(dialog).getByLabelText("名称"), { target: { value: "备用通道" } });
    // 触发 RAM 字段失焦 → 出现「请选择 RAM 账户」字段级错误
    fireEvent.blur(within(dialog).getByLabelText("RAM 账户"));
    expect(await within(dialog).findByText("请选择 RAM 账户")).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "创建通道" })).toBeDisabled();
    fireEvent.click(within(dialog).getByRole("button", { name: "创建通道" }));
    await waitFor(() => expect(postedChannel).toBeNull());
  });

  it("非 admin 空 RAM 账户：引导文案可见且不显示管理 RAM 链接", async () => {
    mountDomainsApi({ ramAccounts: [], me: makeMeWithDomains(["domains:write"]) });
    renderPage(<DomainsPage />);
    await screen.findByText("203.0.113.10");
    fireEvent.click(screen.getAllByRole("button", { name: /新建通道/ })[0]);
    const dialog = await screen.findByRole("dialog");
    expect(await within(dialog).findByText("请先在阿里云 RAM 管理登记账户")).toBeInTheDocument();
    expect(within(dialog).queryByRole("link", { name: /管理 RAM 账户/ })).toBeNull();
  });

  it("创建通道：POST 提交体带 name/provider/ramAccountId/endpoint/status/priority", async () => {
    let posted: Record<string, unknown> | null = null;
    mountDomainsApi({
      me: makeMeWithDomains(["domains:write"], "admin"),
      onPostChannel: (body) => { posted = body; },
    });
    renderPage(<DomainsPage />);
    await screen.findByText("203.0.113.10");
    fireEvent.click(screen.getAllByRole("button", { name: /新建通道/ })[0]);
    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("名称"), { target: { value: "备用域名通道" } });
    fireEvent.change(within(dialog).getByLabelText("Endpoint（可选）"), {
      target: { value: "https://alidns.aliyuncs.com/" },
    });
    fireEvent.change(within(dialog).getByLabelText("优先级（0–10000）"), { target: { value: "200" } });
    // Base UI Select: pointerDown + click 打开，选择 RAM 账户
    const ramTrigger = within(dialog).getByLabelText("RAM 账户");
    fireEvent.pointerDown(ramTrigger, { button: 0, ctrlKey: false });
    fireEvent.click(ramTrigger);
    const option = await screen.findByRole("option", { name: /短信主账号/ });
    fireEvent.pointerDown(option, { button: 0, ctrlKey: false });
    fireEvent.pointerUp(option, { button: 0, ctrlKey: false });
    fireEvent.click(option);
    fireEvent.click(within(dialog).getByRole("button", { name: "创建通道" }));
    await waitFor(() => expect(posted).not.toBeNull());
    expect(posted).toMatchObject({
      name: "备用域名通道",
      provider: "aliyun",
      ramAccountId: "ram-1",
      endpoint: "https://alidns.aliyuncs.com/",
      status: "active",
      priority: 200,
    });
  });

  it("403：通道接口 403 显示权限不足（带页头），域名接口 403 在域名卡内显示权限不足", async () => {
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithDomains(["domains:write"]));
      if (url === "/api/domains/channels") {
        return json({ code: "E_FORBIDDEN", message: "当前账号没有执行此操作的权限" }, 403);
      }
      throw new Error(`unexpected request: ${url}`);
    });
    const first = renderPage(<DomainsPage />);
    expect(await screen.findByText("无法查看域名管理")).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "域名管理" })).toBeInTheDocument();
    first.unmount();

    // 通道成功但域名列表 403
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithDomains(["domains:write"]));
      if (url === "/api/domains/ram-accounts") return json({ items: RAM_ACCOUNTS });
      if (url === "/api/domains/channels") return json({ items: [CHANNEL] });
      if (url.startsWith("/api/domains?") || url === "/api/domains") {
        return json({ code: "E_FORBIDDEN", message: "当前账号没有执行此操作的权限" }, 403);
      }
      throw new Error(`unexpected request: ${url}`);
    });
    // 重新渲染（卸载已挂载组件避免旧 DOM 干扰）
    const { unmount } = renderPage(<DomainsPage />);
    expect(await screen.findByText("无法查看域名列表")).toBeInTheDocument();
    unmount();
  });

  it("分页：域名列表与解析记录翻页请求携带 page/pageSize", async () => {
    const calls: string[] = [];
    mountApi((url, init) => {
      calls.push(url);
      if (url.startsWith("/api/auth/me")) return json(makeMeWithDomains(["domains:write"]));
      if (url === "/api/domains/ram-accounts") return json({ items: RAM_ACCOUNTS });
      if (url === "/api/domains/channels") return json({ items: [CHANNEL] });
      if (url.startsWith("/api/domains?") || url === "/api/domains") {
        const parsed = new URL(url, "http://localhost");
        const page = Number(parsed.searchParams.get("page") ?? "1");
        const pageSize = Number(parsed.searchParams.get("pageSize") ?? "20");
        const items = page === 1 ? [DOMAIN] : [OTHER_DOMAIN];
        return json({ items, total: 25, page, pageSize });
      }
      if (url.startsWith("/api/domains/example.com/records")) {
        const parsed = new URL(url, "http://localhost");
        const page = Number(parsed.searchParams.get("page") ?? "1");
        const pageSize = Number(parsed.searchParams.get("pageSize") ?? "20");
        const items = page === 1 ? [RECORD] : [{ ...RECORD, recordId: "r-page2", rr: "p2" }];
        return json({ items, total: 25, page, pageSize });
      }
      throw new Error(`unexpected request: ${url} ${init.method ?? "GET"}`);
    });
    renderPage(<DomainsPage />);
    await screen.findByText("203.0.113.10");

    // 同页双列表只挂一个活动列表的 PaginationFooter（壳层页脚）：解析记录面板默认活动？
    // 进入域名卡片即切回域名列表。
    const footer = () => screen.getByRole("navigation", { name: "分页" }).closest('[data-slot="pagination-footer"]') as HTMLElement;
    /* 失败条件：若两张列表各挂内联 DataPagination（list-page-footer）或未进壳层 app-footer → 断言失败。 */
    expect(document.querySelector('[data-slot="app-footer"] [data-slot="pagination-footer"]')).not.toBeNull();
    expect(document.querySelector('[data-slot="list-page-footer"]')).toBeNull();
    const recordsPanel = screen.getByRole("region", { name: "解析记录" });
    // 记录分页：进入记录面板激活其页脚 → 翻到第 2 页
    fireEvent.pointerEnter(recordsPanel);
    await waitFor(() => expect(footer().getAttribute("data-slot")).toBe("pagination-footer"));
    expect(footer().querySelector('[data-slot="pagination-page-size"]')).not.toBeNull();
    expect(within(footer()).getByLabelText("第 2 页")).toHaveAttribute(
      "href",
      expect.stringContaining("recordsPage=2"),
    );
    fireEvent.click(within(footer()).getByRole("button", { name: "下一页" }));
    await waitFor(() =>
      expect(calls.some((url) => url.includes("/example.com/records") && url.includes("page=2"))).toBe(true),
    );

    // 域名分页：进入域名卡片激活域名列表页脚 → 翻到第 2 页
    const domainPanel = screen.getByRole("region", { name: "域名" });
    fireEvent.pointerEnter(domainPanel);
    await waitFor(() => expect(within(footer()).getByText(/共 25 条/)).toBeInTheDocument());
    expect(within(footer()).getByLabelText("第 2 页")).toHaveAttribute(
      "href",
      expect.stringContaining("page=2"),
    );
    /* P1-B：真实链接与左键翻页同语义——href 同样清 recordsPage/recordsPageSize/domain，不激活记录页脚。 */
    const domainPage2Href = within(footer()).getByLabelText("第 2 页").getAttribute("href") ?? "";
    expect(domainPage2Href).not.toContain("recordsPage");
    expect(domainPage2Href).not.toContain("domain=");
    fireEvent.click(within(footer()).getByRole("button", { name: "下一页" }));
    await waitFor(() =>
      expect(calls.some((url) => /\/api\/domains\?.*page=2/.test(url))).toBe(true),
    );
    /* 单层 footer：页脚只经壳层注册，内容区无 list-page-footer（待 shell 探针专用断言）。 */
    expect(document.querySelectorAll('[data-slot="pagination-footer"]').length).toBeLessThanOrEqual(1);
  });

  it("URL 直达与错误态：?channelId=ch-2&page=2 直开第 2 页；列表失败卸载页脚", async () => {
    const secondChannel: DomainChannel = {
      ...CHANNEL,
      id: "ch-2",
      name: "备用域名通道",
      priority: 50,
      createdAt: "2026-12-19T08:00:00.000Z",
    };
    const calls: string[] = [];
    mountApi((url) => {
      calls.push(url);
      if (url.startsWith("/api/auth/me")) return json(makeMeWithDomains(["domains:write"]));
      if (url === "/api/domains/ram-accounts") return json({ items: RAM_ACCOUNTS });
      if (url === "/api/domains/channels") return json({ items: [CHANNEL, secondChannel] });
      if (url.startsWith("/api/domains?") || url === "/api/domains") {
        const parsed = new URL(url, "http://localhost");
        const page = Number(parsed.searchParams.get("page") ?? "1");
        if (parsed.searchParams.get("channelId") === "ch-2") {
          return json({ items: [{ ...DOMAIN, domainName: "second.example" }], total: 25, page, pageSize: 20 });
        }
        return json({ items: [DOMAIN], total: 25, page, pageSize: 20 });
      }
      if (url.startsWith("/api/domains/second.example/records")) {
        return json({ items: [RECORD], total: 25, page: 2, pageSize: 20 });
      }
      throw new Error(`unexpected request: ${url}`);
    });
    const firstView = renderPage(<DomainsPage />, { route: "/domains?channelId=ch-2&page=2" });
    expect(await screen.findAllByText("second.example")).toHaveLength(2);
    await waitFor(() =>
      expect(
        calls.some(
          (url) =>
            url.startsWith("/api/domains?") &&
            url.includes("channelId=ch-2") &&
            url.includes("page=2"),
        ),
      ).toBe(true),
    );
    const pagination = document.querySelector<HTMLElement>(
      '[data-slot="app-footer"] [data-slot="pagination-footer"]',
    );
    expect(pagination).not.toBeNull();
    expect(within(pagination!).getByText("第 21–25 条，共 25 条")).toBeInTheDocument();
    expect(within(pagination!).getByRole("button", { name: "下一页" })).toBeDisabled();

    /* 域名列表错误态：页脚卸载。 */
    firstView.unmount();
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithDomains(["domains:write"]));
      if (url === "/api/domains/ram-accounts") return json({ items: RAM_ACCOUNTS });
      if (url === "/api/domains/channels") return json({ items: [CHANNEL] });
      if (url.startsWith("/api/domains?") || url === "/api/domains") {
        return json({ code: "E_INTERNAL", message: "服务异常" }, 500);
      }
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<DomainsPage />);
    expect(await screen.findByText("域名列表暂时无法加载")).toBeInTheDocument();
    expect(document.querySelector('[data-slot="app-footer"] [data-slot="pagination-footer"]')).toBeNull();
  });

  it("解析记录 URL 直达：?domain=other.example&recordsPage=2 激活记录页脚并请求第 2 页，链接保留域名", async () => {
    const calls: string[] = [];
    mountApi((url, init) => {
      calls.push(url);
      if (url.startsWith("/api/auth/me")) return json(makeMeWithDomains(["domains:write"]));
      if (url === "/api/domains/ram-accounts") return json({ items: RAM_ACCOUNTS });
      if (url === "/api/domains/channels") return json({ items: [CHANNEL] });
      if (url.startsWith("/api/domains?") || url === "/api/domains") {
        return json({ items: [DOMAIN, OTHER_DOMAIN], total: 2, page: 1, pageSize: 20 });
      }
      if (url.startsWith("/api/domains/other.example/records")) {
        const parsed = new URL(url, "http://localhost");
        const page = Number(parsed.searchParams.get("page") ?? "1");
        return json({ items: [{ ...RECORD, domainName: "other.example", rr: "api", recordId: "r-2" }], total: 45, page, pageSize: 20 });
      }
      if (url.startsWith("/api/domains/example.com/records")) {
        return json({ items: [RECORD], total: 1, page: 1, pageSize: 20 });
      }
      throw new Error(`unexpected request: ${url} ${init.method ?? "GET"}`);
    });
    const view = renderPage(<DomainsPage />, {
      route: "/domains?domain=other.example&recordsPage=2",
    });
    expect(await screen.findByText("203.0.113.10")).toBeInTheDocument();
    await waitFor(() =>
      expect(
        calls.some(
          (url) =>
            url.startsWith("/api/domains/other.example/records") &&
            url.includes("page=2"),
        ),
      ).toBe(true),
    );
    const pagination = document.querySelector<HTMLElement>(
      '[data-slot="app-footer"] [data-slot="pagination-footer"]',
    );
    expect(pagination).not.toBeNull();
    expect(within(pagination!).getByText("第 21–40 条，共 45 条")).toBeInTheDocument();
    expect(within(pagination!).getByLabelText("第 3 页")).toHaveAttribute(
      "href",
      expect.stringContaining("domain=other.example"),
    );
    expect(within(pagination!).getByLabelText("第 3 页")).toHaveAttribute(
      "href",
      expect.stringContaining("recordsPage=3"),
    );
    view.unmount();
  });

  it("停用通道点页头刷新：不请求 /api/domains", async () => {
    const disabledOnly: DomainChannel = {
      ...CHANNEL,
      id: "ch-2",
      name: "停用通道",
      status: "disabled",
      ramAccountStatus: "disabled",
    };
    const calls = mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMeWithDomains(["domains:write"]));
      if (url === "/api/domains/ram-accounts") return json({ items: RAM_ACCOUNTS });
      if (url === "/api/domains/channels") return json({ items: [disabledOnly] });
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<DomainsPage />);
    await screen.findByText("当前域名通道已停用");
    const channelsBefore = calls.calls.filter((url) => url === "/api/domains/channels").length;
    const before = calls.calls.filter((url) => url.startsWith("/api/domains?")).length;
    fireEvent.click(screen.getByRole("button", { name: /刷新/ }));
    await waitFor(() =>
      expect(calls.calls.filter((url) => url === "/api/domains/channels").length).toBeGreaterThan(
        channelsBefore,
      ),
    );
    expect(calls.calls.filter((url) => url.startsWith("/api/domains?")).length).toBe(before);
    expect(before).toBe(0);
  });

  it("双入口：accounts 入口 admin 的管理 RAM 链接不指向内部 /aliyun-ram", async () => {
    mountDomainsApi({ me: makeMeWithDomains(["domains:write"], "admin") });
    renderPage(
      <EntryProvider entry="accounts">
        <DomainsPage />
      </EntryProvider>,
    );
    const link = await screen.findByRole("link", { name: /管理 RAM 账户/ });
    expect(link.getAttribute("href")).toBe(`${hiveOrigin()}/aliyun-ram`);
    expect(link.getAttribute("href")).not.toBe("/aliyun-ram");
  });

  it("切换两个 active 通道：不会以旧域名 + 新 channelId 发记录请求", async () => {
    const secondChannel: DomainChannel = {
      ...CHANNEL,
      id: "ch-2",
      name: "备用域名通道",
      priority: 50,
      createdAt: "2026-12-19T08:00:00.000Z",
    };
    const calls: string[] = [];
    mountApi((url, init) => {
      calls.push(url);
      if (url.startsWith("/api/auth/me")) return json(makeMeWithDomains(["domains:write"]));
      if (url === "/api/domains/ram-accounts") return json({ items: RAM_ACCOUNTS });
      if (url === "/api/domains/channels") return json({ items: [CHANNEL, secondChannel] });
      if (url.startsWith("/api/domains?") || url === "/api/domains") {
        const parsed = new URL(url, "http://localhost");
        if (parsed.searchParams.get("channelId") === "ch-2") {
          return json({ items: [{ ...DOMAIN, domainName: "second.example" }], total: 1, page: 1, pageSize: 20 });
        }
        return json({ items: [DOMAIN], total: 1, page: 1, pageSize: 20 });
      }
      if (url.startsWith("/api/domains/example.com/records")) {
        return json({ items: [RECORD], total: 1, page: 1, pageSize: 20 });
      }
      if (url.startsWith("/api/domains/second.example/records")) {
        return json({ items: [{ ...RECORD, recordId: "r-s", domainName: "second.example", rr: "s" }], total: 1, page: 1, pageSize: 20 });
      }
      throw new Error(`unexpected request: ${url} ${init.method ?? "GET"}`);
    });
    renderPage(<DomainsPage />);
    await screen.findByText("203.0.113.10");

    const channelBar = screen.getByRole("region", { name: "域名通道" });
    const select = within(channelBar).getByRole("combobox", { name: "选择域名通道" });
    fireEvent.pointerDown(select, { button: 0, ctrlKey: false });
    fireEvent.click(select);
    const option = await screen.findByRole("option", { name: /备用域名通道/ });
    fireEvent.pointerDown(option, { button: 0, ctrlKey: false });
    fireEvent.pointerUp(option, { button: 0, ctrlKey: false });
    fireEvent.click(option);
    expect((await screen.findAllByText("second.example")).length).toBeGreaterThan(0);
    await waitFor(() =>
      expect(calls.some((url) => url.includes("/second.example/records") && url.includes("channelId=ch-2"))).toBe(true),
    );
    // 不得出现旧域名 + 新通道的记录请求
    expect(
      calls.some((url) => url.includes("/example.com/records") && url.includes("channelId=ch-2")),
    ).toBe(false);
  });

describe("DomainsPage · 对话框三段标准布局", () => {
  it("新建解析记录对话框为 split 三段：header 固定、DialogBody 唯一滚动、footer 固定", async () => {
    mountDomainsApi();
    renderPage(<DomainsPage />);
    expect(await screen.findByText("203.0.113.10")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /新建记录/ }));
    const dialog = await screen.findByRole("dialog");
    const info = splitDialogSummary(dialog);
    expect(info.isSplit).toBe(true);
    expect(info.headerHasPadding).toBe(true);
    expect(info.bodyIsScrollContainer).toBe(true);
    expect(info.footerFixed).toBe(true);
    expect(info.allOk).toBe(true);
  });
});

});
