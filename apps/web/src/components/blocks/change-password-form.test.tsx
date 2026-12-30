// FDE2E Hive web —— 改密表单单测（强改密保留 redirectTo → 改密成功签发 sso_code 回跳 hive）
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router";

const externalNav = vi.hoisted(() => ({ replace: vi.fn(), assign: vi.fn() }));
vi.mock("@/lib/external-nav", () => ({
  replaceExternal: externalNav.replace,
  assignExternal: externalNav.assign,
}));

import { ChangePasswordForm } from "@/components/blocks/change-password-form";

const fetchMock = vi.fn<typeof fetch>();

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function renderForm(initialPath = "/change-password", forced = true) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[initialPath]}>
        <Routes>
          <Route path="/change-password" element={<ChangePasswordForm forced={forced} />} />
          <Route path="/" element={<div>home-page</div>} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

function fillAndSubmit() {
  fireEvent.change(screen.getByLabelText("当前密码"), { target: { value: "initial-pass-123" } });
  fireEvent.change(screen.getByLabelText("新密码"), { target: { value: "rotated-pass-456" } });
  fireEvent.change(screen.getByLabelText("确认新密码"), { target: { value: "rotated-pass-456" } });
  fireEvent.click(screen.getByRole("button", { name: /设置新密码并继续/ }));
}

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
  externalNav.assign.mockReset();
});

describe("ChangePasswordForm", () => {
  it("带合法 hive redirectTo：改密成功后签发 sso_code 并整页回跳（绝对 URL 附 sso_code）", async () => {
    fetchMock.mockImplementation(async (input) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url === "/api/auth/sso/issue") return json({ ssoCode: "sso-cpw" });
      if (url === "/api/auth/password") return json({ ok: true, mustChangePassword: false });
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    const target = "https://hive.fde2e.com/users?x=1";
    renderForm(`/change-password?redirectTo=${encodeURIComponent(target)}`);

    fillAndSubmit();

    await waitFor(() => expect(externalNav.assign).toHaveBeenCalledTimes(1));
    expect(externalNav.assign).toHaveBeenCalledWith(
      "https://hive.fde2e.com/users?x=1&sso_code=sso-cpw",
    );
    const issueCall = fetchMock.mock.calls.find(([input]) => String(input) === "/api/auth/sso/issue");
    expect(JSON.parse(String(issueCall?.[1]?.body))).toEqual({ redirectTo: target });
  });

  it("相对 redirectTo=/users：绝对化为 hive URL 后签发并回跳", async () => {
    fetchMock.mockImplementation(async (input) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url === "/api/auth/sso/issue") return json({ ssoCode: "sso-rel" });
      if (url === "/api/auth/password") return json({ ok: true, mustChangePassword: false });
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderForm(`/change-password?redirectTo=${encodeURIComponent("/users")}`);

    fillAndSubmit();

    await waitFor(() => expect(externalNav.assign).toHaveBeenCalledTimes(1));
    const issueCall = fetchMock.mock.calls.find(([input]) => String(input) === "/api/auth/sso/issue");
    expect(JSON.parse(String(issueCall?.[1]?.body))).toEqual({
      redirectTo: "https://hive.fde2e.com/users",
    });
    expect(externalNav.assign).toHaveBeenCalledWith(
      "https://hive.fde2e.com/users?sso_code=sso-rel",
    );
  });

  it("无 redirectTo：改密成功展示成功态与「进入我的账号」，不签发 sso_code", async () => {
    fetchMock.mockImplementation(async (input) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url === "/api/auth/password") return json({ ok: true, mustChangePassword: false });
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderForm("/change-password");

    fillAndSubmit();

    expect(await screen.findByText("密码已更新")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /进入我的账号/ })).toBeInTheDocument();
    expect(externalNav.assign).not.toHaveBeenCalled();
    expect(
      fetchMock.mock.calls.some(([input]) => String(input) === "/api/auth/sso/issue"),
    ).toBe(false);
  });

  it("非法 redirectTo（外部站点）被忽略：改密成功走默认成功态，不签发", async () => {
    fetchMock.mockImplementation(async (input) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      if (url === "/api/auth/password") return json({ ok: true, mustChangePassword: false });
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderForm(`/change-password?redirectTo=${encodeURIComponent("https://evil.example/")}`);

    fillAndSubmit();

    expect(await screen.findByText("密码已更新")).toBeInTheDocument();
    expect(externalNav.assign).not.toHaveBeenCalled();
  });
});
