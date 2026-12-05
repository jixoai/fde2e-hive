// FDE2E Hive web —— 账号邮箱身份（管理面）单测（change feat-hive-email-identity 任务 3.3）
//
// 覆盖：列表渲染（active/disabled/primary/source/verified 口径）→ 新增成功 → 新增字段
// 校验 → 停用确认（确认前不发请求）→ 停用最后一个 active 的 409 人话 → 设 primary →
// 权限不足 → 加载失败可重试 → 空态。
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";

import { AccountEmailIdentitySection } from "@/routes/admin/account-email-identities";
import type { AdminAccountEmailsResponse } from "@/lib/api";

const ACCOUNT_ID = "u1";

function email(
  over: Partial<AdminAccountEmailsResponse["items"][number]> &
    Pick<AdminAccountEmailsResponse["items"][number], "id" | "address">,
): AdminAccountEmailsResponse["items"][number] {
  const active = over.active ?? true;
  return {
    source: "manual",
    isPrimary: false,
    active,
    status: active ? "active" : "disabled",
    verified: true,
    ...over,
  };
}

const LIST: AdminAccountEmailsResponse = {
  primaryEmail: "alice@fde2e.com",
  items: [
    email({
      id: "e1",
      address: "alice@fde2e.com",
      source: "mailbox",
      isPrimary: true,
      verified: true,
    }),
    email({
      id: "e2",
      address: "alice@users.hive.internal",
      source: "username",
      verified: false,
    }),
    email({
      id: "e3",
      address: "old.alice@fde2e.com",
      source: "manual",
      active: false,
      verified: true,
    }),
  ],
};

/** 变更后的列表（新增一行 primary 不变）。 */
const AFTER_ADD: AdminAccountEmailsResponse = {
  primaryEmail: "alice@fde2e.com",
  items: [
    ...LIST.items,
    email({ id: "e4", address: "new.alice@fde2e.com", source: "manual", verified: false }),
  ],
};

/** 停用主邮箱后后端把最早的 active 身份提升为主邮箱。 */
const AFTER_DISABLE_PRIMARY: AdminAccountEmailsResponse = {
  primaryEmail: "alice@users.hive.internal",
  items: [
    email({
      id: "e1",
      address: "alice@fde2e.com",
      source: "mailbox",
      active: false,
      verified: true,
    }),
    email({
      id: "e2",
      address: "alice@users.hive.internal",
      source: "username",
      isPrimary: true,
      verified: false,
    }),
    email({
      id: "e3",
      address: "old.alice@fde2e.com",
      source: "manual",
      active: false,
      verified: true,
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

function renderSection() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <AccountEmailIdentitySection accountId={ACCOUNT_ID} />
    </QueryClientProvider>,
  );
}

function calledUrls(): string[] {
  return fetchMock.mock.calls.map((call) => String(call[0]));
}

/** 按「URL 片段 + HTTP 方法」定位请求（同一端点有 GET 与 POST/PATCH）。 */
function requestFor(urlFragment: string, method: string): RequestInit | undefined {
  const call = fetchMock.mock.calls.find((entry) => {
    const init = entry[1] as RequestInit | undefined;
    const resolved = init?.method ?? "GET";
    return String(entry[0]).includes(urlFragment) && resolved === method;
  });
  return call?.[1] as RequestInit | undefined;
}

async function openEmailMenu(address: string) {
  const trigger = await screen.findByRole("button", { name: `邮箱 ${address} 的更多操作` });
  fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false });
  fireEvent.click(trigger);
}

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
});

describe("AccountEmailIdentitySection", () => {
  it("列表渲染：primary 标识、active/disabled 状态、来源与验证口径", async () => {
    fetchMock.mockImplementation((input) => {
      const url = String(input);
      if (url.includes("/emails")) return Promise.resolve(json(LIST));
      throw new Error(`unexpected request: ${url}`);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderSection();

    /* 三个地址都可见（含已停用的历史身份）。 */
    expect(await screen.findByText("alice@fde2e.com")).toBeInTheDocument();
    expect(screen.getByText("alice@users.hive.internal")).toBeInTheDocument();
    expect(screen.getByText("old.alice@fde2e.com")).toBeInTheDocument();

    /* primary 有明确标识且只出现一次。 */
    const primaryBadges = screen.getAllByText("主邮箱");
    expect(primaryBadges).toHaveLength(1);

    /* 状态语义走 lib/status：active → success，disabled → neutral（弱化但可见）。 */
    expect(screen.getAllByText("可用于登录")[0]).toHaveAttribute("data-tone", "success");
    expect(screen.getByText("已停用")).toHaveAttribute("data-tone", "neutral");

    /* 来源与验证状态。 */
    expect(screen.getByText("工作邮箱")).toBeInTheDocument();
    expect(screen.getByText("用户名派生")).toBeInTheDocument();
    expect(screen.getByText("管理员添加")).toBeInTheDocument();
    expect(screen.getByText("未验证")).toBeInTheDocument();
    expect(screen.getAllByText("已验证")).toHaveLength(2);

    /* 请求走服务端管理面端点。 */
    expect(calledUrls()).toContain(`/api/admin/accounts/${ACCOUNT_ID}/emails`);
  });

  it("新增邮箱：成功后清空输入并刷新列表", async () => {
    /* 有状态 mock：POST 之后 GET 必须返回新列表（真实服务端语义；
       若 GET 永远返回旧列表，就测不出「成功后刷新」这条断言）。 */
    let current = LIST;
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      const method = (init as RequestInit | undefined)?.method ?? "GET";
      if (url.includes("/emails") && method === "POST") {
        current = AFTER_ADD;
        return Promise.resolve(json(current));
      }
      if (url.includes("/emails")) return Promise.resolve(json(current));
      throw new Error(`unexpected request: ${url}`);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderSection();

    await screen.findByText("alice@fde2e.com");
    const input = screen.getByLabelText("添加邮箱身份");
    fireEvent.change(input, { target: { value: "  New.Alice@FDE2E.com  " } });
    fireEvent.click(screen.getByRole("button", { name: "添加" }));

    await waitFor(() => {
      expect(requestFor("/emails", "POST")).toBeDefined();
    });
    const post = requestFor("/emails", "POST");
    expect(JSON.parse(String(post?.body))).toEqual({ email: "new.alice@fde2e.com" });

    /* 后端返回全量列表 → 新地址出现在列表中，输入框清空。 */
    expect(await screen.findByText("new.alice@fde2e.com")).toBeInTheDocument();
    expect(input).toHaveValue("");
  });

  it("新增邮箱：格式错误就地提示且不发请求", async () => {
    fetchMock.mockImplementation((input) => {
      const url = String(input);
      if (url.includes("/emails")) return Promise.resolve(json(LIST));
      throw new Error(`unexpected request: ${url}`);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderSection();

    await screen.findByText("alice@fde2e.com");
    const before = fetchMock.mock.calls.length;
    const input = screen.getByLabelText("添加邮箱身份");
    fireEvent.change(input, { target: { value: "not-an-address" } });
    fireEvent.click(screen.getByRole("button", { name: "添加" }));

    expect(await screen.findByText(/请输入完整邮箱地址/)).toBeInTheDocument();
    expect(input).toHaveAttribute("aria-invalid", "true");
    expect(fetchMock.mock.calls.length).toBe(before);
  });

  it("新增邮箱：地址冲突 409 用人话落在字段上", async () => {
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      const method = (init as RequestInit | undefined)?.method ?? "GET";
      if (url.includes("/emails") && method === "POST") {
        return Promise.resolve(
          json({ code: "E_CONFLICT", message: "该邮箱已被其它账号用作登录身份" }, 409),
        );
      }
      if (url.includes("/emails")) return Promise.resolve(json(LIST));
      throw new Error(`unexpected request: ${url}`);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderSection();

    await screen.findByText("alice@fde2e.com");
    fireEvent.change(screen.getByLabelText("添加邮箱身份"), {
      target: { value: "taken@fde2e.com" },
    });
    fireEvent.click(screen.getByRole("button", { name: "添加" }));

    expect(await screen.findByText("该邮箱已被其它账号用作登录身份")).toBeInTheDocument();
  });

  it("停用邮箱：点击不直接发请求，确认后才 PATCH active=false", async () => {
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      const method = (init as RequestInit | undefined)?.method ?? "GET";
      if (url.includes("/emails") && method === "PATCH") {
        return Promise.resolve(json(AFTER_DISABLE_PRIMARY));
      }
      if (url.includes("/emails")) return Promise.resolve(json(LIST));
      throw new Error(`unexpected request: ${url}`);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderSection();

    await screen.findByText("alice@fde2e.com");
    await openEmailMenu("alice@fde2e.com");
    fireEvent.click(await screen.findByRole("menuitem", { name: "停用邮箱身份" }));

    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText("停用邮箱身份？")).toBeInTheDocument();
    /* 主邮箱停用需说明自动提升行为（影响面）。 */
    expect(within(dialog).getByText(/把最早的其它可用邮箱提升为主邮箱/)).toBeInTheDocument();
    /* 确认前不发请求。 */
    expect(calledUrls().some((url) => url.includes("/emails/" + "e1"))).toBe(false);

    /* 取消同样不发请求。 */
    fireEvent.click(within(dialog).getByRole("button", { name: "取消" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    expect(calledUrls().some((url) => url.includes("/emails/e1"))).toBe(false);

    /* 再次确认 → 才发 PATCH。 */
    await openEmailMenu("alice@fde2e.com");
    fireEvent.click(await screen.findByRole("menuitem", { name: "停用邮箱身份" }));
    const confirmDialog = await screen.findByRole("alertdialog");
    fireEvent.click(within(confirmDialog).getByRole("button", { name: "停用邮箱" }));

    await waitFor(() => {
      const patch = requestFor("/emails/e1", "PATCH");
      expect(patch?.method).toBe("PATCH");
      expect(JSON.parse(String(patch?.body))).toEqual({ active: false });
    });

    /* 结果按服务端返回值刷新：主邮箱已迁移。 */
    await waitFor(() => {
      expect(screen.getAllByText("主邮箱")).toHaveLength(1);
    });
    const promoted = await screen.findByText("alice@users.hive.internal");
    expect(promoted).toBeInTheDocument();
  });

  it("停用最后一个可用邮箱：后端 409 翻成页内人话，列表不变", async () => {
    /* 只剩一个 active 身份：本用例覆盖「最后一个可用邮箱」这一种冲突。 */
    const singleActive: AdminAccountEmailsResponse = {
      primaryEmail: "alice@users.hive.internal",
      items: [
        email({
          id: "e2",
          address: "alice@users.hive.internal",
          source: "username",
          isPrimary: true,
          verified: false,
        }),
      ],
    };
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      const method = (init as RequestInit | undefined)?.method ?? "GET";
      if (url.includes("/emails") && method === "PATCH") {
        return Promise.resolve(
          json({ code: "E_CONFLICT", message: "不能停用最后一个可用邮箱" }, 409),
        );
      }
      if (url.includes("/emails")) return Promise.resolve(json(singleActive));
      throw new Error(`unexpected request: ${url}`);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderSection();

    await screen.findByText("alice@users.hive.internal");
    await openEmailMenu("alice@users.hive.internal");
    fireEvent.click(await screen.findByRole("menuitem", { name: "停用邮箱身份" }));
    const dialog = await screen.findByRole("alertdialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "停用邮箱" }));

    /* 人话：服务端原句 + 停用后果说明；不出现内部错误码。 */
    expect(
      await screen.findByText(/不能停用最后一个可用邮箱；账号需要至少一个可用邮箱/),
    ).toBeInTheDocument();
    expect(screen.queryByText(/E_CONFLICT/)).toBeNull();
    /* 列表未被乐观更新：该地址仍是可用状态。 */
    expect(screen.getByText("可用于登录")).toBeInTheDocument();
  });

  it("设为主邮箱：PATCH isPrimary=true 并刷新主邮箱标识", async () => {
    const afterPrimary: AdminAccountEmailsResponse = {
      primaryEmail: "alice@users.hive.internal",
      items: [
        email({ id: "e1", address: "alice@fde2e.com", source: "mailbox", verified: true }),
        email({
          id: "e2",
          address: "alice@users.hive.internal",
          source: "username",
          isPrimary: true,
          verified: false,
        }),
        email({
          id: "e3",
          address: "old.alice@fde2e.com",
          source: "manual",
          active: false,
          verified: true,
        }),
      ],
    };
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      const method = (init as RequestInit | undefined)?.method ?? "GET";
      if (url.includes("/emails") && method === "PATCH") return Promise.resolve(json(afterPrimary));
      if (url.includes("/emails")) return Promise.resolve(json(LIST));
      throw new Error(`unexpected request: ${url}`);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderSection();

    await screen.findByText("alice@users.hive.internal");
    await openEmailMenu("alice@users.hive.internal");
    fireEvent.click(await screen.findByRole("menuitem", { name: "设为主邮箱" }));

    await waitFor(() => {
      const patch = requestFor("/emails/e2", "PATCH");
      expect(patch?.method).toBe("PATCH");
      expect(JSON.parse(String(patch?.body))).toEqual({ isPrimary: true });
    });

    /* 主邮箱标识迁移到目标地址（按服务端返回，不做本地推断）。 */
    await waitFor(() => expect(screen.getAllByText("主邮箱")).toHaveLength(1));
  });

  it("停用状态的邮箱不提供「设为主邮箱」，只提供「启用」", async () => {
    fetchMock.mockImplementation((input) => {
      const url = String(input);
      if (url.includes("/emails")) return Promise.resolve(json(LIST));
      throw new Error(`unexpected request: ${url}`);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderSection();

    await screen.findByText("old.alice@fde2e.com");
    await openEmailMenu("old.alice@fde2e.com");
    expect(screen.queryByRole("menuitem", { name: "设为主邮箱" })).toBeNull();
    expect(screen.getByRole("menuitem", { name: "启用邮箱身份" })).toBeInTheDocument();
  });

  it("启用邮箱身份：PATCH active=true", async () => {
    const afterEnable: AdminAccountEmailsResponse = {
      ...LIST,
      items: LIST.items.map((item) =>
        item.id === "e3" ? { ...item, active: true, status: "active" } : item,
      ),
    };
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      const method = (init as RequestInit | undefined)?.method ?? "GET";
      if (url.includes("/emails") && method === "PATCH") return Promise.resolve(json(afterEnable));
      if (url.includes("/emails")) return Promise.resolve(json(LIST));
      throw new Error(`unexpected request: ${url}`);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderSection();

    await screen.findByText("old.alice@fde2e.com");
    await openEmailMenu("old.alice@fde2e.com");
    fireEvent.click(screen.getByRole("menuitem", { name: "启用邮箱身份" }));

    await waitFor(() => {
      const patch = requestFor("/emails/e3", "PATCH");
      expect(patch?.method).toBe("PATCH");
      expect(JSON.parse(String(patch?.body))).toEqual({ active: true });
    });
    /* 启用后该行恢复 active 语义，可再次设为 primary。 */
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "邮箱 old.alice@fde2e.com 的更多操作" })).toBeInTheDocument();
    });
  });

  it("权限不足：403 渲染无权限态且不显示新增表单", async () => {
    fetchMock.mockImplementation((input) => {
      const url = String(input);
      if (url.includes("/emails")) {
        return Promise.resolve(json({ code: "E_FORBIDDEN", message: "没有权限执行该操作" }, 403));
      }
      throw new Error(`unexpected request: ${url}`);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderSection();

    expect(await screen.findByText("权限不足")).toBeInTheDocument();
    expect(screen.getByText(/仅对管理员开放/)).toBeInTheDocument();
    expect(screen.queryByLabelText("添加邮箱身份")).toBeNull();
  });

  it("加载失败：可重试（重试重新请求）", async () => {
    fetchMock.mockImplementation((input) => {
      const url = String(input);
      if (url.includes("/emails")) return Promise.resolve(json({ code: "E_INTERNAL", message: "服务异常" }, 500));
      throw new Error(`unexpected request: ${url}`);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderSection();

    expect(await screen.findByText("邮箱身份暂时无法加载")).toBeInTheDocument();
    const before = fetchMock.mock.calls.length;
    fireEvent.click(screen.getByRole("button", { name: "重试" }));
    await waitFor(() => expect(fetchMock.mock.calls.length).toBeGreaterThan(before));
  });

  it("空态：没有任何身份时给出可执行说明", async () => {
    fetchMock.mockImplementation((input) => {
      const url = String(input);
      if (url.includes("/emails")) return Promise.resolve(json({ items: [], primaryEmail: null }));
      throw new Error(`unexpected request: ${url}`);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderSection();

    expect(await screen.findByText("还没有邮箱身份")).toBeInTheDocument();
    expect(screen.getByText(/在下方添加一个即可启用邮箱登录与找回密码/)).toBeInTheDocument();
    expect(screen.getByLabelText("添加邮箱身份")).toBeInTheDocument();
  });
});
