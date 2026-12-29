// FDE2E Hive web —— 登录页 Passkey 按钮单测
// 覆盖：不支持时禁用并给原因、begin→get→finish 成功回调、用户取消给可读提示、错误分支。
import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor } from "@testing-library/react";

const mocks = vi.hoisted(() => ({
  beginMutate: vi.fn(),
  finishMutate: vi.fn(),
  detectSupport: vi.fn(),
  getAssertion: vi.fn(),
}));

vi.mock("@/lib/hooks", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/hooks")>();
  return {
    ...actual,
    useWebAuthnLoginBegin: () => ({ mutateAsync: mocks.beginMutate, isPending: false }),
    useWebAuthnLoginFinish: () => ({ mutateAsync: mocks.finishMutate, isPending: false }),
  };
});

vi.mock("@/lib/webauthn-browser", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/webauthn-browser")>();
  return {
    ...actual,
    detectPasskeySupport: mocks.detectSupport,
    getAssertionCredential: mocks.getAssertion,
  };
});

import { PasskeyLoginButton } from "@/components/blocks/passkey-login-button";
import { PasskeyUserCancelledError } from "@/lib/webauthn-browser";
import { ApiError } from "@/lib/api";
import { renderPage } from "@/test/list-harness";

function renderButton(
  props: Partial<React.ComponentProps<typeof PasskeyLoginButton>> = {},
): { onSuccess: ReturnType<typeof vi.fn>; onError: ReturnType<typeof vi.fn> } {
  const onSuccess = vi.fn();
  const onError = vi.fn();
  renderPage(
    <PasskeyLoginButton onSuccess={onSuccess} onError={onError} {...props} />,
    { route: "/login" },
  );
  return { onSuccess, onError };
}

beforeEach(() => {
  mocks.beginMutate.mockReset();
  mocks.finishMutate.mockReset();
  mocks.detectSupport.mockReset();
  mocks.getAssertion.mockReset();
  mocks.detectSupport.mockReturnValue({ supported: true });
});

describe("PasskeyLoginButton", () => {
  it("浏览器不支持时按钮禁用并展示原因", () => {
    mocks.detectSupport.mockReturnValue({
      supported: false,
      reason: "当前浏览器不支持通行密钥（WebAuthn）",
    });
    renderButton();
    const button = screen.getByRole("button", { name: /使用通行密钥（Passkey）登录/ });
    expect(button).toBeDisabled();
    expect(screen.getByText("当前浏览器不支持通行密钥（WebAuthn）")).toBeInTheDocument();
  });

  it("begin → get → finish 成功时回调 onSuccess(mustChangePassword)", async () => {
    mocks.beginMutate.mockResolvedValue({ ceremonyId: "c-1", options: { challenge: "AQID" } });
    mocks.getAssertion.mockResolvedValue({ id: "cred" });
    mocks.finishMutate.mockResolvedValue({ account: { id: "u-1" }, mustChangePassword: false });
    const { onSuccess, onError } = renderButton();

    fireEvent.click(screen.getByRole("button", { name: /使用通行密钥（Passkey）登录/ }));

    await waitFor(() => expect(onSuccess).toHaveBeenCalledWith(false));
    expect(mocks.beginMutate).toHaveBeenCalledWith(undefined);
    expect(mocks.getAssertion).toHaveBeenCalledWith({ challenge: "AQID" });
    expect(mocks.finishMutate).toHaveBeenCalledWith({
      ceremonyId: "c-1",
      credential: { id: "cred" },
    });
    expect(onError).toHaveBeenCalledWith("");
  });

  it("携带 identifier 时传给 begin 与 finish", async () => {
    mocks.beginMutate.mockResolvedValue({ ceremonyId: "c-2", options: {} });
    mocks.getAssertion.mockResolvedValue({ id: "cred" });
    mocks.finishMutate.mockResolvedValue({ account: { id: "u-1" }, mustChangePassword: true });
    const { onSuccess } = renderButton({ identifier: "alice@fde2e.com" });

    fireEvent.click(screen.getByRole("button", { name: /使用通行密钥（Passkey）登录/ }));

    await waitFor(() => expect(onSuccess).toHaveBeenCalledWith(true));
    expect(mocks.beginMutate).toHaveBeenCalledWith("alice@fde2e.com");
    expect(mocks.finishMutate).toHaveBeenCalledWith({
      ceremonyId: "c-2",
      credential: { id: "cred" },
      identifier: "alice@fde2e.com",
    });
  });

  it("用户取消时给出可读提示", async () => {
    mocks.beginMutate.mockResolvedValue({ ceremonyId: "c-3", options: {} });
    mocks.getAssertion.mockRejectedValue(new PasskeyUserCancelledError());
    const { onSuccess, onError } = renderButton();

    fireEvent.click(screen.getByRole("button", { name: /使用通行密钥（Passkey）登录/ }));

    await waitFor(() =>
      expect(onError).toHaveBeenCalledWith("已取消通行密钥登录，可重试或改用密码登录"),
    );
    expect(screen.getByText("已取消通行密钥登录，可重试或改用密码登录")).toBeInTheDocument();
    expect(onSuccess).not.toHaveBeenCalled();
  });

  it("服务端错误（401）展示人话提示且不判成功", async () => {
    mocks.beginMutate.mockResolvedValue({ ceremonyId: "c-4", options: {} });
    mocks.getAssertion.mockResolvedValue({ id: "cred" });
    mocks.finishMutate.mockRejectedValue(new ApiError(401, "E_INVALID_CREDENTIALS", "通行密钥验证失败"));
    const { onSuccess, onError } = renderButton();

    fireEvent.click(screen.getByRole("button", { name: /使用通行密钥（Passkey）登录/ }));

    await waitFor(() => expect(onError).toHaveBeenCalledWith("通行密钥验证失败"));
    expect(onSuccess).not.toHaveBeenCalled();
    expect(screen.getByText("通行密钥验证失败")).toBeInTheDocument();
  });

  it("begin 失败时不调用 get，显示错误", async () => {
    mocks.beginMutate.mockRejectedValue(new ApiError(503, "E_UNAVAILABLE", "Passkey 登录未启用"));
    const { onError } = renderButton();

    fireEvent.click(screen.getByRole("button", { name: /使用通行密钥（Passkey）登录/ }));

    await waitFor(() => expect(onError).toHaveBeenCalledWith("Passkey 登录未启用"));
    expect(mocks.getAssertion).not.toHaveBeenCalled();
  });
});
