// FDE2E Hive web —— API 令牌页单测（列表 / 一次性明文 / verify 自测 / 吊销确认 / 空态 / 权限态）
import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";

import { TokensPage } from "@/routes/tokens-page";
import type { ApiToken } from "@/lib/api";
import { json, makeMe, mountApi, renderPage, type ApiHandler } from "@/test/list-harness";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const ACTIVE_TOKEN: ApiToken = {
  id: "tk-1",
  name: "CI 部署",
  start: "hive_ci",
  scopes: ["domains:read", "tokens:read"],
  expiresAt: "2027-02-01T00:00:00.000Z",
  createdAt: "2026-11-01T10:00:00.000Z",
  lastRequest: null,
};

const EXPIRED_TOKEN: ApiToken = {
  id: "tk-2",
  name: "旧脚本",
  start: "hive_old",
  scopes: ["account:read"],
  expiresAt: "2026-01-01T00:00:00.000Z",
  createdAt: "2025-12-01T10:00:00.000Z",
  lastRequest: "2025-12-15T08:30:00.000Z",
};

const CREATED_TOKEN: ApiToken = {
  id: "tk-new",
  name: "新令牌",
  start: "hive_new",
  scopes: ["account:read", "domains:read"],
  expiresAt: "2026-12-09T00:00:00.000Z",
  createdAt: "2026-11-09T00:00:00.000Z",
  lastRequest: null,
};

function handler(overrides: {
  items?: ApiToken[];
  listStatus?: number;
  listCode?: string;
} = {}): ApiHandler {
  const items = overrides.items ?? [ACTIVE_TOKEN, EXPIRED_TOKEN];
  return (url, init) => {
    if (url === "/api/tokens" && init.method === "POST") {
      return json({ token: "hive_plain_secret_value", apiKey: CREATED_TOKEN }, 201);
    }
    if (url.startsWith("/api/tokens/") && init.method === "DELETE") {
      return json({ ok: true, revoked: true, apiKey: ACTIVE_TOKEN });
    }
    if (url.startsWith("/api/tokens")) {
      if (overrides.listStatus) {
        return json(
          { code: overrides.listCode ?? "E_FORBIDDEN", message: "没有权限" },
          overrides.listStatus,
        );
      }
      return json({ total: items.length, items });
    }
    if (url.startsWith("/api/auth/me")) return json(makeMe());
    throw new Error(`unexpected request: ${url}`);
  };
}

afterEach(() => {
  vi.unstubAllGlobals();
  window.localStorage.clear();
});

describe("TokensPage", () => {
  it("列表：渲染名称 / 前缀 / 作用域与过期态", async () => {
    mountApi(handler());
    renderPage(<TokensPage />, { route: "/tokens" });

    expect(await screen.findByText("CI 部署")).toBeInTheDocument();
    expect(document.querySelectorAll("h1")).toHaveLength(0);
    expect(screen.getByRole("heading", { level: 1, name: "API 令牌" })).toBeInTheDocument();
    expect(screen.getByText("hive_ci…")).toBeInTheDocument();
    /* 一级视图是人话标签；原始 scope 只作为技术标识出现在 title。 */
    expect(screen.getByText("读取域名")).toBeInTheDocument();
    expect(screen.getByText("读取 API 令牌")).toBeInTheDocument();
    expect(screen.queryByText("domains:read")).toBeNull();
    expect(screen.getByTitle("读取域名 · 技术标识 domains:read")).toBeInTheDocument();
    expect(screen.getByText("从未使用")).toBeInTheDocument();
    expect(screen.getByText("已过期")).toBeInTheDocument();
    expect(screen.getByText("共 2 枚令牌")).toBeInTheDocument();
  });

  it("作用域徽章：桌面表格最多 2 个 + `+N` 折叠，剩余项进 title（单行防撑行）", async () => {
    mountApi(
      handler({
        items: [{ ...ACTIVE_TOKEN, scopes: ["domains:read", "tunnels:write", "audit:read"] }],
      }),
    );
    renderPage(<TokensPage />, { route: "/tokens" });

    await screen.findByText("CI 部署");
    expect(screen.getByText("读取域名")).toBeInTheDocument();
    expect(screen.getByText("管理隧道")).toBeInTheDocument();
    /* 第 3 个作用域不在一级视图（避免 1024 下换行撑高行），但人话+原始标识保留在 +N 的 title。 */
    expect(screen.queryByText("读取审计日志")).toBeNull();
    expect(screen.getByText("+1")).toHaveAttribute(
      "title",
      "另有 1 项作用域：读取审计日志（audit:read）",
    );
  });

  it("创建：一次性明文仅显示一次，verify 只凭令牌校验 /api/auth/me", async () => {
    const base = handler();
    const bodies: string[] = [];
    const api = mountApi((url, init) => {
      if (url === "/api/tokens" && init.method === "POST") bodies.push(String(init.body));
      return base(url, init);
    });
    renderPage(<TokensPage />, { route: "/tokens" });

    await screen.findByText("CI 部署");
    fireEvent.click(screen.getByRole("button", { name: "创建令牌" }));

    const createDialog = await screen.findByRole("dialog");
    fireEvent.change(within(createDialog).getByLabelText("名称"), {
      target: { value: "新令牌" },
    });
    fireEvent.click(within(createDialog).getByRole("button", { name: "创建令牌" }));

    /* 一次性明文对话框 */
    const plaintextDialog = await screen.findByRole("dialog", { name: "令牌已创建" });
    expect(within(plaintextDialog).getByText("仅显示一次")).toBeInTheDocument();
    expect(within(plaintextDialog).getByDisplayValue("hive_plain_secret_value")).toBeInTheDocument();
    expect(
      within(plaintextDialog).getByRole("button", { name: "复制令牌" }),
    ).toBeInTheDocument();

    /* 创建请求体：默认最小权限（只读，无任何写作用域）+ 默认 30 天 */
    const post = JSON.parse(bodies[0] ?? "{}") as {
      name: string;
      scopes: string[];
      expiresInDays: number;
    };
    expect(post.name).toBe("新令牌");
    expect(post.expiresInDays).toBe(30);
    expect(post.scopes).toHaveLength(12);
    expect(post.scopes).toContain("domains:read");
    expect(post.scopes).toContain("models:read");
    expect(post.scopes).toContain("sms:read");
    expect(post.scopes).toContain("mail:read");
    expect(post.scopes).not.toContain("mail:write");
    expect(post.scopes).not.toContain("mail:send");
    expect(post.scopes).not.toContain("tunnels:write");
    expect(post.scopes).not.toContain("tokens:write");

    /* verify：只带 Authorization、不带 cookie */
    fireEvent.click(
      within(plaintextDialog).getByRole("button", { name: "校验令牌" }),
    );
    expect(await within(plaintextDialog).findByText("校验通过")).toBeInTheDocument();
    const verifyInit = api.initOf("/api/auth/me");
    expect(new Headers(verifyInit.headers).get("authorization")).toBe(
      "Bearer hive_plain_secret_value",
    );
    expect(verifyInit.credentials).toBe("omit");

    /* 关闭后明文不可再获取 */
    fireEvent.click(within(plaintextDialog).getByRole("button", { name: "我已妥善保存" }));
    await waitFor(() => {
      expect(screen.queryByText("hive_plain_secret_value")).not.toBeInTheDocument();
    });
  }, 20000);

  it("创建：预设「部署」套用后进入写权限二次确认，scopes 原样提交", async () => {
    const bodies: string[] = [];
    const base = handler();
    mountApi((url, init) => {
      if (url === "/api/tokens" && init.method === "POST") bodies.push(String(init.body));
      return base(url, init);
    });
    renderPage(<TokensPage />, { route: "/tokens" });

    await screen.findByText("CI 部署");
    fireEvent.click(screen.getByRole("button", { name: "创建令牌" }));

    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("名称"), {
      target: { value: "部署令牌" },
    });
    /* 选择器里的复选框仍是固定 scope 白名单（不是能力目录）。 */
    expect(within(dialog).getByRole("checkbox", { name: "读取隧道" })).toBeInTheDocument();
    expect(within(dialog).queryByRole("checkbox", { name: "查看域名" })).toBeNull();
    /* 邮件能力按敏感度拆开：读/写/发信是三个独立勾选项。 */
    expect(within(dialog).getByRole("checkbox", { name: "读取邮箱与邮件" })).toBeInTheDocument();
    expect(
      within(dialog).getByRole("checkbox", { name: "管理邮箱数据（草稿/标签/通讯录/附件）" }),
    ).toBeInTheDocument();
    expect(within(dialog).getByRole("checkbox", { name: "发送邮件" })).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: /^部署/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: "创建令牌" }));

    /* 写权限先给二次确认，取消返回修改不提交。 */
    expect(await screen.findByText("创建含写权限的令牌？")).toBeInTheDocument();
    expect(bodies).toHaveLength(0);
    fireEvent.click(screen.getByRole("button", { name: "返回修改" }));
    expect(await screen.findByText("创建 API 令牌")).toBeInTheDocument();

    const returned = await screen.findByRole("dialog");
    fireEvent.click(within(returned).getByRole("button", { name: "创建令牌" }));
    fireEvent.click(await screen.findByRole("button", { name: "仍要创建" }));

    await waitFor(() => expect(bodies).toHaveLength(1));
    const post = JSON.parse(bodies[0] ?? "{}") as { name: string; scopes: string[] };
    expect(post.name).toBe("部署令牌");
    expect(post.scopes).toEqual(["account:read", "tunnels:read", "tunnels:write"]);
  }, 20000);

  it("创建对话框取消时不发出创建请求", async () => {
    const base = handler();
    const bodies: string[] = [];
    mountApi((url, init) => {
      if (url === "/api/tokens" && init.method === "POST") bodies.push(String(init.body));
      return base(url, init);
    });
    renderPage(<TokensPage />, { route: "/tokens" });

    await screen.findByText("CI 部署");
    fireEvent.click(screen.getByRole("button", { name: "创建令牌" }));

    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "取消" }));

    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(bodies).toHaveLength(0);
  });

  it("吊销：键入令牌名方可确认，确认后 DELETE", async () => {
    const api = mountApi(handler());
    renderPage(<TokensPage />, { route: "/tokens" });

    await screen.findByText("CI 部署");
    fireEvent.click(screen.getByRole("button", { name: "令牌 CI 部署 的更多操作" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "吊销令牌" }));

    const dialog = await screen.findByRole("alertdialog");
    const confirm = within(dialog).getByRole("button", { name: "吊销令牌" });
    expect(confirm).toBeDisabled();

    const input = within(dialog).getByRole("textbox");
    fireEvent.change(input, { target: { value: "CI" } });
    expect(confirm).toBeDisabled();

    fireEvent.change(input, { target: { value: "CI 部署" } });
    expect(confirm).toBeEnabled();

    fireEvent.click(confirm);
    await waitFor(() => {
      expect(api.calls).toContain("/api/tokens/tk-1");
    });
    expect(api.initOf("/api/tokens/tk-1").method).toBe("DELETE");
  }, 20000);

  it("空态：给出创建令牌引导", async () => {
    mountApi(handler({ items: [] }));
    renderPage(<TokensPage />, { route: "/tokens" });

    const title = await screen.findByText("还没有 API 令牌");
    const region = title.closest('[data-slot="empty-state"]') as HTMLElement;
    expect(within(region).getByRole("button", { name: "创建令牌" })).toBeInTheDocument();
  });

  it("权限态：403 呈现权限不足与归位动作", async () => {
    mountApi(handler({ listStatus: 403, listCode: "E_FORBIDDEN" }));
    renderPage(<TokensPage />, { route: "/tokens" });

    expect(await screen.findByText("需要相应权限")).toBeInTheDocument();
    expect(screen.getByText("返回总览")).toBeInTheDocument();
  });
});
