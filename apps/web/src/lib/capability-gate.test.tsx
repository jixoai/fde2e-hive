// FDE2E Hive web —— 能力门单测（useCapabilities / CapabilityGate / CapabilityDenied）
//
// 锁定：只认 capabilities（不枚举 role/kind）、过期能力失败关闭、数组 AND 语义、
// /me 加载中不闪「权限不足」、未登录/无能力时给「权限不足 + 申请路径」。
import type * as React from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render, renderHook, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import type { Capability } from "@/lib/api";
import { CapabilityDenied, CapabilityGate, useCapabilities } from "@/lib/capability-gate";
import { makeMe } from "@/test/list-harness";

function capability(
  name: string,
  expiresAt: string | null = null,
): Capability {
  return { capability: name, source: "manual", expiresAt };
}

function meResponse(capabilities: Capability[]): Response {
  return new Response(JSON.stringify({ ...makeMe(), capabilities }), {
    status: 200,
    headers: { "Content-Type": "application/json" },
  });
}

function stubMe(response: Response): void {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => response.clone()),
  );
}

function makeClient(): QueryClient {
  return new QueryClient({ defaultOptions: { queries: { retry: false } } });
}

function renderWithQuery(ui: React.ReactNode) {
  const client = makeClient();
  return render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>);
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("CapabilityGate", () => {
  it("具备能力时渲染 children", async () => {
    stubMe(meResponse([capability("domains:write")]));
    renderWithQuery(
      <CapabilityGate need="domains:write">
        <button type="button">申请域名</button>
      </CapabilityGate>,
    );
    expect(await screen.findByRole("button", { name: "申请域名" })).toBeInTheDocument();
  });

  it("缺少能力时渲染默认「权限不足」：人话能力名 + 申请路径，不露原始 slug/角色", async () => {
    stubMe(meResponse([capability("domains:read")]));
    renderWithQuery(
      <CapabilityGate need="domains:write">
        <button type="button">申请域名</button>
      </CapabilityGate>,
    );
    expect(await screen.findByText("权限不足")).toBeInTheDocument();
    expect(screen.getByText(/管理域名/)).toBeInTheDocument();
    expect(screen.getByText(/联系管理员/)).toBeInTheDocument();
    expect(screen.queryByText(/domains:write/)).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "申请域名" })).not.toBeInTheDocument();
  });

  it("前缀通配：pay.app:* 匹配任一 pay.app:<appid>:<role> 派生能力", async () => {
    stubMe(meResponse([capability("pay.app:app_AbCdEfGhIjKlMnOpQr:read")]));
    renderWithQuery(
      <CapabilityGate need="pay.app:*">
        <span>可进交易</span>
      </CapabilityGate>,
    );
    expect(await screen.findByText("可进交易")).toBeInTheDocument();
  });

  it("前缀通配不跨族：pay.app:* 不匹配 pay:read", async () => {
    stubMe(meResponse([capability("pay:read")]));
    renderWithQuery(
      <CapabilityGate need="pay.app:*">
        <span>可进交易</span>
      </CapabilityGate>,
    );
    expect(await screen.findByText("权限不足")).toBeInTheDocument();
    expect(screen.queryByText("可进交易")).not.toBeInTheDocument();
  });

  it("数组 need 需全部满足（AND）", async () => {
    stubMe(meResponse([capability("domains:write")]));
    renderWithQuery(
      <CapabilityGate need={["domains:write", "tunnels:write"]}>
        <span>双写动作</span>
      </CapabilityGate>,
    );
    expect(await screen.findByText("权限不足")).toBeInTheDocument();
    expect(screen.queryByText("双写动作")).not.toBeInTheDocument();
  });

  it("过期能力视为不可用（失败关闭）", async () => {
    stubMe(meResponse([capability("domains:write", "2020-01-01T00:00:00.000Z")]));
    renderWithQuery(
      <CapabilityGate need="domains:write">
        <span>可写</span>
      </CapabilityGate>,
    );
    expect(await screen.findByText("权限不足")).toBeInTheDocument();
    expect(screen.queryByText("可写")).not.toBeInTheDocument();
  });

  it("过期时间无法解析时失败关闭（不当作永久能力）", async () => {
    stubMe(meResponse([capability("domains:write", "not-a-date")]));
    renderWithQuery(
      <CapabilityGate need="domains:write">
        <span>可写</span>
      </CapabilityGate>,
    );
    expect(await screen.findByText("权限不足")).toBeInTheDocument();
    expect(screen.queryByText("可写")).not.toBeInTheDocument();
  });

  it("fallback 可覆盖默认权限态", async () => {
    stubMe(meResponse([]));
    renderWithQuery(
      <CapabilityGate need="domains:write" fallback={<span>请先升级套餐</span>}>
        <span>可写</span>
      </CapabilityGate>,
    );
    expect(await screen.findByText("请先升级套餐")).toBeInTheDocument();
  });

  it("加载中渲染 pendingFallback，不闪「权限不足」", async () => {
    let resolveFetch!: (response: Response) => void;
    vi.stubGlobal(
      "fetch",
      vi.fn(
        () =>
          new Promise<Response>((resolve) => {
            resolveFetch = resolve;
          }),
      ),
    );

    renderWithQuery(
      <CapabilityGate need="domains:write" pendingFallback={<span>加载中</span>}>
        <span>可写</span>
      </CapabilityGate>,
    );
    expect(screen.getByText("加载中")).toBeInTheDocument();
    expect(screen.queryByText("权限不足")).not.toBeInTheDocument();

    await act(async () => {
      resolveFetch(meResponse([capability("domains:write")]));
    });
    expect(await screen.findByText("可写")).toBeInTheDocument();
  });

  it("未登录（/me 401 → null）按无能力处理", async () => {
    stubMe(
      new Response(JSON.stringify({ code: "E_UNAUTHENTICATED", message: "登录状态已失效" }), {
        status: 401,
        headers: { "Content-Type": "application/json" },
      }),
    );
    renderWithQuery(
      <CapabilityGate need="domains:write">
        <span>可写</span>
      </CapabilityGate>,
    );
    expect(await screen.findByText("权限不足")).toBeInTheDocument();
  });
});

describe("useCapabilities", () => {
  it("can 按能力集判定：单值 / 数组 AND / 空数组", async () => {
    stubMe(meResponse([capability("domains:write"), capability("audit:read")]));
    const client = makeClient();
    const { result } = renderHook(() => useCapabilities(), {
      wrapper: ({ children }: { children: React.ReactNode }) => (
        <QueryClientProvider client={client}>{children}</QueryClientProvider>
      ),
    });

    await waitFor(() => expect(result.current.isLoading).toBe(false));
    expect(result.current.can("domains:write")).toBe(true);
    expect(result.current.can("tunnels:write")).toBe(false);
    expect(result.current.can(["domains:write", "audit:read"])).toBe(true);
    expect(result.current.can(["domains:write", "tunnels:write"])).toBe(false);
    expect(result.current.can([])).toBe(true);
    expect(result.current.capabilities).toHaveLength(2);
  });
});

describe("CapabilityDenied", () => {
  it("可自定义标题/说明/申请动作", () => {
    render(
      <CapabilityDenied
        need="tokens:write"
        title="需要令牌管理能力"
        description="找管理员开通「管理 API 令牌」后再来。"
        action={<a href="/account">去账户页</a>}
      />,
    );
    expect(screen.getByText("需要令牌管理能力")).toBeInTheDocument();
    expect(screen.getByText("找管理员开通「管理 API 令牌」后再来。")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "去账户页" })).toBeInTheDocument();
  });
});
