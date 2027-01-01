// FDE2E Hive web —— API 令牌页单测（列表 / 创建对话框 Steps 步骤流 / 一次性明文 / verify 自测 /
// 吊销确认 / 空态 / 权限态；change feat-hive-tokens-steps）
import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";

import { TokensPage } from "@/routes/tokens-page";
import type { ApiToken } from "@/lib/api";
import {
  json,
  makeMe,
  mountApi,
  mountMobileViewport,
  renderPage,
  resetViewport,
  type ApiHandler,
} from "@/test/list-harness";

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

/** 默认只读作用域（12 项读取类 scope，保序；与 lib/token-scopes DEFAULT_TOKEN_SCOPES 逐项一致）。 */
const READONLY_SCOPES = [
  "account:read",
  "dive:read",
  "models:read",
  "tokenapi:read",
  "audit:read",
  "mail:read",
  "sms:read",
  "domains:read",
  "pay:read",
  "tunnels:read",
  "turn:read",
  "tokens:read",
];

/** 创建对话框的步骤条状态（Steps 组件 data-slot=step；不依赖视觉类）。 */
function stepOf(dialog: HTMLElement, id: string): HTMLElement {
  const el = dialog.querySelector(`[data-slot="step"][data-step="${id}"]`);
  if (!el) throw new Error(`step ${id} not found`);
  return el as HTMLElement;
}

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

async function openCreateDialog(): Promise<HTMLElement> {
  fireEvent.click(screen.getByRole("button", { name: "创建令牌" }));
  return (await screen.findByRole("dialog", { name: "创建访问令牌" })) as HTMLElement;
}

afterEach(() => {
  vi.unstubAllGlobals();
  window.localStorage.clear();
  resetViewport();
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
    const createDialog = await openCreateDialog();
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

describe("TokensPage · 创建访问令牌对话框 Steps 步骤流", () => {
  it("Steps 语义（只读默认）：固定标题「创建访问令牌」、单步 fill、sr-only 描述、无手写 stage 文案", async () => {
    mountApi(handler());
    renderPage(<TokensPage />, { route: "/tokens" });
    await screen.findByText("CI 部署");

    const dialog = await openCreateDialog();

    /* 步骤条：Steps dialog 内嵌形态、单步 fill（只读不打断流程）。 */
    const stepsRoot = dialog.querySelector('[data-slot="steps"]') as HTMLElement;
    expect(stepsRoot).toHaveAttribute("data-variant", "dialog");
    const nav = within(dialog).getByRole("navigation", { name: "创建访问令牌步骤" });
    const list = within(nav).getByRole("list");
    expect(list.tagName).toBe("OL");
    expect(within(list).getAllByRole("listitem")).toHaveLength(1);
    const steps = Array.from(dialog.querySelectorAll<HTMLElement>('[data-slot="step"]'));
    expect(steps.map((step) => step.getAttribute("data-step"))).toEqual(["fill"]);
    expect(steps.map((step) => step.getAttribute("data-status"))).toEqual(["current"]);
    expect(steps[0]).toHaveAttribute("aria-current", "step");
    expect(within(steps[0]).getByText("填写令牌信息")).toBeInTheDocument();

    /* 固定标题；旧手写 stage 标题/说明句/步数文案已移除（删除测试）。 */
    expect(within(dialog).getByRole("heading", { name: "创建访问令牌" })).toBeInTheDocument();
    expect(within(dialog).queryByText("创建 API 令牌")).toBeNull();
    expect(within(dialog).queryByText("创建含写权限的令牌？")).toBeNull();
    expect(within(dialog).queryByText(/第\s*[一二三1-3]\s*步/)).toBeNull();
    expect(within(dialog).queryByText(/·\s*\d+\s*\/\s*\d+/)).toBeNull();
    expect(within(dialog).queryByRole("progressbar")).toBeNull();
    const description = dialog.querySelector('[data-slot="dialog-description"]') as HTMLElement;
    expect(description).toBeInTheDocument();
    expect(description.className).toContain("sr-only");

    /* 当前步内容区由当前步标题命名。 */
    expect(within(dialog).getByRole("region", { name: "填写令牌信息" })).toHaveTextContent(
      "名称",
    );

    /* 页脚：取消 / 创建令牌；选择器内置动作行已由 hideSave 隐藏（对话框内唯一主操作）。 */
    expect(within(dialog).getAllByRole("button", { name: "取消" })).toHaveLength(1);
    expect(within(dialog).getAllByRole("button", { name: "创建令牌" })).toHaveLength(1);
    const footerButtons = Array.from(
      dialog.querySelectorAll('[data-slot="steps-footer"] button'),
    ) as HTMLButtonElement[];
    expect(footerButtons.map((button) => button.textContent?.trim())).toEqual(["取消", "创建令牌"]);
  });

  it("选择写作用域动态变为 2 步；前进/上一步/已完成步回跳均保留草稿与焦点归还", async () => {
    mountApi(handler());
    renderPage(<TokensPage />, { route: "/tokens" });
    await screen.findByText("CI 部署");

    const dialog = await openCreateDialog();
    fireEvent.change(within(dialog).getByLabelText("名称"), { target: { value: "部署令牌" } });
    fireEvent.change(within(dialog).getByLabelText("过期天数"), { target: { value: "14" } });

    /* 选择写作用域前：只有 fill 一步，页脚是「创建令牌」。 */
    expect(dialog.querySelectorAll('[data-slot="step"]')).toHaveLength(1);
    fireEvent.click(within(dialog).getByRole("checkbox", { name: "管理隧道" }));

    /* 含写权限：步骤条变为 2 步（fill current → confirm upcoming），页脚主按钮切为下一步。 */
    expect(
      Array.from(dialog.querySelectorAll<HTMLElement>('[data-slot="step"]')).map((step) =>
        step.getAttribute("data-step"),
      ),
    ).toEqual(["fill", "confirm"]);
    expect(stepOf(dialog, "fill")).toHaveAttribute("aria-current", "step");
    expect(stepOf(dialog, "confirm")).toHaveAttribute("data-status", "upcoming");
    expect(within(stepOf(dialog, "confirm")).getByText("确认写权限范围")).toBeInTheDocument();
    expect(within(dialog).queryByRole("button", { name: "创建令牌" })).toBeNull();

    /* 取消写作用域 → 步骤条即时回落单步（只读不打断）。 */
    fireEvent.click(within(dialog).getByRole("checkbox", { name: "管理隧道" }));
    expect(dialog.querySelectorAll('[data-slot="step"]')).toHaveLength(1);
    expect(within(dialog).getByRole("button", { name: "创建令牌" })).toBeInTheDocument();
    /* 恢复写作用域再前进。 */
    fireEvent.click(within(dialog).getByRole("checkbox", { name: "管理隧道" }));

    fireEvent.click(within(dialog).getByRole("button", { name: /下一步：确认写权限/ }));
    expect(stepOf(dialog, "fill")).toHaveAttribute("data-status", "done");
    expect(stepOf(dialog, "confirm")).toHaveAttribute("aria-current", "step");
    expect(within(dialog).getByRole("region", { name: "确认写权限范围" })).toBeInTheDocument();
    expect(within(dialog).getByText("写权限会改变你的资源")).toBeInTheDocument();

    /* 上一步回退：草稿保留（名称/天数/作用域）。 */
    fireEvent.click(within(dialog).getByRole("button", { name: /上一步/ }));
    expect(stepOf(dialog, "fill")).toHaveAttribute("aria-current", "step");
    expect(within(dialog).getByLabelText("名称")).toHaveValue("部署令牌");
    expect(within(dialog).getByLabelText("过期天数")).toHaveValue(14);
    expect(within(dialog).getByRole("checkbox", { name: "管理隧道" })).toHaveAttribute(
      "aria-checked",
      "true",
    );

    /* 再前进 → 已完成步 fill 是原生 Button，点击回跳；焦点落在当前步标签。 */
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步：确认写权限/ }));
    const fillTrigger = within(stepOf(dialog, "fill")).getByRole("button");
    expect(fillTrigger).toHaveAttribute("data-slot", "button");
    fireEvent.click(fillTrigger);
    expect(stepOf(dialog, "fill")).toHaveAttribute("aria-current", "step");
    expect(stepOf(dialog, "confirm")).toHaveAttribute("data-status", "upcoming");
    expect(within(stepOf(dialog, "confirm")).queryByRole("button")).toBeNull();
    const currentLabel = stepOf(dialog, "fill").querySelector('[data-slot="step-label"]');
    expect(currentLabel).toHaveAttribute("tabindex", "-1");
    expect(document.activeElement).toBe(currentLabel);
    expect(within(dialog).getByLabelText("名称")).toHaveValue("部署令牌");
    expect(within(dialog).getByLabelText("过期天数")).toHaveValue(14);
    expect(within(dialog).getByRole("checkbox", { name: "管理隧道" })).toHaveAttribute(
      "aria-checked",
      "true",
    );
  }, 20000);

  it("只读短路：默认只读作用域直接创建，payload 精确（不回确认步）", async () => {
    const bodies: string[] = [];
    const base = handler();
    mountApi((url, init) => {
      if (url === "/api/tokens" && init.method === "POST") bodies.push(String(init.body));
      return base(url, init);
    });
    renderPage(<TokensPage />, { route: "/tokens" });
    await screen.findByText("CI 部署");

    const dialog = await openCreateDialog();
    fireEvent.change(within(dialog).getByLabelText("名称"), { target: { value: "只读脚本" } });
    fireEvent.change(within(dialog).getByLabelText("过期天数"), { target: { value: "14" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "创建令牌" }));

    const plaintextDialog = await screen.findByRole("dialog", { name: "令牌已创建" });
    expect(within(plaintextDialog).getByDisplayValue("hive_plain_secret_value")).toBeInTheDocument();
    /* 只读令牌不进入确认步：创建框中没有「仍要创建」/「确认写权限范围」。 */
    expect(screen.queryByRole("button", { name: "仍要创建" })).toBeNull();
    expect(screen.queryByRole("region", { name: "确认写权限范围" })).toBeNull();

    await waitFor(() => expect(bodies).toHaveLength(1));
    const post = JSON.parse(bodies[0] ?? "{}") as Record<string, unknown>;
    expect(post).toEqual({ name: "只读脚本", scopes: READONLY_SCOPES, expiresInDays: 14 });
  }, 20000);

  it("写权限确认步：展示危险警示与摘要，确认后 payload 精确（部署预设 3 项/1 写）", async () => {
    const bodies: string[] = [];
    const base = handler();
    mountApi((url, init) => {
      if (url === "/api/tokens" && init.method === "POST") bodies.push(String(init.body));
      return base(url, init);
    });
    renderPage(<TokensPage />, { route: "/tokens" });
    await screen.findByText("CI 部署");

    const dialog = await openCreateDialog();
    fireEvent.change(within(dialog).getByLabelText("名称"), { target: { value: "部署令牌" } });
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
    fireEvent.click(within(dialog).getByRole("button", { name: "下一步：确认写权限" }));

    /* 写权限先给确认步：摘要 + 危险警示，此时不提交。确认步内容短，不再撑满定高。 */
    expect(stepOf(dialog, "confirm")).toHaveAttribute("aria-current", "step");
    const confirmContent = dialog.matches('[data-slot="dialog-content"]')
      ? dialog
      : (dialog.closest('[data-slot="dialog-content"]') as HTMLElement);
    expect(confirmContent.className).not.toContain("md:h-");
    expect(within(dialog).getByRole("alert")).toHaveTextContent("写权限会改变你的资源");
    expect(within(dialog).getByRole("alert")).toHaveTextContent("管理隧道");
    expect(
      within(dialog).getByText(
        /令牌「部署令牌」将授予 3 项作用域（1 项写权限），\s*30 天后过期。/,
      ),
    ).toBeInTheDocument();
    expect(bodies).toHaveLength(0);

    /* 上一步返回修改不提交。 */
    fireEvent.click(within(dialog).getByRole("button", { name: "上一步" }));
    expect(stepOf(dialog, "fill")).toHaveAttribute("aria-current", "step");
    expect(within(dialog).getByRole("button", { name: /下一步：确认写权限/ })).toBeInTheDocument();

    fireEvent.click(within(dialog).getByRole("button", { name: /下一步：确认写权限/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: "仍要创建" }));

    const plaintextDialog = await screen.findByRole("dialog", { name: "令牌已创建" });
    expect(within(plaintextDialog).getByDisplayValue("hive_plain_secret_value")).toBeInTheDocument();
    await waitFor(() => expect(bodies).toHaveLength(1));
    const post = JSON.parse(bodies[0] ?? "{}") as Record<string, unknown>;
    expect(post).toEqual({
      name: "部署令牌",
      scopes: ["account:read", "tunnels:read", "tunnels:write"],
      expiresInDays: 30,
    });
  }, 20000);

  it("填写步校验拦截：空名称/非法天数驻留 fill、就地报错、聚焦名称、不切换不 POST", async () => {
    const bodies: string[] = [];
    const base = handler();
    mountApi((url, init) => {
      if (url === "/api/tokens" && init.method === "POST") bodies.push(String(init.body));
      return base(url, init);
    });
    renderPage(<TokensPage />, { route: "/tokens" });
    await screen.findByText("CI 部署");

    const dialog = await openCreateDialog();
    fireEvent.change(within(dialog).getByLabelText("过期天数"), { target: { value: "0" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "创建令牌" }));

    expect(stepOf(dialog, "fill")).toHaveAttribute("aria-current", "step");
    expect(within(dialog).getByText("请输入令牌名称")).toBeInTheDocument();
    expect(within(dialog).getByText("过期天数须为 1–90 的整数")).toBeInTheDocument();
    expect(document.activeElement).toBe(within(dialog).getByLabelText("名称"));
    expect(bodies).toHaveLength(0);

    /* 写权限路径同样驻留 fill：校验失败不进入确认步。 */
    fireEvent.click(within(dialog).getByRole("button", { name: /^部署/ }));
    fireEvent.change(within(dialog).getByLabelText("名称"), { target: { value: "部署令牌" } });
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步：确认写权限/ }));
    expect(stepOf(dialog, "fill")).toHaveAttribute("aria-current", "step");
    expect(within(dialog).queryByText("写权限会改变你的资源")).toBeNull();
    expect(within(dialog).getByText("过期天数须为 1–90 的整数")).toBeInTheDocument();
    expect(bodies).toHaveLength(0);

    /* 修正天数后可前进。 */
    fireEvent.change(within(dialog).getByLabelText("过期天数"), { target: { value: "7" } });
    fireEvent.click(within(dialog).getByRole("button", { name: /下一步：确认写权限/ }));
    expect(stepOf(dialog, "confirm")).toHaveAttribute("aria-current", "step");
  }, 20000);

  it("提交在途（写权限确认步）：完成步降级为标签、上一步与仍要创建禁用，完成后一次性明文出现", async () => {
    let resolveCreate: (response: Response) => void = () => undefined;
    let postBody: Record<string, unknown> | null = null;
    const base = handler();
    mountApi((url, init) => {
      if (url === "/api/tokens" && init.method === "POST") {
        postBody = JSON.parse(String(init.body)) as Record<string, unknown>;
        /* ApiHandler 类型声明为同步 Response；mountApi 的 fetch 桩是 async，可真实挂起。 */
        return new Promise<Response>((resolve) => {
          resolveCreate = resolve;
        }) as unknown as Response;
      }
      return base(url, init);
    });
    renderPage(<TokensPage />, { route: "/tokens" });
    await screen.findByText("CI 部署");

    const dialog = await openCreateDialog();
    fireEvent.change(within(dialog).getByLabelText("名称"), { target: { value: "部署令牌" } });
    fireEvent.click(within(dialog).getByRole("button", { name: /^部署/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: "下一步：确认写权限" }));
    fireEvent.click(within(dialog).getByRole("button", { name: "仍要创建" }));

    await waitFor(() => expect(postBody).not.toBeNull());
    /* 在途：仍要创建禁用（含 Spinner）、上一步禁用、已完成步触发降级为标签（点不动）。 */
    const confirmButton = within(dialog).getByRole("button", { name: /仍要创建/ });
    expect(confirmButton).toBeDisabled();
    expect(confirmButton.querySelector('[data-slot="spinner"]')).not.toBeNull();
    expect(within(dialog).getByRole("button", { name: /上一步/ })).toBeDisabled();
    expect(within(stepOf(dialog, "fill")).queryByRole("button")).toBeNull();
    expect(stepOf(dialog, "fill").querySelector('[data-slot="step-label"]')).not.toBeNull();
    fireEvent.click(stepOf(dialog, "fill"));
    expect(stepOf(dialog, "confirm")).toHaveAttribute("aria-current", "step");
    expect(postBody).toEqual({
      name: "部署令牌",
      scopes: ["account:read", "tunnels:read", "tunnels:write"],
      expiresInDays: 30,
    });

    resolveCreate(json({ token: "hive_plain_secret_value", apiKey: CREATED_TOKEN }, 201));
    const plaintextDialog = await screen.findByRole("dialog", { name: "令牌已创建" });
    expect(within(plaintextDialog).getByDisplayValue("hive_plain_secret_value")).toBeInTheDocument();
  }, 20000);

  it("提交在途（只读单步）：取消与创建令牌禁用，不切换边界；完成后一次性明文出现", async () => {
    let resolveCreate: (response: Response) => void = () => undefined;
    const base = handler();
    mountApi((url, init) => {
      if (url === "/api/tokens" && init.method === "POST") {
        /* ApiHandler 类型声明为同步 Response；mountApi 的 fetch 桩是 async，可真实挂起。 */
        return new Promise<Response>((resolve) => {
          resolveCreate = resolve;
        }) as unknown as Response;
      }
      return base(url, init);
    });
    renderPage(<TokensPage />, { route: "/tokens" });
    await screen.findByText("CI 部署");

    const dialog = await openCreateDialog();
    fireEvent.change(within(dialog).getByLabelText("名称"), { target: { value: "只读脚本" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "创建令牌" }));

    await waitFor(() =>
      expect(within(dialog).getByRole("button", { name: /创建令牌/ })).toBeDisabled(),
    );
    expect(within(dialog).getByRole("button", { name: "取消" })).toBeDisabled();
    expect(
      within(dialog).getByRole("button", { name: /创建令牌/ }).querySelector('[data-slot="spinner"]'),
    ).not.toBeNull();
    expect(dialog.querySelectorAll('[data-slot="step"]')).toHaveLength(1);

    resolveCreate(json({ token: "hive_plain_secret_value", apiKey: CREATED_TOKEN }, 201));
    expect(
      await screen.findByRole("dialog", { name: "令牌已创建" }),
    ).toBeInTheDocument();
  }, 20000);

  it("创建失败：就地显示「创建失败」并退回 fill 步，草稿与选择保留", async () => {
    const base = handler();
    mountApi((url, init) => {
      if (url === "/api/tokens" && init.method === "POST") {
        return json({ code: "E_INTERNAL", message: "服务暂时不可用" }, 500);
      }
      return base(url, init);
    });
    renderPage(<TokensPage />, { route: "/tokens" });
    await screen.findByText("CI 部署");

    const dialog = await openCreateDialog();
    fireEvent.change(within(dialog).getByLabelText("名称"), { target: { value: "部署令牌" } });
    fireEvent.click(within(dialog).getByRole("button", { name: /^部署/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: "下一步：确认写权限" }));
    fireEvent.click(within(dialog).getByRole("button", { name: "仍要创建" }));

    /* 确认步失败 → 退回 fill 步并就地显示「创建失败」，草稿保留。 */
    await waitFor(() => expect(stepOf(dialog, "fill")).toHaveAttribute("aria-current", "step"));
    const alert = within(dialog).getByRole("alert");
    expect(alert).toHaveTextContent("创建失败");
    expect(alert).toHaveTextContent("服务暂时不可用");
    expect(within(dialog).getByLabelText("名称")).toHaveValue("部署令牌");
    expect(within(dialog).getByRole("checkbox", { name: "管理隧道" })).toHaveAttribute(
      "aria-checked",
      "true",
    );
  }, 20000);

  it("取消关闭后重新打开：回到只读 fill 单步并重置名称/天数/作用域/错误", async () => {
    mountApi(handler());
    renderPage(<TokensPage />, { route: "/tokens" });
    await screen.findByText("CI 部署");

    let dialog = await openCreateDialog();
    fireEvent.change(within(dialog).getByLabelText("名称"), { target: { value: "部署令牌" } });
    fireEvent.change(within(dialog).getByLabelText("过期天数"), { target: { value: "7" } });
    fireEvent.click(within(dialog).getByRole("button", { name: /^部署/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: "下一步：确认写权限" }));
    expect(stepOf(dialog, "confirm")).toHaveAttribute("aria-current", "step");

    /* 确认步通过右上角关闭（X）退出：向导关闭。 */
    fireEvent.click(within(dialog).getByRole("button", { name: "关闭" }));
    await waitFor(() =>
      expect(screen.queryByRole("dialog", { name: "创建访问令牌" })).toBeNull(),
    );

    dialog = await openCreateDialog();
    expect(stepOf(dialog, "fill")).toHaveAttribute("aria-current", "step");
    expect(dialog.querySelectorAll('[data-slot="step"]')).toHaveLength(1);
    expect(within(dialog).getByLabelText("名称")).toHaveValue("");
    expect(within(dialog).getByLabelText("过期天数")).toHaveValue(30);
    expect(within(dialog).getByRole("checkbox", { name: "管理隧道" })).toHaveAttribute(
      "aria-checked",
      "false",
    );
    expect(within(dialog).getByRole("checkbox", { name: "读取隧道" })).toHaveAttribute(
      "aria-checked",
      "true",
    );
    expect(within(dialog).queryByRole("alert")).toBeNull();

    /* 填写步取消同样关闭并重置；重新打开无错误。 */
    fireEvent.change(within(dialog).getByLabelText("名称"), { target: { value: "临时" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "取消" }));
    await waitFor(() =>
      expect(screen.queryByRole("dialog", { name: "创建访问令牌" })).toBeNull(),
    );
    dialog = await openCreateDialog();
    expect(stepOf(dialog, "fill")).toHaveAttribute("aria-current", "step");
    expect(within(dialog).getByLabelText("名称")).toHaveValue("");
    expect(within(dialog).queryByRole("alert")).toBeNull();
  }, 20000);

  it("390 窄屏：Steps dialog 内嵌形态、内容区独立滚动、步骤触发器与页脚按钮 44px 触控类齐备", async () => {
    mountMobileViewport();
    mountApi(handler());
    renderPage(<TokensPage />, { route: "/tokens" });
    await screen.findByText("CI 部署");

    const dialog = await openCreateDialog();
    const stepsRoot = dialog.querySelector('[data-slot="steps"]') as HTMLElement;
    expect(stepsRoot).toHaveAttribute("data-variant", "dialog");
    expect(stepsRoot.className).toContain("min-h-0");
    expect(stepsRoot.className).toContain("flex-1");
    const content = dialog.querySelector('[data-slot="steps-content"]') as HTMLElement;
    expect(content.className).toContain("overflow-y-auto");
    expect(content.className).toContain("min-h-0");
    expect(content.className).toContain("flex-1");

    /* 只读单步页脚两个按钮 44px。 */
    const step1Buttons = Array.from(
      dialog.querySelectorAll('[data-slot="steps-footer"] button'),
    ) as HTMLButtonElement[];
    expect(step1Buttons.map((button) => button.textContent?.trim())).toEqual(["取消", "创建令牌"]);
    for (const button of step1Buttons) {
      expect(button.className).toContain("max-md:h-11");
      expect(button.className).toContain("pointer-coarse:h-11");
    }
    /* 窄屏选择器卡片不参与 flex 分配（随内容自然展开，由 Steps 内容区滚动），无内部高度截断。 */
    const picker = dialog.querySelector('[data-permission-picker="true"]') as HTMLElement;
    expect(picker).not.toBeNull();
    const pickerShell = picker.parentElement as HTMLElement;
    expect(pickerShell.className).toContain("max-md:flex-none");
    expect(pickerShell.parentElement?.className).toContain("md:flex-row");

    /* 写权限两步：已完成步触发器是 Button 且窄屏 44px；确认步页脚两个按钮 44px。 */
    fireEvent.change(within(dialog).getByLabelText("名称"), { target: { value: "部署令牌" } });
    fireEvent.click(within(dialog).getByRole("button", { name: /^部署/ }));
    /* dialog + hideSave：预设差异提示默认折叠（不挤占列表视口；摘要与 chips 仍在底部）。 */
    const presetNotice = within(dialog).getByText("已应用「部署」").closest("details");
    expect(presetNotice).not.toHaveAttribute("open");
    fireEvent.click(within(dialog).getByRole("button", { name: "下一步：确认写权限" }));
    expect(stepOf(dialog, "confirm")).toHaveAttribute("aria-current", "step");
    const stepTrigger = within(stepOf(dialog, "fill")).getByRole("button");
    expect(stepTrigger.className).toContain("max-md:min-h-11");
    expect(stepTrigger.className).toContain("pointer-coarse:min-h-11");
    const step2Buttons = Array.from(
      dialog.querySelectorAll('[data-slot="steps-footer"] button'),
    ) as HTMLButtonElement[];
    expect(step2Buttons.map((button) => button.textContent?.trim())).toEqual(["上一步", "仍要创建"]);
    for (const button of step2Buttons) {
      expect(button.className).toContain("max-md:h-11");
      expect(button.className).toContain("pointer-coarse:h-11");
    }

    /* Dialog 壳：内容区在 dialog 内独立滚动（DialogContent 不承担滚动），窄屏单滚动容器。 */
    const dialogContent = dialog.matches('[data-slot="dialog-content"]')
      ? dialog
      : (dialog.closest('[data-slot="dialog-content"]') as HTMLElement);
    expect(dialogContent.className).toContain("flex-col");
    expect(dialogContent.className).toContain("p-0");
    expect(dialogContent.className).toContain("max-h-");
  });

  it("桌面填写步定高（md+ 撑满视口给列表留 ≥260px）；确认步随内容收缩", async () => {
    mountApi(handler());
    renderPage(<TokensPage />, { route: "/tokens" });
    await screen.findByText("CI 部署");

    const dialog = await openCreateDialog();
    const content = dialog.matches('[data-slot="dialog-content"]')
      ? dialog
      : (dialog.closest('[data-slot="dialog-content"]') as HTMLElement);
    expect(content.className).toContain("md:h-[min(868px");
    fireEvent.change(within(dialog).getByLabelText("名称"), { target: { value: "部署令牌" } });
    fireEvent.click(within(dialog).getByRole("button", { name: /^部署/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: "下一步：确认写权限" }));
    expect(content.className).not.toContain("md:h-");
  });

  it("桌面两栏结构：填写步包装 md:flex-row + 选择器 md:flex-1，选择器内置动作行隐藏", async () => {
    mountApi(handler());
    renderPage(<TokensPage />, { route: "/tokens" });
    await screen.findByText("CI 部署");

    const dialog = await openCreateDialog();
    const picker = dialog.querySelector('[data-permission-picker="true"]') as HTMLElement;
    expect(picker).not.toBeNull();
    expect(picker.getAttribute("data-variant")).toBe("dialog");
    const pickerShell = picker.parentElement as HTMLElement;
    expect(pickerShell.parentElement?.className).toContain("md:flex-row");
    expect(pickerShell.parentElement?.className).toContain("md:min-h-0");
    expect(pickerShell.parentElement?.className).toContain("md:flex-1");
    expect(pickerShell.className).toContain("md:flex-1");
    /* hideSave：dialog 形态不渲染选择器内置「取消」/「创建令牌」动作行。 */
    expect(within(picker).queryByRole("button", { name: "取消" })).toBeNull();
    expect(within(picker).queryByRole("button", { name: "创建令牌" })).toBeNull();
    expect(within(picker).queryByRole("button", { name: /授予 \d+ 项能力/ })).toBeNull();
  });
});
