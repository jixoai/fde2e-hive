// FDE2E Hive web —— 管理组 · 能力分配页单测（Steps 3 步工作流，change feat-hive-capabilities-steps）
// 覆盖：未选空态落步骤 1 / 深链直达步骤 2 / 选账户进入步骤 2 / 步骤 2 目录 + 摘要 /
// 下一步进确认步 / 保存 payload / 破坏性移除二次确认 / 危险授予确认门 / 步骤回跳保留选择 /
// 切账户不串选择 / 步骤 3 直接能力明细与单项回收 / 搜索无结果 / 加载失败隐藏保存入口。
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter, useNavigate } from "react-router";

import { toast } from "sonner";

import { AdminCapabilitiesPage } from "@/routes/admin/capabilities-page";
import type { AccountsPage, Capability, CapabilityAdminResponse } from "@/lib/api";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));
const successToast = vi.mocked(toast.success);

type GrantInput = { capability: string; expiresAt?: string };

function makeAccount(id: string, overrides: Record<string, unknown> = {}) {
  return {
    id,
    username: id === "u1" ? "alice" : "bob",
    displayName: id === "u1" ? "Alice" : "Bob",
    email: `${id}@users.hive.internal`,
    role: "运维",
    banned: false,
    kind: "sub" as const,
    parentAccountId: "u0",
    createdVia: "internal" as const,
    mustChangePassword: false,
    initialPasswordExpiresAt: null,
    createdAt: "2026-11-01T08:00:00.000Z",
    banReason: null,
    banExpires: null,
    capabilities: [] as Capability[],
    ...overrides,
  };
}

const ACCOUNTS: AccountsPage = {
  total: 2,
  page: 1,
  pageSize: 20,
  items: [makeAccount("u1"), makeAccount("u2")],
};

const BASE_ITEMS: Capability[] = [
  { capability: "domains:read", source: "manual", expiresAt: null },
  { capability: "tunnels:release", source: "manual", expiresAt: null },
  { capability: "files.read", source: "invite", expiresAt: "2026-01-01T00:00:00.000Z" },
];

function capsResponse(items: Capability[] = BASE_ITEMS): CapabilityAdminResponse {
  return {
    items,
    effective: [
      ...items,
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
}

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const fetchMock = vi.fn<typeof fetch>();

/** 有状态 mock：PUT 成功后按提交 grants 更新能力清单（模拟服务端整套替换后回读）。 */
type MockOptions = {
  capsError?: boolean;
  /** PUT 第 N 次（1-based）返回 500，用于验证失败后重试路径。 */
  putFailOnce?: boolean;
  /** 为 true 时 PUT 挂起，返回 { resolvePut } 由测试手动放行（验证在途态）。 */
  deferPut?: boolean;
  /** 为 true 时 DELETE 挂起，用于验证回收在途跨账户。 */
  deferDelete?: boolean;
};

type DeferredPut = { resolve: () => void; accountId?: string };
type DeferredDelete = { resolve: () => void; accountId?: string };

function mockApi(options: MockOptions = {}): {
  pendingPuts: DeferredPut[];
  pendingDeletes: DeferredDelete[];
} {
  /* 按账户各自存状态：切账户/跨账户在途 PUT 完成后 refetch 不会把别的账户的清单串过来。 */
  const itemsByAccount = new Map<string, Capability[]>();
  const itemsFor = (accountId: string | undefined) =>
    itemsByAccount.get(accountId ?? "") ?? BASE_ITEMS;
  let putAttempts = 0;
  const pendingPuts: DeferredPut[] = [];
  const pendingDeletes: DeferredDelete[] = [];
  fetchMock.mockImplementation((input, init) => {
    const url = String(input);
    const method = (init as RequestInit | undefined)?.method ?? "GET";
    if (url.includes("/capabilities")) {
      if (options.capsError) {
        return Promise.resolve(json({ code: "E_INTERNAL", message: "服务异常" }, 500));
      }
      const accountId = url.match(/accounts\/([^/]+)\/capabilities/)?.[1];
      if (method === "PUT") {
        putAttempts += 1;
        if (options.putFailOnce && putAttempts === 1) {
          return Promise.resolve(json({ code: "E_INTERNAL", message: "保存服务暂时不可用" }, 500));
        }
        const body = JSON.parse(String((init as RequestInit).body)) as { grants: GrantInput[] };
        const apply = () => {
          itemsByAccount.set(
            accountId ?? "",
            body.grants.map((grant) => ({
              capability: grant.capability,
              source: "manual" as const,
              expiresAt: grant.expiresAt ?? null,
            })),
          );
        };
        if (options.deferPut) {
          return new Promise<Response>((resolve) => {
            pendingPuts.push({
              accountId,
              resolve: () => {
                apply();
                resolve(json(capsResponse(itemsFor(accountId))));
              },
            });
          });
        }
        apply();
        return Promise.resolve(json(capsResponse(itemsFor(accountId))));
      }
      if (method === "DELETE") {
        const slug = decodeURIComponent(url.split("/capabilities/")[1] ?? "");
        const apply = () => {
          itemsByAccount.set(
            accountId ?? "",
            itemsFor(accountId).filter((item) => item.capability !== slug),
          );
        };
        if (options.deferDelete) {
          return new Promise<Response>((resolve) => {
            pendingDeletes.push({
              accountId,
              resolve: () => {
                apply();
                resolve(json({ ok: true }));
              },
            });
          });
        }
        apply();
        return Promise.resolve(json({ ok: true }));
      }
      return Promise.resolve(json(capsResponse(itemsFor(accountId))));
    }
    if (url.startsWith("/api/admin/accounts?") && method === "GET") {
      return Promise.resolve(json(ACCOUNTS));
    }
    return Promise.resolve(json(ACCOUNTS));
  });
  vi.stubGlobal("fetch", fetchMock);
  return { pendingPuts, pendingDeletes };
}

let navigateRef: ((to: string) => void) | null = null;

function Navigator() {
  const navigate = useNavigate();
  navigateRef = (to: string) => navigate(to, { replace: true });
  return null;
}

function renderPage(entry = "/capabilities") {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[entry]}>
        <Navigator />
        <AdminCapabilitiesPage />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

function clickNext(): void {
  fireEvent.click(screen.getByRole("button", { name: /下一步：确认并保存/ }));
}

function calledUrls(): string[] {
  return fetchMock.mock.calls.map((call) => String(call[0]));
}

function putCalls() {
  return fetchMock.mock.calls.filter(
    (call) => (call[1] as RequestInit | undefined)?.method === "PUT",
  );
}

function stepEl(id: string): HTMLElement {
  const el = document.querySelector(`[data-slot="step"][data-step="${id}"]`);
  if (!el) throw new Error(`step ${id} not found`);
  return el as HTMLElement;
}

function currentRegion(name: RegExp): HTMLElement {
  return screen.getByRole("region", { name });
}

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
  successToast.mockClear();
});

describe("AdminCapabilitiesPage · 步骤 1 选择账户", () => {
  it("未选账户：落步骤 1，不请求能力清单，不渲染目录与保存入口", async () => {
    mockApi();
    renderPage();

    expect(stepEl("select")).toHaveAttribute("aria-current", "step");
    expect(stepEl("configure")).toHaveAttribute("data-status", "upcoming");
    const region = currentRegion(/选择账户/);
    expect(await within(region).findByRole("radio", { name: /Alice/ })).toBeInTheDocument();
    expect(calledUrls().some((url) => url.includes("/capabilities"))).toBe(false);
    expect(screen.queryByText("能力目录")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /保存变更/ })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: /下一步：配置能力/ })).toBeDisabled();
  });

  it("选中账户后进入步骤 2（配置能力）并加载该账户能力清单", async () => {
    mockApi();
    renderPage();

    fireEvent.click(await screen.findByRole("radio", { name: /Alice/ }));

    expect(stepEl("select")).toHaveAttribute("data-status", "done");
    expect(stepEl("configure")).toHaveAttribute("aria-current", "step");
    expect(await screen.findByText("能力目录")).toBeInTheDocument();
    expect(await screen.findByRole("heading", { name: "Alice" })).toBeInTheDocument();
    expect(calledUrls().some((url) => url.includes("/api/admin/accounts/u1/capabilities"))).toBe(
      true,
    );
  });
});

describe("AdminCapabilitiesPage · 深链账户兜底", () => {
  it("深链账户不在账户列表第一页：按 id 取详情展示主体摘要", async () => {
    const zed = makeAccount("u9", {
      username: "zed",
      displayName: "Zed",
      kind: "personal",
      parentAccountId: null,
    });
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      const method = (init as RequestInit | undefined)?.method ?? "GET";
      if (url.includes("/capabilities")) return Promise.resolve(json(capsResponse(BASE_ITEMS)));
      if (url.startsWith("/api/admin/accounts?")) return Promise.resolve(json(ACCOUNTS));
      if (url === "/api/admin/accounts/u9" && method === "GET") {
        return Promise.resolve(json({ account: zed }));
      }
      return Promise.resolve(json({ ok: true }));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage("/capabilities?accountId=u9");

    expect(await screen.findByRole("heading", { name: "Zed" })).toBeInTheDocument();
    expect(screen.getByText("zed")).toBeInTheDocument();
  });
});

describe("AdminCapabilitiesPage · 步骤 2 配置能力", () => {
  it("深链 ?accountId= 直达步骤 2：主体面板 + 能力目录 + 摘要，保存按钮只在步骤 3", async () => {
    mockApi();
    renderPage("/capabilities?accountId=u1");

    expect(await screen.findByRole("heading", { name: "Alice" })).toBeInTheDocument();
    expect(screen.getAllByText("alice").length).toBeGreaterThan(0);
    expect(screen.getByText("组织成员")).toBeInTheDocument();
    expect(screen.getByText("u0")).toBeInTheDocument();
    expect(stepEl("configure")).toHaveAttribute("aria-current", "step");

    expect(await screen.findByText("能力目录")).toBeInTheDocument();
    expect(screen.getAllByText("查看域名").length).toBeGreaterThan(0);
    expect(screen.getAllByText("申请与修改").length).toBeGreaterThan(0);
    expect(screen.getAllByText(/继承.*不可在此移除/).length).toBeGreaterThan(0);

    /* 步骤 2 页脚：上一步 / 下一步；保存按钮不在本步（hideSave）。 */
    expect(screen.getByRole("button", { name: /下一步：确认并保存/ })).toBeEnabled();
    expect(screen.queryByRole("button", { name: /保存变更/ })).not.toBeInTheDocument();
    expect(screen.queryByText("直接能力明细")).not.toBeInTheDocument();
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

  it("步骤 2 → 3 回跳保留未保存选择；切账户不把旧账户选择带过去", async () => {
    mockApi();
    renderPage("/capabilities?accountId=u1");

    /* 取消已授予的「查看域名」（baseline 选中）。 */
    const domainBox = await screen.findByRole("checkbox", { name: "查看域名" });
    expect(domainBox).toHaveAttribute("aria-checked", "true");
    fireEvent.click(domainBox);
    expect(domainBox).toHaveAttribute("aria-checked", "false");

    fireEvent.click(screen.getByRole("button", { name: /下一步：确认并保存/ }));
    expect(stepEl("confirm")).toHaveAttribute("aria-current", "step");

    /* 回跳步骤 2（点击步骤条的已完成步骤）：未保存选择仍保留。 */
    fireEvent.click(within(stepEl("configure")).getByRole("button"));
    expect(stepEl("configure")).toHaveAttribute("aria-current", "step");
    expect(
      await screen.findByRole("checkbox", { name: "查看域名" }),
    ).toHaveAttribute("aria-checked", "false");

    /* 回步骤 1 改选 Bob：Bob 的勾选回落到其基线（查看域名 为选中），不继承 Alice 的改动。 */
    fireEvent.click(screen.getByRole("button", { name: /上一步/ }));
    fireEvent.click(await screen.findByRole("radio", { name: /Bob/ }));
    expect(await screen.findByRole("heading", { name: "Bob" })).toBeInTheDocument();
    expect(
      await screen.findByRole("checkbox", { name: "查看域名" }),
    ).toHaveAttribute("aria-checked", "true");
  });
});

describe("AdminCapabilitiesPage · 步骤 3 确认并保存", () => {
  it("确认步只读变更清单：新增/回收逐项列出，保存 payload 继承项不提交、既有项保留 expiresAt", async () => {
    mockApi();
    renderPage("/capabilities?accountId=u1");

    /* 回收 domains:read，授予 domains:write；继承的 audit:read 不在提交面里。 */
    fireEvent.click(await screen.findByRole("checkbox", { name: "查看域名" }));
    fireEvent.click(screen.getByRole("checkbox", { name: "申请与修改" }));
    fireEvent.click(screen.getByRole("button", { name: /下一步：确认并保存/ }));

    const region = currentRegion(/确认并保存/);
    expect(await within(region).findByText("变更摘要")).toBeInTheDocument();
    expect(within(region).getByText("Alice · alice")).toBeInTheDocument();
    /* 新增/回收逐项（限定在确认步的变更清单里，避免与直接能力明细的同名文本冲突）。 */
    const diffList = region.querySelector('[data-slot="capability-confirm-diff"]') as HTMLElement;
    expect(diffList).not.toBeNull();
    expect(within(diffList).getByText("申请与修改")).toBeInTheDocument();
    expect(within(diffList).getByText("查看域名")).toBeInTheDocument();
    expect(within(diffList).getAllByText(/^[+−]$/)).toHaveLength(2);

    fireEvent.click(screen.getByRole("button", { name: /保存变更/ }));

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

    /* 回读后（服务端已更新）摘要归零并出现行内成功回执。 */
    expect(await within(region).findByText(/已保存 2 项能力/)).toBeInTheDocument();
  });

  it("步骤 3 直接能力明细：人话名 + 来源 + 有效期 + 过期状态，可单项回收", async () => {
    mockApi();
    renderPage("/capabilities?accountId=u1");

    fireEvent.click(await screen.findByRole("button", { name: /下一步：确认并保存/ }));
    expect(stepEl("confirm")).toHaveAttribute("aria-current", "step");

    const detailCard = screen.getByText("直接能力明细").closest('[data-slot="card"]');
    expect(detailCard).not.toBeNull();
    const list = within(detailCard as HTMLElement).getByRole("list");
    expect(within(list).getAllByRole("listitem")).toHaveLength(3);
    expect(within(list).getByText("读取文件")).toBeInTheDocument();
    expect(
      within(list).getByText(/来源：邀请注册 · 有效至 \d{4}-\d{2}-\d{2} \d{2}:\d{2}$/),
    ).toBeInTheDocument();
    expect(within(list).getByText("已过期")).toHaveAttribute("data-tone", "warning");

    fireEvent.click(within(list).getByRole("button", { name: "回收 读取文件" }));
    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText(/将从该账户移除「读取文件」/)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "回收能力" }));

    await waitFor(() => {
      expect(
        calledUrls().some((url) => url.includes("/api/admin/accounts/u1/capabilities/files.read")),
      ).toBe(true);
    });
    /* 回收后列表即时剔除该项（缓存更新 + refetch 回读一致）。 */
    await waitFor(() => {
      const card = screen.getByText("直接能力明细").closest('[data-slot="card"]') as HTMLElement;
      expect(within(card).queryByText("读取文件")).not.toBeInTheDocument();
    });
    expect(within(list).getAllByRole("listitem")).toHaveLength(2);
  });

  it("回收过期项后立即保存：已回收的过期项不会被 buildGrantPayload 保留写回", async () => {
    mockApi();
    renderPage("/capabilities?accountId=u1");

    await screen.findByText("能力目录");
    clickNext();
    const detailCard = screen.getByText("直接能力明细").closest('[data-slot="card"]') as HTMLElement;
    fireEvent.click(within(detailCard).getByRole("button", { name: "回收 读取文件" }));
    const dialog = await screen.findByRole("alertdialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "回收能力" }));
    await waitFor(() =>
      expect(calledUrls().some((url) => url.endsWith("/capabilities/files.read"))).toBe(true),
    );

    /* 不做别的改动：回到步骤 2 改选一个能力使其可保存，再保存——payload 不得含 files.read。 */
    fireEvent.click(screen.getByRole("button", { name: /上一步：返回配置/ }));
    fireEvent.click(await screen.findByRole("checkbox", { name: "查看隧道" }));
    clickNext();
    fireEvent.click(screen.getByRole("button", { name: /保存变更/ }));
    await waitFor(() => expect(putCalls()).toHaveLength(1));
    const body = JSON.parse(String((putCalls()[0][1] as RequestInit).body)) as {
      grants: Array<{ capability: string }>;
    };
    expect(body.grants.map((grant) => grant.capability)).not.toContain("files.read");
  });

  it("破坏性移除：步骤 3 保存前弹二次确认，取消不保存，确认后才 PUT", async () => {
    mockApi();
    renderPage("/capabilities?accountId=u1");

    /* 取消已授予的「释放隧道」（danger）。 */
    fireEvent.click(await screen.findByRole("checkbox", { name: "释放隧道" }));
    fireEvent.click(screen.getByRole("button", { name: /下一步：确认并保存/ }));
    expect(stepEl("confirm")).toHaveAttribute("aria-current", "step");

    fireEvent.click(screen.getByRole("button", { name: /保存变更/ }));

    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText("保存会回收破坏性能力")).toBeInTheDocument();
    expect(within(dialog).getByText(/不可逆/)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "取消" }));
    expect(putCalls()).toHaveLength(0);
    expect(screen.getByRole("button", { name: /保存变更/ })).toBeEnabled();

    fireEvent.click(screen.getByRole("button", { name: /保存变更/ }));
    const retryDialog = await screen.findByRole("alertdialog");
    fireEvent.click(within(retryDialog).getByRole("button", { name: "回收 1 项并保存" }));

    await waitFor(() => expect(putCalls()).toHaveLength(1));
    const body = JSON.parse(String((putCalls()[0][1] as RequestInit).body)) as {
      grants: Array<{ capability: string }>;
    };
    expect(body.grants.map((grant) => grant.capability)).not.toContain("tunnels:release");
  });

  it("危险授予确认门：步骤 3 未勾选确认不可保存，勾选后放行", async () => {
    mockApi();
    renderPage("/capabilities?accountId=u1");

    fireEvent.click(await screen.findByRole("checkbox", { name: "释放域名" }));
    fireEvent.click(screen.getByRole("button", { name: /下一步：确认并保存/ }));

    const region = currentRegion(/确认并保存/);
    expect(within(region).getByText("1 项破坏性能力待授予")).toBeInTheDocument();
    const save = screen.getByRole("button", { name: /保存变更/ });
    /* 保存键可点（仅无改动/保存中禁用）；未勾选确认时点击 → 不发 PUT，就地提示勾选。 */
    expect(save).toBeEnabled();
    fireEvent.click(save);
    expect(putCalls()).toHaveLength(0);
    expect(within(region).getByText(/保存前请勾选/)).toBeInTheDocument();

    fireEvent.click(
      within(region).getByRole("checkbox", { name: /我确认这些能力可释放或吊销资源/ }),
    );
    fireEvent.click(save);

    await waitFor(() => expect(putCalls()).toHaveLength(1));
    const body = JSON.parse(String((putCalls()[0][1] as RequestInit).body)) as {
      grants: Array<{ capability: string }>;
    };
    expect(body.grants.map((grant) => grant.capability)).toContain("domains:release");
  });
});

describe("AdminCapabilitiesPage · URL 步骤与重试路径", () => {
  it("?step=confirm 直达确认步；?step=select 落回步骤 1", async () => {
    mockApi();
    const confirmView = renderPage("/capabilities?accountId=u1&step=confirm");
    expect(await screen.findByText("变更摘要")).toBeInTheDocument();
    expect(stepEl("confirm")).toHaveAttribute("aria-current", "step");
    confirmView.unmount();

    mockApi();
    renderPage("/capabilities?accountId=u1&step=select");
    expect(await screen.findByRole("radio", { name: /Alice/ })).toBeInTheDocument();
    expect(stepEl("select")).toHaveAttribute("aria-current", "step");
  });

  it("保存失败后改选：旧错误清空，需重新勾选确认门才可保存", async () => {
    mockApi({ putFailOnce: true });
    renderPage("/capabilities?accountId=u1");

    /* 首次失败：新增破坏性能力并勾选确认 → PUT 500。 */
    fireEvent.click(await screen.findByRole("checkbox", { name: "释放域名" }));
    clickNext();
    const region = currentRegion(/确认并保存/);
    fireEvent.click(within(region).getByRole("checkbox", { name: /我确认这些能力可释放或吊销资源/ }));
    fireEvent.click(screen.getByRole("button", { name: /保存变更/ }));
    expect(await screen.findByText("保存失败")).toBeInTheDocument();
    expect(putCalls()).toHaveLength(1);

    /* 回步骤 2 改选（清掉确认勾选）：取消「释放域名」，改选另一项破坏性能力「封禁账号」。 */
    fireEvent.click(screen.getByRole("button", { name: /上一步：返回配置/ }));
    fireEvent.click(await screen.findByRole("checkbox", { name: "释放域名" }));
    fireEvent.click(screen.getByRole("checkbox", { name: "封禁账号" }));
    clickNext();
    /* 错误块已随选择变化消失（put.reset）；新选择需要重新确认。 */
    expect(screen.queryByText("保存失败")).not.toBeInTheDocument();
    const save = screen.getByRole("button", { name: /保存变更/ });
    fireEvent.click(save);
    expect(putCalls()).toHaveLength(1);
    expect(within(currentRegion(/确认并保存/)).getByText(/保存前请勾选/)).toBeInTheDocument();

    fireEvent.click(
      within(currentRegion(/确认并保存/)).getByRole("checkbox", {
        name: /我确认这些能力可释放或吊销资源/,
      }),
    );
    fireEvent.click(save);
    await waitFor(() => expect(putCalls()).toHaveLength(2));
    const body = JSON.parse(String((putCalls()[1][1] as RequestInit).body)) as {
      grants: Array<{ capability: string }>;
    };
    expect(body.grants.map((grant) => grant.capability)).toContain("accounts:ban");
    expect(body.grants.map((grant) => grant.capability)).not.toContain("domains:release");
  });

  it("保存失败后用「重试保存」按钮：确认仍满足时直接重试；切账户后旧账户错误不串入", async () => {
    mockApi({ putFailOnce: true });
    renderPage("/capabilities?accountId=u1");

    fireEvent.click(await screen.findByRole("checkbox", { name: "查看隧道" }));
    clickNext();
    fireEvent.click(screen.getByRole("button", { name: /保存变更/ }));
    expect(await screen.findByText("保存失败")).toBeInTheDocument();

    /* 不切账户：点「重试保存」直接成功（第二次 PUT mock 放行）。 */
    fireEvent.click(screen.getByRole("button", { name: "重试保存" }));
    await waitFor(() => expect(putCalls()).toHaveLength(2));
    await waitFor(() => expect(screen.queryByText("保存失败")).not.toBeInTheDocument());

    /* 切到 Bob 再触发一次失败（mock 已放行？再开一个失败账户模拟：直接复用同一场景用 putFailOnce 已消耗）。
       改为验证切换账户时错误块不残留：先造一个失败，再切账户。 */
    mockApi({ putFailOnce: true });
    fireEvent.click(screen.getByRole("button", { name: /上一步：返回配置/ }));
    fireEvent.click(screen.getByRole("button", { name: /上一步/ }));
    fireEvent.click(await screen.findByRole("radio", { name: /Bob/ }));
    await screen.findByRole("heading", { name: "Bob" });
    fireEvent.click(await screen.findByRole("checkbox", { name: "查看隧道" }));
    clickNext();
    fireEvent.click(screen.getByRole("button", { name: /保存变更/ }));
    expect(await screen.findByText("保存失败")).toBeInTheDocument();
    /* 切回 Alice：Bob 的保存失败不显示。 */
    fireEvent.click(within(stepEl("select")).getByRole("button"));
    fireEvent.click(await screen.findByRole("radio", { name: /Alice/ }));
    await screen.findByRole("heading", { name: "Alice" });
    fireEvent.click(screen.getByRole("button", { name: /下一步：确认并保存/ }));
    expect(screen.queryByText("保存失败")).not.toBeInTheDocument();
  });

  it("破坏性移除保存失败后点「重试保存」：再次走二次确认（不直接 PUT）", async () => {
    mockApi({ putFailOnce: true });
    renderPage("/capabilities?accountId=u1");

    fireEvent.click(await screen.findByRole("checkbox", { name: "释放隧道" }));
    clickNext();
    fireEvent.click(screen.getByRole("button", { name: /保存变更/ }));
    const first = await screen.findByRole("alertdialog");
    fireEvent.click(within(first).getByRole("button", { name: "回收 1 项并保存" }));
    expect(await screen.findByText("保存失败")).toBeInTheDocument();
    expect(putCalls()).toHaveLength(1);

    /* 重试保存：再次弹二次确认，取消则不 PUT。 */
    fireEvent.click(screen.getByRole("button", { name: "重试保存" }));
    const retry = await screen.findByRole("alertdialog");
    expect(within(retry).getByText("保存会回收破坏性能力")).toBeInTheDocument();
    fireEvent.click(within(retry).getByRole("button", { name: "取消" }));
    expect(putCalls()).toHaveLength(1);

    fireEvent.click(screen.getByRole("button", { name: "重试保存" }));
    const again = await screen.findByRole("alertdialog");
    fireEvent.click(within(again).getByRole("button", { name: "回收 1 项并保存" }));
    await waitFor(() => expect(putCalls()).toHaveLength(2));
  });

  it("回收在用项后：步骤 2 取消勾选、变更摘要同步（draft/baseline 一致）", async () => {
    mockApi();
    renderPage("/capabilities?accountId=u1");

    await screen.findByText("能力目录");
    clickNext();
    const detailCard = screen.getByText("直接能力明细").closest('[data-slot="card"]') as HTMLElement;
    fireEvent.click(within(detailCard).getByRole("button", { name: "回收 查看域名" }));
    const dialog = await screen.findByRole("alertdialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "回收能力" }));
    await waitFor(() =>
      expect(calledUrls().some((url) => url.endsWith("/capabilities/domains%3Aread") || url.endsWith("/capabilities/domains:read"))).toBe(true),
    );

    fireEvent.click(screen.getByRole("button", { name: /上一步：返回配置/ }));
    expect(await screen.findByRole("checkbox", { name: "查看域名" })).toHaveAttribute(
      "aria-checked",
      "false",
    );
    /* baseline 已由缓存剔除：不再显示「回收 1」的脏态。 */
    expect(screen.getByText(/与已保存版本一致/)).toBeInTheDocument();
  });

  it("保存回执绑定账户：Alice 保存后切到 Bob 不显示 Alice 的「已保存」", async () => {
    mockApi();
    renderPage("/capabilities?accountId=u1");

    fireEvent.click(await screen.findByRole("checkbox", { name: "查看隧道" }));
    clickNext();
    fireEvent.click(screen.getByRole("button", { name: /保存变更/ }));
    await waitFor(() => expect(screen.getByText(/已保存 3 项能力/)).toBeInTheDocument());

    fireEvent.click(within(stepEl("select")).getByRole("button"));
    fireEvent.click(await screen.findByRole("radio", { name: /Bob/ }));
    await screen.findByRole("heading", { name: "Bob" });
    clickNext();
    expect(screen.queryByText(/已保存 \d+ 项能力/)).not.toBeInTheDocument();
  });

  it("步骤 2 的「重置」恢复 baseline 并清掉确认门/告警", async () => {
    mockApi();
    renderPage("/capabilities?accountId=u1");

    fireEvent.click(await screen.findByRole("checkbox", { name: "释放域名" }));
    clickNext();
    const region = currentRegion(/确认并保存/);
    fireEvent.click(screen.getByRole("button", { name: "保存变更" }));
    expect(within(region).getByText(/保存前请勾选/)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /上一步：返回配置/ }));
    fireEvent.click(await screen.findByRole("button", { name: /重置/ }));
    expect(screen.getByRole("checkbox", { name: "释放域名" })).toHaveAttribute(
      "aria-checked",
      "false",
    );
    clickNext();
    expect(screen.getByText("与已保存版本一致")).toBeInTheDocument();
    expect(screen.queryByText(/保存前请勾选/)).not.toBeInTheDocument();
    /* 无改动：保存键禁用。 */
    expect(screen.getByRole("button", { name: /保存变更/ })).toBeDisabled();
  });
});

describe("AdminCapabilitiesPage · 跨账户确认门与告警", () => {
  it("confirmDanger 绑定账户：Alice 勾选确认后切到 Bob 需重新勾选", async () => {
    mockApi();
    renderPage("/capabilities?accountId=u1");

    fireEvent.click(await screen.findByRole("checkbox", { name: "释放域名" }));
    clickNext();
    const region = currentRegion(/确认并保存/);
    const gate = within(region).getByRole("checkbox", { name: /我确认这些能力可释放或吊销资源/ });
    fireEvent.click(gate);
    expect(gate).toHaveAttribute("aria-checked", "true");

    /* 切到 Bob 再选同样危险项：确认勾选不继承。 */
    fireEvent.click(within(stepEl("select")).getByRole("button"));
    fireEvent.click(await screen.findByRole("radio", { name: /Bob/ }));
    await screen.findByRole("heading", { name: "Bob" });
    fireEvent.click(await screen.findByRole("checkbox", { name: "释放域名" }));
    clickNext();
    const bobRegion = currentRegion(/确认并保存/);
    const bobGate = within(bobRegion).getByRole("checkbox", { name: /我确认这些能力可释放或吊销资源/ });
    expect(bobGate).toHaveAttribute("aria-checked", "false");
    const save = screen.getByRole("button", { name: /保存变更/ });
    fireEvent.click(save);
    expect(putCalls()).toHaveLength(0);
    expect(within(bobRegion).getByText(/保存前请勾选/)).toHaveAttribute("role", "alert");
  });

  it("gateWarning 绑定账户且有 role=alert：Alice 告警后切到 Bob 不残留", async () => {
    mockApi();
    renderPage("/capabilities?accountId=u1");

    fireEvent.click(await screen.findByRole("checkbox", { name: "释放域名" }));
    clickNext();
    const region = currentRegion(/确认并保存/);
    fireEvent.click(screen.getByRole("button", { name: /保存变更/ }));
    expect(within(region).getByText(/保存前请勾选/)).toHaveAttribute("role", "alert");

    fireEvent.click(within(stepEl("select")).getByRole("button"));
    fireEvent.click(await screen.findByRole("radio", { name: /Bob/ }));
    await screen.findByRole("heading", { name: "Bob" });
    expect(screen.queryByText(/保存前请勾选/)).not.toBeInTheDocument();
    clickNext();
    expect(screen.queryByText(/保存前请勾选/)).not.toBeInTheDocument();
  });
});

describe("AdminCapabilitiesPage · 保存中与账户归属", () => {
  it("confirmDanger 账户归属隔离：Bob 预置 danger 草稿 → 切 Alice 勾选确认 → 切回 Bob 不经改选 gate 仍为未勾选，点保存不发 PUT", async () => {
    mockApi();
    renderPage("/capabilities?accountId=u2");

    /* Bob 先勾选危险项（产生草稿），然后进确认步看到 gate。 */
    await screen.findByText("能力目录");
    fireEvent.click(await screen.findByRole("checkbox", { name: "释放域名" }));
    clickNext();
    const bobRegion1 = currentRegion(/确认并保存/);
    expect(
      within(bobRegion1).getByRole("checkbox", { name: /我确认这些能力可释放或吊销资源/ }),
    ).toHaveAttribute("aria-checked", "false");

    /* 切到 Alice 并勾选确认。 */
    fireEvent.click(within(stepEl("select")).getByRole("button"));
    fireEvent.click(await screen.findByRole("radio", { name: /Alice/ }));
    await screen.findByRole("heading", { name: "Alice" });
    fireEvent.click(await screen.findByRole("checkbox", { name: "释放域名" }));
    clickNext();
    const aliceRegion = currentRegion(/确认并保存/);
    fireEvent.click(
      within(aliceRegion).getByRole("checkbox", { name: /我确认这些能力可释放或吊销资源/ }),
    );
    expect(
      within(aliceRegion).getByRole("checkbox", { name: /我确认这些能力可释放或吊销资源/ }),
    ).toHaveAttribute("aria-checked", "true");

    /* 切回 Bob：草稿按账户保留（危险项仍选中），但确认勾选不继承；不经改选直接下一步保存 → 不发 PUT。 */
    fireEvent.click(within(stepEl("select")).getByRole("button"));
    fireEvent.click(await screen.findByRole("radio", { name: /Bob/ }));
    await screen.findByRole("heading", { name: "Bob" });
    clickNext();
    const bobRegion2 = currentRegion(/确认并保存/);
    expect(within(bobRegion2).getByText("1 项破坏性能力待授予")).toBeInTheDocument();
    const bobGate = within(bobRegion2).getByRole("checkbox", {
      name: /我确认这些能力可释放或吊销资源/,
    });
    expect(bobGate).toHaveAttribute("aria-checked", "false");
    fireEvent.click(screen.getByRole("button", { name: /保存变更/ }));
    expect(putCalls()).toHaveLength(0);
    expect(within(bobRegion2).getByText(/保存前请勾选/)).toBeInTheDocument();
  });

  it("保存在途：选择器只读、步骤回跳禁用、页脚禁用；PUT 完成后回执出现", async () => {
    const { pendingPuts } = mockApi({ deferPut: true });
    renderPage("/capabilities?accountId=u1");

    fireEvent.click(await screen.findByRole("checkbox", { name: "查看隧道" }));
    clickNext();
    fireEvent.click(screen.getByRole("button", { name: /保存变更/ }));
    await waitFor(() => expect(pendingPuts).toHaveLength(1));

    /* 页脚按钮与步骤条触发器在途禁用/降级。 */
    expect(screen.getByRole("button", { name: /上一步：返回配置/ })).toBeDisabled();
    expect(screen.getByRole("button", { name: /保存变更/ })).toBeDisabled();
    expect(within(stepEl("configure")).queryByRole("button")).toBeNull();

    /* 浏览器后退到步骤 2：选择器只读（改选被拒），在途 PUT 不被 detach。 */
    navigateRef?.("/capabilities?accountId=u1");
    await waitFor(() => expect(screen.getByText("能力目录")).toBeInTheDocument());
    const domainBox = await screen.findByRole("checkbox", { name: "查看域名" });
    expect(domainBox).toHaveAttribute("aria-disabled", "true");
    expect(screen.getAllByText("只读").length).toBeGreaterThan(0);
    fireEvent.click(domainBox);
    expect(domainBox).toHaveAttribute("aria-checked", "true");

    pendingPuts[0].resolve();
    /* 回到确认步：回执出现（在途 PUT 的 per-call onSuccess 没有被 detach）。 */
    navigateRef?.("/capabilities?accountId=u1&step=confirm");
    await waitFor(() => expect(screen.getByText(/已保存 3 项能力/)).toBeInTheDocument());
  });

  it("跨账户在途 PUT 完成不覆盖当前账户草稿：Alice 在途 → 浏览器后退切 Bob 改选 → 放行 Alice PUT 后 Bob 草稿仍在", async () => {
    const { pendingPuts } = mockApi({ deferPut: true });
    renderPage("/capabilities?accountId=u1");

    fireEvent.click(await screen.findByRole("checkbox", { name: "查看隧道" }));
    clickNext();
    fireEvent.click(screen.getByRole("button", { name: /保存变更/ }));
    await waitFor(() => expect(pendingPuts).toHaveLength(1));

    /* 模拟浏览器后退到步骤 2/步骤 1 并改选 Bob（不经过 goStep 守卫，直接改 URL）。 */
    navigateRef?.("/capabilities?accountId=u2");
    await screen.findByRole("heading", { name: "Bob" });
    const bobBox = await screen.findByRole("checkbox", { name: "查看域名" });
    expect(bobBox).toHaveAttribute("aria-checked", "true");
    fireEvent.click(bobBox); // 取消勾选 → Bob 有了未保存草稿
    expect(await screen.findByRole("checkbox", { name: "查看域名" })).toHaveAttribute(
      "aria-checked",
      "false",
    );

    /* 放行 Alice 的在途 PUT：等可观测落定信号（onSuccess 的 toast 文案），再断言
       Bob 草稿未被 Alice 的 onSuccess 覆盖（旧单槽 draft 实现会在此时把 Bob 改回已勾选）。 */
    successToast.mockClear();
    pendingPuts[0].resolve();
    await waitFor(() => expect(successToast).toHaveBeenCalledWith("已保存 3 项能力"));
    expect(screen.getByRole("heading", { name: "Bob" })).toBeInTheDocument();
    expect(screen.getByRole("checkbox", { name: "查看域名" })).toHaveAttribute("aria-checked", "false");
    expect(screen.getByRole("button", { name: /下一步：确认并保存/ })).toBeInTheDocument();
    /* 回执只属于当前账户：Bob 不出现 Alice 的「已保存」回执；切回 Alice 也不补显。 */
    expect(screen.queryByText(/已保存 \d+ 项能力/)).not.toBeInTheDocument();
    navigateRef?.("/capabilities?accountId=u1&step=confirm");
    expect(await screen.findByText("与已保存版本一致")).toBeInTheDocument();
    expect(stepEl("confirm")).toHaveAttribute("aria-current", "step");
    expect(screen.queryByText(/已保存 \d+ 项能力/)).not.toBeInTheDocument();
  });

  it("回收在途跨账户：切到 Bob 后放行 Alice 回收，草稿剔除被回收能力（切回不显示为新增）", async () => {
    const { pendingDeletes } = mockApi({ deferDelete: true });
    renderPage("/capabilities?accountId=u1");

    /* Alice 先有未保存草稿（勾选查看隧道），再进确认步回收已授予的查看域名。 */
    fireEvent.click(await screen.findByRole("checkbox", { name: "查看隧道" }));
    clickNext();
    fireEvent.click(await screen.findByRole("button", { name: "回收 查看域名" }));
    fireEvent.click(await screen.findByRole("button", { name: "回收能力" }));
    await waitFor(() => expect(pendingDeletes).toHaveLength(1));

    /* 回收在途时切到 Bob（浏览器后退式 URL 变更），再放行 Alice 的回收。 */
    navigateRef?.("/capabilities?accountId=u2");
    await screen.findByRole("heading", { name: "Bob" });
    successToast.mockClear();
    pendingDeletes[0].resolve();
    await waitFor(() => expect(successToast).toHaveBeenCalledWith("已回收「查看域名」"));

    /* 切回 Alice：草稿已剔除查看域名 → 步骤 2 未勾选，步骤 3 不把它当「新增」重授。 */
    navigateRef?.("/capabilities?accountId=u1");
    await screen.findByRole("heading", { name: "Alice" });
    expect(screen.getByRole("checkbox", { name: "查看域名" })).toHaveAttribute("aria-checked", "false");
    clickNext();
    const confirmRegion = currentRegion(/确认并保存/);
    await waitFor(() => expect(within(confirmRegion).queryByText("查看域名")).not.toBeInTheDocument());
    expect(within(confirmRegion).getByText("查看隧道")).toBeInTheDocument();
  });
});

describe("AdminCapabilitiesPage · 加载失败", () => {
  it("?step=confirm 加载失败：确认步当前内容区显示错误，不渲染保存入口", async () => {
    mockApi({ capsError: true });
    renderPage("/capabilities?accountId=u1&step=confirm");

    expect(await screen.findByText("能力清单暂时无法加载")).toBeInTheDocument();
    expect(stepEl("confirm")).toHaveAttribute("aria-current", "step");
    expect(screen.queryByRole("button", { name: /保存变更/ })).not.toBeInTheDocument();
  });

  it("能力清单加载失败：当前步骤显示错误块且不渲染保存入口（防误清空）", async () => {
    mockApi({ capsError: true });
    renderPage("/capabilities?accountId=u1");

    expect(await screen.findByText("能力清单暂时无法加载")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /保存变更/ })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /下一步：确认并保存/ })).not.toBeInTheDocument();
    expect(screen.queryByText("能力目录")).not.toBeInTheDocument();
    /* 错误态仍可回步骤 1 换账户。 */
    expect(screen.getByRole("button", { name: /上一步：选择账户/ })).toBeEnabled();
  });
});


describe("AdminCapabilitiesPage · 壳层页脚接入（feat-hive-mobile-header-autohide）", () => {
  it("步骤主操作经 PageFooter 渲染：按钮在 page-footer 内，Steps 不再自渲染 steps-footer", async () => {
    mockApi();
    const { container } = renderPage();
    const next = await screen.findByRole("button", { name: /下一步：配置能力/ });
    const footer = container.querySelector('[data-slot="page-footer"]');
    expect(footer).not.toBeNull();
    expect(footer?.contains(next)).toBe(true);
    expect(container.querySelector('[data-slot="steps-footer"]')).toBeNull();
  });

  it("步骤 2/3 的页脚按钮同样在 page-footer 内（上一步 / 下一步 / 保存变更）", async () => {
    mockApi();
    const { container } = renderPage("/capabilities?accountId=u1");
    await screen.findByText("能力目录");
    const footer = () => container.querySelector('[data-slot="page-footer"]');
    expect(footer()?.contains(screen.getByRole("button", { name: /上一步$/ }))).toBe(true);
    expect(footer()?.contains(screen.getByRole("button", { name: /下一步：确认并保存/ }))).toBe(true);
    clickNext();
    await screen.findByText("变更摘要");
    expect(footer()?.contains(screen.getByRole("button", { name: /保存变更/ }))).toBe(true);
  });
});
