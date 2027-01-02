// FDE2E Hive web —— 路由守卫测（hive 未登录落本地 /login 带 redirectTo / accounts 未登录保留 redirectTo / 已登录带 redirectTo → /authorize 授权确认（不自动签发）/ 强改密门 / 非 admin 权限态）
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";

const externalNav = vi.hoisted(() => ({ replace: vi.fn(), assign: vi.fn() }));
vi.mock("@/lib/external-nav", () => ({
  replaceExternal: externalNav.replace,
  assignExternal: externalNav.assign,
}));

import { RedirectIfAuthenticated, RequireAdmin, RequireAuth } from "@/routes/guards";
import { EntryProvider } from "@/lib/entry-context";
import type { MeResponse } from "@/lib/api";

const ME: MeResponse = {
  account: {
    id: "u1",
    username: "admin1",
    displayName: "管理员",
    email: "admin1@users.hive.internal",
    role: "admin",
    banned: false,
    createdVia: "internal",
    mustChangePassword: false,
    initialPasswordExpiresAt: null,
    createdAt: "2026-11-09T00:00:00.000Z",
    realm: "internal",
    actorKind: "human",
  },
  mustChangePassword: false,
  capabilities: [],
  primaryEmail: "admin1@fde2e.com",
  emails: [],
};

function LoginStub() {
  const location = useLocation();
  const from = (location.state as { from?: string } | null)?.from ?? "";
  return <div>{`login-stub:${location.search}|from=${from}`}</div>;
}

function meResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function ChangePasswordStub() {
  const location = useLocation();
  return <div>{`change-password-stub:${location.search}`}</div>;
}

function AuthorizeStub() {
  const location = useLocation();
  return <div>{`authorize-stub:${location.pathname}${location.search}`}</div>;
}

function renderGuarded(
  meBody: MeResponse | { code: string; message: string },
  status = 200,
  options: {
    admin?: boolean;
    entry?: "hive" | "accounts";
    path?: string;
    fetchMock?: ReturnType<typeof vi.fn<typeof fetch>>;
  } = {},
) {
  const fetchMock =
    options.fetchMock ??
    vi.fn<typeof fetch>().mockResolvedValue(meResponse(meBody, status));
  vi.stubGlobal("fetch", fetchMock);
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  const entry = options.entry ?? "hive";
  return render(
    <QueryClientProvider client={queryClient}>
      <EntryProvider entry={entry}>
        <MemoryRouter initialEntries={[options.path ?? "/secret"]}>
          <Routes>
            <Route
              path="/secret"
              element={
                <RequireAuth>
                  {options.admin ? (
                    <RequireAdmin>{<div>admin-content</div>}</RequireAdmin>
                  ) : (
                    <div>secret-content</div>
                  )}
                </RequireAuth>
              }
            />
            <Route path="/login" element={<LoginStub />} />
            <Route path="/change-password" element={<ChangePasswordStub />} />
            <Route path="/authorize" element={<AuthorizeStub />} />
            <Route path="/switch-account" element={<div>{`switch-account-stub`}</div>} />
          </Routes>
        </MemoryRouter>
      </EntryProvider>
    </QueryClientProvider>,
  );
}

afterEach(() => {
  vi.unstubAllGlobals();
  externalNav.replace.mockReset();
  externalNav.assign.mockReset();
});

describe("RequireAuth", () => {
  it("hive 入口未登录（401）→ 本地 /login 并带当前 hive 绝对 URL 的 redirectTo", async () => {
    renderGuarded({ code: "E_UNAUTHENTICATED", message: "请先登录" }, 401, { entry: "hive" });
    const stub = await screen.findByText(/^login-stub:/);
    const search = (stub.textContent ?? "").split("|from=")[0];
    expect(externalNav.replace).not.toHaveBeenCalled();
    const raw = decodeURIComponent(search.replace(/^login-stub:\?redirectTo=/, ""));
    expect(raw).toBe(`${window.location.origin}/secret`);
  });

  it("hive 入口未登录（401）也保留 path+query+hash 于 redirectTo", async () => {
    renderGuarded({ code: "E_UNAUTHENTICATED", message: "请先登录" }, 401, {
      entry: "hive",
      path: "/secret?tab=1#top",
    });
    const stub = await screen.findByText(/^login-stub:/);
    const search = (stub.textContent ?? "").split("|from=")[0];
    const raw = decodeURIComponent(search.replace(/^login-stub:\?redirectTo=/, ""));
    expect(raw).toBe(`${window.location.origin}/secret?tab=1#top`);
  });

  it("accounts 入口未登录 → 跳 /login（不跨域），无 redirectTo 时保留 state.from", async () => {
    renderGuarded({ code: "E_UNAUTHENTICATED", message: "请先登录" }, 401, { entry: "accounts" });
    expect(await screen.findByText("login-stub:|from=/secret")).toBeInTheDocument();
    expect(externalNav.replace).not.toHaveBeenCalled();
  });

  it("accounts 入口未登录且带 redirectTo → /login 保留 redirectTo", async () => {
    const target = "https://hive.fde2e.com/users?x=1";
    renderGuarded({ code: "E_UNAUTHENTICATED", message: "请先登录" }, 401, {
      entry: "accounts",
      path: `/secret?redirectTo=${encodeURIComponent(target)}`,
    });
    const stub = await screen.findByText(/^login-stub:/);
    expect(stub.textContent).toBe(
      `login-stub:?redirectTo=${encodeURIComponent(target)}|from=`,
    );
  });

  it("已登录且带合法 redirectTo 且会话受众匹配入口 → /authorize?redirectTo=…（不自动签发、不整页跳转）", async () => {
    const target = "https://hive.fde2e.com/users?x=1";
    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.startsWith("/api/auth/me")) return meResponse({ ...ME, sessionAudience: "accounts" });
      return meResponse({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    renderGuarded({ ...ME, sessionAudience: "accounts" }, 200, {
      entry: "accounts",
      path: `/secret?redirectTo=${encodeURIComponent(target)}`,
      fetchMock,
    });
    expect(
      await screen.findByText(
        `authorize-stub:/authorize?redirectTo=${encodeURIComponent(target)}`,
      ),
    ).toBeInTheDocument();
    expect(externalNav.assign).not.toHaveBeenCalled();
    expect(fetchMock.mock.calls.some(([input]) => String(input).includes("/api/auth/sso/"))).toBe(false);
  });

  it("hive 入口会话受众不匹配（accounts）→ 视为未登录跳 /login?redirectTo=<当前 hive URL>，不渲染受保护内容", async () => {
    renderGuarded({ ...ME, sessionAudience: "accounts" }, 200, { entry: "hive" });
    const stub = await screen.findByText(/^login-stub:/);
    expect(screen.queryByText("secret-content")).not.toBeInTheDocument();
    const search = (stub.textContent ?? "").split("|from=")[0];
    expect(externalNav.replace).not.toHaveBeenCalled();
    const raw = decodeURIComponent(search.replace(/^login-stub:\?redirectTo=/, ""));
    expect(raw).toBe(`${window.location.origin}/secret`);
  });

  it("hive 入口会话受众匹配（hive）→ 渲染受保护内容", async () => {
    renderGuarded({ ...ME, sessionAudience: "hive" }, 200, { entry: "hive" });
    expect(await screen.findByText("secret-content")).toBeInTheDocument();
  });

  it("hive 入口 RequireAdmin + 受众不匹配（生产症状）：跳登录页，不渲染 admin-content、不出现「加载失败」", async () => {
    renderGuarded({ ...ME, sessionAudience: "accounts" }, 200, { entry: "hive", admin: true });
    expect(await screen.findByText(/^login-stub:/)).toBeInTheDocument();
    expect(screen.queryByText("admin-content")).not.toBeInTheDocument();
    expect(screen.queryByText("加载失败")).not.toBeInTheDocument();
  });

  it("accounts 入口会话受众不匹配（hive）→ 视为未登录跳 /login，无 redirectTo 保留 state.from", async () => {
    renderGuarded({ ...ME, sessionAudience: "hive" }, 200, { entry: "accounts" });
    expect(await screen.findByText("login-stub:|from=/secret")).toBeInTheDocument();
    expect(screen.queryByText("secret-content")).not.toBeInTheDocument();
  });

  it("accounts 入口已登录且相对 redirectTo=/users → /authorize 携带绝对 hive URL", async () => {
    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.startsWith("/api/auth/me")) return meResponse(ME);
      return meResponse({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    renderGuarded(ME, 200, {
      entry: "accounts",
      path: `/secret?redirectTo=${encodeURIComponent("/users")}`,
      fetchMock,
    });
    expect(
      await screen.findByText(
        `authorize-stub:/authorize?redirectTo=${encodeURIComponent("https://hive.fde2e.com/users")}`,
      ),
    ).toBeInTheDocument();
    expect(externalNav.assign).not.toHaveBeenCalled();
  });

  it("accounts 入口 /switch-account?redirectTo=… 不被守卫弹回 /authorize（切换页可达）", async () => {
    const target = "https://hive.fde2e.com/users";
    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.startsWith("/api/auth/me")) return meResponse(ME);
      return meResponse({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    renderGuarded(ME, 200, {
      entry: "accounts",
      path: `/switch-account?redirectTo=${encodeURIComponent(target)}`,
      fetchMock,
    });
    expect(await screen.findByText("switch-account-stub")).toBeInTheDocument();
  });

  it("mustChangePassword=true → 重定向 /change-password（无 redirectTo 时不带 query）", async () => {
    renderGuarded({ ...ME, mustChangePassword: true, account: { ...ME.account, mustChangePassword: true } });
    expect(await screen.findByText("change-password-stub:")).toBeInTheDocument();
  });

  it("mustChangePassword=true 且带合法 redirectTo → /change-password 保留编码后的绝对 hive target", async () => {
    const target = "https://hive.fde2e.com/users?x=1";
    renderGuarded({ ...ME, mustChangePassword: true, account: { ...ME.account, mustChangePassword: true } }, 200, {
      entry: "accounts",
      path: `/secret?redirectTo=${encodeURIComponent(target)}`,
    });
    expect(
      await screen.findByText(
        `change-password-stub:?redirectTo=${encodeURIComponent(target)}`,
      ),
    ).toBeInTheDocument();
    expect(externalNav.assign).not.toHaveBeenCalled();
  });

  it("mustChangePassword=true 时 /change-password 自身仍放行（不循环重定向）", async () => {
    renderGuarded({ ...ME, mustChangePassword: true, account: { ...ME.account, mustChangePassword: true } }, 200, {
      entry: "accounts",
      path: `/change-password?redirectTo=${encodeURIComponent("https://hive.fde2e.com/users")}`,
    });
    expect(
      await screen.findByText(
        `change-password-stub:?redirectTo=${encodeURIComponent("https://hive.fde2e.com/users")}`,
      ),
    ).toBeInTheDocument();
  });

  it("已登录且无强改密 → 渲染受保护内容", async () => {
    renderGuarded(ME);
    expect(await screen.findByText("secret-content")).toBeInTheDocument();
  });
});

describe("RedirectIfAuthenticated", () => {
  function renderPublic(
    options: { entry?: "hive" | "accounts"; path?: string; me?: MeResponse; fetchMock?: ReturnType<typeof vi.fn<typeof fetch>> } = {},
  ) {
    const fetchMock =
      options.fetchMock ??
      vi
        .fn<typeof fetch>()
        .mockResolvedValue(
          meResponse(options.me ?? { ...ME, mustChangePassword: true, account: { ...ME.account, mustChangePassword: true } }),
        );
    vi.stubGlobal("fetch", fetchMock);
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
    });
    return render(
      <QueryClientProvider client={queryClient}>
        <EntryProvider entry={options.entry ?? "accounts"}>
          <MemoryRouter initialEntries={[options.path ?? "/login"]}>
            <Routes>
              <Route
                path="/login"
                element={
                  <RedirectIfAuthenticated>
                    <div>login-form</div>
                  </RedirectIfAuthenticated>
                }
              />
              <Route path="/change-password" element={<ChangePasswordStub />} />
              <Route path="/authorize" element={<AuthorizeStub />} />
              <Route path="/" element={<div>home-page</div>} />
            </Routes>
          </MemoryRouter>
        </EntryProvider>
      </QueryClientProvider>,
    );
  }

  it("已登录且 mustChangePassword 带 redirectTo → /change-password 保留编码后的绝对 hive target", async () => {
    const target = "https://hive.fde2e.com/users?x=1";
    renderPublic({ path: `/login?redirectTo=${encodeURIComponent(target)}` });
    expect(
      await screen.findByText(`change-password-stub:?redirectTo=${encodeURIComponent(target)}`),
    ).toBeInTheDocument();
    expect(externalNav.assign).not.toHaveBeenCalled();
  });

  it("已登录且 mustChangePassword 无 redirectTo → /change-password", async () => {
    renderPublic();
    expect(await screen.findByText("change-password-stub:")).toBeInTheDocument();
  });

  it("已登录且从账户菜单「添加账号」（state.addAccount）进入 /login → 放行登录表单", async () => {
    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.startsWith("/api/auth/me")) return meResponse(ME);
      return meResponse({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
    });
    render(
      <QueryClientProvider client={queryClient}>
        <EntryProvider entry="accounts">
          <MemoryRouter
            initialEntries={[{ pathname: "/login", state: { addAccount: true } }]}
          >
            <Routes>
              <Route
                path="/login"
                element={
                  <RedirectIfAuthenticated>
                    <div>login-form</div>
                  </RedirectIfAuthenticated>
                }
              />
              <Route path="/" element={<div>home-page</div>} />
            </Routes>
          </MemoryRouter>
        </EntryProvider>
      </QueryClientProvider>,
    );
    expect(await screen.findByText("login-form")).toBeInTheDocument();
    expect(screen.queryByText("home-page")).toBeNull();
  });

  it("accounts 入口会话受众不匹配（hive）→ 视为未登录，渲染登录表单 children（不归位 / 不跳 /authorize）", async () => {
    renderPublic({ entry: "accounts", me: { ...ME, sessionAudience: "hive" } });
    expect(await screen.findByText("login-form")).toBeInTheDocument();
    expect(screen.queryByText("home-page")).not.toBeInTheDocument();
    expect(screen.queryByText(/^authorize-stub:/)).not.toBeInTheDocument();
  });

  it("已登录且非强改密、带 redirectTo → 导航到 /authorize 授权确认（不自动签发、不整页跳转）", async () => {
    const target = "https://hive.fde2e.com/users";
    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url.startsWith("/api/auth/me")) return meResponse(ME);
      return meResponse({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    renderPublic({
      path: `/login?redirectTo=${encodeURIComponent(target)}`,
      fetchMock,
    });
    expect(
      await screen.findByText(
        `authorize-stub:/authorize?redirectTo=${encodeURIComponent(target)}`,
      ),
    ).toBeInTheDocument();
    expect(externalNav.assign).not.toHaveBeenCalled();
    expect(fetchMock.mock.calls.some(([input]) => String(input).includes("/api/auth/sso/"))).toBe(false);
  });
});

describe("RequireAdmin", () => {
  it("hive 入口非 admin → 权限不足态，归位到我的 FDE2E 账号（不重复品牌头于 inline）", async () => {
    renderGuarded({ ...ME, account: { ...ME.account, role: "user" } }, 200, { admin: true });
    expect(await screen.findByText("需要管理员权限")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /回到我的 FDE2E 账号/ })).toBeInTheDocument();
    expect(screen.getByText("Hive 管理端")).toBeInTheDocument();
  });

  it("admin → 放行", async () => {
    renderGuarded(ME, 200, { admin: true });
    expect(await screen.findByText("admin-content")).toBeInTheDocument();
  });

  it("inline 变体：就地渲染权限态，不输出品牌头", async () => {
    const fetchMock = vi
      .fn<typeof fetch>()
      .mockResolvedValue(meResponse({ ...ME, account: { ...ME.account, role: "user" } }));
    vi.stubGlobal("fetch", fetchMock);
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={queryClient}>
        <EntryProvider entry="hive">
          <MemoryRouter initialEntries={["/users"]}>
            <RequireAdmin variant="inline">
              <div>admin-content</div>
            </RequireAdmin>
          </MemoryRouter>
        </EntryProvider>
      </QueryClientProvider>,
    );

    expect(await screen.findByText("需要管理员权限")).toBeInTheDocument();
    expect(screen.queryByText("Hive 管理端")).not.toBeInTheDocument();
  });

  it("internal 非 admin 在 hive 仍被管理组拦下（文案「需要管理员权限」不变）", async () => {
    renderGuarded(
      { ...ME, account: { ...ME.account, role: "user", realm: "internal" } },
      200,
      { admin: true },
    );
    expect(await screen.findByText("需要管理员权限")).toBeInTheDocument();
    expect(screen.getByText("当前账号没有访问该页面的权限。")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /回到我的 FDE2E 账号/ })).toHaveAttribute(
      "href",
      "https://account.fde2e.com/account",
    );
  });

  it("令牌登录会话豁免强改密门且不跳 /authorize（令牌持有即授权）", async () => {
    const tokenMe: MeResponse = {
      ...ME,
      account: { ...ME.account, role: "user", actorKind: "agent", mustChangePassword: true },
      mustChangePassword: true,
      tokenLogin: true,
    };
    const fetchMock = vi.fn<typeof fetch>(async () => meResponse(tokenMe));
    vi.stubGlobal("fetch", fetchMock);
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
    });
    render(
      <QueryClientProvider client={queryClient}>
        <EntryProvider entry="hive">
          <MemoryRouter initialEntries={["/mail"]}>
            <Routes>
              <Route
                path="/mail"
                element={
                  <RequireAuth>
                    <div>mail-page</div>
                  </RequireAuth>
                }
              />
              <Route path="/change-password" element={<ChangePasswordStub />} />
            </Routes>
          </MemoryRouter>
        </EntryProvider>
      </QueryClientProvider>,
    );
    expect(await screen.findByText("mail-page")).toBeInTheDocument();
    expect(screen.queryByText(/change-password-stub/)).toBeNull();
  });
});

describe("守卫壳品牌标识按入口分流", () => {
  it("accounts 入口：GuardFrame 品牌位用 AccountBrandMark（/account-icon/icon-256.png），非 BrandMark", async () => {
    renderGuarded({ ...ME, account: { ...ME.account, role: "user" } }, 200, { admin: true, entry: "accounts" });
    expect(await screen.findByText("需要管理员权限")).toBeInTheDocument();
    const header = document.querySelector("header");
    const img = header?.querySelector('img[data-slot="account-brand-mark"]');
    expect(img).not.toBeNull();
    expect(img?.getAttribute("src")).toBe("/account-icon/icon-256.png");
    /* 预成型超椭圆资产不叠圆角裁剪：img 无 rounded-*、object-contain；
       img 到直接品牌壳层（header）之间无 overflow-hidden（Card 等页面布局容器不计），与 #81 spec 同语义。 */
    expect(img?.className).not.toMatch(/\brounded(-[a-z0-9]+)?\b/);
    expect(img?.className).toContain("object-contain");
    expect(img?.className).not.toContain("overflow-hidden");
    for (let node = img?.parentElement ?? null; node; node = node.parentElement) {
      expect(node.className).not.toContain("overflow-hidden");
      if (node.tagName === "HEADER") break;
    }
    expect(header?.querySelector('[data-slot="brand-mark"]')).toBeNull();
  });

  it("hive 入口：GuardFrame 品牌位保持 BrandMark，不渲染账号站点图标、不请求 /account-icon/*", async () => {
    renderGuarded({ ...ME, account: { ...ME.account, role: "user" } }, 200, { admin: true, entry: "hive" });
    expect(await screen.findByText("需要管理员权限")).toBeInTheDocument();
    const header = document.querySelector("header");
    expect(header?.querySelector('[data-slot="brand-mark"]')).not.toBeNull();
    expect(header?.querySelector('[data-slot="account-brand-mark"]')).toBeNull();
    expect(document.querySelector('img[src^="/account-icon/"]')).toBeNull();
  });
});
