// FDE2E Hive web —— hive 管理端 `/` 重定向单测（admin → /users；非 admin → 第一个可见自助条目；无可见条目 → 权限态）
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";

import { HiveIndexRedirect } from "@/routes/hive-index-redirect";
import { EntryProvider } from "@/lib/entry-context";
import type { Capability } from "@/lib/api";
import { json, makeMe, mountApi } from "@/test/list-harness";
import { resetUrlTokenForTests, setActiveUrlToken } from "@/lib/url-token";

function PathStub({ label }: { label: string }) {
  const location = useLocation();
  return <div>{`${label}:${location.pathname}`}</div>;
}

function renderIndex(
  capabilities: Capability[] = [],
  account = makeMe().account,
  quickAccessItems: unknown[] = [],
) {
  mountApi((url) => {
    if (url.startsWith("/api/auth/me")) return json({ ...makeMe(account), capabilities });
    if (url.startsWith("/api/agent-quick-access")) return json({ items: quickAccessItems });
    throw new Error(`unexpected request: ${url}`);
  });
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <EntryProvider entry="hive">
        <MemoryRouter initialEntries={["/"]}>
          <Routes>
            <Route path="/" element={<HiveIndexRedirect />} />
            <Route path="/users" element={<PathStub label="users-page" />} />
            <Route path="/tunnels" element={<PathStub label="tunnels-page" />} />
            <Route path="/webrtc" element={<PathStub label="webrtc-page" />} />
            <Route path="/agent-quick-access" element={<PathStub label="quick-access-page" />} />
          </Routes>
        </MemoryRouter>
      </EntryProvider>
    </QueryClientProvider>,
  );
}

afterEach(() => {
  vi.unstubAllGlobals();
  resetUrlTokenForTests();
});

describe("HiveIndexRedirect", () => {
  it("admin → /users（员工列表）", async () => {
    renderIndex([], makeMe({ role: "admin", realm: "internal" }).account);
    expect(await screen.findByText("users-page:/users")).toBeInTheDocument();
  });

  it("非 admin internal 员工持 tunnels:read → 落到第一个可见自助条目 /tunnels", async () => {
    renderIndex(
      [{ capability: "tunnels:read", source: "manual", expiresAt: null }],
      makeMe({ role: "user", realm: "internal" }).account,
    );
    expect(await screen.findByText("tunnels-page:/tunnels")).toBeInTheDocument();
  });

  it("非 admin 持 webrtc:read + mail.basic → 落到首个可见条目（webrtc 在 mail 之前）", async () => {
    renderIndex(
      [
        { capability: "webrtc:read", source: "manual", expiresAt: null },
        { capability: "mail.basic", source: "manual", expiresAt: null },
      ],
      makeMe({ role: "user", realm: "internal" }).account,
    );
    expect(await screen.findByText("webrtc-page:/webrtc")).toBeInTheDocument();
  });

  it("非 admin 有挂靠 → 落到 /agent-quick-access（AI 员工直达是员工管理组首个可见条目）", async () => {
    renderIndex([], makeMe({ role: "user", realm: "internal" }).account, [
      {
        id: "att-quick-1",
        agentAccountId: "agent-1",
        agentUsername: "apple-agent",
        agentDisplayName: "Apple",
        createdAt: "2026-12-20T10:12:00.000Z",
        expiresAt: null,
        quickLoginToken: "hive_tok",
        quickLoginTokenPrefix: "hive_tok",
        quickLoginTokenExpiresAt: null,
      },
    ]);
    expect(await screen.findByText("quick-access-page:/agent-quick-access")).toBeInTheDocument();
  });

  it("非 admin internal 挂靠查询 pending 时不闪「没有可用的 Hive 应用」空态，结果返回后再落 /agent-quick-access", async () => {
    let release: ((value: Response) => void) | null = null;
    const pending = new Promise<Response>((resolve) => {
      release = resolve;
    });
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "user", realm: "internal" }));
      if (url.startsWith("/api/agent-quick-access")) return pending as unknown as Response;
      throw new Error(`unexpected request: ${url}`);
    });
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
    });
    render(
      <QueryClientProvider client={queryClient}>
        <EntryProvider entry="hive">
          <MemoryRouter initialEntries={["/"]}>
            <Routes>
              <Route path="/" element={<HiveIndexRedirect />} />
              <Route path="/agent-quick-access" element={<PathStub label="quick-access-page" />} />
            </Routes>
          </MemoryRouter>
        </EntryProvider>
      </QueryClientProvider>,
    );
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(screen.queryByText("当前账号没有可用的 Hive 应用")).toBeNull();
    release!(
      json({
        items: [
          {
            id: "att-quick-1",
            agentAccountId: "agent-1",
            agentUsername: "apple-agent",
            agentDisplayName: "Apple",
            createdAt: "2026-12-20T10:12:00.000Z",
            expiresAt: null,
            quickLoginToken: "hive_tok",
            quickLoginTokenPrefix: "hive_tok",
            quickLoginTokenExpiresAt: null,
          },
        ],
      }),
    );
    expect(await screen.findByText("quick-access-page:/agent-quick-access")).toBeInTheDocument();
  });

  it("admin 在挂靠查询 pending 时仍立即落 /users（不被挂靠查询阻塞）", async () => {
    const requests: string[] = [];
    mountApi((url) => {
      requests.push(url);
      if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "admin", realm: "internal" }));
      if (url.startsWith("/api/agent-quick-access")) {
        return new Promise<Response>(() => undefined) as unknown as Response;
      }
      throw new Error(`unexpected request: ${url}`);
    });
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
    });
    render(
      <QueryClientProvider client={queryClient}>
        <EntryProvider entry="hive">
          <MemoryRouter initialEntries={["/"]}>
            <Routes>
              <Route path="/" element={<HiveIndexRedirect />} />
              <Route path="/users" element={<PathStub label="users-page" />} />
            </Routes>
          </MemoryRouter>
        </EntryProvider>
      </QueryClientProvider>,
    );
    expect(await screen.findByText("users-page:/users")).toBeInTheDocument();
    // admin 不需要挂靠查询：既不发请求也不被其 pending 阻塞
    expect(requests.some((url) => url.startsWith("/api/agent-quick-access"))).toBe(false);
  });

  it("admin 有挂靠 → 仍落 /users（AI 员工直达排在 admin 条目之后）", async () => {
    renderIndex([], makeMe({ role: "admin", realm: "internal" }).account, [
      {
        id: "att-quick-1",
        agentAccountId: "agent-1",
        agentUsername: "apple-agent",
        agentDisplayName: "Apple",
        createdAt: "2026-12-20T10:12:00.000Z",
        expiresAt: null,
        quickLoginToken: "hive_tok",
        quickLoginTokenPrefix: "hive_tok",
        quickLoginTokenExpiresAt: null,
      },
    ]);
    expect(await screen.findByText("users-page:/users")).toBeInTheDocument();
  });

  it("非 admin 无任何能力 → 不渲染空白页，给「没有可用的 Hive 应用」权限态与回 accounts 入口", async () => {
    renderIndex([], makeMe({ role: "user", realm: "internal" }).account);
    expect(await screen.findByText("当前账号没有可用的 Hive 应用")).toBeInTheDocument();
    const back = screen.getByRole("button", { name: "返回 FDE2E 账号" });
    expect(back.getAttribute("href")).toBe("https://account.fde2e.com/");
  });

  it("URL 令牌模式：返回 FDE2E 账号外链带 token 查询", async () => {
    setActiveUrlToken("tok-tab");
    renderIndex([], makeMe({ role: "user", realm: "internal" }).account);
    expect(await screen.findByText("当前账号没有可用的 Hive 应用")).toBeInTheDocument();
    const back = screen.getByRole("button", { name: "返回 FDE2E 账号" });
    expect(back.getAttribute("href")).toBe("https://account.fde2e.com/?token=tok-tab");
  });
});
