// FDE2E Hive web —— /cli/authorize 命令行授权页组件测（change hive-cli §5.3 路径 A）
//
// 覆盖：query 解析（port/redirect_uri/state/challenge/method）、回跳 URL 组装、
// 授权/取消请求体、非法回环地址在发起请求前被拒（防开放重定向）。
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router";

import {
  CliAuthorizePage,
  buildCliCallbackUrl,
  parseCliAuthorizeParams,
} from "@/routes/cli-authorize-page";

const CHALLENGE = "a".repeat(43);

const ME = {
  account: {
    id: "u1",
    username: "alice",
    displayName: "Alice",
    email: "alice@users.hive.internal",
    role: null,
    banned: false,
    kind: "personal",
    parentAccountId: null,
    createdVia: "open",
    mustChangePassword: false,
    initialPasswordExpiresAt: null,
    createdAt: "2026-01-01T00:00:00.000Z",
  },
  mustChangePassword: false,
  capabilities: [],
};

const fetchMock = vi.fn<typeof fetch>();

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
});

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function renderPage(url: string) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[url]}>
        <Routes>
          <Route path="/cli/authorize" element={<CliAuthorizePage />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

function stubApi(authorize: (body: Record<string, unknown>) => unknown) {
  fetchMock.mockImplementation(async (input, init) => {
    const url = String(input);
    if (url === "/api/auth/me") return jsonResponse(200, ME);
    if (url === "/api/cli/token") {
      const body = JSON.parse(String(init?.body ?? "{}")) as Record<string, unknown>;
      return jsonResponse(200, authorize(body));
    }
    return jsonResponse(404, { code: "E_NOT_FOUND", message: "not found" });
  });
  vi.stubGlobal("fetch", fetchMock);
}

describe("parseCliAuthorizeParams", () => {
  it("port 模式：派生 127.0.0.1 回跳地址并保留 state/challenge", () => {
    const result = parseCliAuthorizeParams(
      new URLSearchParams({ port: "51234", state: "st-1", challenge: CHALLENGE, method: "S256" }),
    );
    expect(result).toEqual({
      ok: true,
      value: {
        state: "st-1",
        codeChallenge: CHALLENGE,
        redirectUri: "http://127.0.0.1:51234/callback",
        deviceName: null,
      },
    });
  });

  it("redirect_uri 模式：localhost 合法；非回环/非 http/带 query 一律拒绝", () => {
    const ok = parseCliAuthorizeParams(
      new URLSearchParams({
        redirect_uri: "http://localhost:41000/callback",
        state: "s",
        challenge: CHALLENGE,
        device_name: "mac-studio",
      }),
    );
    expect(ok.ok).toBe(true);
    if (ok.ok) {
      expect(ok.value.redirectUri).toBe("http://localhost:41000/callback");
      expect(ok.value.deviceName).toBe("mac-studio");
    }

    for (const redirect of [
      "https://evil.example/callback",
      "http://127.0.0.1.evil.example:8080/callback",
      "http://10.0.0.1:8080/callback",
      "https://127.0.0.1:8080/callback",
      "http://127.0.0.1:8080/callback?x=1",
      "http://127.0.0.1/callback",
    ]) {
      const rejected = parseCliAuthorizeParams(
        new URLSearchParams({ redirect_uri: redirect, state: "s", challenge: CHALLENGE }),
      );
      expect(rejected.ok).toBe(false);
    }
  });

  it("缺 state / challenge 非法 / 非 S256 / 端口非法 → 明确错误", () => {
    expect(parseCliAuthorizeParams(new URLSearchParams({ port: "1" })).ok).toBe(false);
    expect(
      parseCliAuthorizeParams(new URLSearchParams({ port: "1", state: "s", challenge: "short" })).ok,
    ).toBe(false);
    expect(
      parseCliAuthorizeParams(
        new URLSearchParams({ port: "1", state: "s", challenge: CHALLENGE, method: "plain" }),
      ).ok,
    ).toBe(false);
    expect(
      parseCliAuthorizeParams(new URLSearchParams({ port: "0", state: "s", challenge: CHALLENGE })).ok,
    ).toBe(false);
  });
});

describe("buildCliCallbackUrl", () => {
  it("批准：带 code + state；拒绝：带 error=access_denied + state", () => {
    const approved = new URL(
      buildCliCallbackUrl("http://127.0.0.1:51234/callback", {
        decision: "approve",
        code: "the-code",
        state: "the-state",
      }),
    );
    expect(approved.searchParams.get("code")).toBe("the-code");
    expect(approved.searchParams.get("state")).toBe("the-state");
    expect(approved.searchParams.get("error")).toBeNull();

    const denied = new URL(
      buildCliCallbackUrl("http://127.0.0.1:51234/callback", {
        decision: "deny",
        state: "the-state",
      }),
    );
    expect(denied.searchParams.get("error")).toBe("access_denied");
    expect(denied.searchParams.get("state")).toBe("the-state");
    expect(denied.searchParams.get("code")).toBeNull();
  });
});

describe("CliAuthorizePage", () => {
  it("展示设备/账号/请求能力；点「授权」提交 approve 请求（state/challenge/redirect）", async () => {
    stubApi((body) => ({
      decision: "approve",
      code: "hive-code-1",
      error: null,
      redirectUri: String(body.redirectUri),
      state: String(body.state),
      expiresAt: "2026-11-09T10:05:00.000Z",
    }));
    renderPage(`/cli/authorize?port=51234&state=st-1&challenge=${CHALLENGE}&method=S256`);

    await screen.findByText("授权命令行登录");
    expect(screen.getByText("命令行设备")).toBeInTheDocument();
    await screen.findByText("Alice");
    expect(screen.getByText("账号信息")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /^授权$/ }));

    await waitFor(() => {
      const call = fetchMock.mock.calls.find(([input]) => String(input) === "/api/cli/token");
      expect(call).toBeTruthy();
    });
    const call = fetchMock.mock.calls.find(([input]) => String(input) === "/api/cli/token");
    const body = JSON.parse(String((call?.[1] as RequestInit | undefined)?.body)) as Record<string, unknown>;
    expect(body).toEqual({
      state: "st-1",
      codeChallenge: CHALLENGE,
      method: "S256",
      redirectUri: "http://127.0.0.1:51234/callback",
      decision: "approve",
    });
  });

  it("点「取消」提交 deny 请求（回跳带 error=access_denied 由纯函数保证）", async () => {
    stubApi((body) => ({
      decision: "deny",
      code: null,
      error: "access_denied",
      redirectUri: String(body.redirectUri),
      state: String(body.state),
      expiresAt: null,
    }));
    renderPage(`/cli/authorize?port=51235&state=st-2&challenge=${CHALLENGE}`);

    await screen.findByText("授权命令行登录");
    fireEvent.click(screen.getByRole("button", { name: /取消/ }));

    await waitFor(() => {
      expect(fetchMock.mock.calls.some(([input]) => String(input) === "/api/cli/token")).toBe(true);
    });
    const call = fetchMock.mock.calls.find(([input]) => String(input) === "/api/cli/token");
    const body = JSON.parse(String((call?.[1] as RequestInit | undefined)?.body)) as Record<string, unknown>;
    expect(body.decision).toBe("deny");
    expect(body.redirectUri).toBe("http://127.0.0.1:51235/callback");
  });

  it("非法回跳地址（开放重定向）在发请求前被拒：显示错误且无操作按钮", async () => {
    stubApi(() => ({}));
    renderPage(
      `/cli/authorize?redirect_uri=${encodeURIComponent("https://evil.example/cb")}&state=s&challenge=${CHALLENGE}`,
    );

    await screen.findByText("授权请求无效");
    expect(screen.getByText(/回调地址不是本机回环地址/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^授权$/ })).toBeNull();
    expect(fetchMock.mock.calls.some(([input]) => String(input) === "/api/cli/token")).toBe(false);
  });

  it("服务端拒绝（403）→ 错误 Alert，按钮恢复可用", async () => {
    fetchMock.mockImplementation(async (input) => {
      const url = String(input);
      if (url === "/api/auth/me") return jsonResponse(200, ME);
      return jsonResponse(403, { code: "E_PASSWORD_CHANGE_REQUIRED", message: "请先修改初始密码" });
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage(`/cli/authorize?port=51236&state=st-3&challenge=${CHALLENGE}`);

    await screen.findByText("授权命令行登录");
    fireEvent.click(screen.getByRole("button", { name: /^授权$/ }));

    await screen.findByText("授权失败");
    expect(screen.getByText("请先修改初始密码")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /^授权$/ })).toBeEnabled();
  });
});
