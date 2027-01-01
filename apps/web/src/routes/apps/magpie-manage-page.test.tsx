// FDE2E Hive web —— Hive Magpie 管理页单测（五态 / Web Key 掩码 / 分组并发 / 余额分发 / 用量缓存）
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router";

import type {
  MagpieAccountOption,
  MagpieBinding,
  MagpieGroup,
  MagpieService,
} from "@/lib/api";
import { MagpieManagePage } from "@/routes/apps/magpie-manage-page";

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const SERVICE: MagpieService = {
  id: "11111111-2222-3333-4444-555555555555",
  slug: "fde2e",
  name: "FDE2E 默认",
  baseUrl: "https://fde2e.aiweb.xin",
  enabled: true,
  isDefault: true,
  webKeyConfigured: true,
  webKeyMask: "••••••••",
  userKeyCount: 2,
  createdAt: "2026-12-28T00:00:00.000Z",
  updatedAt: "2026-12-28T00:00:00.000Z",
};

const GROUPS: MagpieGroup[] = [
  {
    key: "normal",
    name: "普通组",
    defaultBalanceCents: 0,
    concurrency: 4,
    sortOrder: 0,
    memberCount: 2,
    updatedAt: "2026-12-28T00:00:00.000Z",
  },
  {
    key: "vip",
    name: "VIP 组",
    defaultBalanceCents: 1000,
    concurrency: 6,
    sortOrder: 1,
    memberCount: 0,
    updatedAt: "2026-12-28T00:00:00.000Z",
  },
  {
    key: "svip",
    name: "SVIP 组",
    defaultBalanceCents: 10000,
    concurrency: 10,
    sortOrder: 2,
    memberCount: 0,
    updatedAt: "2026-12-28T00:00:00.000Z",
  },
];

const BINDINGS: MagpieBinding[] = [
  {
    accountId: "acct-1",
    username: "alice",
    displayName: "Alice",
    serviceId: SERVICE.id,
    serviceSlug: "fde2e",
    serviceName: "FDE2E 默认",
    baseUrl: SERVICE.baseUrl,
    magpieKeyId: "mk-1",
    magpieKeyName: "hive-alice",
    magpieKeyMasked: "sk-magpie-key-…123456",
    groupKey: "normal",
    groupName: "普通组",
    concurrency: 4,
    balanceCents: 1000,
    quotasEnabled: true,
    usedCents: 123,
    usageSyncedAt: "2026-12-30T08:15:00.000Z",
    createdAt: "2026-12-28T00:00:00.000Z",
    updatedAt: "2026-12-28T00:00:00.000Z",
  },
];

const ACCOUNTS: MagpieAccountOption[] = [
  {
    id: "acct-1",
    username: "alice",
    displayName: "Alice",
    role: "user",
    status: "active",
    bound: true,
    groupKey: "normal",
    balanceCents: 1000,
    quotasEnabled: true,
    usedCents: 123,
    usageSyncedAt: "2026-12-30T08:15:00.000Z",
  },
  {
    id: "acct-2",
    username: "bob",
    displayName: "Bob",
    role: "user",
    status: "active",
    bound: false,
  },
];

const fetchMock = vi.fn<typeof fetch>();

function renderPage() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={["/apps/magpie"]}>
        <MagpieManagePage />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

function calls() {
  return fetchMock.mock.calls.map((call) => ({
    url: String(call[0]),
    method: (call[1] as RequestInit | undefined)?.method ?? "GET",
    body: (() => {
      const raw = (call[1] as RequestInit | undefined)?.body;
      if (typeof raw !== "string" || raw.length === 0) return undefined;
      try {
        return JSON.parse(raw) as Record<string, unknown>;
      } catch {
        return raw;
      }
    })(),
  }));
}

function mountApi(overrides?: {
  services?: MagpieService[];
  groups?: MagpieGroup[];
  bindings?: MagpieBinding[];
  accounts?: MagpieAccountOption[];
  groupUpdateResponse?: unknown;
  servicesStatus?: number;
}) {
  const services = overrides?.services ?? [SERVICE];
  const groups = overrides?.groups ?? GROUPS;
  const bindings = overrides?.bindings ?? BINDINGS;
  const accounts = overrides?.accounts ?? ACCOUNTS;
  fetchMock.mockImplementation((input, init) => {
    const url = String(input);
    const method = (init as RequestInit | undefined)?.method ?? "GET";
    if (overrides?.servicesStatus && overrides.servicesStatus >= 400) {
      return Promise.resolve(
        json({ code: "E_INTERNAL", message: "Magpie 管理暂时不可用" }, overrides.servicesStatus),
      );
    }
    if (url.startsWith("/api/apps/magpie/services") && method === "GET") {
      return Promise.resolve(json({ items: services }));
    }
    if (url.endsWith("/test") && method === "POST") {
      return Promise.resolve(json({ ok: true, baseUrl: SERVICE.baseUrl, keyCount: 13, latencyMs: 42 }));
    }
    if (url === "/api/apps/magpie/services" && method === "POST") {
      return Promise.resolve(json({ service: services[0] }, 201));
    }
    if (url.startsWith("/api/apps/magpie/services/") && method === "PUT") {
      return Promise.resolve(json({ service: services[0] }));
    }
    if (url.startsWith("/api/apps/magpie/services/") && method === "DELETE") {
      return Promise.resolve(json({ ok: true }));
    }
    if (url === "/api/apps/magpie/groups" && method === "GET") {
      return Promise.resolve(json({ items: groups }));
    }
    if (url.startsWith("/api/apps/magpie/groups/") && method === "PUT") {
      return Promise.resolve(
        json(
          overrides?.groupUpdateResponse ?? {
            group: { ...groups[0], concurrency: 8 },
            apply: { total: 2, succeeded: 2, failed: [] },
          },
        ),
      );
    }
    if (url.startsWith("/api/apps/magpie/bindings") && method === "GET") {
      return Promise.resolve(json({ items: bindings }));
    }
    if (url.startsWith("/api/apps/magpie/bindings/") && method === "PUT") {
      return Promise.resolve(json({ binding: { ...bindings[0], groupKey: "vip", balanceCents: 1000 } }));
    }
    if (url === "/api/apps/magpie/accounts" && method === "GET") {
      return Promise.resolve(json({ items: accounts }));
    }
    if (url === "/api/apps/magpie/balances/grant" && method === "POST") {
      return Promise.resolve(
        json({
          mode: "add",
          amountCents: 500,
          total: 2,
          succeeded: 1,
          failed: [{ accountId: "acct-2", username: "bob", error: "Magpie 上游请求失败" }],
        }),
      );
    }
    return Promise.resolve(json({ code: "E_NOT_FOUND", message: "not found" }, 404));
  });
  vi.stubGlobal("fetch", fetchMock);
}

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
});

describe("MagpieManagePage", () => {
  it("渲染实例列表：只显示 Web Key 掩码，测试连接可用", async () => {
    mountApi();
    renderPage();

    expect(await screen.findByText("FDE2E 默认")).toBeInTheDocument();
    expect(screen.getByText("••••••••")).toBeInTheDocument();
    expect(screen.getByText("默认")).toBeInTheDocument();
    expect(screen.getByText("https://fde2e.aiweb.xin")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /测试连接/ }));
    expect(await screen.findByText(/连接成功：FDE2E 默认 有 13 个网关 Key（42 ms）/)).toBeInTheDocument();
    const testCall = calls().find((call) => call.url.endsWith("/test"));
    expect(testCall?.method).toBe("POST");
  });

  it("新增实例：提交 webKey 后弹窗关闭且不回显明文", async () => {
    mountApi();
    renderPage();

    await screen.findByText("FDE2E 默认");
    fireEvent.click(screen.getByRole("button", { name: "新增实例" }));
    fireEvent.change(screen.getByLabelText("服务标识"), { target: { value: "legacy" } });
    fireEvent.change(screen.getByLabelText("名称"), { target: { value: "旧实例" } });
    fireEvent.change(screen.getByLabelText("服务地址（baseUrl）"), {
      target: { value: "https://magpie.aiweb.xin" },
    });
    fireEvent.change(screen.getByLabelText("Magpie Web Key"), {
      target: { value: "old-web-key-secret-0001" },
    });
    fireEvent.click(screen.getByRole("button", { name: "创建服务" }));

    await waitFor(() => {
      const post = calls().find((call) => call.method === "POST" && call.url === "/api/apps/magpie/services");
      expect(post?.body).toEqual({
        slug: "legacy",
        name: "旧实例",
        baseUrl: "https://magpie.aiweb.xin",
        webKey: "old-web-key-secret-0001",
        enabled: true,
        isDefault: false,
      });
    });
    await waitFor(() =>
      expect(screen.queryByLabelText("Magpie Web Key")).not.toBeInTheDocument(),
    );
    expect(document.body.textContent ?? "").not.toContain("old-web-key-secret-0001");
  });

  it("分组页默认展示普通组/VIP/SVIP 默认值，修改并发触发批量下发", async () => {
    mountApi();
    renderPage();

    await screen.findByText("FDE2E 默认");
    fireEvent.click(screen.getByRole("tab", { name: "分组与并发" }));

    expect(await screen.findByText("普通组")).toBeInTheDocument();
    expect(screen.getByText("VIP 组")).toBeInTheDocument();
    expect(screen.getByText("SVIP 组")).toBeInTheDocument();

    const editButtons = screen.getAllByRole("button", { name: "编辑" });
    fireEvent.click(editButtons[0]);
    const concurrencyInput = screen.getByLabelText("并发上限") as HTMLInputElement;
    fireEvent.change(concurrencyInput, { target: { value: "8" } });
    fireEvent.click(screen.getByRole("button", { name: "保存并下发" }));

    await waitFor(() => {
      const put = calls().find((call) => call.method === "PUT" && call.url === "/api/apps/magpie/groups/normal");
      expect(put?.body).toEqual({ name: "普通组", defaultBalanceCents: 0, concurrency: 8 });
    });
    expect(await screen.findByText(/并发批量下发（normal）：成功 2\/2/)).toBeInTheDocument();
  });

  it("用户 Key 页展示掩码与调整余额", async () => {
    mountApi();
    renderPage();

    await screen.findByText("FDE2E 默认");
    fireEvent.click(screen.getByRole("tab", { name: "用户 Key" }));

    expect(await screen.findByText("alice")).toBeInTheDocument();
    expect(screen.getByText("sk-magpie-key-…123456")).toBeInTheDocument();
    expect(screen.queryByText(/sk-magpie-key-0123/)).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "调整" }));
    const balanceInput = screen.getByLabelText("积分余额（USD）") as HTMLInputElement;
    fireEvent.change(balanceInput, { target: { value: "10.00" } });
    fireEvent.click(screen.getByRole("button", { name: "保存并下发" }));

    await waitFor(() => {
      const put = calls().find(
        (call) => call.method === "PUT" && call.url === "/api/apps/magpie/bindings/acct-1",
      );
      expect(put?.body).toEqual({ groupKey: "normal", balanceCents: 1000 });
    });
  });

  it("绑定表展示余额、已用、并发、配额可见与同步时间；未同步已用显示 —，且无余额上限列", async () => {
    const synced: MagpieBinding = {
      ...BINDINGS[0],
      accountId: "acct-1",
      username: "alice",
      balanceCents: 1000,
      usedCents: 123,
      quotasEnabled: true,
      usageSyncedAt: "2026-12-30T08:15:00.000Z",
    };
    const unsynced: MagpieBinding = {
      ...BINDINGS[0],
      accountId: "acct-2",
      username: "bob",
      magpieKeyId: "mk-2",
      magpieKeyName: "hive-bob",
      balanceCents: 200,
      quotasEnabled: false,
      // 未同步：usedCents 虽为 0 也必须显示 —。余额来自钱包余额列（始终显示）。
      usedCents: 0,
      usageSyncedAt: null,
    };
    mountApi({ bindings: [synced, unsynced] });
    renderPage();

    await screen.findByText("FDE2E 默认");
    fireEvent.click(screen.getByRole("tab", { name: "用户 Key" }));

    await screen.findByText("alice");
    const tables = screen.getAllByRole("table");
    const table = tables.find((candidate) =>
      Array.from(candidate.querySelectorAll("thead th")).some((th) => th.textContent === "余额"),
    );
    expect(table).toBeDefined();
    if (!table) return;
    const headers = Array.from(table.querySelectorAll("thead th")).map((th) => th.textContent);
    // 表头为 余额 / 已用 / 并发，不再有 余额上限 列。
    expect(headers).toContain("余额");
    expect(headers).toContain("已用");
    expect(headers).toContain("并发");
    expect(headers).toContain("配额可见");
    expect(headers).not.toContain("余额上限");
    expect(table.textContent ?? "").not.toContain("上限");

    const rowText = Array.from(table.querySelectorAll("tbody tr")).map((tr) => tr.textContent);
    expect(rowText).toHaveLength(2);
    const aliceCells = Array.from(table.querySelectorAll("tbody tr")[0].querySelectorAll("td")).map(
      (td) => td.textContent,
    );
    expect(aliceCells[3]).toBe("$10.00"); // 余额
    expect(aliceCells[4]).toBe("$1.23"); // 已用
    expect(aliceCells[5]).toBe("4"); // 并发
    expect(aliceCells[6]).toBe("可看用量");
    expect(aliceCells[7]).toContain("同步于 2026-12-30");

    const bobCells = Array.from(table.querySelectorAll("tbody tr")[1].querySelectorAll("td")).map(
      (td) => td.textContent,
    );
    expect(bobCells[3]).toBe("$2.00"); // 余额（钱包余额，始终展示）
    expect(bobCells[4]).toBe("—"); // 已用（未同步，即使 usedCents=0）
    expect(bobCells[6]).toBe("不可看用量");
    expect(bobCells[7]).not.toContain("同步于");
  });

  it("分发余额页部分失败时逐条展示失败原因", async () => {
    mountApi();
    renderPage();

    await screen.findByText("FDE2E 默认");
    fireEvent.click(screen.getByRole("tab", { name: "分发余额" }));
    const amountInput = await screen.findByLabelText("累加余额（USD）");
    fireEvent.change(amountInput, { target: { value: "5.00" } });
    fireEvent.click(screen.getByRole("button", { name: /分发余额到分组 普通组/ }));
    fireEvent.click(screen.getByRole("button", { name: "确认分发" }));

    await waitFor(() => {
      const post = calls().find((call) => call.url === "/api/apps/magpie/balances/grant");
      expect(post?.body).toEqual({ groupKey: "normal", amountCents: 500, mode: "add" });
    });
    expect(await screen.findByText(/分发完成：成功 1\/2/)).toBeInTheDocument();
    expect(screen.getByText(/bob：Magpie 上游请求失败/)).toBeInTheDocument();
  });

  it("无实例时新增弹窗默认勾选设为默认服务", async () => {
    mountApi({ services: [] });
    renderPage();

    expect(await screen.findByText("还没有 Magpie 实例")).toBeInTheDocument();
    const addButtons = screen.getAllByRole("button", { name: "新增实例" });
    fireEvent.click(addButtons[0]);
    expect(screen.getByLabelText("设为默认服务")).toHaveAttribute("aria-checked", "true");
  });

  it("加载失败展示错误态", async () => {
    mountApi({ servicesStatus: 500 });
    renderPage();
    expect(await screen.findByText("Magpie 服务列表暂时无法加载")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /重试/ })).toBeInTheDocument();
  });
});
